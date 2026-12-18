package manager_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/rabbitears-media/bridge/bridge/internal/manager"
)

func TestSonarrSendAddsAnAbsentShowWithOnlyTheWantedSeasons(t *testing.T) {
	f, c := newFake(t, map[string]reply{
		"GET /api/v3/series?tvdbId=81189": {200, `[]`},
		"GET /api/v3/series/lookup?term=tvdb%3A81189": {200, `[
			{"title":"Breaking Badly","tvdbId":1,"seasons":[]},
			{"title":"Breaking Bad","tvdbId":81189,"year":2008,"images":[{"coverType":"poster"}],"seasons":[
				{"seasonNumber":0,"monitored":true},{"seasonNumber":1,"monitored":true},
				{"seasonNumber":2,"monitored":false},{"seasonNumber":3,"monitored":true}]}]`},
		"POST /api/v3/series": {201, `{"id":12,"tvdbId":81189}`},
	})
	ref, err := manager.Sonarr(c, http.DefaultClient).Send(context.Background(), manager.Want{TMDBID: 1396, TVDBID: 81189, Seasons: []int{2, 3}})
	if err != nil {
		t.Fatal(err)
	}
	if ref != "sonarr:12" {
		t.Errorf("ref = %q", ref)
	}
	f.wantCalls("GET /api/v3/series?tvdbId=81189", "GET /api/v3/series/lookup?term=tvdb%3A81189", "POST /api/v3/series")
	jsonEqual(t, "POST body", f.body("POST /api/v3/series"), `{
		"title":"Breaking Bad","tvdbId":81189,"year":2008,"images":[{"coverType":"poster"}],
		"seasons":[{"seasonNumber":0,"monitored":false},{"seasonNumber":1,"monitored":false},
			{"seasonNumber":2,"monitored":true},{"seasonNumber":3,"monitored":true}],
		"qualityProfileId":4,"rootFolderPath":"/media","seasonFolder":true,"monitored":true,
		"monitorNewItems":"none",
		"addOptions":{"monitor":"skip","searchForMissingEpisodes":true,"searchForCutoffUnmetEpisodes":false}}`)
}

func TestSonarrSendMonitorsAndSearchesTheWantedSeasonsOfAPresentShow(t *testing.T) {
	f, c := newFake(t, map[string]reply{
		"GET /api/v3/series?tvdbId=81189": {200, `[{"id":12,"tvdbId":81189,"monitored":false,"custom":{"x":[1,{"y":null}]},
			"statistics":{"sizeOnDisk":9007199254740993},
			"seasons":[{"seasonNumber":1,"monitored":true,"statistics":{"episodeCount":7}},
				{"seasonNumber":2,"monitored":false},{"seasonNumber":3,"monitored":false},{"seasonNumber":4,"monitored":false}]}]`},
		"PUT /api/v3/series/12": {202, `{"id":12}`},
		"POST /api/v3/command":  {201, `{"id":5}`},
	})
	ref, err := manager.Sonarr(c, http.DefaultClient).Send(context.Background(), manager.Want{TVDBID: 81189, Seasons: []int{2, 4}})
	if err != nil {
		t.Fatal(err)
	}
	if ref != "sonarr:12" {
		t.Errorf("ref = %q", ref)
	}
	f.wantCalls("GET /api/v3/series?tvdbId=81189", "PUT /api/v3/series/12", "POST /api/v3/command", "POST /api/v3/command")
	put := f.rawBody("PUT /api/v3/series/12")
	for _, s := range []string{`"custom":{"x":[1,{"y":null}]}`, `"sizeOnDisk":9007199254740993`, `"statistics":{"episodeCount":7}`} {
		if !strings.Contains(put, s) {
			t.Errorf("PUT body %s lacks %s", put, s)
		}
	}
	body := f.body("PUT /api/v3/series/12")
	if body["monitored"] != true {
		t.Errorf("series monitored = %v", body["monitored"])
	}
	jsonEqual(t, "seasons", body["seasons"], `[
		{"seasonNumber":1,"monitored":true,"statistics":{"episodeCount":7}},
		{"seasonNumber":2,"monitored":true},{"seasonNumber":3,"monitored":false},{"seasonNumber":4,"monitored":true}]`)
	cmds := f.rawBodies("POST /api/v3/command")
	for i, want := range []string{`{"name":"SeasonSearch","seriesId":12,"seasonNumber":2}`, `{"name":"SeasonSearch","seriesId":12,"seasonNumber":4}`} {
		var got any
		jsonUnmarshal(t, cmds[i], &got)
		jsonEqual(t, "command", got, want)
	}
}

func TestSonarrSendRefusesAShowTheLookupDoesNotFind(t *testing.T) {
	_, c := newFake(t, map[string]reply{
		"GET /api/v3/series?tvdbId=5":             {200, `[]`},
		"GET /api/v3/series/lookup?term=tvdb%3A5": {200, `[{"title":"Else","tvdbId":6}]`},
	})
	_, err := manager.Sonarr(c, http.DefaultClient).Send(context.Background(), manager.Want{TVDBID: 5, Seasons: []int{1}})
	wantRefused(t, err, 404, "Sonarr found no show with TVDB id 5")
}

func TestSonarrSendRefusesNoSeasons(t *testing.T) {
	f, c := newFake(t, nil)
	_, err := manager.Sonarr(c, http.DefaultClient).Send(context.Background(), manager.Want{TVDBID: 5})
	wantRefused(t, err, 400, "No seasons were requested")
	f.wantCalls()
}

func TestSonarrSendRefusesAValidationFailure(t *testing.T) {
	_, c := newFake(t, map[string]reply{
		"GET /api/v3/series?tvdbId=5":             {200, `[]`},
		"GET /api/v3/series/lookup?term=tvdb%3A5": {200, `[{"title":"Five","tvdbId":5,"seasons":[{"seasonNumber":1}]}]`},
		"POST /api/v3/series":                     {400, `[{"propertyName":"RootFolderPath","errorMessage":"Folder is not writable"},{"propertyName":"Path","errorMessage":"Path is already configured"}]`},
	})
	_, err := manager.Sonarr(c, http.DefaultClient).Send(context.Background(), manager.Want{TVDBID: 5, Seasons: []int{1}})
	wantRefused(t, err, 400, "Folder is not writable; Path is already configured")
}

func TestSonarrSendRetriesWhatIsNotAboutTheTitle(t *testing.T) {
	for _, c := range []struct {
		name   string
		routes map[string]reply
	}{
		{"add 404", map[string]reply{
			"GET /api/v3/series?tvdbId=5":             {200, `[]`},
			"GET /api/v3/series/lookup?term=tvdb%3A5": {200, `[{"title":"Five","tvdbId":5,"seasons":[{"seasonNumber":1}]}]`},
			"POST /api/v3/series":                     {404, `{"message":"QualityProfile not found"}`},
		}},
		{"put 409", map[string]reply{
			"GET /api/v3/series?tvdbId=5": {200, `[{"id":12,"tvdbId":5,"seasons":[{"seasonNumber":1}]}]`},
			"PUT /api/v3/series/12":       {409, ``},
		}},
		{"command 429", map[string]reply{
			"GET /api/v3/series?tvdbId=5": {200, `[{"id":12,"tvdbId":5,"seasons":[{"seasonNumber":1}]}]`},
			"PUT /api/v3/series/12":       {202, `{}`},
			"POST /api/v3/command":        {429, ``},
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, cfg := newFake(t, c.routes)
			_, err := manager.Sonarr(cfg, http.DefaultClient).Send(context.Background(), manager.Want{TVDBID: 5, Seasons: []int{1}})
			var r *manager.Refused
			if err == nil || errors.As(err, &r) {
				t.Errorf("err = %v, want a plain error", err)
			}
		})
	}
}

// TMDB and TVDB can number seasons differently; a season Sonarr lacks would never be imported.
func TestSonarrSendRefusesASeasonTheShowLacks(t *testing.T) {
	for _, c := range []struct {
		name   string
		routes map[string]reply
		calls  []string
		season int
	}{
		{"present", map[string]reply{
			"GET /api/v3/series?tvdbId=5": {200, `[{"id":12,"tvdbId":5,"seasons":[{"seasonNumber":1},{"seasonNumber":2}]}]`},
		}, []string{"GET /api/v3/series?tvdbId=5"}, 3},
		{"absent", map[string]reply{
			"GET /api/v3/series?tvdbId=5":             {200, `[]`},
			"GET /api/v3/series/lookup?term=tvdb%3A5": {200, `[{"title":"Five","tvdbId":5,"seasons":[{"seasonNumber":1}]}]`},
		}, []string{"GET /api/v3/series?tvdbId=5", "GET /api/v3/series/lookup?term=tvdb%3A5"}, 3},
		{"no seasons listed", map[string]reply{
			"GET /api/v3/series?tvdbId=5":             {200, `[]`},
			"GET /api/v3/series/lookup?term=tvdb%3A5": {200, `[{"title":"Five","tvdbId":5}]`},
		}, []string{"GET /api/v3/series?tvdbId=5", "GET /api/v3/series/lookup?term=tvdb%3A5"}, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, cfg := newFake(t, c.routes)
			_, err := manager.Sonarr(cfg, http.DefaultClient).Send(context.Background(), manager.Want{TVDBID: 5, Seasons: []int{1, 3}})
			wantRefused(t, err, 400, fmt.Sprintf("Sonarr has no season %d of this show", c.season))
			f.wantCalls(c.calls...)
		})
	}
}

func TestSonarrImported(t *testing.T) {
	const series = `{"id":12,"seasons":[
		{"seasonNumber":1,"statistics":{"episodeCount":7,"episodeFileCount":7}},
		{"seasonNumber":2,"statistics":{"episodeCount":13,"episodeFileCount":12}},
		{"seasonNumber":3,"statistics":{"episodeCount":0,"episodeFileCount":0}},
		{"seasonNumber":4},
		{"seasonNumber":5,"statistics":{"episodeCount":10,"episodeFileCount":11}}]}`
	cases := []struct {
		seasons []int
		want    bool
	}{
		{[]int{1}, true},
		{[]int{1, 5}, true},
		{[]int{1, 2}, false},
		{[]int{3}, false},
		{[]int{4}, false},
		{[]int{9}, false},
		{nil, false},
	}
	for _, tc := range cases {
		f, c := newFake(t, map[string]reply{"GET /api/v3/series/12": {200, series}})
		got, err := manager.Sonarr(c, http.DefaultClient).Imported(context.Background(), "sonarr:12", tc.seasons)
		if err != nil || got != tc.want {
			t.Errorf("Imported(%v) = %v, %v; want %v", tc.seasons, got, err, tc.want)
		}
		if tc.seasons != nil {
			f.wantCalls("GET /api/v3/series/12")
		}
	}
}
