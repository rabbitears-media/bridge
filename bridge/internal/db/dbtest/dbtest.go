// Package dbtest gives tests a migrated database in a temp file.
package dbtest

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/rabbitears-media/bridge/bridge/internal/db"
)

// Open returns a fully migrated database that is closed with the test.
func Open(t *testing.T) *sql.DB {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := db.Migrate(d); err != nil {
		t.Fatal(err)
	}
	return d
}
