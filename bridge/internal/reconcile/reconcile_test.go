package reconcile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rabbitears-media/bridge/bridge/internal/db"
	"github.com/rabbitears-media/bridge/bridge/internal/db/dbtest"
	"github.com/rabbitears-media/bridge/bridge/internal/manager"
	"github.com/rabbitears-media/bridge/bridge/internal/rabbitears"
	"github.com/rabbitears-media/bridge/bridge/internal/store"
)

// now is off UTC and has nanoseconds, so a body that sends it unnormalized fails.
var now = time.Date(2026, 12, 17, 9, 30, 15, 123456789, time.FixedZone("EST", -5*3600))

const nowJSON = "2026-12-17T14:30:15Z"

type answer struct {
	status int
	body   string
}

// fakeRE is the Rabbit Ears server's API: lists by status, PATCHes recorded.
type fakeRE struct {
	t *testing.T

	mu        sync.Mutex
	lists     map[string]string // status → JSON array
	gets      map[string]string // id → JSON; else the approved list's entry, status approved
	deleted   map[string]bool   // ids GET answers 404 for
	fail      *answer           // answers every call when set
	failPatch *answer           // answers every PATCH when set
	patches   []string          // "<id> <body>"
	calls     int

	passes  atomic.Int32  // approved lists, one per pass
	inPass  atomic.Int32  // from the approved list to the end of the processing list
	overlap atomic.Bool   // an approved list arrived while a pass was running
	gate    chan struct{} // when set, the first pass waits on it
	slow    time.Duration // added to each approved list
}

func (f *fakeRE) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.calls++
	fail, failPatch := f.fail, f.failPatch
	f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer re_key" {
		f.t.Errorf("authorization: %q", r.Header.Get("Authorization"))
	}
	if fail != nil {
		w.WriteHeader(fail.status)
		_, _ = io.WriteString(w, fail.body)
		return
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/v2/requests":
		status := r.URL.Query().Get("status")
		switch status {
		case "approved":
			if f.inPass.Add(1) > 1 {
				f.overlap.Store(true)
			}
			if f.passes.Add(1) == 1 && f.gate != nil {
				<-f.gate
			}
			time.Sleep(f.slow)
		case "processing":
			defer f.inPass.Add(-1)
		}
		f.mu.Lock()
		list := f.lists[status]
		f.mu.Unlock()
		if list == "" {
			list = "[]"
		}
		_, _ = io.WriteString(w, list)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v2/requests/"):
		id := strings.TrimPrefix(r.URL.Path, "/api/v2/requests/")
		f.mu.Lock()
		got, ok := f.gets[id]
		list := f.lists["approved"]
		deleted := f.deleted[id]
		f.mu.Unlock()
		if deleted {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"code":"not_found","message":"no such request"}`)
			return
		}
		if !ok {
			var reqs []map[string]any
			_ = json.Unmarshal([]byte(list), &reqs)
			for _, req := range reqs {
				if req["id"] == id {
					req["status"] = "approved"
					b, _ := json.Marshal(req)
					got, ok = string(b), true
				}
			}
		}
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, got)
	case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/api/v2/requests/"):
		if failPatch != nil {
			w.WriteHeader(failPatch.status)
			_, _ = io.WriteString(w, failPatch.body)
			return
		}
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.patches = append(f.patches, strings.TrimPrefix(r.URL.Path, "/api/v2/requests/")+" "+string(b))
		f.mu.Unlock()
		_, _ = io.WriteString(w, `{}`)
	default:
		f.t.Errorf("unexpected %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeRE) set(status, list string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lists[status] = list
}

func (f *fakeRE) answer(a, patch *answer) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail, f.failPatch = a, patch
}

func (f *fakeRE) sent() ([]string, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.patches...), f.calls
}

type fakeManager struct {
	mu       sync.Mutex
	wants    []manager.Want
	checks   []string // "<ref> <seasons>"
	send     func(manager.Want) (string, error)
	imported func(ref string) (bool, error)
}

func (m *fakeManager) Probe(context.Context) (*manager.Probe, error) {
	return nil, errors.New("unused")
}

func (m *fakeManager) Send(_ context.Context, w manager.Want) (string, error) {
	m.mu.Lock()
	m.wants = append(m.wants, w)
	m.mu.Unlock()
	if m.send == nil {
		return "", errors.New("unexpected Send")
	}
	return m.send(w)
}

func (m *fakeManager) Imported(_ context.Context, ref string, seasons []int) (bool, error) {
	m.mu.Lock()
	m.checks = append(m.checks, fmt.Sprint(ref, " ", seasons))
	m.mu.Unlock()
	if m.imported == nil {
		return false, errors.New("unexpected Imported")
	}
	return m.imported(ref)
}

type harness struct {
	r       *Reconciler
	st      *store.Store
	re      *fakeRE
	mgrs    map[string]*fakeManager
	configs map[string]manager.Config
	revoked atomic.Int32
}

// newHarness registers the bridge with a fake server (unless unregistered)
// and sets up a fake manager for each kind.
func newHarness(t *testing.T, registered bool, kinds ...string) *harness {
	t.Helper()
	h := &harness{
		st:      store.New(dbtest.Open(t)),
		re:      &fakeRE{t: t, lists: map[string]string{}, gets: map[string]string{}, deleted: map[string]bool{}},
		mgrs:    map[string]*fakeManager{},
		configs: map[string]manager.Config{},
	}
	srv := httptest.NewServer(h.re)
	t.Cleanup(srv.Close)
	if registered {
		if err := h.st.SaveRegistration(&store.Registration{ExtensionID: "bridge", ServerURL: srv.URL, APIKey: "re_key", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	for _, k := range kinds {
		if _, err := h.st.PutManager(&store.Manager{Kind: k, URL: "http://" + k, APIKey: k + "_key", QualityProfileID: 4, RootFolder: "/" + k}, "admin"); err != nil {
			t.Fatal(err)
		}
		h.mgrs[k] = &fakeManager{}
	}
	h.r = New(h.st, srv.Client(), slog.New(slog.DiscardHandler), func() { h.revoked.Add(1) })
	h.r.now = func() time.Time { return now }
	var mu sync.Mutex
	h.r.newManager = func(kind string, c manager.Config, _ *http.Client) (manager.Manager, error) {
		mu.Lock()
		defer mu.Unlock()
		h.configs[kind] = c
		m, ok := h.mgrs[kind]
		if !ok {
			t.Errorf("newManager(%q) without a row", kind)
			return nil, errors.New("no fake")
		}
		return m, nil
	}
	return h
}

func (h *harness) wantPatches(t *testing.T, want ...string) {
	t.Helper()
	got, _ := h.re.sent()
	if !reflect.DeepEqual(got, want) && (len(got) != 0 || len(want) != 0) {
		t.Fatalf("patches:\n got %q\nwant %q", got, want)
	}
}

func (h *harness) wantSynced(t *testing.T, at time.Time, lastError string) {
	t.Helper()
	s := h.r.State()
	if s.LastSyncAt == nil || !s.LastSyncAt.Equal(at) || s.LastError != lastError || s.NeedsUpdate || s.RequestsOff {
		t.Fatalf("state: %+v (LastSyncAt %v)", s, s.LastSyncAt)
	}
}

func TestSendsApprovedMovie(t *testing.T) {
	h := newHarness(t, true, "radarr", "sonarr")
	h.re.set("approved", `[{"id":"r1","kind":"movie","tmdbId":603,"title":"The Matrix","status":"approved","seasons":[]}]`)
	h.mgrs["radarr"].send = func(manager.Want) (string, error) { return "radarr:7", nil }

	if err := h.r.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.wantPatches(t, `r1 {"status":"processing","externalRef":"radarr:7"}`)
	if w := h.mgrs["radarr"].wants; !reflect.DeepEqual(w, []manager.Want{{TMDBID: 603, Title: "The Matrix"}}) {
		t.Fatalf("wants: %+v", w)
	}
	if c := h.configs["radarr"]; c != (manager.Config{URL: "http://radarr", APIKey: "radarr_key", QualityProfileID: 4, RootFolder: "/radarr"}) {
		t.Fatalf("config: %+v", c)
	}
	h.wantSynced(t, now, "")
}

func TestSendsApprovedShow(t *testing.T) {
	h := newHarness(t, true, "sonarr")
	h.re.set("approved", `[{"id":"r2","kind":"show","tmdbId":1399,"tvdbId":121361,"title":"GoT","status":"approved",`+
		`"seasons":[{"number":1,"available":true},{"number":3,"available":false}]}]`)
	h.mgrs["sonarr"].send = func(manager.Want) (string, error) { return "sonarr:9", nil }

	if err := h.r.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.wantPatches(t, `r2 {"status":"processing","externalRef":"sonarr:9"}`)
	if w := h.mgrs["sonarr"].wants; !reflect.DeepEqual(w, []manager.Want{{TMDBID: 1399, TVDBID: 121361, Title: "GoT", Seasons: []int{1, 3}}}) {
		t.Fatalf("wants: %+v", w)
	}
}

// An admin can decline a request between the list and the send.
func TestSkipsARequestNoLongerApproved(t *testing.T) {
	for _, kinds := range [][]string{{"radarr"}, {}} {
		h := newHarness(t, true, kinds...)
		h.re.set("approved", `[{"id":"r1","kind":"movie","tmdbId":603,"title":"The Matrix","status":"approved"}]`)
		h.re.gets["r1"] = `{"id":"r1","kind":"movie","tmdbId":603,"title":"The Matrix","status":"declined"}`
		if err := h.r.Once(context.Background()); err != nil {
			t.Fatal(err)
		}
		h.wantPatches(t)
		for k, m := range h.mgrs {
			if len(m.wants) != 0 {
				t.Fatalf("%s sent %+v", k, m.wants)
			}
		}
		h.wantSynced(t, now, "")
	}
}

// An admin can delete a request between the list and the send; the pass goes on.
func TestSkipsARequestDeletedSinceTheList(t *testing.T) {
	h := newHarness(t, true, "radarr")
	h.re.set("approved", `[{"id":"r1","kind":"movie","tmdbId":1,"title":"A"},{"id":"r2","kind":"movie","tmdbId":2,"title":"B"}]`)
	h.re.deleted["r1"] = true
	h.mgrs["radarr"].send = func(manager.Want) (string, error) { return "radarr:8", nil }
	if err := h.r.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.wantPatches(t, `r2 {"status":"processing","externalRef":"radarr:8"}`)
	if w := h.mgrs["radarr"].wants; len(w) != 1 || w[0].TMDBID != 2 {
		t.Fatalf("wants: %+v", w)
	}
	h.wantSynced(t, now, "")
}

func TestSendsTheFreshCopy(t *testing.T) {
	h := newHarness(t, true, "sonarr")
	h.re.set("approved", `[{"id":"r2","kind":"show","tmdbId":1399,"title":"GoT","status":"approved","seasons":[{"number":1}]}]`)
	h.re.gets["r2"] = `{"id":"r2","kind":"show","tmdbId":1399,"tvdbId":121361,"title":"GoT","status":"approved","seasons":[{"number":1},{"number":2}]}`
	h.mgrs["sonarr"].send = func(manager.Want) (string, error) { return "sonarr:9", nil }
	if err := h.r.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.wantPatches(t, `r2 {"status":"processing","externalRef":"sonarr:9"}`)
	if w := h.mgrs["sonarr"].wants; !reflect.DeepEqual(w, []manager.Want{{TMDBID: 1399, TVDBID: 121361, Title: "GoT", Seasons: []int{1, 2}}}) {
		t.Fatalf("wants: %+v", w)
	}
}

func TestFailsWhatCannotBeSent(t *testing.T) {
	for _, c := range []struct {
		name, request, reason string
		kinds                 []string
	}{
		{"movie without radarr", `{"id":"r1","kind":"movie","tmdbId":1,"title":"M"}`, "Radarr is not set up in the bridge", []string{"sonarr"}},
		{"show without sonarr", `{"id":"r1","kind":"show","tmdbId":1,"tvdbId":2,"title":"S"}`, "Sonarr is not set up in the bridge", []string{"radarr"}},
		{"show without tvdb id", `{"id":"r1","kind":"show","tmdbId":1,"title":"S"}`, "This show has no TVDB id, which Sonarr needs", []string{"sonarr"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, true, c.kinds...)
			h.re.set("approved", "["+c.request+"]")
			if err := h.r.Once(context.Background()); err != nil {
				t.Fatal(err)
			}
			h.wantPatches(t, `r1 {"status":"failed","reason":"`+c.reason+`"}`)
			for k, m := range h.mgrs {
				if len(m.wants) != 0 {
					t.Fatalf("%s sent %+v", k, m.wants)
				}
			}
			h.wantSynced(t, now, "")
		})
	}
}

func TestRefusedFailsWithItsMessage(t *testing.T) {
	h := newHarness(t, true, "radarr")
	h.re.set("approved", `[{"id":"r1","kind":"movie","tmdbId":1,"title":"M"}]`)
	h.mgrs["radarr"].send = func(manager.Want) (string, error) {
		return "", fmt.Errorf("radarr: %w", &manager.Refused{Status: 400, Message: strings.Repeat("é", 600)})
	}
	if err := h.r.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.wantPatches(t, `r1 {"status":"failed","reason":"`+strings.Repeat("é", 500)+`"}`)
	h.wantSynced(t, now, "")
}

func TestManagerErrorLeavesRequestApproved(t *testing.T) {
	h := newHarness(t, true, "radarr")
	h.re.set("approved", `[{"id":"r1","kind":"movie","tmdbId":1,"title":"A"},{"id":"r2","kind":"movie","tmdbId":2,"title":"B"}]`)
	h.mgrs["radarr"].send = func(w manager.Want) (string, error) {
		if w.TMDBID == 1 {
			return "", errors.New("connection refused")
		}
		return "radarr:8", nil
	}
	if err := h.r.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.wantPatches(t, `r2 {"status":"processing","externalRef":"radarr:8"}`)
	h.wantSynced(t, now, "Radarr: connection refused")

	later := now.Add(time.Minute)
	h.r.now = func() time.Time { return later }
	h.re.set("approved", "[]")
	if err := h.r.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.wantSynced(t, later, "")
}

func TestMarksImported(t *testing.T) {
	yes := func(string) (bool, error) { return true, nil }
	no := func(string) (bool, error) { return false, nil }
	for _, c := range []struct {
		name, request string
		imported      func(string) (bool, error)
		patches       []string
		checks        []string // on the kind the ref names
		lastError     string
	}{
		{"movie imported", `{"id":"r1","kind":"movie","externalRef":"radarr:7"}`, yes,
			[]string{`r1 {"importedAt":"` + nowJSON + `"}`}, []string{"radarr:7 []"}, ""},
		{"show imported", `{"id":"r1","kind":"show","externalRef":"sonarr:3","seasons":[{"number":2},{"number":4}]}`, yes,
			[]string{`r1 {"importedAt":"` + nowJSON + `"}`}, []string{"sonarr:3 [2 4]"}, ""},
		{"not yet", `{"id":"r1","kind":"movie","externalRef":"radarr:7"}`, no, nil, []string{"radarr:7 []"}, ""},
		{"already imported", `{"id":"r1","kind":"movie","externalRef":"radarr:7","importedAt":"2026-01-01T00:00:00Z"}`, yes, nil, nil, ""},
		{"gone", `{"id":"r1","kind":"show","externalRef":"sonarr:3","seasons":[{"number":1}]}`,
			func(string) (bool, error) { return false, fmt.Errorf("sonarr: %w", manager.ErrGone) },
			[]string{`r1 {"status":"failed","reason":"Sonarr no longer has this title"}`}, []string{"sonarr:3 [1]"}, ""},
		{"manager error", `{"id":"r1","kind":"show","externalRef":"sonarr:3","seasons":[{"number":1}]}`,
			func(string) (bool, error) { return false, errors.New("timeout") }, nil, []string{"sonarr:3 [1]"}, "Sonarr: timeout"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, true, "radarr", "sonarr")
			h.re.set("processing", "["+c.request+"]")
			for _, m := range h.mgrs {
				m.imported = c.imported
			}
			if err := h.r.Once(context.Background()); err != nil {
				t.Fatal(err)
			}
			h.wantPatches(t, c.patches...)
			var checks []string
			for _, k := range []string{"radarr", "sonarr"} {
				checks = append(checks, h.mgrs[k].checks...)
			}
			if !reflect.DeepEqual(checks, c.checks) {
				t.Fatalf("Imported calls: %q", checks)
			}
			h.wantSynced(t, now, c.lastError)
		})
	}
}

func TestSkipsRefsOfUnconfiguredManagers(t *testing.T) {
	h := newHarness(t, true, "radarr")
	h.re.set("processing", `[{"id":"r1","kind":"show","externalRef":"sonarr:3"},{"id":"r2","kind":"movie","externalRef":"radarrx:1"},`+
		`{"id":"r3","kind":"movie","externalRef":""}]`)
	h.mgrs["radarr"].imported = func(string) (bool, error) { return true, nil }
	if err := h.r.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.wantPatches(t)
	if c := h.mgrs["radarr"].checks; len(c) != 0 {
		t.Fatalf("Imported calls: %q", c)
	}
	h.wantSynced(t, now, "")
}

func TestServerAnswers(t *testing.T) {
	for _, c := range []struct {
		name        string
		fail, patch *answer
		wantErr     error // nil: Once returns nil
		state       func(State) bool
		calls       int // to the server, before the pass stops
	}{
		{"requests off", &answer{403, `{"code":"requests_off","message":"off"}`}, nil, nil,
			func(s State) bool { return s.RequestsOff && !s.NeedsUpdate && s.LastError == "" && s.LastSyncAt == nil }, 1},
		{"needs update", &answer{403, `{"code":"forbidden","message":"no"}`}, nil, rabbitears.ErrNeedsUpdate,
			func(s State) bool { return s.NeedsUpdate && !s.RequestsOff && s.LastError == "" && s.LastSyncAt == nil }, 1},
		{"server error", &answer{500, `{"code":"internal","message":"boom"}`}, nil, errAny,
			func(s State) bool {
				return s.LastError == "rabbitears: server answered 500: boom" && s.LastSyncAt == nil && !s.NeedsUpdate && !s.RequestsOff
			}, 1},
		{"rate limited", &answer{429, `{"code":"rate_limited","message":"slow down"}`}, nil, errAny,
			func(s State) bool {
				return s.LastError == "rabbitears: server answered 429: slow down" && s.LastSyncAt == nil && !s.NeedsUpdate && !s.RequestsOff
			}, 1},
		{"update not approved", nil, &answer{403, `{"code":"forbidden"}`}, rabbitears.ErrNeedsUpdate,
			func(s State) bool { return s.NeedsUpdate && s.LastSyncAt == nil }, 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, true, "radarr")
			h.re.set("approved", `[{"id":"r1","kind":"movie","tmdbId":1,"title":"A"},{"id":"r2","kind":"movie","tmdbId":2,"title":"B"}]`)
			h.mgrs["radarr"].send = func(manager.Want) (string, error) { return "radarr:1", nil }
			h.r.state.LastError = "from before"
			h.re.answer(c.fail, c.patch)

			err := h.r.Once(context.Background())
			if (c.wantErr == nil) != (err == nil) || (c.wantErr != nil && !errors.Is(c.wantErr, errAny) && !errors.Is(err, c.wantErr)) {
				t.Fatalf("Once: %v", err)
			}
			if s := h.r.State(); !c.state(s) {
				t.Fatalf("state: %+v", s)
			}
			if _, calls := h.re.sent(); calls != c.calls {
				t.Fatalf("%d calls, want %d", calls, c.calls)
			}

			h.re.answer(nil, nil)
			h.re.set("approved", "[]")
			if err := h.r.Once(context.Background()); err != nil {
				t.Fatal(err)
			}
			h.wantSynced(t, now, "")
		})
	}
}

// errAny stands for any error in TestServerAnswers.
var errAny = errors.New("any")

func TestCheck(t *testing.T) {
	for _, c := range []struct {
		name       string
		fail       *answer
		registered bool
		revoked    int32
	}{
		{"valid", nil, true, 0},
		{"revoked", &answer{401, `{"code":"unauthorized"}`}, false, 1},
		{"rate limited", &answer{429, ``}, true, 0},
		{"server error", &answer{500, ``}, true, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, true)
			h.re.answer(c.fail, nil)
			registered, _ := h.r.Check(context.Background())
			if registered != c.registered || h.revoked.Load() != c.revoked {
				t.Fatalf("registered %v, revoked %d", registered, h.revoked.Load())
			}
			if _, err := h.st.Registration(); errors.Is(err, db.ErrNotFound) == c.registered {
				t.Fatalf("registration: %v", err)
			}
			if _, calls := h.re.sent(); calls != 1 {
				t.Fatalf("%d calls", calls)
			}
		})
	}
	h := newHarness(t, false)
	if registered, err := h.r.Check(context.Background()); registered || err != nil {
		t.Fatalf("unregistered: %v, %v", registered, err)
	}
}

func TestRevokedDeletesRegistration(t *testing.T) {
	h := newHarness(t, true, "radarr")
	h.re.answer(&answer{401, `{"code":"unauthorized","message":"revoked"}`}, nil)
	if err := h.r.Once(context.Background()); !errors.Is(err, rabbitears.ErrUnauthorized) {
		t.Fatalf("Once: %v", err)
	}
	if _, err := h.st.Registration(); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("registration: %v", err)
	}
	if n := h.revoked.Load(); n != 1 {
		t.Fatalf("onRevoked called %d times", n)
	}
	if err := h.r.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, calls := h.re.sent(); calls != 1 {
		t.Fatalf("%d calls", calls)
	}
	if n := h.revoked.Load(); n != 1 {
		t.Fatalf("onRevoked called %d times", n)
	}
}

func TestUnregisteredDoesNothing(t *testing.T) {
	h := newHarness(t, false, "radarr")
	if err := h.r.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, calls := h.re.sent(); calls != 0 {
		t.Fatalf("%d calls", calls)
	}
	if len(h.configs) != 0 {
		t.Fatalf("managers built: %v", h.configs)
	}
	if s := h.r.State(); s != (State{}) {
		t.Fatalf("state: %+v", s)
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !cond(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// run starts Run and returns a stop that cancels it and waits for it to return.
func run(t *testing.T, r *Reconciler) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	return func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("Run did not return after cancel")
		}
	}
}

func TestRunPassesAtStartAndOnPoke(t *testing.T) {
	h := newHarness(t, true)
	h.r.interval = time.Hour
	stop := run(t, h.r)
	waitFor(t, "the first pass", func() bool { return h.re.passes.Load() == 1 && h.re.inPass.Load() == 0 })
	h.r.Poke()
	waitFor(t, "the poked pass", func() bool { return h.re.passes.Load() == 2 })
	stop()
}

func TestRunCoalescesPokes(t *testing.T) {
	h := newHarness(t, true)
	h.r.interval = time.Hour
	h.re.gate = make(chan struct{})
	stop := run(t, h.r)
	waitFor(t, "the first pass", func() bool { return h.re.passes.Load() == 1 })
	for range 10 {
		h.r.Poke()
	}
	close(h.re.gate)
	waitFor(t, "the poked pass", func() bool { return h.re.passes.Load() == 2 && h.re.inPass.Load() == 0 })
	stop()
	if n := h.re.passes.Load(); n != 2 {
		t.Fatalf("%d passes", n)
	}
}

func TestRunTicks(t *testing.T) {
	h := newHarness(t, true)
	h.r.interval = 5 * time.Millisecond
	stop := run(t, h.r)
	waitFor(t, "three passes", func() bool { return h.re.passes.Load() >= 3 })
	stop()
}

func TestOnceRunsOnePassAtATime(t *testing.T) {
	h := newHarness(t, true)
	h.re.slow = 20 * time.Millisecond
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			if err := h.r.Once(context.Background()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if h.re.overlap.Load() || h.re.passes.Load() != 2 {
		t.Fatalf("overlap %v, %d passes", h.re.overlap.Load(), h.re.passes.Load())
	}
}

func TestLeavesUnknownKinds(t *testing.T) {
	h := newHarness(t, true, "radarr", "sonarr")
	h.re.set("approved", `[{"id":"r1","kind":"album","tmdbId":1,"title":"A"}]`)
	if err := h.r.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.wantPatches(t)
	h.wantSynced(t, now, "")
}
