package noviman

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

//go:embed migrations/*.sql
var migrations embed.FS

type Config struct {
	ComicHost      *ComicHost
	MFAKey         []byte
	DSN, DataDir   string
	Production     bool
	TrustedProxies TrustedProxies
}
type Store struct {
	DB     *sql.DB
	Config Config
}
type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}
type queries struct {
	ctx context.Context
	q   queryer
}
type Row map[string]any
type failure struct {
	status  int
	message string
}

func (e failure) Error() string { return e.message }
func require(ok bool, status int, msg string) {
	if !ok {
		panic(failure{status, msg})
	}
}
func check(err error) {
	if err != nil {
		panic(err)
	}
}
func commandError(err *error) {
	if v := recover(); v != nil {
		if e, ok := v.(error); ok {
			*err = e
		} else {
			panic(v)
		}
	}
}

// A query or domain error aborts the transaction before the HTTP or CLI boundary handles it.
func (s *Store) transaction(ctx context.Context, fn func(queries)) {
	tx, e := s.DB.BeginTx(ctx, nil)
	check(e)
	defer tx.Rollback()
	fn(queries{ctx, tx})
	check(tx.Commit())
}
func (q queries) rows(stmt string, args ...any) []Row {
	rs, e := q.q.QueryContext(q.ctx, stmt, args...)
	check(e)
	defer rs.Close()
	cols, e := rs.Columns()
	check(e)
	result := []Row{}
	vals := make([]any, len(cols))
	dest := make([]any, len(cols))
	for i := range cols {
		dest[i] = &vals[i]
	}
	for rs.Next() {
		check(rs.Scan(dest...))
		row := make(Row, len(cols))
		for i, k := range cols {
			v := vals[i]
			switch x := v.(type) {
			case []byte:
				v = string(x)
			case time.Time:
				v = x.UTC().Format(time.DateTime)
			}
			row[k] = v
		}
		result = append(result, row)
	}
	check(rs.Err())
	return result
}
func (q queries) find(stmt string, args ...any) Row {
	rs := q.rows(stmt, args...)
	if len(rs) == 0 {
		return nil
	}
	return rs[0]
}
func (q queries) one(stmt string, args ...any) Row {
	r := q.find(stmt, args...)
	require(r != nil, 404, "یافت نشد")
	return r
}
func (q queries) exec(stmt string, args ...any) sql.Result {
	v, e := q.q.ExecContext(q.ctx, stmt, args...)
	check(e)
	return v
}
func (q queries) insert(stmt string, args ...any) int64 {
	return num(q.one(stmt+" RETURNING id", args...)["id"])
}
func (q queries) lockUser(id int64) {
	q.one("SELECT id FROM users WHERE id=$1 FOR UPDATE", id)
}
func str(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}
func num(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case nil:
		return 0
	}
	n, _ := strconv.ParseInt(str(v), 10, 64)
	return n
}
func flag(v any) bool { return v == true || num(v) != 0 }
func now() time.Time  { return time.Now().UTC() }
func Open(c Config) (*Store, error) {
	if c.DataDir == "" {
		c.DataDir = "var"
	}
	if e := os.MkdirAll(c.DataDir, 0700); e != nil {
		return nil, e
	}
	if c.DSN == "" {
		return nil, errors.New("NOVIMAN_DSN must identify a PostgreSQL database")
	}
	cfg, err := pgx.ParseConfig(c.DSN)
	if err != nil {
		return nil, fmt.Errorf("PostgreSQL configuration: %w", err)
	}
	cfg.RuntimeParams["timezone"] = "UTC"
	cfg.RuntimeParams["application_name"] = "noviman"
	cfg.RuntimeParams["idle_in_transaction_session_timeout"] = "30s"
	cfg.ConnectTimeout = 5 * time.Second
	db := stdlib.OpenDB(*cfg)
	db.SetMaxOpenConns(24)
	db.SetMaxIdleConns(6)
	db.SetConnMaxIdleTime(5 * time.Minute)
	db.SetConnMaxLifetime(30 * time.Minute)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db, c}, nil
}

// The lock is released on both commit and rollback. DDL and its version marker
// are atomic, even when several instances start during a rolling deployment.
func (s *Store) Migrate(ctx context.Context) (err error) {
	defer commandError(&err)
	s.transaction(ctx, func(q queries) {
		q.exec("SELECT pg_advisory_xact_lock(779110821)")
		q.exec("CREATE TABLE IF NOT EXISTS schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())")
		files, e := migrations.ReadDir("migrations")
		check(e)
		applied := q.rows("SELECT name FROM schema_migrations ORDER BY name")
		for i, row := range applied {
			if i >= len(files) || row["name"] != files[i].Name() {
				panic(errors.New("unexpected schema history, use a fresh database for this pre-release"))
			}
		}
		for _, file := range files[len(applied):] {
			source, e := migrations.ReadFile("migrations/" + file.Name())
			check(e)
			q.exec(string(source))
			if file.Name() == "001_core.sql" {
				seedDefaults(q)
			}
			q.exec("INSERT INTO schema_migrations(name) VALUES ($1)", file.Name())
		}
	})
	return nil
}

// Serving and background workers never need CREATE, ALTER or DROP privileges.
func (s *Store) CheckSchema(ctx context.Context) error {
	files, err := migrations.ReadDir("migrations")
	if err != nil {
		return err
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT name FROM schema_migrations ORDER BY name")
	if err != nil {
		return fmt.Errorf("check PostgreSQL schema (run noviman migrate): %w", err)
	}
	defer rows.Close()
	mismatch := errors.New("database schema does not match the binary, check the deployment and run noviman migrate")
	i := 0
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		if i >= len(files) || files[i].Name() != name {
			return mismatch
		}
		i++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if i != len(files) {
		return mismatch
	}
	return nil
}
