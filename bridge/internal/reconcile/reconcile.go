// Package reconcile sends the server's approved requests to the media managers
// and reports which of them those managers have imported.
package reconcile

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/rabbitears-media/bridge/bridge/internal/db"
	"github.com/rabbitears-media/bridge/bridge/internal/manager"
	"github.com/rabbitears-media/bridge/bridge/internal/rabbitears"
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

	newManager func(kind string, c manager.Config, h *http.Client) (manager.Manager, error)
	interval   time.Duration

	mu    sync.Mutex // one pass at a time
	smu   sync.Mutex // guards state
	state State
}

// New returns a Reconciler; onRevoked runs after the server revokes the
// bridge's credentials and the registration is deleted.
func New(s *store.Store, h *http.Client, log *slog.Logger, onRevoked func()) *Reconciler {
	return &Reconciler{
		store: s, http: h, log: log, onRevoked: onRevoked, now: time.Now, poke: make(chan struct{}, 1),
		newManager: manager.New, interval: 5 * time.Minute,
	}
}

// Run reconciles once at start, every five minutes, and on Poke, until ctx ends.
func (r *Reconciler) Run(ctx context.Context) {
	t := time.NewTicker(r.interval)
	defer t.Stop()
	for {
		if err := r.Once(ctx); err != nil && ctx.Err() == nil {
			r.log.Warn("reconcile pass stopped", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-r.poke:
		}
	}
}

// Poke asks Run for a pass without waiting; pokes made before it starts one
// coalesce into one.
func (r *Reconciler) Poke() {
	select {
	case r.poke <- struct{}{}:
	default:
	}
}

// Once runs one pass: it sends approved requests to their managers, then marks
// the processing ones the managers have imported. It returns the error that
// stopped the pass early; per-request errors only reach State.
func (r *Reconciler) Once(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	reg, err := r.store.Registration()
	if errors.Is(err, db.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	rows, err := r.store.Managers()
	if err != nil {
		return err
	}
	managers := map[string]manager.Manager{}
	for _, m := range rows {
		mm, err := r.newManager(m.Kind, manager.Config{URL: m.URL, APIKey: m.APIKey, QualityProfileID: m.QualityProfileID, RootFolder: m.RootFolder}, r.http)
		if err != nil {
			return err
		}
		managers[m.Kind] = mm
	}
	p := &pass{Reconciler: r, re: &rabbitears.Client{BaseURL: reg.ServerURL, APIKey: reg.APIKey, HTTP: r.http}, managers: managers}
	if err := p.run(ctx); err != nil {
		return r.stopped(err)
	}
	at := r.now()
	r.update(func(s *State) { s.LastSyncAt, s.LastError = &at, p.lastError })
	return nil
}

// Check asks the server whether the registration still holds, with one list
// call, and handles a revocation as a pass does. It reports whether a
// registration remains; err is any other failure, which leaves it in place.
func (r *Reconciler) Check(ctx context.Context) (registered bool, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	reg, err := r.store.Registration()
	switch {
	case errors.Is(err, db.ErrNotFound):
		return false, nil
	case err != nil:
		return true, err
	}
	re := &rabbitears.Client{BaseURL: reg.ServerURL, APIKey: reg.APIKey, HTTP: r.http}
	if _, err := re.ListRequests(ctx, "approved"); err != nil {
		if err := r.stopped(err); !errors.Is(err, rabbitears.ErrUnauthorized) {
			return true, err
		}
		return false, nil
	}
	return true, nil
}

// stopped records why the server's answer stopped a pass.
func (r *Reconciler) stopped(err error) error {
	switch {
	case errors.Is(err, rabbitears.ErrUnauthorized):
		if derr := r.store.DeleteRegistration(); derr != nil {
			return derr
		}
		r.log.Info("the server revoked the bridge's credentials")
		r.onRevoked()
	case errors.Is(err, rabbitears.ErrRequestsOff):
		r.update(func(s *State) { s.RequestsOff, s.LastError = true, "" })
		return nil
	case errors.Is(err, rabbitears.ErrNeedsUpdate):
		r.update(func(s *State) { s.NeedsUpdate, s.LastError = true, "" })
	default:
		r.update(func(s *State) { s.LastError = err.Error() })
	}
	return err
}

func (r *Reconciler) update(f func(*State)) {
	r.smu.Lock()
	defer r.smu.Unlock()
	f(&r.state)
}

type pass struct {
	*Reconciler
	re        *rabbitears.Client
	managers  map[string]manager.Manager
	lastError string
}

var (
	managerKinds = map[string]string{"movie": "radarr", "show": "sonarr"}
	managerNames = map[string]string{"radarr": "Radarr", "sonarr": "Sonarr"}
)

// run returns only the server's errors; managers' errors go to lastError.
func (p *pass) run(ctx context.Context) error {
	approved, err := p.re.ListRequests(ctx, "approved")
	if err != nil {
		return err
	}
	p.update(func(s *State) { s.NeedsUpdate, s.RequestsOff = false, false })
	for _, req := range approved {
		if err := p.send(ctx, req); err != nil {
			return err
		}
	}
	processing, err := p.re.ListRequests(ctx, "processing")
	if err != nil {
		return err
	}
	for _, req := range processing {
		kind, _, _ := strings.Cut(req.ExternalRef, ":")
		m, ok := p.managers[kind]
		if req.ImportedAt != nil || !ok {
			continue
		}
		done, err := m.Imported(ctx, req.ExternalRef, seasonNumbers(req))
		if errors.Is(err, manager.ErrGone) {
			if err := p.fail(ctx, req, managerNames[kind]+" no longer has this title"); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			p.failed(kind, err)
			continue
		}
		if done {
			at := p.now().UTC().Truncate(time.Second)
			if _, err := p.re.UpdateRequest(ctx, req.ID, rabbitears.Update{ImportedAt: &at}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *pass) send(ctx context.Context, listed rabbitears.Request) error {
	kind, known := managerKinds[listed.Kind]
	if !known { // a kind newer than this bridge: leave it for a bridge that knows it
		return nil
	}
	// An admin may have declined or deleted it, or changed its seasons, since the list.
	fresh, err := p.re.GetRequest(ctx, listed.ID)
	if errors.Is(err, rabbitears.ErrNotFound) {
		return nil
	}
	if err != nil || fresh.Status != "approved" {
		return err
	}
	req := *fresh
	m, ok := p.managers[kind]
	switch {
	case !ok:
		return p.fail(ctx, req, managerNames[kind]+" is not set up in the bridge")
	case kind == "sonarr" && req.TVDBID == nil:
		return p.fail(ctx, req, "This show has no TVDB id, which Sonarr needs")
	}
	w := manager.Want{TMDBID: req.TMDBID, Title: req.Title, Seasons: seasonNumbers(req)}
	if req.TVDBID != nil {
		w.TVDBID = *req.TVDBID
	}
	ref, err := m.Send(ctx, w)
	var refused *manager.Refused
	switch {
	case errors.As(err, &refused):
		return p.fail(ctx, req, truncate(refused.Message, maxReason))
	case err != nil:
		p.failed(kind, err)
		return nil
	}
	status := "processing"
	_, err = p.re.UpdateRequest(ctx, req.ID, rabbitears.Update{Status: &status, ExternalRef: &ref})
	return err
}

func (p *pass) fail(ctx context.Context, req rabbitears.Request, reason string) error {
	status := "failed"
	_, err := p.re.UpdateRequest(ctx, req.ID, rabbitears.Update{Status: &status, Reason: &reason})
	return err
}

// failed remembers a manager's error; the request stays as it is for the next pass.
func (p *pass) failed(kind string, err error) {
	p.lastError = managerNames[kind] + ": " + err.Error()
	p.log.Warn("media manager failed", "manager", kind, "error", err)
}

// maxReason is the server's limit on a request's reason, in characters.
const maxReason = 500

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// seasonNumbers is nil for a movie.
func seasonNumbers(req rabbitears.Request) []int {
	var n []int
	for _, s := range req.Seasons {
		n = append(n, s.Number)
	}
	return n
}

// State returns what the last pass learned.
func (r *Reconciler) State() State {
	r.smu.Lock()
	defer r.smu.Unlock()
	return r.state
}
