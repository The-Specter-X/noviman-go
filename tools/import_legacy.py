"""One-time offline transfer from the last Go schema into a fresh PostgreSQL DB.

Run once without --apply, then repeat with --apply under a write freeze.
No legacy client or schema is used by the Go binary.
"""
import argparse
from contextlib import closing
from itertools import zip_longest
import json
import os
from pathlib import Path
import sqlite3
import sys

import psycopg
from psycopg import sql

# Parents before children. Only known source columns may be discarded.
TABLES = """
users genres novels genre_novel groups group_user projects chapters translations
translation_revisions bookmarks follows ratings entitlements reading_progress
reactions comments comment_votes reports notifications tickets ticket_messages
coin_packages wallet_entries audit_logs mobile_orders mobile_comic_segments
go_reader_settings go_group_posts go_group_preferences go_admin_credits
go_login_history go_read_visits go_chapter_rates
""".split()
SKIP = {"users": {"remember_token"}, "notifications": {"type", "notifiable_type"}}
RENAME = {
    ("notifications", "notifiable_id"): "user_id",
    ("reading_progress", "mobile_version"): "anchor_version",
    ("reading_progress", "mobile_anchor"): "anchor",
}
DEFAULTS = {"genres", "coin_packages", "chapter_rates"}


def require(ok, message):
    if not ok:
        raise ValueError(message)


def source_db(args):
    if args.sqlite:
        db = sqlite3.connect(Path(args.sqlite).resolve(strict=True).as_uri() + "?mode=ro", uri=True)
        db.execute("BEGIN")
        return db
    import pymysql

    db = pymysql.connect(
        host="127.0.0.1", port=int(os.getenv("NOVIMAN_OLD_PORT", "3306")),
        unix_socket=os.getenv("NOVIMAN_OLD_SOCKET"), user=os.environ["NOVIMAN_OLD_USER"],
        password=os.environ["NOVIMAN_OLD_PASSWORD"], database=args.mariadb,
        charset="utf8mb4", cursorclass=pymysql.cursors.SSCursor,
    )
    with db.cursor() as cur:
        cur.execute("SET time_zone = '+00:00'")
        cur.execute("SET SESSION TRANSACTION ISOLATION LEVEL REPEATABLE READ")
        cur.execute("START TRANSACTION WITH CONSISTENT SNAPSHOT, READ ONLY")
    return db


def copy_table(src, dst, old, new):
    dest = sql.Identifier(new)
    metadata = dst.execute("""
        SELECT column_name, data_type, is_identity
        FROM information_schema.columns WHERE table_schema=current_schema() AND table_name=%s
    """, (new,)).fetchall()
    types = {k: typ for k, typ, _ in metadata}
    count = 0
    src.execute(f"SELECT * FROM `{old}`" + (" ORDER BY id" if old == "comments" else ""))
    keep = {}
    for i, column in enumerate(src.description):
        name = column[0]
        if name in SKIP.get(old, set()):
            continue
        mapped = RENAME.get((old, name), name)
        require(mapped in types, f"Unrecognized source column {old}.{name}")
        keep[i] = mapped
    cols = sql.SQL(",").join(map(sql.Identifier, keep.values()))
    with dst.cursor() as cursor, cursor.copy(
        sql.SQL("COPY {} ({}) FROM STDIN").format(dest, cols)
    ) as copy:
        for row in src:
            values = []
            for index, name in keep.items():
                v = row[index]
                if v is not None and types[name] == "boolean":
                    require(v in (0, 1), f"Invalid boolean in {old}.{name}")
                    v = bool(v)
                values.append(v)
            copy.write_row(values)
            count += 1
    result = dst.execute(sql.SQL("SELECT count(*) FROM {}").format(dest)).fetchone()[0]
    require(result == count, f"Row count mismatch for {old}")
    if any(identity == "YES" for _, _, identity in metadata):
        next_id = dst.execute(sql.SQL("SELECT coalesce(max(id), 0)+1 FROM {}").format(dest)).fetchone()[0]
        # RESTART rolls back with the transaction, unlike setval().
        dst.execute(sql.SQL("ALTER TABLE {} ALTER COLUMN id RESTART WITH {}").format(
            dest, sql.Literal(next_id)))
    return count


def verify_rows(src, dst, query, name):
    src.execute(query)
    with dst.cursor(name=name) as other:
        other.execute(query)
        require(all(a == b for a, b in zip_longest(src, other)), f"{name} mismatch")


def transfer(src, dst):
    dst.execute("SET LOCAL TIME ZONE 'UTC'")
    dst.execute("SET LOCAL lock_timeout = '5s'")
    dst.execute("SELECT pg_advisory_xact_lock(779110821)")
    src.execute("SELECT version FROM go_migrations ORDER BY version")
    require([r[0] for r in src] == [1, 2, 3], "Source must be Go schema version 3")
    src.execute("SELECT DISTINCT notifiable_type FROM notifications")
    require(all(r[0] == r"App\Models\User" for r in src), "Unknown notification recipient type")
    versions = dst.execute("SELECT name FROM schema_migrations ORDER BY name").fetchall()
    require([v[0] for v in versions] == [f"00{i}.sql" for i in range(1, 6)],
            "Use a fresh database migrated by this release")
    for (name,) in dst.execute("""SELECT tablename FROM pg_tables WHERE schemaname=current_schema()
            AND tablename <> 'schema_migrations' ORDER BY tablename""").fetchall():
        table = sql.Identifier(name)
        dst.execute(sql.SQL("LOCK TABLE {} IN ACCESS EXCLUSIVE MODE").format(table))
        if name not in DEFAULTS:
            require(dst.execute(sql.SQL("SELECT 1 FROM {} LIMIT 1").format(table)).fetchone() is None,
                    f"Target table {name} has data. Use a fresh, offline PostgreSQL database")
    require(dst.execute("""SELECT (SELECT count(*) FROM genres)=19 AND
        (SELECT count(*) FROM coin_packages)=5 AND
        (SELECT count(*) FROM chapter_rates WHERE coins IS NULL)=2""").fetchone()[0],
        "Target defaults have been changed")
    for name in DEFAULTS:
        dst.execute(sql.SQL("DELETE FROM {}").format(sql.Identifier(name)))

    counts = {}
    for old in TABLES:
        new = "translation_groups" if old == "groups" else old.removeprefix("go_").removeprefix("mobile_")
        counts[new] = copy_table(src, dst, old, new)
    src.execute("SELECT novel_id FROM go_comic_series")
    for (novel_id,) in src:
        require(dst.execute("UPDATE novels SET format='comic' WHERE id=%s", (novel_id,)).rowcount == 1,
                "Missing comic series")
    require(counts["chapter_rates"] == 2, "Missing chapter rates")
    verify_rows(src, dst, "SELECT user_id,SUM(coins) FROM wallet_entries GROUP BY user_id ORDER BY user_id",
                "wallet_balances")
    verify_rows(src, dst, "SELECT id,user_id,translation_id,source FROM entitlements ORDER BY id", "ownership")
    verify_rows(src, dst, "SELECT id,user_id,translation_id,percent FROM reading_progress ORDER BY id", "progress")
    dst.execute("INSERT INTO import_receipt(counts) VALUES (%s)", (json.dumps(counts),))
    print(json.dumps(counts, indent=2, sort_keys=True))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    source = parser.add_mutually_exclusive_group(required=True)
    source.add_argument("--sqlite", metavar="PATH")
    source.add_argument("--mariadb", metavar="DATABASE")
    parser.add_argument("--apply", action="store_true", help="commit instead of rolling back")
    args = parser.parse_args()
    with closing(source_db(args)) as old, closing(old.cursor()) as src:
        with psycopg.connect(os.environ["NOVIMAN_DSN"]) as db:
            transfer(src, db)
            if not args.apply:
                db.rollback()
    print("Import committed." if args.apply else "Rehearsal passed. Rolled back.")


if __name__ == "__main__":
    try:
        main()
    except psycopg.Error as exc:
        # Data in COPY errors or connection strings may be sensitive.
        print(f"Import failed. SQLSTATE {exc.sqlstate}, constraint {exc.diag.constraint_name}, "
              f"table {exc.diag.table_name}. Check database and source integrity.", file=sys.stderr)
        sys.exit(1)
    except (ValueError, KeyError, OSError) as exc:
        sys.exit(str(exc))
