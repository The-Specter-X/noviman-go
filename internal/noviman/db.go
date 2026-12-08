package noviman

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite"
)

//go:embed migrations/001.sql
var baseline string

//go:embed migrations/002.sql
var readerUpdates string

//go:embed migrations/003.sql
var accountTools string

type Config struct {
	Driver, DSN, DataDir, Origin string
	Production                   bool
	TrustedProxies               TrustedProxies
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
	for rs.Next() {
		vals := make([]any, len(cols))
		dest := make([]any, len(cols))
		for i := range cols {
			dest[i] = &vals[i]
		}
		check(rs.Scan(dest...))
		row := Row{}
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
	v, e := q.exec(stmt, args...).LastInsertId()
	check(e)
	return v
}
func (q queries) lockUser(id int64) { q.exec("UPDATE users SET id=id WHERE id=?", id) }
func str(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}
func num(v any) int64 { n, _ := strconv.ParseInt(str(v), 10, 64); return n }
func flag(v any) bool { return v == true || num(v) != 0 }
func now() string     { return time.Now().UTC().Format(time.DateTime) }
func Open(c Config) (*Store, error) {
	if c.DataDir == "" {
		c.DataDir = "var"
	}
	if e := os.MkdirAll(c.DataDir, 0700); e != nil {
		return nil, e
	}
	if c.Driver == "" {
		c.Driver = "sqlite"
	}
	dsn := c.DSN
	switch c.Driver {
	case "sqlite":
		if dsn == "" {
			dsn = filepath.Join(c.DataDir, "noviman.sqlite")
		}
		sep := "?"
		if strings.Contains(dsn, "?") {
			sep = "&"
		}
		dsn += sep + "_pragma=foreign_keys(1)&_pragma=busy_timeout(10000)&_txlock=immediate"
	case "mysql", "mariadb":
		c.Driver = "mysql"
		if dsn == "" {
			return nil, errors.New("NOVIMAN_DSN is required for MariaDB")
		}
		mc, e := mysql.ParseDSN(dsn)
		if e != nil {
			return nil, e
		}
		mc.ParseTime = false
		if mc.Params == nil {
			mc.Params = map[string]string{}
		}
		mc.Params["time_zone"] = "'+00:00'"
		dsn = mc.FormatDSN()
	default:
		return nil, errors.New("unknown database driver")
	}
	db, e := sql.Open(c.Driver, dsn)
	if e != nil {
		return nil, e
	}
	if c.Driver == "sqlite" {
		db.SetMaxOpenConns(1)
	} else {
		db.SetMaxOpenConns(24)
		db.SetConnMaxLifetime(3 * time.Minute)
	}
	if e = db.Ping(); e != nil {
		db.Close()
		return nil, e
	}
	return &Store{db, c}, nil
}
func (s *Store) Migrate(ctx context.Context) (err error) {
	defer commandError(&err)
	conn, e := s.DB.Conn(ctx)
	check(e)
	defer conn.Close()
	q := queries{ctx, conn}
	var tx *sql.Tx
	if s.Config.Driver == "mysql" {
		r := q.one("SELECT GET_LOCK('noviman_go_migrate',30) AS locked")
		require(flag(r["locked"]), 503, "migration lock busy")
		defer q.exec("SELECT RELEASE_LOCK('noviman_go_migrate')")
	} else {
		tx, e = conn.BeginTx(ctx, nil)
		check(e)
		defer tx.Rollback()
		q.q = tx
	}
	q.exec("CREATE TABLE IF NOT EXISTS go_migrations (version INTEGER PRIMARY KEY)")
	pk, fk := "INTEGER PRIMARY KEY", "INTEGER"
	if s.Config.Driver == "mysql" {
		pk, fk = "BIGINT UNSIGNED PRIMARY KEY AUTO_INCREMENT", "BIGINT UNSIGNED"
	}
	dialect := strings.NewReplacer("@PK", pk, "@FK", fk, "@TIMES", "created_at DATETIME DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME DEFAULT CURRENT_TIMESTAMP")
	for index, source := range []string{baseline, readerUpdates, accountTools} {
		version := index + 1
		if q.find("SELECT version FROM go_migrations WHERE version=?", version) != nil {
			continue
		}
		for _, stmt := range strings.Split(dialect.Replace(source), ";") {
			if strings.TrimSpace(stmt) != "" {
				q.exec(stmt)
			}
		}
		// MariaDB commits DDL implicitly. Record the completed version and its seed data together.
		if s.Config.Driver == "mysql" {
			tx, e = conn.BeginTx(ctx, nil)
			check(e)
			defer tx.Rollback()
			q.q = tx
		}
		if version == 1 {
			q.rows("SELECT mobile_anchor,mobile_version FROM reading_progress LIMIT 0")
			seedDefaults(q)
		}
		if version == 3 {
			adoptPublishedPrices(q)
		}
		q.exec("INSERT INTO go_migrations(version) VALUES(?)", version)
		if s.Config.Driver == "mysql" {
			check(tx.Commit())
			q.q = conn
		}
	}
	if s.Config.Driver != "mysql" {
		check(tx.Commit())
	}
	return nil
}
