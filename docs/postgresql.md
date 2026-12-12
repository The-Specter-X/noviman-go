# PostgreSQL cutover and recovery

The new binary requires PostgreSQL. It will refuse a missing schema or a different migration version. The one-time tool reads version 3 of the previous **Go** schema from MariaDB or SQLite and transfers it to a fresh database. It never writes to the source. Android’s local SQLite database stays on the phone.

## Upgrade an existing PostgreSQL installation

For a database already running migrations 001–004, back up the database and media and stop application writers. Use the updated binary with the database owner DSN to run `./noviman migrate`, then `psql "$NOVIMAN_DSN" -v ON_ERROR_STOP=1 -f deploy/postgresql/runtime.sql`. Do not run the legacy importer on this database. Run `ANALYZE` and restart the service with the restricted runtime DSN. Keep the original MFA key. Migration 005 backfills translation identities and changes three foreign keys, so allow a maintenance window on a large installation. Only the database owner should have CREATE privileges on the application schema.

Verify a previously purchased chapter and progress, staff sign-in, and a test verification message. Check failed mail attempts in logs and review `SELECT area, count(*), max(attempts) FROM media_removals GROUP BY area` for storage failures. Purge testing belongs in an isolated copy.

## 1. Prepare and rehearse

Use the same release for the schema, importer and server. Keep the old binary, configuration, database and media intact. Test a restore of a consistent source backup plus `NOVIMAN_DATA` on a separate host. Check free space for PostgreSQL tables, indexes, temporary files, backups, WAL and both media trees. Measure downtime with this copy.

Install PostgreSQL 17 or later with `pg_trgm` available. Use a dedicated empty database with UTF-8 encoding and a non-superuser owner. For example, from a PostgreSQL operator account run the following commands once. Use your normal secret manager or peer authentication. For password authentication, use interactive `psql` and `\password` for each login and a protected password file, without passwords in shell history.

```sh
createuser --no-superuser --no-createdb --no-createrole noviman_owner
createuser --no-superuser --no-createdb --no-createrole noviman_runtime
createdb --owner=noviman_owner --encoding=UTF8 --template=template0 noviman_pg
```

The examples below use loopback PostgreSQL on the same machine. Restrict database listeners to the local machine. Use a certificate-verified connection for a remote database. Substitute the correct authentication parameters. If the database service manages extensions, ask the operator to install `pg_trgm` in `public` first.

```sh
go build -trimpath -o noviman ./cmd/noviman
export NOVIMAN_DSN='postgresql://noviman_owner@127.0.0.1/noviman_pg'
./noviman migrate
```

A brand new installation can skip the import and go directly to step 3. Do not run the demo seeder on a production database. The importer expects only untouched migration defaults. Do not start any service, including a scheduler, against this new database yet.

## 2. Transfer the old installation

Use Python 3.10 or later in an isolated environment. The dependencies are only for this operation.

```sh
python3 -m venv /tmp/noviman-transfer
. /tmp/noviman-transfer/bin/activate
python -m pip install 'psycopg[binary]>=3.2,<4' 'PyMySQL>=1.1,<2'
```

For MariaDB, use a local read-only account with SELECT on the source database and InnoDB tables. Set `NOVIMAN_OLD_USER` and `NOVIMAN_OLD_PASSWORD` securely. The default is loopback port 3306, with optional `NOVIMAN_OLD_PORT` or `NOVIMAN_OLD_SOCKET`. For SQLite use the path to the old file, with its WAL files if present.

Choose **one** rehearsal command. The default run copies the complete snapshot, validates it, then rolls back. Keep the output of counts for comparison.

```sh
python tools/import_legacy.py --mariadb noviman
# Or, for an old local SQLite installation
python tools/import_legacy.py --sqlite /srv/noviman/var/noviman.sqlite
```

For the real cutover, put the public site and API behind maintenance responses. Stop the old service, publisher, uploads and any other writers. Capture and verify a final database backup and a matching copy of `NOVIMAN_DATA/public` and `NOVIMAN_DATA/private`. Run the same command with `--apply` appended once against the final source. Remove old credentials from the environment. Preserve the old installation until the rollback window has passed.

The importer uses a read-only snapshot and a single PostgreSQL transaction. It retains account and content IDs, password hashes, purchase and wallet records, progress and anchors, settings, tickets, reports, audit history and comic manifests. It checks counts, compares each wallet balance, purchase and reading percentage, restores identity sequences and writes a receipt. A constraint violation or invalid value cancels the transaction. Investigate any failure on a copy. Never bypass integrity checks to force cutover. Old sessions, remember tokens and mail links are retired. Reissue verification links as needed.

## 3. Authorize and validate

As the owner, inspect the receipt after import, grant only runtime permissions and refresh the planner statistics.

```sh
psql "$NOVIMAN_DSN" -v ON_ERROR_STOP=1 -c 'SELECT imported_at, counts FROM import_receipt'
psql "$NOVIMAN_DSN" -v ON_ERROR_STOP=1 -f deploy/postgresql/runtime.sql
vacuumdb --analyze-only --dbname="$NOVIMAN_DSN"
```

Generate a 32-byte key with `openssl rand -hex 32` once in a secure environment. Store it separately as `NOVIMAN_MFA_KEY` and keep an encrypted recovery copy. The service and operator commands must use the same key. Losing or changing it requires re-enrolling staff. Keep system clocks synchronized. Remove demo credentials before exposing the site. For each imported verified administrator use `./noviman rotate-staff-key USERNAME` at a private terminal and enroll the displayed secret in an authenticator. Wait for a new code after using one. Never send secrets in tickets or logs.

Configure the service with the runtime DSN, its persistent MFA key and the correct media directory. The service does not need the owner credentials.

```sh
export NOVIMAN_DSN='postgresql://noviman_runtime@127.0.0.1/noviman_pg'
export NOVIMAN_ENV=production
export NOVIMAN_ORIGIN=https://medisonjan.ir
export NOVIMAN_LISTEN=127.0.0.1:8000
export NOVIMAN_DATA=/srv/noviman/var
export NOVIMAN_TRUSTED_PROXIES=127.0.0.1
./noviman serve
```

Before reopening access, verify a guest and a signed-in reader, an owned and a locked translation, a multi-page comic, resume position, balances, staff sign-in, an existing ticket, and image access. Android users with an expired token can sign out and back in. Ensure scheduled publications, pending email delivery and payment processing are controlled during testing. The built-in mail spool requires an external delivery service. Configure the CDN to cache only public assets as described in the README.

## 4. Rollback and ongoing recovery

Before accepting new writes, stop the new service and restore the old binary, configuration and matching media tree to resume from the frozen source. Once the new service has accepted writes, switching back blindly loses those changes. Pause writes again and recover PostgreSQL or reconcile all new activity, especially purchases and credits, before resuming. There is no dual-write path.

Back up PostgreSQL and private media together, encrypt copies off the VPS, and keep the MFA wrapping key in a separate recovery store. Use tested base backups plus archived WAL when a daily dump would risk too much data. Check a logical restore periodically in an isolated database with the same extensions. Run restore checks without a publishing worker or live email transport.

```sh
# Use a backup role able to read all Noviman tables. Set BACKUP_DSN separately.
umask 077
pg_dump -Fc --file=noviman.dump "$BACKUP_DSN"
createdb noviman_restore_check
pg_restore --exit-on-error --no-owner --no-acl --dbname=noviman_restore_check noviman.dump
psql -d noviman_restore_check -c 'SELECT count(*), sum(coins) FROM wallet_entries'
```

Monitor disk headroom, backup age, failed logins, API errors and the age of queued events. Alert if the oldest job keeps growing across delivery cycles.

```sql
SELECT count(*) AS pending, now() - min(created_at) AS oldest FROM notification_jobs;
```
