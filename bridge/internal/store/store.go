// Package store keeps the bridge's registration and media managers in SQLite.
package store

import (
	"errors"
	"time"

	"github.com/rabbitears-media/bridge/bridge/internal/db"
	"github.com/rabbitears-media/bridge/bridge/internal/uid"
)

var errNotImplemented = errors.New("not implemented")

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

// Store reads and writes the bridge's tables.
type Store struct{ d db.DBTX }

// New returns a Store over d.
func New(d db.DBTX) *Store { return &Store{d: d} }

// Registration returns the registration, or db.ErrNotFound when none exists.
func (s *Store) Registration() (*Registration, error) { return nil, errNotImplemented }

// SaveRegistration stores r, or returns db.ErrConflict when one exists.
func (s *Store) SaveRegistration(r *Registration) error { return errNotImplemented }

// DeleteRegistration removes the registration.
func (s *Store) DeleteRegistration() error { return errNotImplemented }

// Managers returns every manager, ordered by kind.
func (s *Store) Managers() ([]*Manager, error) { return nil, errNotImplemented }

// Manager returns the manager of kind, or db.ErrNotFound.
func (s *Store) Manager(kind string) (*Manager, error) { return nil, errNotImplemented }

// PutManager inserts m or replaces the manager of its kind, keeping the
// replaced row's id and created_* columns; by is the server account id.
func (s *Store) PutManager(m *Manager, by string) (created bool, err error) {
	return false, errNotImplemented
}

// DeleteManager removes the manager of kind, or returns db.ErrNotFound.
func (s *Store) DeleteManager(kind string) error { return errNotImplemented }
