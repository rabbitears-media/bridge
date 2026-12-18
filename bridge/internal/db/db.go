// Package db opens the SQLite database, runs migrations and holds the helpers
// every repository shares.
package db

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

var (
	// ErrNotFound is returned when a row does not exist.
	ErrNotFound = errors.New("not found")
	// ErrConflict is returned when a unique constraint rejects a write.
	ErrConflict = errors.New("conflict")
)

// DBTX is satisfied by *sql.DB and *sql.Tx so repositories run in either.
type DBTX interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

// Open opens (creating if needed) the database at path with foreign keys on
// and a busy timeout. A transaction takes the write lock as it begins, so one
// that reads and then writes never fails on the upgrade. ":memory:" gets
// exactly one connection, since each connection to it is a database of its
// own.
func Open(path string) (*sql.DB, error) {
	dsn := fmt.Sprintf("file:%s?_txlock=immediate&_pragma=foreign_keys(1)&_pragma=busy_timeout(30000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)", path)
	d, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	conns := 4
	if path == ":memory:" {
		conns = 1
	}
	d.SetMaxOpenConns(conns)
	d.SetMaxIdleConns(conns)
	return d, nil
}

// RestrictMode makes the database at path, and its -wal and -shm files when
// present, readable by the owner only: they hold API keys and secrets. SQLite
// gives the -wal and -shm files it creates later the database's mode.
func RestrictMode(path string) error {
	if err := os.Chmod(path, 0o600); err != nil {
		return err
	}
	for _, p := range []string{path + "-wal", path + "-shm"} {
		if err := os.Chmod(p, 0o600); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Wrap maps SQLite constraint failures and missing rows onto the package
// errors, leaving anything else untouched.
func Wrap(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	var se *sqlite.Error
	if errors.As(err, &se) {
		switch se.Code() {
		case sqlite3.SQLITE_CONSTRAINT_UNIQUE, sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY:
			return fmt.Errorf("%w: %s", ErrConflict, se.Error())
		}
	}
	return err
}

// Scanner is a *sql.Row or *sql.Rows.
type Scanner interface{ Scan(...any) error }

// Collect scans every row of a query with scan and closes the rows. It takes
// the query's error too, returned wrapped in place of any rows.
func Collect[T any](rows *sql.Rows, err error, scan func(Scanner) (T, error)) ([]T, error) {
	if err != nil {
		return nil, Wrap(err)
	}
	defer func() { _ = rows.Close() }()
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, Wrap(rows.Err())
}

// ExecOne runs a write that must touch exactly one row, else ErrNotFound.
func ExecOne(d DBTX, query string, args ...any) error {
	res, err := d.Exec(query, args...)
	if err != nil {
		return Wrap(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Now is the current instant as the database keeps it: UTC, to the millisecond.
func Now() time.Time { return Instant(time.Now()) }

// Instant is t as the database keeps it, for an injected clock.
func Instant(t time.Time) time.Time { return t.UTC().Truncate(time.Millisecond) }

// Ms encodes an instant as Unix milliseconds, so the stored value is UTC
// whatever zone the caller's time carries.
func Ms(t time.Time) int64 { return t.UnixMilli() }

// FromMs decodes stored Unix milliseconds into a UTC time.
func FromMs(ms int64) time.Time { return time.UnixMilli(ms).UTC() }

// NullStr stores the empty string as NULL.
func NullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// InTx runs fn atomically. When d is a *sql.DB it opens a transaction; when d
// is already a *sql.Tx it joins the caller's.
func InTx(d DBTX, fn func(DBTX) error) error {
	sdb, ok := d.(*sql.DB)
	if !ok {
		return fn(d)
	}
	tx, err := sdb.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}
