// Package httpapi serves every route of the bridge: the status page, the
// manifest, registration, webhooks, the embedded admin module and the admin
// API the Rabbit Ears server proxies.
package httpapi

import (
	"io/fs"
	"log/slog"
	"net/http"

	"github.com/rabbitears-media/bridge/bridge/internal/reconcile"
	"github.com/rabbitears-media/bridge/bridge/internal/store"
)

// Deps is what the routes need.
type Deps struct {
	Store      *store.Store
	Reconciler *reconcile.Reconciler
	Pairing    *Pairing
	// HTTP calls the media managers when probing; nil is a client with a 30 s timeout.
	HTTP *http.Client
	// UI is the web build served under /ui/; main passes webui.Site().
	UI      fs.FS
	Version string
	Log     *slog.Logger
}

// New returns the bridge's handler.
func New(d Deps) http.Handler {
	return http.NewServeMux()
}
