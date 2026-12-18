package rabbitears_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rabbitears-media/bridge/bridge/internal/rabbitears"
)

const movieJSON = `{"id":"r1","kind":"movie","tmdbId":603,"title":"The Matrix","status":"approved","mine":true,"extra":1,"seasons":[]}`
const showJSON = `{"id":"r2","kind":"show","tmdbId":1399,"tvdbId":121361,"title":"GoT","status":"processing","reason":"why","externalRef":"sonarr:7",` +
	`"importedAt":"2026-03-04T05:06:07Z","seasons":[{"number":1,"available":true},{"number":2,"available":false}]}`

func newClient(t *testing.T, h http.HandlerFunc) *rabbitears.Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &rabbitears.Client{BaseURL: srv.URL, APIKey: "re_key", HTTP: srv.Client()}
}

func TestListRequestsBareArray(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v2/requests" || r.URL.Query().Get("status") != "processing" {
			t.Errorf("request: %s %s", r.Method, r.URL)
		}
		if r.Header.Get("Authorization") != "Bearer re_key" || r.Header.Get("Accept") != "application/json" {
			t.Errorf("headers: %v", r.Header)
		}
		_, _ = io.WriteString(w, "["+movieJSON+","+showJSON+"]")
	})
	got, err := c.ListRequests(context.Background(), "processing")
	if err != nil || len(got) != 2 {
		t.Fatalf("%v %v", got, err)
	}
	if m := got[0]; m.ID != "r1" || m.Kind != "movie" || m.TMDBID != 603 || m.TVDBID != nil || m.Title != "The Matrix" || m.Status != "approved" || m.ImportedAt != nil {
		t.Fatalf("%+v", m)
	}
	s := got[1]
	if s.TVDBID == nil || *s.TVDBID != 121361 || s.Reason != "why" || s.ExternalRef != "sonarr:7" ||
		s.ImportedAt == nil || !s.ImportedAt.Equal(time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)) ||
		len(s.Seasons) != 2 || s.Seasons[0] != (rabbitears.Season{Number: 1, Available: true}) || s.Seasons[1] != (rabbitears.Season{Number: 2}) {
		t.Fatalf("%+v", s)
	}
}

func TestListRequestsItemsObject(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"items":[`+movieJSON+`],"next":null}`)
	})
	got, err := c.ListRequests(context.Background(), "approved")
	if err != nil || len(got) != 1 || got[0].ID != "r1" {
		t.Fatalf("%v %v", got, err)
	}
}

func TestListRequestsEmpty(t *testing.T) {
	for _, body := range []string{`[]`, `{"items":[]}`} {
		c := newClient(t, func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, body) })
		if got, err := c.ListRequests(context.Background(), "approved"); err != nil || len(got) != 0 {
			t.Fatalf("%s: %v %v", body, got, err)
		}
	}
}

func TestBaseURLTrailingSlash(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/requests/r1" {
			t.Errorf("path %q", r.URL.Path)
		}
		_, _ = io.WriteString(w, movieJSON)
	})
	c.BaseURL += "/"
	if got, err := c.GetRequest(context.Background(), "r1"); err != nil || got.ID != "r1" {
		t.Fatalf("%v %v", got, err)
	}
}

func TestUpdateRequestBody(t *testing.T) {
	var body string
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch || r.URL.Path != "/api/v2/requests/r2" || r.Header.Get("Content-Type") != "application/json" ||
			r.Header.Get("Authorization") != "Bearer re_key" {
			t.Errorf("request: %s %s %v", r.Method, r.URL, r.Header)
		}
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		_, _ = io.WriteString(w, showJSON)
	})
	str := func(s string) *string { return &s }
	at := time.Date(2026, 3, 4, 7, 6, 7, 0, time.FixedZone("x", 2*3600))
	cases := []struct {
		u    rabbitears.Update
		want string
	}{
		{rabbitears.Update{Status: str("processing"), ExternalRef: str("radarr:3")}, `{"status":"processing","externalRef":"radarr:3"}`},
		{rabbitears.Update{Status: str("failed"), Reason: str("nope")}, `{"status":"failed","reason":"nope"}`},
		{rabbitears.Update{ImportedAt: &at}, `{"importedAt":"2026-03-04T07:06:07+02:00"}`},
		{rabbitears.Update{}, `{}`},
	}
	for _, tc := range cases {
		got, err := c.UpdateRequest(context.Background(), "r2", tc.u)
		if err != nil || got.ID != "r2" || got.ExternalRef != "sonarr:7" {
			t.Fatalf("%v %v", got, err)
		}
		if body != tc.want {
			t.Errorf("body %s, want %s", body, tc.want)
		}
	}
}

func TestErrorMapping(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		is     error
		text   string
	}{
		{"401", 401, `{"code":"unauthorized","message":"revoked"}`, rabbitears.ErrUnauthorized, ""},
		{"requests off", 403, `{"code":"requests_off","message":"off"}`, rabbitears.ErrRequestsOff, ""},
		{"needs update", 403, `{"code":"forbidden","message":"no"}`, rabbitears.ErrNeedsUpdate, ""},
		{"403 not json", 403, `nope`, rabbitears.ErrNeedsUpdate, ""},
		{"404", 404, `{"code":"not_found","message":"no such request"}`, rabbitears.ErrNotFound, ""},
		{"500 json", 500, `{"code":"internal","message":"boom"}`, nil, "boom"},
		{"502 plain", 502, `bad gateway`, nil, "bad gateway"},
	}
	for _, tc := range cases {
		c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, tc.body)
		})
		ctx := context.Background()
		_, e1 := c.ListRequests(ctx, "approved")
		_, e2 := c.GetRequest(ctx, "r1")
		_, e3 := c.UpdateRequest(ctx, "r1", rabbitears.Update{})
		for _, err := range []error{e1, e2, e3} {
			if err == nil {
				t.Fatalf("%s: no error", tc.name)
			}
			if tc.is != nil && !errors.Is(err, tc.is) {
				t.Errorf("%s: %v is not %v", tc.name, err, tc.is)
			}
			if tc.is == nil {
				for _, s := range []error{rabbitears.ErrUnauthorized, rabbitears.ErrRequestsOff, rabbitears.ErrNeedsUpdate, rabbitears.ErrNotFound} {
					if errors.Is(err, s) {
						t.Errorf("%s: mapped to %v", tc.name, s)
					}
				}
				if !strings.Contains(err.Error(), fmt.Sprint(tc.status)) || !strings.Contains(err.Error(), tc.text) {
					t.Errorf("%s: %q lacks status and %q", tc.name, err, tc.text)
				}
			}
		}
	}
}

func TestNetworkErrorIsPlain(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	c := &rabbitears.Client{BaseURL: srv.URL, APIKey: "k", HTTP: srv.Client()}
	srv.Close()
	_, err := c.GetRequest(context.Background(), "r1")
	if err == nil || errors.Is(err, rabbitears.ErrUnauthorized) {
		t.Fatalf("%v", err)
	}
}

func macHex(secret, msg string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(msg))
	return hex.EncodeToString(m.Sum(nil))
}

func TestSign(t *testing.T) {
	at := time.Unix(1_700_000_000, 999_000_000)
	body := []byte(`{"id":"d1","sentAt":"x"}`)
	want := "t=1700000000,v1=" + macHex("whsec", "1700000000."+string(body))
	if got := rabbitears.Sign("whsec", at, body); got != want {
		t.Fatalf("%s != %s", got, want)
	}
}

func TestVerify(t *testing.T) {
	const secret = "whsec"
	body := []byte(`{"id":"d1"}`)
	signed := time.Unix(1_700_000_000, 0)
	hdr := rabbitears.Sign(secret, signed, body)
	good := macHex(secret, "1700000000."+string(body))
	bad := strings.Repeat("0", 64)

	ok := func(name, header string, b []byte, now time.Time) {
		t.Helper()
		if err := rabbitears.Verify(secret, header, b, now); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	rejected := func(name, header string, b []byte, now time.Time) {
		t.Helper()
		if err := rabbitears.Verify(secret, header, b, now); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	ok("now", hdr, body, signed)
	ok("+5m", hdr, body, signed.Add(5*time.Minute))
	rejected("+5m1s", hdr, body, signed.Add(5*time.Minute+time.Second))
	ok("-5m", hdr, body, signed.Add(-5*time.Minute))
	rejected("-5m1s", hdr, body, signed.Add(-5*time.Minute-time.Second))
	rejected("tampered body", hdr, []byte(`{"id":"d2"}`), signed)
	rejected("wrong secret", rabbitears.Sign("other", signed, body), body, signed)
	rejected("t altered", "t=1700000001,v1="+good, body, signed)
	rejected("empty", "", body, signed)
	rejected("no v1", "t=1700000000", body, signed)
	rejected("no t", "v1="+good, body, signed)
	rejected("bad t", "t=abc,v1="+good, body, signed)
	rejected("non-hex v1", "t=1700000000,v1=zz", body, signed)
	rejected("wrong v1", "t=1700000000,v1="+bad, body, signed)
	rejected("garbage", "garbage", body, signed)
	ok("extra parts", "v0=abc, t=1700000000 ,v1="+good+",foo=bar", body, signed)
	ok("second v1 matches", "t=1700000000,v1="+bad+",v1="+good, body, signed)
	ok("first v1 matches", "t=1700000000,v1="+good+",v1="+bad, body, signed)
	rejected("no v1 matches", "t=1700000000,v1="+bad+",v1="+bad, body, signed)
}

func TestRedirectIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://elsewhere.example/api/v2/requests/r1", http.StatusMovedPermanently)
	}))
	t.Cleanup(srv.Close)
	h := srv.Client()
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c := &rabbitears.Client{BaseURL: srv.URL, APIKey: "re_key", HTTP: h}
	status := "processing"
	_, err := c.UpdateRequest(context.Background(), "r1", rabbitears.Update{Status: &status})
	want := "rabbitears: answered 301 Moved Permanently redirect to https://elsewhere.example/api/v2/requests/r1; use the final address"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}
