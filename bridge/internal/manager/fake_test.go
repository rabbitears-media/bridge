package manager_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/rabbitears-media/bridge/bridge/internal/manager"
)

const (
	apiKey = "secret-key"
	prefix = "/arr"
)

type reply struct {
	status int
	body   string
}

// fake is a Radarr or Sonarr served under prefix, answering "METHOD /path?query" routes.
type fake struct {
	t      *testing.T
	routes map[string]reply
	mu     sync.Mutex
	calls  []string
	bodies []string // parallel to calls
}

func newFake(t *testing.T, routes map[string]reply) (*fake, manager.Config) {
	t.Helper()
	f := &fake{t: t, routes: routes}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	// The trailing slash and base path are what users paste.
	return f, manager.Config{URL: srv.URL + prefix + "/", APIKey: apiKey, QualityProfileID: 4, RootFolder: "/media"}
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	if got := r.Header.Get("X-Api-Key"); got != apiKey {
		f.t.Errorf("%s %s: X-Api-Key = %q", r.Method, r.URL, got)
	}
	path, ok := strings.CutPrefix(r.URL.Path, prefix+"/")
	if !ok {
		f.t.Errorf("%s %s: missing base path", r.Method, r.URL)
	}
	key := r.Method + " /" + path
	if r.URL.RawQuery != "" {
		key += "?" + r.URL.RawQuery
	}
	body, _ := io.ReadAll(r.Body)
	if len(body) > 0 && r.Header.Get("Content-Type") != "application/json" {
		f.t.Errorf("%s: Content-Type = %q", key, r.Header.Get("Content-Type"))
	}
	f.mu.Lock()
	f.calls = append(f.calls, key)
	f.bodies = append(f.bodies, string(body))
	f.mu.Unlock()
	rep, ok := f.routes[key]
	if !ok {
		f.t.Errorf("unexpected request %s", key)
		rep = reply{http.StatusNotImplemented, ""}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(rep.status)
	_, _ = io.WriteString(w, rep.body)
}

func (f *fake) wantCalls(want ...string) {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.Equal(f.calls, want) {
		f.t.Errorf("calls:\n got %q\nwant %q", f.calls, want)
	}
}

// rawBodies returns the bodies sent with key, in order.
func (f *fake) rawBodies(key string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for i, c := range f.calls {
		if c == key {
			out = append(out, f.bodies[i])
		}
	}
	return out
}

func (f *fake) rawBody(key string) string {
	f.t.Helper()
	b := f.rawBodies(key)
	if len(b) != 1 {
		f.t.Fatalf("%d requests %s, want 1", len(b), key)
	}
	return b[0]
}

// body returns the one JSON body sent with key, decoded.
func (f *fake) body(key string) map[string]any {
	f.t.Helper()
	raw := f.rawBody(key)
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		f.t.Fatalf("%s body %q: %v", key, raw, err)
	}
	return m
}

// jsonEqual compares got with want after a JSON round trip of want.
func jsonEqual(t *testing.T, what string, got any, want string) {
	t.Helper()
	var w any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	g, _ := json.Marshal(got)
	var gn any
	_ = json.Unmarshal(g, &gn)
	gb, _ := json.Marshal(gn)
	wb, _ := json.Marshal(w)
	if string(gb) != string(wb) {
		t.Errorf("%s:\n got %s\nwant %s", what, gb, wb)
	}
}

func jsonUnmarshal(t *testing.T, s string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(s), v); err != nil {
		t.Fatalf("%q: %v", s, err)
	}
}
