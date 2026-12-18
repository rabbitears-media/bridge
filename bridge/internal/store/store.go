// Package store keeps the bridge's registration and media managers in SQLite.
package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/rabbitears-media/bridge/bridge/internal/db"
	"github.com/rabbitears-media/bridge/bridge/internal/uid"
)

// Registration is the Rabbit Ears server's pairing with this bridge. At most
// one exists.
type Registration struct {
	ExtensionID, ServerURL, APIKey, WebhookSecret, ProxySecret string
	CreatedAt                                                  time.Time
}

// Manager is one media manager's settings; there is at most one per kind.
type Manager struct {
	ID                    uid.ID
	Kind, URL, APIKey     string
	QualityProfileID      int
	RootFolder            string
	CreatedAt, ModifiedAt time.Time
	CreatedBy, ModifiedBy string
}

// KeyFor returns the stored API key when url is the stored address, a trailing
// slash aside: the key must never go to an address the admin did not save it for.
func (m *Manager) KeyFor(url string) (string, bool) {
	return m.APIKey, strings.TrimSuffix(m.URL, "/") == strings.TrimSuffix(url, "/")
}

// Store reads and writes the bridge's tables.
type Store struct{ d db.DBTX }

// New returns a Store over d.
func New(d db.DBTX) *Store { return &Store{d: d} }

// Registration returns the registration, or db.ErrNotFound when none exists.
func (s *Store) Registration() (*Registration, error) {
	var r Registration
	var created int64
	err := s.d.QueryRow(`SELECT extension_id, server_url, api_key, webhook_secret, proxy_secret, created_at FROM registration`).
		Scan(&r.ExtensionID, &r.ServerURL, &r.APIKey, &r.WebhookSecret, &r.ProxySecret, &created)
	if err != nil {
		return nil, db.Wrap(err)
	}
	r.CreatedAt = db.FromMs(created)
	return &r, nil
}

// SaveRegistration stores r, or returns db.ErrConflict when one exists.
func (s *Store) SaveRegistration(r *Registration) error {
	_, err := s.d.Exec(`INSERT INTO registration (id, extension_id, server_url, api_key, webhook_secret, proxy_secret, created_at)
		VALUES (1,?,?,?,?,?,?)`, r.ExtensionID, r.ServerURL, r.APIKey, r.WebhookSecret, r.ProxySecret, db.Ms(r.CreatedAt))
	return db.Wrap(err)
}

// DeleteRegistration removes the registration.
func (s *Store) DeleteRegistration() error {
	_, err := s.d.Exec(`DELETE FROM registration`)
	return db.Wrap(err)
}

const managerCols = `id, kind, url, api_key, quality_profile_id, root_folder, created_at, modified_at, created_by, modified_by`

func scanManager(sc db.Scanner) (*Manager, error) {
	var m Manager
	var created, modified int64
	var by, modBy sql.NullString
	if err := sc.Scan(&m.ID, &m.Kind, &m.URL, &m.APIKey, &m.QualityProfileID, &m.RootFolder, &created, &modified, &by, &modBy); err != nil {
		return nil, db.Wrap(err)
	}
	m.CreatedAt, m.ModifiedAt, m.CreatedBy, m.ModifiedBy = db.FromMs(created), db.FromMs(modified), by.String, modBy.String
	return &m, nil
}

// Managers returns every manager, ordered by kind.
func (s *Store) Managers() ([]*Manager, error) {
	rows, err := s.d.Query(`SELECT ` + managerCols + ` FROM manager ORDER BY kind`)
	return db.Collect(rows, err, scanManager)
}

// Manager returns the manager of kind, or db.ErrNotFound.
func (s *Store) Manager(kind string) (*Manager, error) {
	return scanManager(s.d.QueryRow(`SELECT `+managerCols+` FROM manager WHERE kind = ?`, kind))
}

var (
	// ErrNoKey is PutManager's answer to a blank key when no key is stored.
	ErrNoKey = errors.New("no key is stored")
	// ErrNewAddress is PutManager's answer to a blank key for another address.
	ErrNewAddress = errors.New("the key is stored for another address")
)

// PutManager inserts m or replaces the manager of its kind, keeping the
// replaced row's id and created_* columns; by is the server account id. A blank
// APIKey keeps the stored key, read in the same transaction, when m.URL is its
// address (see KeyFor).
func (s *Store) PutManager(m *Manager, by string) (created bool, err error) {
	err = db.InTx(s.d, func(d db.DBTX) error {
		now := db.Now()
		old, err := New(d).Manager(m.Kind)
		switch {
		case errors.Is(err, db.ErrNotFound):
			if m.APIKey == "" {
				return ErrNoKey
			}
			created = true
			m.ID, m.CreatedAt, m.CreatedBy = uid.New(), now, by
		case err != nil:
			return err
		default:
			if m.APIKey == "" {
				key, ok := old.KeyFor(m.URL)
				if !ok {
					return ErrNewAddress
				}
				m.APIKey = key
			}
			m.ID, m.CreatedAt, m.CreatedBy = old.ID, old.CreatedAt, old.CreatedBy
		}
		m.ModifiedAt, m.ModifiedBy = now, by
		_, err = d.Exec(`INSERT INTO manager (`+managerCols+`) VALUES (?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT (kind) DO UPDATE SET url = excluded.url, api_key = excluded.api_key,
			quality_profile_id = excluded.quality_profile_id, root_folder = excluded.root_folder,
			modified_at = excluded.modified_at, modified_by = excluded.modified_by`,
			m.ID, m.Kind, m.URL, m.APIKey, m.QualityProfileID, m.RootFolder, db.Ms(m.CreatedAt), db.Ms(now),
			db.NullStr(m.CreatedBy), db.NullStr(by))
		return db.Wrap(err)
	})
	return created, err
}

// DeleteManager removes the manager of kind, or returns db.ErrNotFound.
func (s *Store) DeleteManager(kind string) error {
	return db.ExecOne(s.d, `DELETE FROM manager WHERE kind = ?`, kind)
}
