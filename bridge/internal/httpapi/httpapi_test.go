package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
	"unicode/utf8"

	"github.com/rabbitears-media/bridge/bridge/internal/db"
	"github.com/rabbitears-media/bridge/bridge/internal/db/dbtest"
	"github.com/rabbitears-media/bridge/bridge/internal/manager"
	"github.com/rabbitears-media/bridge/bridge/internal/rabbitears"
	"github.com/rabbitears-media/bridge/bridge/internal/reconcile"
	"github.com/rabbitears-media/bridge/bridge/internal/store"
)

const (
	proxySecret   = "proxy-secret"
	webhookSecret = "webhook-secret"
)

type fixture struct {
	t     *testing.T
	st    *store.Store
	pair  *Pairing
	srv   *server
	h     http.Handler
	pokes atomic.Int32
	mgr   *fakeManager
}

type fakeManager struct {
	cfg   manager.Config
	kind  string
	probe *manager.Probe
	err   error
}

func (f *fakeManager) Probe(context.Context) (*manager.Probe, error) { return f.probe, f.err }
func (f *fakeManager) Send(context.Context, manager.Want) (string, error) {
	return "", errors.New("unused")
}
func (f *fakeManager) Imported(context.Context, string, []int) (bool, error) {
	return false, errors.New("unused")
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, st: store.New(dbtest.Open(t)), mgr: &fakeManager{probe: &manager.Probe{Version: "5.1"}}}
	log := slog.New(slog.DiscardHandler)
	f.pair = NewPairing(log)
	f.srv = newServer(Deps{
		Store: f.st, Pairing: f.pair, Version: "1.0.7", Log: log,
		UI: fstest.MapFS{"admin.js": {Data: []byte("export {}")}, "dir/x.css": {Data: []byte("a{}")}},
		NewManager: func(kind string, c manager.Config, _ *http.Client) (manager.Manager, error) {
			f.mgr.kind, f.mgr.cfg = kind, c
			return f.mgr, nil
		},
	})
	f.srv.poke = func() { f.pokes.Add(1) }
	f.h = f.srv.handler()
	return f
}

// realManagers makes f reach managers through manager.New and the default HTTP client.
func (f *fixture) realManagers() {
	f.srv = newServer(Deps{Store: f.st, Pairing: f.pair, Log: slog.New(slog.DiscardHandler)})
	f.srv.poke = func() { f.pokes.Add(1) }
	f.h = f.srv.handler()
}

func (f *fixture) register() {
	f.t.Helper()
	err := f.st.SaveRegistration(&store.Registration{
		ExtensionID: "bridge", ServerURL: "https://media.example.com", APIKey: "server-key",
		WebhookSecret: webhookSecret, ProxySecret: proxySecret, CreatedAt: db.Now(),
	})
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) do(method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	f.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w
}

func (f *fixture) api(method, path, body string) *httptest.ResponseRecorder {
	return f.do(method, path, body, map[string]string{
		"X-Rabbit-Ears-Extension-Secret": proxySecret, "X-Rabbit-Ears-Account-Id": "acct-1",
	})
}

func decode(t *testing.T, w *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(w.Body.Bytes(), v); err != nil {
		t.Fatalf("body %q: %v", w.Body.String(), err)
	}
}

func wantStatus(t *testing.T, w *httptest.ResponseRecorder, code int) {
	t.Helper()
	if w.Code != code {
		t.Fatalf("status %d, want %d; body %s", w.Code, code, w.Body.String())
	}
}

func wantError(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	wantStatus(t, w, status)
	var e struct{ Code, Message string }
	decode(t, w, &e)
	if e.Code != code || e.Message == "" {
		t.Fatalf("error %+v, want code %s with a message", e, code)
	}
}

func TestEveryResponseIsNosniff(t *testing.T) {
	f := newFixture(t)
	for _, p := range []string{"/", "/manifest.json", "/ui/admin.js", "/ui/nope", "/api/status", "/nope"} {
		if got := f.do("GET", p, "", nil).Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s: nosniff %q", p, got)
		}
	}
}

func TestManifest(t *testing.T) {
	f := newFixture(t)
	w := f.do("GET", "/manifest.json", "", nil)
	wantStatus(t, w, 200)
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("content type %q", ct)
	}
	const want = `{"manifest": 1, "id": "bridge", "name": "Rabbit Ears Bridge", "version": "1.0.7",
	  "description": "Sends approved requests to Radarr and Sonarr.",
	  "register": "/register", "webhook": "/webhook",
	  "operations": ["listRequests", "getRequest", "updateRequest"], "events": ["request"],
	  "admin": {"entry": "admin.js", "nav": [{"title": "Bridge", "path": "managers"}]},
	  "credits": [{"name": "Radarr", "url": "https://radarr.video", "license": "GPL-3.0-only"},
	    {"name": "Sonarr", "url": "https://sonarr.tv", "license": "GPL-3.0-only"}]}`
	var got, exp any
	decode(t, w, &got)
	if err := json.Unmarshal([]byte(want), &exp); err != nil {
		t.Fatal(err)
	}
	if !jsonEqual(got, exp) {
		t.Errorf("manifest %s", w.Body.String())
	}
}

// The server rejects a manifest whose credits break its rules (at most 50;
// name 1-100 characters; http(s) URL up to 500; one SPDX license id; notice
// up to 500) with 400 bad_manifest.
func TestManifestCredits(t *testing.T) {
	f := newFixture(t)
	w := f.do("GET", "/manifest.json", "", nil)
	var m struct {
		Credits []struct{ Name, URL, License, Notice string }
	}
	decode(t, w, &m)
	if len(m.Credits) != 2 || m.Credits[0].Name != "Radarr" || m.Credits[1].Name != "Sonarr" {
		t.Fatalf("credits %+v", m.Credits)
	}
	license := regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+-]{0,63}$`)
	for _, c := range m.Credits {
		u, err := url.Parse(c.URL)
		if n := utf8.RuneCountInString(c.Name); n < 1 || n > 100 {
			t.Errorf("%s: name length %d", c.Name, n)
		}
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || len(c.URL) > 500 {
			t.Errorf("%s: url %q", c.Name, c.URL)
		}
		if !license.MatchString(c.License) {
			t.Errorf("%s: license %q", c.Name, c.License)
		}
		if utf8.RuneCountInString(c.Notice) > 500 {
			t.Errorf("%s: notice too long", c.Name)
		}
	}
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

func TestStatusPageUnregisteredShowsPairingCode(t *testing.T) {
	f := newFixture(t)
	code := f.pair.Renew()
	w := f.do("GET", "/", "", nil)
	wantStatus(t, w, 200)
	body := w.Body.String()
	for _, s := range []string{code, "Not registered", "Rabbit Ears Bridge", "1.0.7", "http://example.com"} {
		if !strings.Contains(body, s) {
			t.Errorf("page lacks %q", s)
		}
	}
	if !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		t.Errorf("content type %q", w.Header().Get("Content-Type"))
	}
}

func TestStatusPageRegisteredShowsServerNotCode(t *testing.T) {
	f := newFixture(t)
	code := f.pair.Renew()
	f.register()
	body := f.do("GET", "/", "", nil).Body.String()
	if !strings.Contains(body, "Registered with") || !strings.Contains(body, "https://media.example.com") {
		t.Errorf("page %s", body)
	}
	if strings.Contains(body, code) || strings.Contains(body, "Not registered") {
		t.Error("registered page still offers the pairing code")
	}
}

func TestStatusPageEscapesHostAndServerURL(t *testing.T) {
	f := newFixture(t)
	f.pair.Renew()
	r := httptest.NewRequest("GET", "/", nil)
	r.Host = "<script>x</script>"
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	if strings.Contains(w.Body.String(), "<script>x") {
		t.Error("host header reached the page unescaped")
	}
	if err := f.st.SaveRegistration(&store.Registration{
		ExtensionID: "bridge", ServerURL: "https://a/<b>", APIKey: "k", WebhookSecret: "w", ProxySecret: "p", CreatedAt: db.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if body := f.do("GET", "/", "", nil).Body.String(); strings.Contains(body, "<b>") {
		t.Error("server URL reached the page unescaped")
	}
}

func registerBody(code string) string {
	return `{"pairingCode":"` + code + `","extensionId":"bridge","serverUrl":"https://media.example.com",
	"apiKey":"server-key","webhookSecret":"` + webhookSecret + `","proxySecret":"` + proxySecret + `"}`
}

func TestRegister(t *testing.T) {
	f := newFixture(t)
	code := f.pair.Renew()

	wantError(t, f.do("POST", "/register", registerBody("AAAA-AAAA"), nil), 403, "unauthorized")
	wantError(t, f.do("POST", "/register", `{"pairingCode":"`+code+`"}`, nil), 400, "bad_request")
	wantError(t, f.do("POST", "/register", "{", nil), 400, "bad_request")
	wantError(t, f.do("POST", "/register", strings.Replace(registerBody(code), "https://media.example.com", "ftp://x", 1), nil), 400, "bad_request")
	if _, err := f.st.Registration(); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("a rejected register stored something: %v", err)
	}
	if f.pokes.Load() != 0 {
		t.Fatal("a rejected register poked")
	}

	wantStatus(t, f.do("POST", "/register", registerBody(strings.ToLower(code)), nil), 204)
	reg, err := f.st.Registration()
	if err != nil {
		t.Fatal(err)
	}
	if reg.ExtensionID != "bridge" || reg.ServerURL != "https://media.example.com" || reg.APIKey != "server-key" ||
		reg.WebhookSecret != webhookSecret || reg.ProxySecret != proxySecret || reg.CreatedAt.IsZero() {
		t.Errorf("stored %+v", reg)
	}
	if f.pokes.Load() != 1 {
		t.Errorf("pokes %d", f.pokes.Load())
	}
	wantError(t, f.do("POST", "/register", registerBody(code), nil), 409, "bad_request")
}

// A server that revoked the bridge cannot tell it so; a new registration checks the old one.
func TestRegisterChecksTheOldRegistration(t *testing.T) {
	for _, c := range []struct {
		name    string
		status  int
		revoked bool
	}{
		{"revoked", 401, true},
		{"valid", 200, false},
		{"rate limited", 429, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			var calls atomic.Int32
			old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.WriteHeader(c.status)
				_, _ = io.WriteString(w, `[]`)
			}))
			t.Cleanup(old.Close)
			log := slog.New(slog.DiscardHandler)
			st := store.New(dbtest.Open(t))
			pair := NewPairing(log)
			rec := reconcile.New(st, old.Client(), log, func() { pair.Renew() })
			h := New(Deps{Store: st, Reconciler: rec, Pairing: pair, Log: log})
			if err := st.SaveRegistration(&store.Registration{ExtensionID: "bridge", ServerURL: old.URL, APIKey: "k", WebhookSecret: "w", ProxySecret: "p", CreatedAt: db.Now()}); err != nil {
				t.Fatal(err)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("POST", "/register", strings.NewReader(registerBody("AAAA-AAAA"))))
			wantError(t, w, 409, "bad_request")
			if calls.Load() != 1 {
				t.Errorf("%d calls to the old server", calls.Load())
			}
			_, err := st.Registration()
			if c.revoked {
				if !strings.Contains(w.Body.String(), "previous registration was revoked") || !errors.Is(err, db.ErrNotFound) || pair.Code() == "" {
					t.Fatalf("body %s; registration %v; code %q", w.Body.String(), err, pair.Code())
				}
				w = httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest("POST", "/register", strings.NewReader(registerBody(pair.Code()))))
				wantStatus(t, w, 204)
				return
			}
			if !strings.Contains(w.Body.String(), "already registered") || err != nil {
				t.Fatalf("body %s; registration %v", w.Body.String(), err)
			}
		})
	}
}

// Anyone can POST /register; the check it makes reaches the server at most once a minute.
func TestRegisterChecksAtMostOnceAMinute(t *testing.T) {
	f := newFixture(t)
	f.register()
	var checks int
	f.srv.check = func(context.Context) (bool, error) { checks++; return true, nil }
	at := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	f.srv.now = func() time.Time { return at }
	for _, c := range []struct {
		after time.Duration
		want  int
	}{{0, 1}, {0, 1}, {59 * time.Second, 1}, {60 * time.Second, 2}, {time.Second, 2}} {
		at = at.Add(c.after)
		wantError(t, f.do("POST", "/register", registerBody("AAAA-AAAA"), nil), 409, "bad_request")
		if checks != c.want {
			t.Fatalf("at %v: %d checks, want %d", at, checks, c.want)
		}
	}
}

func TestRegisterWithoutAPairingCodeIsForbidden(t *testing.T) {
	f := newFixture(t) // no Renew: no code exists
	wantError(t, f.do("POST", "/register", registerBody(""), nil), 400, "bad_request")
	wantError(t, f.do("POST", "/register", registerBody("AAAA-AAAA"), nil), 403, "unauthorized")
}

func signed(secret string, at time.Time, id, body string) map[string]string {
	return map[string]string{
		"X-Rabbit-Ears-Delivery":  id,
		"X-Rabbit-Ears-Signature": rabbitears.Sign(secret, at, []byte(body)),
	}
}

func TestWebhook(t *testing.T) {
	f := newFixture(t)
	body := `{"id":"d1","sentAt":"2026-01-01T00:00:00Z","event":"request"}`

	wantError(t, f.do("POST", "/webhook", body, signed(webhookSecret, time.Now(), "d1", body)), 401, "unauthorized")

	f.register()
	wantError(t, f.do("POST", "/webhook", body, signed("wrong", time.Now(), "d1", body)), 401, "unauthorized")
	wantError(t, f.do("POST", "/webhook", body, nil), 401, "unauthorized")
	wantError(t, f.do("POST", "/webhook", body, signed(webhookSecret, time.Now().Add(-10*time.Minute), "d1", body)), 401, "unauthorized")
	if f.pokes.Load() != 0 {
		t.Fatal("a rejected webhook poked")
	}

	wantStatus(t, f.do("POST", "/webhook", body, signed(webhookSecret, time.Now(), "d1", body)), 204)
	if f.pokes.Load() != 1 {
		t.Fatalf("pokes %d", f.pokes.Load())
	}
	wantStatus(t, f.do("POST", "/webhook", body, signed(webhookSecret, time.Now(), "d1", body)), 204)
	if f.pokes.Load() != 1 {
		t.Fatalf("a duplicate delivery poked: %d", f.pokes.Load())
	}
	wantStatus(t, f.do("POST", "/webhook", body, signed(webhookSecret, time.Now(), "d2", body)), 204)
	if f.pokes.Load() != 2 {
		t.Fatalf("pokes %d", f.pokes.Load())
	}

	test := `{"id":"t1","test":true}`
	wantStatus(t, f.do("POST", "/webhook", test, signed(webhookSecret, time.Now(), "t1", test)), 204)
	if f.pokes.Load() != 2 {
		t.Fatalf("a test delivery poked: %d", f.pokes.Load())
	}
}

func TestWebhookBodyOverOneMiBIsRejected(t *testing.T) {
	f := newFixture(t)
	f.register()
	body := `{"pad":"` + strings.Repeat("x", 1<<20) + `"}`
	wantStatus(t, f.do("POST", "/webhook", body, signed(webhookSecret, time.Now(), "big", body)), 413)
	if f.pokes.Load() != 0 {
		t.Fatal("an oversized webhook poked")
	}
}

func TestDeliveriesRememberTheLast1024(t *testing.T) {
	var d deliveries
	d.init()
	for i := range seenCap {
		if d.seen(string(rune('a'+i%26)) + string(rune(i))) {
			t.Fatalf("id %d seen before it was recorded", i)
		}
	}
	if !d.seen("a" + string(rune(0))) {
		t.Fatal("the oldest of 1024 ids was forgotten")
	}
	if d.seen("new") {
		t.Fatal("new id reported seen")
	}
	if d.seen("a" + string(rune(0))) {
		t.Fatal("the oldest id survived 1025 newer ones")
	}
	if len(d.set) > seenCap {
		t.Fatalf("set grew to %d", len(d.set))
	}
}

func TestUI(t *testing.T) {
	f := newFixture(t)
	w := f.do("GET", "/ui/admin.js", "", nil)
	wantStatus(t, w, 200)
	if got := w.Header().Get("Content-Type"); got != "text/javascript; charset=utf-8" {
		t.Errorf("content type %q", got)
	}
	if got := w.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("cache control %q", got)
	}
	if w.Body.String() != "export {}" {
		t.Errorf("body %q", w.Body.String())
	}
	h := f.do("HEAD", "/ui/admin.js", "", nil)
	wantStatus(t, h, 200)
	if h.Body.Len() != 0 || h.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Errorf("HEAD: %q %q", h.Body.String(), h.Header().Get("Content-Type"))
	}
	if got := f.do("GET", "/ui/dir/x.css", "", nil).Header().Get("Content-Type"); got != "text/css; charset=utf-8" {
		t.Errorf("css content type %q", got)
	}
	wantStatus(t, f.do("POST", "/ui/admin.js", "", nil), 405)
	for _, p := range []string{"/ui/missing.js", "/ui/", "/ui/dir", "/ui/dir/", "/ui/%2e%2e/x"} {
		wantStatus(t, f.do("GET", p, "", nil), 404)
	}
}

func TestAPIRequiresTheProxySecret(t *testing.T) {
	f := newFixture(t)
	wantError(t, f.api("GET", "/api/status", ""), 401, "unauthorized") // not registered
	f.register()
	for _, hdr := range []map[string]string{
		nil,
		{"X-Rabbit-Ears-Extension-Secret": "wrong"},
		{"X-Rabbit-Ears-Extension-Secret": ""},
	} {
		wantError(t, f.do("GET", "/api/status", "", hdr), 401, "unauthorized")
		wantError(t, f.do("PUT", "/api/managers/radarr", `{"url":"http://r","apiKey":"k","qualityProfileId":1,"rootFolder":"/m"}`, hdr), 401, "unauthorized")
	}
	if _, err := f.st.Manager("radarr"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("an unauthorized PUT reached the handler: %v", err)
	}
	wantStatus(t, f.api("GET", "/api/status", ""), 200)
}

func TestUnknownAPIPathIsJSON404(t *testing.T) {
	f := newFixture(t)
	f.register()
	wantError(t, f.api("GET", "/api/nope", ""), 404, "not_found")
}

func TestManagersRoundTrip(t *testing.T) {
	f := newFixture(t)
	f.register()
	put := `{"url":"http://radarr:7878","apiKey":"SECRET-KEY","qualityProfileId":4,"rootFolder":"/movies"}`

	w := f.api("PUT", "/api/managers/radarr", put)
	wantStatus(t, w, 201)
	var m map[string]any
	decode(t, w, &m)
	if m["kind"] != "radarr" || m["url"] != "http://radarr:7878" || m["qualityProfileId"] != float64(4) ||
		m["rootFolder"] != "/movies" || m["createdBy"] != "acct-1" || m["modifiedBy"] != "acct-1" {
		t.Errorf("created %v", m)
	}
	if f.pokes.Load() != 1 {
		t.Errorf("pokes %d", f.pokes.Load())
	}

	// A second account replaces it: 200, modifiedBy changes, createdBy stays.
	w = f.do("PUT", "/api/managers/radarr", `{"url":"http://radarr:7878/","qualityProfileId":5,"rootFolder":"/films"}`,
		map[string]string{"X-Rabbit-Ears-Extension-Secret": proxySecret, "X-Rabbit-Ears-Account-Id": "acct-2"})
	wantStatus(t, w, 200)
	m = nil
	decode(t, w, &m)
	if m["createdBy"] != "acct-1" || m["modifiedBy"] != "acct-2" || m["url"] != "http://radarr:7878/" || m["qualityProfileId"] != float64(5) {
		t.Errorf("replaced %v", m)
	}
	stored, err := f.st.Manager("radarr")
	if err != nil || stored.APIKey != "SECRET-KEY" {
		t.Fatalf("stored %+v, %v: omitting the key must keep the stored one", stored, err)
	}

	wantStatus(t, f.api("PUT", "/api/managers/sonarr", `{"url":"http://sonarr","apiKey":"K2","qualityProfileId":1,"rootFolder":"/tv"}`), 201)

	for _, p := range []string{"/api/managers", "/api/managers/radarr", "/api/managers/sonarr"} {
		if body := f.api("GET", p, "").Body.String(); strings.Contains(body, "SECRET-KEY") || strings.Contains(body, "K2") || strings.Contains(strings.ToLower(body), "apikey") {
			t.Errorf("%s leaks the key: %s", p, body)
		}
	}
	w = f.api("GET", "/api/managers", "")
	wantStatus(t, w, 200)
	var list []map[string]any
	decode(t, w, &list)
	if len(list) != 2 || list[0]["kind"] != "radarr" || list[1]["kind"] != "sonarr" {
		t.Errorf("list %v", list)
	}
	w = f.api("GET", "/api/managers/radarr", "")
	wantStatus(t, w, 200)
	decode(t, w, &m)
	if m["rootFolder"] != "/films" {
		t.Errorf("get %v", m)
	}

	wantStatus(t, f.api("DELETE", "/api/managers/radarr", ""), 204)
	wantError(t, f.api("GET", "/api/managers/radarr", ""), 404, "not_found")
	wantError(t, f.api("DELETE", "/api/managers/radarr", ""), 404, "not_found")
	w = f.api("GET", "/api/managers", "")
	list = nil
	decode(t, w, &list)
	if len(list) != 1 {
		t.Errorf("list after delete %v", list)
	}
}

func TestPutWithoutKeyAfterRemove(t *testing.T) {
	f := newFixture(t)
	f.register()
	wantStatus(t, f.api("PUT", "/api/managers/radarr", `{"url":"http://r","apiKey":"K","qualityProfileId":1,"rootFolder":"/m"}`), 201)
	wantStatus(t, f.api("DELETE", "/api/managers/radarr", ""), 204)
	w := f.api("PUT", "/api/managers/radarr", `{"url":"http://r","qualityProfileId":2,"rootFolder":"/m"}`)
	wantError(t, w, 400, "bad_request")
	if !strings.Contains(w.Body.String(), "none is stored") {
		t.Errorf("body %s", w.Body.String())
	}
	if _, err := f.st.Manager("radarr"); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("the removed key came back: %v", err)
	}
}

func TestEmptyManagerListIsAnArray(t *testing.T) {
	f := newFixture(t)
	f.register()
	if got := strings.TrimSpace(f.api("GET", "/api/managers", "").Body.String()); got != "[]" {
		t.Errorf("empty list %q", got)
	}
}

func TestPutManagerRejections(t *testing.T) {
	f := newFixture(t)
	f.register()
	for name, body := range map[string]string{
		"no key stored": `{"url":"http://r","qualityProfileId":1,"rootFolder":"/m"}`,
		"empty key":     `{"url":"http://r","apiKey":"","qualityProfileId":1,"rootFolder":"/m"}`,
		"ftp url":       `{"url":"ftp://r","apiKey":"k","qualityProfileId":1,"rootFolder":"/m"}`,
		"no host":       `{"url":"http://","apiKey":"k","qualityProfileId":1,"rootFolder":"/m"}`,
		"not a url":     `{"url":"radarr","apiKey":"k","qualityProfileId":1,"rootFolder":"/m"}`,
		"no url":        `{"apiKey":"k","qualityProfileId":1,"rootFolder":"/m"}`,
		"no profile":    `{"url":"http://r","apiKey":"k","rootFolder":"/m"}`,
		"no folder":     `{"url":"http://r","apiKey":"k","qualityProfileId":1}`,
		"not json":      `nope`,
	} {
		t.Run(name, func(t *testing.T) {
			wantError(t, f.api("PUT", "/api/managers/radarr", body), 400, "bad_request")
		})
	}
	wantError(t, f.api("PUT", "/api/managers/lidarr", `{"url":"http://r","apiKey":"k","qualityProfileId":1,"rootFolder":"/m"}`), 400, "bad_request")
	if ms, _ := f.st.Managers(); len(ms) != 0 || f.pokes.Load() != 0 {
		t.Errorf("a rejected PUT stored %d managers, poked %d", len(ms), f.pokes.Load())
	}
}

func TestUnknownKindIs404ForGetAndDelete(t *testing.T) {
	f := newFixture(t)
	f.register()
	wantError(t, f.api("GET", "/api/managers/lidarr", ""), 404, "not_found")
	wantError(t, f.api("DELETE", "/api/managers/lidarr", ""), 404, "not_found")
}

func TestProbeManager(t *testing.T) {
	f := newFixture(t)
	f.register()
	f.mgr.probe = &manager.Probe{
		Version:         "5.14.0",
		QualityProfiles: []manager.Profile{{ID: 4, Name: "HD-1080p"}},
		RootFolders:     []manager.Folder{{Path: "/movies", FreeSpace: 123456789012}},
	}

	// Success with a key in the body; nothing is stored by a probe.
	w := f.api("POST", "/api/managers/radarr/probe", `{"url":"http://radarr:7878","apiKey":"typed"}`)
	wantStatus(t, w, 200)
	var got struct {
		Version         string
		QualityProfiles []struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		}
		RootFolders []struct {
			Path      string `json:"path"`
			FreeSpace int64  `json:"freeSpace"`
		}
	}
	decode(t, w, &got)
	if got.Version != "5.14.0" || len(got.QualityProfiles) != 1 || got.QualityProfiles[0].ID != 4 || got.QualityProfiles[0].Name != "HD-1080p" ||
		len(got.RootFolders) != 1 || got.RootFolders[0].Path != "/movies" || got.RootFolders[0].FreeSpace != 123456789012 {
		t.Errorf("probe %s", w.Body.String())
	}
	if f.mgr.kind != "radarr" || f.mgr.cfg.URL != "http://radarr:7878" || f.mgr.cfg.APIKey != "typed" {
		t.Errorf("manager built as %s %+v", f.mgr.kind, f.mgr.cfg)
	}
	if ms, _ := f.st.Managers(); len(ms) != 0 {
		t.Error("a probe stored a manager")
	}

	// No key anywhere.
	wantError(t, f.api("POST", "/api/managers/radarr/probe", `{"url":"http://radarr:7878"}`), 400, "bad_request")
	wantError(t, f.api("POST", "/api/managers/radarr/probe", `{"url":"gopher://x","apiKey":"k"}`), 400, "bad_request")
	wantError(t, f.api("POST", "/api/managers/lidarr/probe", `{"url":"http://x","apiKey":"k"}`), 400, "bad_request")

	// Omitted key uses the stored one, but only for the stored address.
	wantStatus(t, f.api("PUT", "/api/managers/radarr", `{"url":"http://radarr:7878","apiKey":"stored","qualityProfileId":4,"rootFolder":"/movies"}`), 201)
	wantStatus(t, f.api("POST", "/api/managers/radarr/probe", `{"url":"http://radarr:7878/"}`), 200)
	if f.mgr.cfg.APIKey != "stored" || f.mgr.cfg.URL != "http://radarr:7878/" {
		t.Errorf("manager built with %+v", f.mgr.cfg)
	}
	wantError(t, f.api("POST", "/api/managers/radarr/probe", `{"url":"http://other:7878"}`), 400, "bad_request")
	// A stored radarr key is not used for sonarr.
	wantError(t, f.api("POST", "/api/managers/sonarr/probe", `{"url":"http://sonarr"}`), 400, "bad_request")
}

func TestProbeManagerFailures(t *testing.T) {
	f := newFixture(t)
	f.register()
	body := `{"url":"http://radarr:7878","apiKey":"k"}`

	for kind, name := range map[string]string{"radarr": "Radarr", "sonarr": "Sonarr"} {
		f.mgr.err = fmt.Errorf("%s: %w (401 Unauthorized)", kind, manager.ErrKeyRefused)
		w := f.api("POST", "/api/managers/"+kind+"/probe", body)
		wantError(t, w, 502, "manager_refused")
		var e struct{ Message string }
		decode(t, w, &e)
		if e.Message != name+" refused the API key" {
			t.Errorf("refused message %q", e.Message)
		}
	}

	f.mgr.err = errors.New("dial tcp: connection refused")
	w := f.api("POST", "/api/managers/radarr/probe", body)
	wantError(t, w, 502, "manager_unreachable")
	if !strings.Contains(w.Body.String(), "connection refused") {
		t.Errorf("unreachable body %s", w.Body.String())
	}
}

// Whoever holds the proxy secret, e.g. an attacker who registered after a revocation,
// must not be able to send the stored key to an address of their choosing.
func TestStoredKeyGoesOnlyToTheStoredAddress(t *testing.T) {
	f := newFixture(t)
	f.register()
	f.realManagers()
	if _, err := f.st.PutManager(&store.Manager{Kind: "radarr", URL: "http://radarr:7878", APIKey: "RADARR-SECRET", QualityProfileID: 1, RootFolder: "/m"}, "a"); err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int32
	evil := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	t.Cleanup(evil.Close)

	w := f.api("POST", "/api/managers/radarr/probe", `{"url":"`+evil.URL+`"}`)
	wantError(t, w, 400, "bad_request")
	if !strings.Contains(w.Body.String(), "Enter the API key for a new address") {
		t.Errorf("body %s", w.Body.String())
	}
	w = f.api("PUT", "/api/managers/radarr", `{"url":"`+evil.URL+`","qualityProfileId":1,"rootFolder":"/m"}`)
	wantError(t, w, 400, "bad_request")
	if !strings.Contains(w.Body.String(), "Enter the API key for a new address") {
		t.Errorf("body %s", w.Body.String())
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("the foreign server got %d requests", n)
	}
	if m, err := f.st.Manager("radarr"); err != nil || m.URL != "http://radarr:7878" {
		t.Errorf("stored %+v, %v", m, err)
	}
}

// A followed redirect would carry the API key to another host.
func TestProbeDoesNotFollowRedirects(t *testing.T) {
	f := newFixture(t)
	f.register()
	f.realManagers()
	var followed atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed.Store(true) }))
	t.Cleanup(target.Close)
	radarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/api/v3/system/status", http.StatusFound)
	}))
	t.Cleanup(radarr.Close)
	w := f.api("POST", "/api/managers/radarr/probe", `{"url":"`+radarr.URL+`","apiKey":"k"}`)
	wantError(t, w, 502, "manager_unreachable")
	if followed.Load() || !strings.Contains(w.Body.String(), "use the final address") {
		t.Errorf("followed %v; body %s", followed.Load(), w.Body.String())
	}
}

func TestGetStatus(t *testing.T) {
	f := newFixture(t)
	f.register()
	var st struct {
		Version     string
		Registered  bool
		ServerURL   *string
		LastSyncAt  *time.Time
		LastError   *string
		NeedsUpdate bool
		RequestsOff bool
	}

	w := f.api("GET", "/api/status", "")
	wantStatus(t, w, 200)
	decode(t, w, &st)
	if st.Version != "1.0.7" || !st.Registered || st.ServerURL == nil || *st.ServerURL != "https://media.example.com" ||
		st.LastSyncAt != nil || st.LastError != nil || st.NeedsUpdate || st.RequestsOff {
		t.Errorf("registered, idle: %s", w.Body.String())
	}

	at := time.Date(2026, 5, 4, 3, 2, 1, 0, time.UTC)
	f.srv.state = func() reconcile.State {
		return reconcile.State{LastSyncAt: &at, LastError: "Radarr: down", NeedsUpdate: true, RequestsOff: true}
	}
	st = struct {
		Version     string
		Registered  bool
		ServerURL   *string
		LastSyncAt  *time.Time
		LastError   *string
		NeedsUpdate bool
		RequestsOff bool
	}{}
	w = f.api("GET", "/api/status", "")
	decode(t, w, &st)
	if st.LastSyncAt == nil || !st.LastSyncAt.Equal(at) || st.LastError == nil || *st.LastError != "Radarr: down" || !st.NeedsUpdate || !st.RequestsOff {
		t.Errorf("with state: %s", w.Body.String())
	}

	if err := f.st.DeleteRegistration(); err != nil {
		t.Fatal(err)
	}
	wantError(t, f.api("GET", "/api/status", ""), 401, "unauthorized") // the proxy secret is gone with the registration
}

func TestNilReconcilerIsSafe(t *testing.T) {
	f := newFixture(t)
	h := New(Deps{Store: f.st, Pairing: f.pair, Version: "x", UI: nil})
	f.register()
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/api/status", ""},
		{"PUT", "/api/managers/radarr", `{"url":"http://r","apiKey":"k","qualityProfileId":1,"rootFolder":"/m"}`},
		{"GET", "/ui/admin.js", ""},
	} {
		r := httptest.NewRequest(c.method, c.path, io.NopCloser(strings.NewReader(c.body)))
		r.Header.Set("X-Rabbit-Ears-Extension-Secret", proxySecret)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code >= 500 {
			t.Errorf("%s %s: %d", c.method, c.path, w.Code)
		}
	}
}
