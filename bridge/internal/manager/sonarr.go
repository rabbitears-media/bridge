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

type sonarr struct{ client }

// Sonarr returns the Manager for a Sonarr at c.URL.
func Sonarr(c Config, h *http.Client) Manager { return &sonarr{client{"sonarr", c, h}} }

func (s *sonarr) Probe(ctx context.Context) (*Probe, error) { return s.probe(ctx) }

type series struct {
	ID      int64    `json:"id"`
	TVDBID  int64    `json:"tvdbId"`
	Seasons []season `json:"seasons"`
}

type season struct {
	SeasonNumber int `json:"seasonNumber"`
	Statistics   *struct {
		EpisodeCount     int `json:"episodeCount"`
		EpisodeFileCount int `json:"episodeFileCount"`
	} `json:"statistics"`
}

func (s *sonarr) Send(ctx context.Context, w Want) (string, error) {
	if len(w.Seasons) == 0 {
		// Nothing would be monitored or searched, and the request would never be imported.
		return "", &Refused{Status: http.StatusBadRequest, Message: "No seasons were requested"}
	}
	var found []json.RawMessage
	if err := s.do(ctx, http.MethodGet, "/api/v3/series", url.Values{"tvdbId": {strconv.FormatInt(w.TVDBID, 10)}}, nil, &found); err != nil {
		return "", err
	}
	o, sr, err := s.match(found, w.TVDBID)
	if err != nil {
		return "", err
	}
	if o == nil {
		return s.add(ctx, w)
	}
	return s.refresh(ctx, sr.ID, o, w.Seasons)
}

// match returns the series in list with tvdbID, whole and decoded, or nil.
func (s *sonarr) match(list []json.RawMessage, tvdbID int64) (object, *series, error) {
	for _, raw := range list {
		var sr series
		if err := json.Unmarshal(raw, &sr); err != nil {
			return nil, nil, fmt.Errorf("sonarr: series: %w", err)
		}
		if sr.TVDBID == tvdbID {
			var o object
			if err := json.Unmarshal(raw, &o); err != nil {
				return nil, nil, fmt.Errorf("sonarr: series: %w", err)
			}
			return o, &sr, nil
		}
	}
	return nil, nil, nil
}

// monitorSeasons monitors the wanted seasons of o and, unless keepOthers, unmonitors the rest.
// A wanted season o does not list is a *Refused: TMDB and TVDB can number seasons differently.
func monitorSeasons(o object, wanted []int, keepOthers bool) error {
	var seasons []object
	if o["seasons"] != nil {
		if err := json.Unmarshal(o["seasons"], &seasons); err != nil {
			return fmt.Errorf("sonarr: seasons: %w", err)
		}
	}
	listed := map[int]bool{}
	for _, x := range seasons {
		var n int
		if err := json.Unmarshal(x["seasonNumber"], &n); err != nil {
			return fmt.Errorf("sonarr: season number: %w", err)
		}
		listed[n] = true
		if want := slices.Contains(wanted, n); want || !keepOthers {
			x.set("monitored", want)
		}
	}
	for _, n := range wanted {
		if !listed[n] {
			return &Refused{Status: http.StatusBadRequest, Message: fmt.Sprintf("Sonarr has no season %d of this show", n)}
		}
	}
	o.set("seasons", seasons)
	return nil
}

// refresh monitors the series and the wanted seasons, keeping the others' flags, and searches each wanted season.
func (s *sonarr) refresh(ctx context.Context, id int64, o object, wanted []int) (string, error) {
	o.set("monitored", true)
	if err := monitorSeasons(o, wanted, true); err != nil {
		return "", err
	}
	if err := s.do(ctx, http.MethodPut, "/api/v3/series/"+strconv.FormatInt(id, 10), nil, o, nil); err != nil {
		return "", err
	}
	for _, n := range wanted {
		cmd := map[string]any{"name": "SeasonSearch", "seriesId": id, "seasonNumber": n}
		if err := s.do(ctx, http.MethodPost, "/api/v3/command", nil, cmd, nil); err != nil {
			return "", err
		}
	}
	return s.ref(id), nil
}

func (s *sonarr) add(ctx context.Context, w Want) (string, error) {
	var found []json.RawMessage
	q := url.Values{"term": {"tvdb:" + strconv.FormatInt(w.TVDBID, 10)}}
	if err := s.do(ctx, http.MethodGet, "/api/v3/series/lookup", q, nil, &found); err != nil {
		return "", err
	}
	o, _, err := s.match(found, w.TVDBID)
	if err != nil {
		return "", err
	}
	if o == nil {
		return "", &Refused{Status: http.StatusNotFound, Message: fmt.Sprintf("Sonarr found no show with TVDB id %d", w.TVDBID)}
	}
	if err := monitorSeasons(o, w.Seasons, false); err != nil {
		return "", err
	}
	o.set("qualityProfileId", s.c.QualityProfileID)
	o.set("rootFolderPath", s.c.RootFolder)
	o.set("seasonFolder", true)
	o.set("monitored", true)
	o.set("monitorNewItems", "none")
	// "skip" makes Sonarr keep the seasons' monitored flags as sent; episodes follow their season.
	o.set("addOptions", map[string]any{"monitor": "skip", "searchForMissingEpisodes": true, "searchForCutoffUnmetEpisodes": false})
	var sr series
	if err := s.do(ctx, http.MethodPost, "/api/v3/series", nil, o, &sr); err != nil {
		return "", refusedIf(err, http.StatusBadRequest)
	}
	return s.ref(sr.ID), nil
}

func (s *sonarr) Imported(ctx context.Context, ref string, seasons []int) (bool, error) {
	id, err := s.refID(ref)
	if err != nil || len(seasons) == 0 {
		return false, err
	}
	var sr series
	if err := s.do(ctx, http.MethodGet, "/api/v3/series/"+strconv.FormatInt(id, 10), nil, nil, &sr); err != nil {
		return false, s.gone(err)
	}
	for _, n := range seasons {
		i := slices.IndexFunc(sr.Seasons, func(x season) bool { return x.SeasonNumber == n })
		if i < 0 {
			return false, nil
		}
		st := sr.Seasons[i].Statistics
		if st == nil || st.EpisodeCount == 0 || st.EpisodeFileCount < st.EpisodeCount {
			return false, nil
		}
	}
	return true, nil
}
