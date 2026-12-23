package httpapi

import (
	_ "embed"
	"errors"
	"html/template"
	"net/http"

	"github.com/rabbitears-media/bridge/bridge/internal/db"
)

//go:embed status.html.tmpl
var statusSrc string

var statusTmpl = template.Must(template.New("status").Parse(statusSrc))

func (s *server) statusPage(w http.ResponseWriter, r *http.Request) {
	data := struct{ Version, Address, Code, ServerURL string }{Version: s.Version}
	reg, err := s.Store.Registration()
	switch {
	case err == nil:
		data.ServerURL = reg.ServerURL
	case errors.Is(err, db.ErrNotFound):
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		data.Address = scheme + "://" + r.Host
		if s.Pairing != nil {
			data.Code = s.Pairing.Code()
		}
	default:
		s.Log.Error("status page", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := statusTmpl.Execute(w, data); err != nil {
		s.Log.Error("status page", "error", err)
	}
}

type manifestDoc struct {
	Manifest    int      `json:"manifest"`
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	Description string   `json:"description"`
	Register    string   `json:"register"`
	Webhook     string   `json:"webhook"`
	Operations  []string `json:"operations"`
	Events      []string `json:"events"`
	Admin       struct {
		Entry string        `json:"entry"`
		Nav   []manifestNav `json:"nav"`
	} `json:"admin"`
	Credits []manifestCredit `json:"credits"`
}

type manifestCredit struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	License string `json:"license"`
}

type manifestNav struct {
	Title string `json:"title"`
	Path  string `json:"path"`
}

func (s *server) manifest(w http.ResponseWriter, _ *http.Request) {
	m := manifestDoc{
		Manifest: 1, ID: "bridge", Name: "Rabbit Ears Bridge", Version: s.Version,
		Description: "Sends approved requests to Radarr and Sonarr.",
		Register:    "/register", Webhook: "/webhook",
		Operations: []string{"listRequests", "getRequest", "updateRequest"},
		Events:     []string{"request"},
		Credits: []manifestCredit{
			{Name: "Radarr", URL: "https://radarr.video", License: "GPL-3.0-only"},
			{Name: "Sonarr", URL: "https://sonarr.tv", License: "GPL-3.0-only"},
		},
	}
	m.Admin.Entry = "admin.js"
	m.Admin.Nav = []manifestNav{{Title: "Bridge", Path: "managers"}}
	writeJSON(w, http.StatusOK, m)
}
