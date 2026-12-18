package manager_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/rabbitears-media/bridge/bridge/internal/manager"
)

func TestProbe(t *testing.T) {
	for _, kind := range []string{"radarr", "sonarr"} {
		t.Run(kind, func(t *testing.T) {
			f, c := newFake(t, map[string]reply{
				"GET /api/v3/system/status":  {200, `{"appName":"X","version":"5.14.0.9383"}`},
				"GET /api/v3/qualityprofile": {200, `[{"id":4,"name":"HD-1080p","items":[]},{"id":6,"name":"Any"}]`},
				"GET /api/v3/rootfolder":     {200, `[{"id":1,"path":"/media","accessible":true,"freeSpace":1099511627776},{"id":2,"path":"/gone","freeSpace":null}]`},
			})
			m, err := manager.New(kind, c, http.DefaultClient)
			if err != nil {
				t.Fatal(err)
			}
			p, err := m.Probe(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			want := &manager.Probe{
				Version:         "5.14.0.9383",
				QualityProfiles: []manager.Profile{{ID: 4, Name: "HD-1080p"}, {ID: 6, Name: "Any"}},
				RootFolders:     []manager.Folder{{Path: "/media", FreeSpace: 1099511627776}, {Path: "/gone"}},
			}
			if !reflect.DeepEqual(p, want) {
				t.Errorf("Probe = %+v, want %+v", p, want)
			}
			f.wantCalls("GET /api/v3/system/status", "GET /api/v3/qualityprofile", "GET /api/v3/rootfolder")
		})
	}
}

func TestRadarrSendAddsAnAbsentMovie(t *testing.T) {
	f, c := newFake(t, map[string]reply{
		"GET /api/v3/movie?tmdbId=603":             {200, `[]`},
		"GET /api/v3/movie/lookup?term=tmdb%3A603": {200, `[{"title":"The Matrix Reloaded","tmdbId":604},{"title":"The Matrix","tmdbId":603,"year":1999,"images":[{"coverType":"poster","remoteUrl":"http://x/p.jpg"}],"monitored":false}]`},
		"POST /api/v3/movie":                       {201, `{"id":42,"title":"The Matrix","tmdbId":603}`},
	})
	ref, err := manager.Radarr(c, http.DefaultClient).Send(context.Background(), manager.Want{TMDBID: 603, Title: "The Matrix"})
	if err != nil {
		t.Fatal(err)
	}
	if ref != "radarr:42" {
		t.Errorf("ref = %q", ref)
	}
	f.wantCalls("GET /api/v3/movie?tmdbId=603", "GET /api/v3/movie/lookup?term=tmdb%3A603", "POST /api/v3/movie")
	jsonEqual(t, "POST body", f.body("POST /api/v3/movie"), `{
		"title":"The Matrix","tmdbId":603,"year":1999,
		"images":[{"coverType":"poster","remoteUrl":"http://x/p.jpg"}],
		"qualityProfileId":4,"rootFolderPath":"/media","monitored":true,
		"minimumAvailability":"released",
		"addOptions":{"monitor":"movieOnly","searchForMovie":true}}`)
}

func TestRadarrSendRemonitorsAndSearchesAPresentMovie(t *testing.T) {
	f, c := newFake(t, map[string]reply{
		"GET /api/v3/movie?tmdbId=603": {200, `[{"id":42,"tmdbId":603,"monitored":false,"hasFile":false,"sizeOnDisk":9007199254740993,"custom":{"nested":[1,{"a":null}]}}]`},
		"PUT /api/v3/movie/42":         {202, `{"id":42}`},
		"POST /api/v3/command":         {201, `{"id":9,"name":"MoviesSearch"}`},
	})
	ref, err := manager.Radarr(c, http.DefaultClient).Send(context.Background(), manager.Want{TMDBID: 603})
	if err != nil {
		t.Fatal(err)
	}
	if ref != "radarr:42" {
		t.Errorf("ref = %q", ref)
	}
	f.wantCalls("GET /api/v3/movie?tmdbId=603", "PUT /api/v3/movie/42", "POST /api/v3/command")
	put := f.rawBody("PUT /api/v3/movie/42")
	for _, s := range []string{`"sizeOnDisk":9007199254740993`, `"custom":{"nested":[1,{"a":null}]}`, `"monitored":true`, `"hasFile":false`} {
		if !strings.Contains(put, s) {
			t.Errorf("PUT body %s lacks %s", put, s)
		}
	}
	jsonEqual(t, "command", f.body("POST /api/v3/command"), `{"name":"MoviesSearch","movieIds":[42]}`)
}

func TestRadarrSendLeavesAMonitoredMovieWithItsFile(t *testing.T) {
	f, c := newFake(t, map[string]reply{
		"GET /api/v3/movie?tmdbId=603": {200, `[{"id":42,"tmdbId":603,"monitored":true,"hasFile":true}]`},
	})
	ref, err := manager.Radarr(c, http.DefaultClient).Send(context.Background(), manager.Want{TMDBID: 603})
	if err != nil || ref != "radarr:42" {
		t.Fatalf("Send = %q, %v", ref, err)
	}
	f.wantCalls("GET /api/v3/movie?tmdbId=603")
}

func TestRadarrSendSearchesAMonitoredMovieWithoutItsFile(t *testing.T) {
	f, c := newFake(t, map[string]reply{
		"GET /api/v3/movie?tmdbId=603": {200, `[{"id":42,"tmdbId":603,"monitored":true,"hasFile":false}]`},
		"POST /api/v3/command":         {201, `{}`},
	})
	if _, err := manager.Radarr(c, http.DefaultClient).Send(context.Background(), manager.Want{TMDBID: 603}); err != nil {
		t.Fatal(err)
	}
	f.wantCalls("GET /api/v3/movie?tmdbId=603", "POST /api/v3/command")
}

func TestRadarrSendRefusesAnUnknownMovie(t *testing.T) {
	_, c := newFake(t, map[string]reply{
		"GET /api/v3/movie?tmdbId=1":             {200, `[]`},
		"GET /api/v3/movie/lookup?term=tmdb%3A1": {200, `[]`},
	})
	_, err := manager.Radarr(c, http.DefaultClient).Send(context.Background(), manager.Want{TMDBID: 1})
	wantRefused(t, err, 404, "Radarr found no movie with TMDB id 1")

	_, c = newFake(t, map[string]reply{
		"GET /api/v3/movie?tmdbId=1":             {200, `[]`},
		"GET /api/v3/movie/lookup?term=tmdb%3A1": {200, `[{"title":"Other","tmdbId":11}]`},
	})
	_, err = manager.Radarr(c, http.DefaultClient).Send(context.Background(), manager.Want{TMDBID: 1})
	wantRefused(t, err, 404, "Radarr found no movie with TMDB id 1")
}

func TestRadarrImported(t *testing.T) {
	for _, hasFile := range []bool{true, false} {
		body := `{"id":42,"hasFile":false}`
		if hasFile {
			body = `{"id":42,"hasFile":true}`
		}
		f, c := newFake(t, map[string]reply{"GET /api/v3/movie/42": {200, body}})
		got, err := manager.Radarr(c, http.DefaultClient).Imported(context.Background(), "radarr:42", nil)
		if err != nil || got != hasFile {
			t.Errorf("Imported = %v, %v; want %v", got, err, hasFile)
		}
		f.wantCalls("GET /api/v3/movie/42")
	}
}

func TestImportedReportsAGoneTitle(t *testing.T) {
	for _, kind := range []string{"radarr", "sonarr"} {
		path := map[string]string{"radarr": "movie", "sonarr": "series"}[kind]
		_, c := newFake(t, map[string]reply{"GET /api/v3/" + path + "/42": {404, `{"message":"NotFound"}`}})
		m, _ := manager.New(kind, c, http.DefaultClient)
		if _, err := m.Imported(context.Background(), kind+":42", []int{1}); !errors.Is(err, manager.ErrGone) {
			t.Errorf("%s: err = %v, want ErrGone", kind, err)
		}
	}
}

func TestImportedRejectsAForeignRef(t *testing.T) {
	for _, ref := range []string{"sonarr:42", "radarr:", "radarr:x"} {
		if _, err := manager.Radarr(manager.Config{URL: "http://127.0.0.1:1"}, http.DefaultClient).Imported(context.Background(), ref, nil); err == nil {
			t.Errorf("Imported(%q) succeeded", ref)
		}
	}
}

// A call's 4xx is not about the title, so it is retried; only Send's per-title answers are *Refused.
func TestErrors(t *testing.T) {
	cases := []struct {
		name       string
		rep        reply
		msg        string // in the error
		keyRefused bool
	}{
		{"message", reply{404, `{"message":"NotFound"}`}, "NotFound", false},
		{"validation", reply{400, `[{"propertyName":"Path","errorMessage":"Path is already configured"},{"propertyName":"RootFolderPath","errorMessage":"Root folder does not exist"}]`},
			"Path is already configured; Root folder does not exist", false},
		{"bare", reply{422, ``}, "422", false},
		{"timeout", reply{408, ``}, "408", false},
		{"conflict", reply{409, `{"message":"busy"}`}, "busy", false},
		{"rate limited", reply{429, ``}, "429", false},
		// A refused key fails every call; retrying keeps requests approved until it is fixed.
		{"bad key", reply{401, ``}, "API key", true},
		{"forbidden", reply{403, ``}, "API key", true},
		{"unavailable", reply{503, `{"message":"busy"}`}, "busy", false},
	}
	for _, kind := range []string{"radarr", "sonarr"} {
		for _, tc := range cases {
			t.Run(kind+"/"+tc.name, func(t *testing.T) {
				_, c := newFake(t, map[string]reply{"GET /api/v3/system/status": tc.rep})
				m, _ := manager.New(kind, c, http.DefaultClient)
				_, err := m.Probe(context.Background())
				var r *manager.Refused
				if err == nil || errors.As(err, &r) || !strings.HasPrefix(err.Error(), kind+": ") || !strings.Contains(err.Error(), tc.msg) {
					t.Errorf("err = %v, want a plain %s error with %q", err, kind, tc.msg)
				}
				if errors.Is(err, manager.ErrKeyRefused) != tc.keyRefused {
					t.Errorf("err = %v, key refused %v", err, !tc.keyRefused)
				}
			})
		}
	}
}

func TestRadarrSendRetriesWhatIsNotAboutTheTitle(t *testing.T) {
	for _, c := range []struct {
		name   string
		routes map[string]reply
	}{
		{"add 404", map[string]reply{
			"GET /api/v3/movie?tmdbId=603":             {200, `[]`},
			"GET /api/v3/movie/lookup?term=tmdb%3A603": {200, `[{"title":"The Matrix","tmdbId":603}]`},
			"POST /api/v3/movie":                       {404, `{"message":"QualityProfile not found"}`},
		}},
		{"put 409", map[string]reply{
			"GET /api/v3/movie?tmdbId=603": {200, `[{"id":42,"tmdbId":603,"monitored":false,"hasFile":true}]`},
			"PUT /api/v3/movie/42":         {409, `{"message":"conflict"}`},
		}},
		{"command 429", map[string]reply{
			"GET /api/v3/movie?tmdbId=603": {200, `[{"id":42,"tmdbId":603,"monitored":true,"hasFile":false}]`},
			"POST /api/v3/command":         {429, ``},
		}},
		{"get 400", map[string]reply{"GET /api/v3/movie?tmdbId=603": {400, `{"message":"bad"}`}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, cfg := newFake(t, c.routes)
			_, err := manager.Radarr(cfg, http.DefaultClient).Send(context.Background(), manager.Want{TMDBID: 603})
			var r *manager.Refused
			if err == nil || errors.As(err, &r) {
				t.Errorf("err = %v, want a plain error", err)
			}
		})
	}
}

func TestRadarrSendRefusesAValidationFailure(t *testing.T) {
	_, c := newFake(t, map[string]reply{
		"GET /api/v3/movie?tmdbId=603":             {200, `[]`},
		"GET /api/v3/movie/lookup?term=tmdb%3A603": {200, `[{"title":"The Matrix","tmdbId":603}]`},
		"POST /api/v3/movie":                       {400, `[{"propertyName":"Path","errorMessage":"Path is already configured"}]`},
	})
	_, err := manager.Radarr(c, http.DefaultClient).Send(context.Background(), manager.Want{TMDBID: 603})
	wantRefused(t, err, 400, "Path is already configured")
}

func TestNetworkErrorNamesTheManager(t *testing.T) {
	_, err := manager.Radarr(manager.Config{URL: "http://127.0.0.1:1"}, http.DefaultClient).Probe(context.Background())
	var r *manager.Refused
	if err == nil || errors.As(err, &r) || !strings.HasPrefix(err.Error(), "radarr: ") {
		t.Errorf("err = %v, want a plain radarr error", err)
	}
}

func wantRefused(t *testing.T, err error, status int, msg string) {
	t.Helper()
	var r *manager.Refused
	if !errors.As(err, &r) {
		t.Fatalf("err = %v, want *Refused", err)
	}
	if r.Status != status || r.Message != msg {
		t.Errorf("Refused = %+v, want {%d %q}", *r, status, msg)
	}
}

func TestRedirectIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `[{"id":42,"tmdbId":603,"monitored":false,"hasFile":true}]`)
			return
		}
		http.Redirect(w, r, "https://radarr.example/api/v3/movie/42", http.StatusMovedPermanently)
	}))
	t.Cleanup(srv.Close)
	h := srv.Client()
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	_, err := manager.Radarr(manager.Config{URL: srv.URL}, h).Send(context.Background(), manager.Want{TMDBID: 603})
	want := "radarr: answered 301 Moved Permanently redirect to https://radarr.example/api/v3/movie/42; use the final address"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}
