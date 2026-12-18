package db_test

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/rabbitears-media/bridge/bridge/internal/db"
)

func openRaw(t *testing.T) *sql.DB {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func TestMigrateAppliesEveryMigrationOnceAndIsRepeatable(t *testing.T) {
	d := openRaw(t)
	for range 2 {
		if err := db.Migrate(d); err != nil {
			t.Fatal(err)
		}
	}
	if v, err := db.Version(d); err != nil || v != db.LatestVersion() || v < 1 {
		t.Fatalf("version %d, want %d: %v", v, db.LatestVersion(), err)
	}
	for _, table := range []string{"registration", "manager"} {
		var n int
		if err := d.QueryRow(`SELECT COUNT(*) FROM sqlite_schema WHERE type = 'table' AND name = ?`, table).Scan(&n); err != nil || n != 1 {
			t.Fatalf("table %s: %d, %v", table, n, err)
		}
	}
}

func TestMigrateRefusesADatabaseNewerThanTheBinary(t *testing.T) {
	d := openRaw(t)
	if err := db.Migrate(d); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO schema_migration VALUES (?, 'future', 0)`, db.LatestVersion()+1); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(d); err == nil {
		t.Fatal("a newer database was migrated")
	}
}
