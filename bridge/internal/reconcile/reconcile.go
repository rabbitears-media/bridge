// Package reconcile sends the server's approved requests to the media managers
// and reports which of them those managers have imported.
package reconcile

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/rabbitears-media/bridge/bridge/internal/store"
)

// State is what the last passes learned, for the status page.
type State struct {
	LastSyncAt               *time.Time
	LastError                string
	NeedsUpdate, RequestsOff bool
}

// Reconciler runs one pass at a time.
type Reconciler struct {
	store     *store.Store
	http      *http.Client
	log       *slog.Logger
	onRevoked func()
	now       func() time.Time
	poke      chan struct{}

	mu    sync.Mutex // one pass at a time
	smu   sync.Mutex // guards state
	state State
}

// New returns a Reconciler; onRevoked runs after the server revokes the
// bridge's credentials and the registration is deleted.
func New(s *store.Store, h *http.Client, log *slog.Logger, onRevoked func()) *Reconciler {
	return &Reconciler{store: s, http: h, log: log, onRevoked: onRevoked, now: time.Now, poke: make(chan struct{}, 1)}
}

// Run reconciles once at start, every five minutes, and on Poke, until ctx ends.
func (r *Reconciler) Run(ctx context.Context) { <-ctx.Done() }

// Poke asks Run for a pass without waiting; pokes made before it starts one
// coalesce into one.
func (r *Reconciler) Poke() {
	select {
	case r.poke <- struct{}{}:
	default:
	}
}

// Once runs one pass.
func (r *Reconciler) Once(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return errors.New("not implemented")
}

// State returns what the last pass learned.
func (r *Reconciler) State() State {
	r.smu.Lock()
	defer r.smu.Unlock()
	return r.state
}
