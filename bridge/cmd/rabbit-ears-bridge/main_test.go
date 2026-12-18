package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A followed redirect would turn a PATCH into a GET and carry the credentials to another host.
func TestHTTPClientDoesNotFollowRedirects(t *testing.T) {
	var followed bool
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed = true }))
	t.Cleanup(target.Close)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusMovedPermanently)
	}))
	t.Cleanup(srv.Close)
	req, _ := http.NewRequest(http.MethodPatch, srv.URL, strings.NewReader("{}"))
	res, err := httpClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusMovedPermanently || followed {
		t.Fatalf("status %d, followed %v", res.StatusCode, followed)
	}
}
