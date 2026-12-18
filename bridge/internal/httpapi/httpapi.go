// Package httpapi serves every route of the bridge: the status page, the
// manifest, registration, webhooks, the embedded admin module and the admin
// API the Rabbit Ears server proxies.
package httpapi

import (
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/rabbitears-media/bridge/bridge/api"
	"github.com/rabbitears-media/bridge/bridge/internal/manager"
	"github.com/rabbitears-media/bridge/bridge/internal/reconcile"
	"github.com/rabbitears-media/bridge/bridge/internal/store"
)

// Deps is what the routes need.
type Deps struct {
	Store      *store.Store
	Reconciler *reconcile.Reconciler // nil serves a zero State and pokes nothing
	Pairing    *Pairing
	// HTTP calls the media managers when probing; nil is a client with a 30 s timeout that
	// follows no redirect.
	HTTP *http.Client
	// NewManager builds the manager a probe calls; nil is manager.New.
	NewManager func(kind string, c manager.Config, h *http.Client) (manager.Manager, error)
	// UI is the web build served under /ui/; main passes webui.Site().
	UI      fs.FS
	Version string
	Log     *slog.Logger
}

const maxBody = 1 << 20

type server struct {
	Deps
	// poke, state and check are Deps.Reconciler's, replaceable by tests.
	poke  func()
	state func() reconcile.State
	check func(context.Context) (registered bool, err error)
	now   func() time.Time
	seen  deliveries

	checkMu   sync.Mutex
	lastCheck time.Time // of the old registration, by /register
}

func newServer(d Deps) *server {
	s := &server{
		Deps: d, poke: func() {}, state: func() reconcile.State { return reconcile.State{} },
		check: func(context.Context) (bool, error) { return true, nil }, now: time.Now,
	}
	if d.Reconciler != nil {
		s.poke, s.state, s.check = d.Reconciler.Poke, d.Reconciler.State, d.Reconciler.Check
	}
	if s.HTTP == nil {
		// Never follow a redirect: it would carry the API key to another address.
		s.HTTP = &http.Client{
			Timeout:       30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	if s.NewManager == nil {
		s.NewManager = manager.New
	}
	if s.Log == nil {
		s.Log = slog.Default()
	}
	s.seen.init()
	return s
}

// New returns the bridge's handler.
func New(d Deps) http.Handler { return newServer(d).handler() }

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.statusPage)
	mux.HandleFunc("GET /manifest.json", s.manifest)
	mux.HandleFunc("POST /register", s.register)
	mux.HandleFunc("POST /webhook", s.webhook)
	mux.HandleFunc("GET /ui/{path...}", s.ui)
	mux.Handle("/api/", s.requireProxy(s.apiMux()))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		mux.ServeHTTP(w, r)
	})
}

func writeError(w http.ResponseWriter, status int, code api.ErrorCode, msg string) {
	writeJSON(w, status, api.Error{Code: code, Message: msg})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
