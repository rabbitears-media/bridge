package manager

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
)

type radarr struct{ client }

// Radarr returns the Manager for a Radarr at c.URL.
func Radarr(c Config, h *http.Client) Manager { return &radarr{client{"radarr", c, h}} }

func (r *radarr) Probe(ctx context.Context) (*Probe, error) { return r.probe(ctx) }

type movie struct {
	ID        int64 `json:"id"`
	TMDBID    int64 `json:"tmdbId"`
	Monitored bool  `json:"monitored"`
	HasFile   bool  `json:"hasFile"`
}

func (r *radarr) Send(ctx context.Context, w Want) (string, error) {
	q := url.Values{"tmdbId": {strconv.FormatInt(w.TMDBID, 10)}}
	var found []json.RawMessage
	if err := r.do(ctx, http.MethodGet, "/api/v3/movie", q, nil, &found); err != nil {
		return "", err
	}
	for _, raw := range found {
		var m movie
		if err := json.Unmarshal(raw, &m); err != nil {
			return "", fmt.Errorf("radarr: movie: %w", err)
		}
		if m.TMDBID == w.TMDBID {
			return r.refresh(ctx, m, raw)
		}
	}
	return r.add(ctx, w)
}

// refresh re-monitors a movie Radarr has and searches for it when it lacks its file.
func (r *radarr) refresh(ctx context.Context, m movie, raw json.RawMessage) (string, error) {
	if !m.Monitored {
		var o object
		if err := json.Unmarshal(raw, &o); err != nil {
			return "", fmt.Errorf("radarr: movie: %w", err)
		}
		o.set("monitored", true)
		if err := r.do(ctx, http.MethodPut, "/api/v3/movie/"+strconv.FormatInt(m.ID, 10), nil, o, nil); err != nil {
			return "", err
		}
	}
	if !m.HasFile {
		cmd := map[string]any{"name": "MoviesSearch", "movieIds": []int64{m.ID}}
		if err := r.do(ctx, http.MethodPost, "/api/v3/command", nil, cmd, nil); err != nil {
			return "", err
		}
	}
	return r.ref(m.ID), nil
}

func (r *radarr) add(ctx context.Context, w Want) (string, error) {
	var found []object
	q := url.Values{"term": {"tmdb:" + strconv.FormatInt(w.TMDBID, 10)}}
	if err := r.do(ctx, http.MethodGet, "/api/v3/movie/lookup", q, nil, &found); err != nil {
		return "", err
	}
	i := slices.IndexFunc(found, func(o object) bool {
		var id int64
		return json.Unmarshal(o["tmdbId"], &id) == nil && id == w.TMDBID
	})
	if i < 0 {
		return "", &Refused{Status: http.StatusNotFound, Message: fmt.Sprintf("Radarr found no movie with TMDB id %d", w.TMDBID)}
	}
	o := found[i]
	o.set("qualityProfileId", r.c.QualityProfileID)
	o.set("rootFolderPath", r.c.RootFolder)
	o.set("monitored", true)
	o.set("minimumAvailability", "released")
	o.set("addOptions", map[string]any{"monitor": "movieOnly", "searchForMovie": true})
	var m movie
	if err := r.do(ctx, http.MethodPost, "/api/v3/movie", nil, o, &m); err != nil {
		return "", refusedIf(err, http.StatusBadRequest)
	}
	return r.ref(m.ID), nil
}

func (r *radarr) Imported(ctx context.Context, ref string, _ []int) (bool, error) {
	id, err := r.refID(ref)
	if err != nil {
		return false, err
	}
	var m movie
	if err := r.do(ctx, http.MethodGet, "/api/v3/movie/"+strconv.FormatInt(id, 10), nil, nil, &m); err != nil {
		return false, r.gone(err)
	}
	return m.HasFile, nil
}
