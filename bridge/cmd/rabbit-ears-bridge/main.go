// Command rabbit-ears-bridge is the Rabbit Ears Bridge: an extension that
// sends the server's approved requests to Radarr and Sonarr.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/rabbitears-media/bridge/bridge/internal/db"
	"github.com/rabbitears-media/bridge/bridge/internal/httpapi"
	"github.com/rabbitears-media/bridge/bridge/internal/reconcile"
	"github.com/rabbitears-media/bridge/bridge/internal/store"
	"github.com/rabbitears-media/bridge/bridge/internal/webui"
)

// version is set at build time by -ldflags -X main.version=<version>.
var version = "dev"

const defaultPort = "8478"

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("bridge stopped", "error", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	port := envOr("RABBIT_EARS_BRIDGE_PORT", defaultPort)
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("RABBIT_EARS_BRIDGE_PORT %q is not a port", port)
	}
	path, err := dbPath()
	if err != nil {
		return err
	}
	d, err := db.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	if err := db.Migrate(d); err != nil {
		return err
	}
	if err := db.RestrictMode(path); err != nil {
		return err
	}
	st := store.New(d)

	pairing := httpapi.NewPairing(log)
	if _, err := st.Registration(); errors.Is(err, db.ErrNotFound) {
		pairing.Renew()
	} else if err != nil {
		return err
	}
	client := httpClient()
	rec := reconcile.New(st, client, log, func() { pairing.Renew() })

	srv := &http.Server{
		Addr: ":" + port,
		Handler: httpapi.New(httpapi.Deps{
			Store: st, Reconciler: rec, Pairing: pairing, HTTP: client,
			UI: webui.Site(), Version: version, Log: log,
		}),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go rec.Run(ctx)
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.ListenAndServe() }()
	log.Info("bridge listening", "addr", srv.Addr, "version", version, "database", path)

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}

// httpClient calls the server and the managers. It never follows a redirect, which would
// turn a write into a GET and carry the credentials to another address.
func httpClient() *http.Client {
	return &http.Client{
		Timeout:       30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// dbPath is RABBIT_EARS_BRIDGE_DB, or the bridge's folder under the user's
// config directory; the folder is made private.
func dbPath() (string, error) {
	if p := os.Getenv("RABBIT_EARS_BRIDGE_DB"); p != "" {
		return p, os.MkdirAll(filepath.Dir(p), 0o700) //nolint:gosec // the operator names the path
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir = filepath.Join(dir, "Rabbit Ears Bridge")
	return filepath.Join(dir, "bridge.db"), os.MkdirAll(dir, 0o700)
}
