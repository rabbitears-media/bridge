package db_test

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rabbitears-media/bridge/bridge/internal/db"
	"github.com/rabbitears-media/bridge/bridge/internal/db/dbtest"
)

func TestWrapMapsMissingRowsAndUniqueViolations(t *testing.T) {
	d := dbtest.Open(t)
	if err := db.Wrap(d.QueryRow(`SELECT id FROM registration`).Scan(new(int))); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("missing row = %v, want ErrNotFound", err)
	}
	ins := `INSERT INTO registration VALUES (1, 'bridge', 'https://s', 'k', 'w', 'p', 0)`
	if _, err := d.Exec(ins); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ins); !errors.Is(db.Wrap(err), db.ErrConflict) {
		t.Fatalf("second registration = %v, want ErrConflict", db.Wrap(err))
	}
	if _, err := d.Exec(`INSERT INTO registration VALUES (2, 'bridge', 'https://s', 'k', 'w', 'p', 0)`); err == nil {
		t.Fatal("a second registration row was accepted")
	}
}

func TestManagerKindIsUniqueAndChecked(t *testing.T) {
	d := dbtest.Open(t)
	ins := `INSERT INTO manager (id, kind, url, api_key, quality_profile_id, root_folder, created_at, modified_at)
		VALUES (?, ?, 'http://r', 'k', 1, '/m', 0, 0)`
	if _, err := d.Exec(ins, []byte{1}, "radarr"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ins, []byte{2}, "radarr"); !errors.Is(db.Wrap(err), db.ErrConflict) {
		t.Fatalf("second radarr = %v, want ErrConflict", db.Wrap(err))
	}
	if _, err := d.Exec(ins, []byte{3}, "lidarr"); err == nil {
		t.Fatal("kind lidarr was accepted")
	}
}

func TestExecOneReportsNotFound(t *testing.T) {
	d := dbtest.Open(t)
	if err := db.ExecOne(d, `DELETE FROM manager WHERE kind = ?`, "radarr"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("delete of nothing = %v, want ErrNotFound", err)
	}
}

func TestInTxRollsBackOnError(t *testing.T) {
	d := dbtest.Open(t)
	boom := errors.New("boom")
	err := db.InTx(d, func(tx db.DBTX) error {
		if _, err := tx.Exec(`INSERT INTO registration VALUES (1, 'bridge', 's', 'k', 'w', 'p', 0)`); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	var n int
	if err := d.QueryRow(`SELECT COUNT(*) FROM registration`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d rows after rollback: %v", n, err)
	}
}

func TestInstantIsUTCMilliseconds(t *testing.T) {
	loc := time.FixedZone("x", -5*3600)
	in := time.Date(2026, 12, 17, 9, 8, 7, 123456789, loc)
	got := db.FromMs(db.Ms(db.Instant(in)))
	if want := time.Date(2026, 12, 17, 14, 8, 7, 123000000, time.UTC); !got.Equal(want) || got.Location() != time.UTC {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestRestrictMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bridge.db")
	open := func() *sql.DB {
		d, err := db.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Migrate(d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	wantPrivate := func(when string) {
		t.Helper()
		for _, p := range []string{path, path + "-wal", path + "-shm"} {
			if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o600 {
				t.Errorf("%s %s: %v, %v", when, filepath.Base(p), fi.Mode().Perm(), err)
			}
		}
	}
	d := open()
	if err := db.RestrictMode(path); err != nil {
		t.Fatal(err)
	}
	wantPrivate("restricted")
	_ = d.Close() // the last close checkpoints and removes -wal and -shm
	if _, err := os.Stat(path + "-wal"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("-wal after close: %v", err)
	}

	// A missing sibling is not an error; a missing database is.
	if err := db.RestrictMode(path); err != nil {
		t.Errorf("without -wal and -shm: %v", err)
	}
	if err := db.RestrictMode(path + ".none"); err == nil {
		t.Error("a missing database was not an error")
	}

	// SQLite creates new -wal and -shm files with the database's mode.
	d = open()
	t.Cleanup(func() { _ = d.Close() })
	if _, err := d.Exec(`DELETE FROM registration`); err != nil {
		t.Fatal(err)
	}
	wantPrivate("recreated")
}
