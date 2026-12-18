//go:build e2e

// Package e2e runs the bridge against a real Rabbit Ears server built from
// the server checkout that SERVER names, with a fake Radarr:
// `make test-e2e SERVER=/path/to/server`. The bridge runs in this process,
// so the test can start a reconcile pass when no webhook would.
package e2e

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rabbitears-media/bridge/bridge/internal/db"
	"github.com/rabbitears-media/bridge/bridge/internal/httpapi"
	"github.com/rabbitears-media/bridge/bridge/internal/reconcile"
	"github.com/rabbitears-media/bridge/bridge/internal/store"
	"github.com/rabbitears-media/bridge/bridge/internal/uid"
	"github.com/rabbitears-media/bridge/bridge/internal/webui"
)

const (
	radarrKey     = "radarr-e2e-key"
	radarrMovieID = 42
	profileID     = 4
	rootFolder    = "/movies"
	movieTMDBID   = 603
	showTMDBID    = 1399
	waitFor       = 15 * time.Second
)

func TestBridgeAgainstServer(t *testing.T) {
	src := os.Getenv("SERVER")
	if src == "" {
		t.Skip("SERVER is unset: run make test-e2e SERVER=/path/to/a/rabbit-ears-server-checkout")
	}

	t.Log("step 1: build and start the server, set up its admin")
	s := startServer(t, buildServer(t, src))
	s.setup(t)
	t.Log("step 2: turn requests on")
	s.enableRequests(t)
	t.Log("step 3: start the bridge")
	b := startBridge(t)
	if page := b.page(t); !strings.Contains(page, "Not registered") || !strings.Contains(page, b.pairing.Code()) {
		t.Fatalf("step 3: the status page shows no pairing code:\n%s", page)
	}
	t.Log("step 4: start a fake Radarr")
	radarr := startRadarr(t)

	t.Log("step 5: register the bridge with the server")
	var preview struct {
		Digest            string   `json:"digest"`
		UnknownOperations []string `json:"unknownOperations"`
	}
	s.must(t, "step 5: previewExtension", http.MethodPost, "/extensions/preview", map[string]any{"url": b.url}, http.StatusOK, &preview)
	if len(preview.UnknownOperations) > 0 {
		t.Fatalf("step 5: the server cannot grant the manifest's operations %v", preview.UnknownOperations)
	}
	var ext struct {
		ID   string `json:"id"`
		Slug string `json:"slug"`
	}
	s.must(t, "step 5: createExtension", http.MethodPost, "/extensions", map[string]any{
		"url": b.url, "serverUrl": s.url, "pairingCode": b.pairing.Code(), "digest": preview.Digest,
	}, http.StatusCreated, &ext)
	if ext.Slug != "bridge" {
		t.Fatalf("step 5: createExtension slug = %q, want bridge", ext.Slug)
	}
	if page := b.page(t); !strings.Contains(page, "Registered with") || !strings.Contains(page, s.url) {
		t.Fatalf("step 5: the status page does not show the registration:\n%s", page)
	}

	t.Log("step 6: set up Radarr through the server's proxy")
	var mgr struct {
		Kind      string `json:"kind"`
		CreatedBy string `json:"createdBy"`
		APIKey    string `json:"apiKey"`
	}
	s.must(t, "step 6: putManager", http.MethodPut, "/ext/bridge/api/managers/radarr", map[string]any{
		"url": radarr.URL, "apiKey": radarrKey, "qualityProfileId": profileID, "rootFolder": rootFolder,
	}, http.StatusCreated, &mgr)
	if mgr.Kind != "radarr" || mgr.APIKey != "" || mgr.CreatedBy != s.account.String() {
		t.Fatalf("step 6: putManager answered %+v, want kind radarr, no apiKey, createdBy %s (the proxy's account id)", mgr, s.account)
	}
	var status struct {
		Registered bool   `json:"registered"`
		ServerURL  string `json:"serverUrl"`
	}
	s.must(t, "step 6: getStatus", http.MethodGet, "/ext/bridge/api/status", nil, http.StatusOK, &status)
	if !status.Registered || status.ServerURL != s.url {
		t.Fatalf("step 6: getStatus = %+v, want registered with %s", status, s.url)
	}
	if _, err := fs.Stat(webui.Site(), "admin.js"); err != nil {
		t.Log("step 6: skipped the admin.js check: this build embeds no web build (make -C bridge build embeds one)")
	} else {
		code, body, header := s.raw(t, http.MethodGet, "/ext/bridge/ui/admin.js", "", nil)
		if code != http.StatusOK || !strings.Contains(header.Get("Content-Type"), "javascript") {
			t.Fatalf("step 6: admin.js through the proxy answered %d %q: %.200s", code, header.Get("Content-Type"), body)
		}
	}

	t.Log("step 7: an approved movie request reaches Radarr")
	movie := s.insertRequest(t, "movie", movieTMDBID, "The Matrix")
	show := s.insertRequest(t, "show", showTMDBID, "Game of Thrones", 1)
	s.approve(t, "step 7", movie)
	s.waitRequest(t, "step 7: the movie request is processing", movie, func(r mediaRequest) bool {
		return r.Status == "processing" && r.ExternalRef == "radarr:"+strconv.Itoa(radarrMovieID)
	})
	added := radarr.added()
	if len(added) != 1 {
		t.Fatalf("step 7: Radarr got %d adds, want 1; calls: %v", len(added), radarr.calls())
	}
	opts, _ := added[0]["addOptions"].(map[string]any)
	if added[0]["tmdbId"] != float64(movieTMDBID) || added[0]["qualityProfileId"] != float64(profileID) ||
		added[0]["rootFolderPath"] != rootFolder || added[0]["monitored"] != true || opts["searchForMovie"] != true {
		t.Fatalf("step 7: Radarr's add was %v", added[0])
	}

	t.Log("step 8 and 9: the movie is imported; a show with no TVDB id fails")
	radarr.setHasFile(true)
	// Approving the show sends a webhook, whose pass also checks the movie.
	s.approve(t, "step 9", show)
	s.waitRequest(t, "step 8: the movie request has importedAt", movie, func(r mediaRequest) bool {
		return r.Status == "processing" && r.ImportedAt != nil
	})
	s.waitRequest(t, "step 9: the show request failed", show, func(r mediaRequest) bool {
		return r.Status == "failed" && r.Reason == "Sonarr is not set up in the bridge"
	})

	t.Log("step 10: deleting the extension returns the bridge to pairing")
	code := b.pairing.Code()
	s.must(t, "step 10: deleteExtension", http.MethodDelete, "/extensions/"+ext.ID, nil, http.StatusNoContent, nil)
	if got, body, _ := s.raw(t, http.MethodGet, "/ext/bridge/api/status", s.token, nil); got != http.StatusNotFound {
		t.Errorf("step 10: the proxy still answers %d for a deleted extension: %.200s", got, body)
	}
	b.rec.Poke()
	eventually(t, "step 10: the bridge shows a new pairing code", func() (bool, string) {
		page := b.page(t)
		next := b.pairing.Code()
		return next != code && strings.Contains(page, "Not registered") && strings.Contains(page, next), page
	})
	if _, err := b.store.Registration(); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("step 10: the bridge kept its registration: %v", err)
	}
}

// server is a running Rabbit Ears server and its admin's device.
type server struct {
	url     string
	db      *sql.DB
	token   string
	account uid.ID
}

func buildServer(t *testing.T, src string) string {
	t.Helper()
	src, err := filepath.Abs(src)
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "rabbit-ears")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "build", "-o", bin, "./cmd/rabbit-ears") //nolint:gosec // the test names the output
	cmd.Dir = filepath.Join(src, "server")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("step 1: go build in %s: %v\n%s", cmd.Dir, err, out)
	}
	return bin
}

func startServer(t *testing.T, bin string) *server {
	t.Helper()
	dir := t.TempDir()
	port := freePort(t)
	path := filepath.Join(dir, "rabbit-ears.db")
	logPath := filepath.Join(dir, "server.log")
	logFile, err := os.Create(logPath) //nolint:gosec // a path under t.TempDir
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin)
	cmd.Env = append(serverEnv(),
		"RABBIT_EARS_PORT="+port, "RABBIT_EARS_DB="+path, "RABBIT_EARS_DATA="+filepath.Join(dir, "data"),
		// TMDB calls fail at once and the test stays offline; Go never proxies loopback.
		"HTTPS_PROXY=http://127.0.0.1:9", "HTTP_PROXY=http://127.0.0.1:9")
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := cmd.Start(); err != nil {
		t.Fatalf("step 1: start the server: %v", err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		select {
		case <-exited:
		case <-time.After(10 * time.Second):
			_ = cmd.Process.Kill()
			<-exited
		}
		_ = logFile.Close()
		if t.Failed() {
			if out, err := os.ReadFile(logPath); err == nil { //nolint:gosec // a path under t.TempDir
				t.Logf("server log:\n%s", tail(out, 8000))
			}
		}
	})

	s := &server{url: "http://127.0.0.1:" + port}
	eventually(t, "step 1: the server answers health", func() (bool, string) {
		select {
		case <-exited:
			out, _ := os.ReadFile(logPath) //nolint:gosec // a path under t.TempDir
			t.Fatalf("step 1: the server exited:\n%s", tail(out, 8000))
		default:
		}
		code, body, _ := s.raw(t, http.MethodGet, "/health", "", nil)
		return code == http.StatusOK, string(body)
	})
	s.db, err = db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.db.Close() })
	return s
}

// serverEnv is this process's environment without the server's settings or
// proxies, which the test sets itself.
func serverEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "RABBIT_EARS_") || strings.HasSuffix(strings.ToUpper(k), "_PROXY") {
			continue
		}
		env = append(env, kv)
	}
	return env
}

func (s *server) setup(t *testing.T) {
	t.Helper()
	var res struct {
		Token string `json:"token"`
		Me    struct {
			Account struct {
				ID uid.ID `json:"id"`
			} `json:"account"`
		} `json:"me"`
	}
	s.must(t, "step 1: setup", http.MethodPost, "/setup", map[string]any{
		"serverName": "E2E", "name": "Ada", "email": "ada@example.com", "password": "correct horse battery",
		"deviceName": "e2e", "platform": "web",
	}, http.StatusCreated, &res)
	s.token, s.account = res.Token, res.Me.Account.ID
}

// enableRequests stores a TMDB key and turns requests on in the database:
// saving a key through the API checks it with TMDB.
func (s *server) enableRequests(t *testing.T) {
	t.Helper()
	if err := db.ExecOne(s.db, `UPDATE server_info SET tmdb_key = 'e2e-not-a-key', requests_enabled = 1 WHERE id = 1`); err != nil {
		t.Fatalf("step 2: %v", err)
	}
	s.must(t, "step 2: listRequests", http.MethodGet, "/requests", nil, http.StatusOK, nil)
}

// insertRequest writes a pending request by the admin straight into the
// database, since creating one through the API asks TMDB.
func (s *server) insertRequest(t *testing.T, kind string, tmdbID int64, title string, seasons ...int) uid.ID {
	t.Helper()
	id, now := uid.New(), db.Ms(time.Now())
	err := db.InTx(s.db, func(tx db.DBTX) error {
		if _, err := tx.Exec(`INSERT INTO media_request (id, kind, tmdb_id, title, status, created_at, modified_at, created_by, modified_by)
			VALUES (?, ?, ?, ?, 'pending', ?, ?, ?, ?)`, id, kind, tmdbID, title, now, now, s.account, s.account); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO media_request_requester (request_id, account_id, created_at) VALUES (?, ?, ?)`,
			id, s.account, now); err != nil {
			return err
		}
		for _, n := range seasons {
			if _, err := tx.Exec(`INSERT INTO media_request_season (request_id, season_number) VALUES (?, ?)`, id, n); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("insert a %s request: %v", kind, err)
	}
	return id
}

// mediaRequest is the server's MediaRequest, decoded here rather than by the
// bridge's client so a renamed field fails the test.
type mediaRequest struct {
	Status      string     `json:"status"`
	Reason      string     `json:"reason"`
	ExternalRef string     `json:"externalRef"`
	ImportedAt  *time.Time `json:"importedAt"`
}

func (s *server) approve(t *testing.T, step string, id uid.ID) {
	t.Helper()
	var r mediaRequest
	s.must(t, step+": updateRequest", http.MethodPatch, "/requests/"+id.String(), map[string]any{"status": "approved"}, http.StatusOK, &r)
	if r.Status != "approved" {
		t.Fatalf("%s: updateRequest answered status %q", step, r.Status)
	}
}

func (s *server) waitRequest(t *testing.T, what string, id uid.ID, ok func(mediaRequest) bool) {
	t.Helper()
	eventually(t, what, func() (bool, string) {
		var r mediaRequest
		s.must(t, what+": getRequest", http.MethodGet, "/requests/"+id.String(), nil, http.StatusOK, &r)
		return ok(r), fmt.Sprintf("%+v", r)
	})
}

// must calls the server's API as the admin, fails unless it answers want, and
// decodes the body into out when out is not nil.
func (s *server) must(t *testing.T, what, method, path string, body any, want int, out any) {
	t.Helper()
	code, raw, _ := s.raw(t, method, path, s.token, body)
	if code != want {
		t.Fatalf("%s: %s %s answered %d, want %d: %.500s", what, method, path, code, want, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("%s: decode %.500s: %v", what, raw, err)
		}
	}
}

func (s *server) raw(t *testing.T, method, path, token string, body any) (int, []byte, http.Header) {
	t.Helper()
	return call(t, method, s.url+"/api/v2"+path, token, body)
}

func call(t *testing.T, method, url, token string, body any) (int, []byte, http.Header) {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, url, r)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return 0, []byte(err.Error()), nil
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b, res.Header
}

// bridge is the bridge, wired as its main wires it, on a test server.
type bridge struct {
	url     string
	store   *store.Store
	pairing *httpapi.Pairing
	rec     *reconcile.Reconciler
}

func startBridge(t *testing.T) *bridge {
	t.Helper()
	log := slog.New(slog.NewTextHandler(t.Output(), nil)).With("from", "bridge")
	d, err := db.Open(filepath.Join(t.TempDir(), "bridge.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(d); err != nil {
		t.Fatal(err)
	}
	st := store.New(d)
	pairing := httpapi.NewPairing(log)
	pairing.Renew()
	client := &http.Client{Timeout: 30 * time.Second}
	rec := reconcile.New(st, client, log, func() { pairing.Renew() })
	ts := httptest.NewServer(httpapi.New(httpapi.Deps{
		Store: st, Reconciler: rec, Pairing: pairing, HTTP: client, UI: webui.Site(), Version: "e2e", Log: log,
	}))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { rec.Run(ctx); close(done) }()
	t.Cleanup(func() {
		cancel()
		<-done
		ts.Close()
		_ = d.Close()
	})
	return &bridge{url: ts.URL, store: st, pairing: pairing, rec: rec}
}

func (b *bridge) page(t *testing.T) string {
	t.Helper()
	code, body, _ := call(t, http.MethodGet, b.url+"/", "", nil)
	if code != http.StatusOK {
		t.Fatalf("the bridge's status page answered %d", code)
	}
	return string(body)
}

// fakeRadarr answers the Radarr v3 calls the bridge makes and keeps the
// movies added to it.
type fakeRadarr struct {
	*httptest.Server
	mu      sync.Mutex
	movies  []map[string]any
	hasFile bool
	log     []string
}

func startRadarr(t *testing.T) *fakeRadarr {
	t.Helper()
	f := &fakeRadarr{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v3/system/status", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"version": "5.0.0.0"})
	})
	mux.HandleFunc("GET /api/v3/qualityprofile", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, []map[string]any{{"id": profileID, "name": "HD-1080p"}})
	})
	mux.HandleFunc("GET /api/v3/rootfolder", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, []map[string]any{{"path": rootFolder, "freeSpace": 1 << 40}})
	})
	mux.HandleFunc("GET /api/v3/movie", func(w http.ResponseWriter, r *http.Request) {
		found := []map[string]any{}
		for _, m := range f.added() {
			if fmt.Sprint(m["tmdbId"]) == r.URL.Query().Get("tmdbId") {
				found = append(found, f.withFile(m))
			}
		}
		writeJSON(w, http.StatusOK, found)
	})
	mux.HandleFunc("GET /api/v3/movie/lookup", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Query().Get("term"), "tmdb:"))
		writeJSON(w, http.StatusOK, []map[string]any{{"tmdbId": id, "title": "The Matrix", "year": 1999, "images": []any{}}})
	})
	mux.HandleFunc("POST /api/v3/movie", func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"message": err.Error()})
			return
		}
		f.mu.Lock()
		f.movies = append(f.movies, m)
		f.mu.Unlock()
		writeJSON(w, http.StatusCreated, f.withFile(m))
	})
	mux.HandleFunc("GET /api/v3/movie/{id}", func(w http.ResponseWriter, r *http.Request) {
		if added := f.added(); len(added) > 0 && r.PathValue("id") == strconv.Itoa(radarrMovieID) {
			writeJSON(w, http.StatusOK, f.withFile(added[0]))
			return
		}
		writeJSON(w, http.StatusNotFound, map[string]any{"message": "NotFound"})
	})
	mux.HandleFunc("POST /api/v3/command", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusCreated, map[string]any{"id": 1})
	})
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.log = append(f.log, r.Method+" "+r.URL.RequestURI())
		f.mu.Unlock()
		if r.Header.Get("X-Api-Key") != radarrKey {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"message": "Unauthorized"})
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeRadarr) added() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.movies...)
}

func (f *fakeRadarr) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.log...)
}

func (f *fakeRadarr) setHasFile(v bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hasFile = v
}

// withFile is the stored movie m as Radarr answers it: with its id and
// whether its file is there.
func (f *fakeRadarr) withFile(m map[string]any) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]any{"id": radarrMovieID, "hasFile": f.hasFile}
	for k, v := range m {
		if k != "id" && k != "hasFile" {
			out[k] = v
		}
	}
	return out
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// eventually polls ok until it reports true, and fails with its last detail
// after waitFor.
func eventually(t *testing.T, what string, ok func() (bool, string)) {
	t.Helper()
	deadline := time.Now().Add(waitFor)
	for {
		done, detail := ok()
		if done {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: not within %s; last: %.1000s", what, waitFor, detail)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
}

func tail(b []byte, n int) []byte {
	if len(b) > n {
		return b[len(b)-n:]
	}
	return b
}
