package db_test

import (
	"errors"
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
