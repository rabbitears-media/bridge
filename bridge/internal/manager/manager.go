// Package manager adapts media managers, Radarr and Sonarr, to one interface.
package manager

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

// Profile is a quality profile.
type Profile struct {
	ID   int
	Name string
}

// Folder is a root folder and the bytes free on it.
type Folder struct {
	Path      string
	FreeSpace int64
}

// Probe is what a manager reports about itself.
type Probe struct {
	Version         string
	QualityProfiles []Profile
	RootFolders     []Folder
}

// Want is a title to send, with the seasons of a show.
type Want struct {
	TMDBID, TVDBID int64
	Title          string
	Seasons        []int
}

// ErrGone is wrapped by Imported's error when the manager no longer has the title.
var ErrGone = errors.New("the title is gone")

// ErrKeyRefused is wrapped by the error of a call the manager answered 401 or 403.
var ErrKeyRefused = errors.New("the API key was refused")

// Refused is a manager's permanent answer about one title: its Message becomes the request's reason.
type Refused struct {
	Status  int
	Message string
}

func (r *Refused) Error() string { return fmt.Sprintf("refused (%d): %s", r.Status, r.Message) }

// Manager is one Radarr or Sonarr.
type Manager interface {
	Probe(ctx context.Context) (*Probe, error)
	// Send adds or re-monitors the title and starts a search; returns externalRef "radarr:<id>" / "sonarr:<id>".
	Send(ctx context.Context, w Want) (ref string, err error)
	// Imported reports whether ref's file (movie) or every season in seasons (show) has its episode files.
	Imported(ctx context.Context, ref string, seasons []int) (bool, error)
}

// Config is how to reach a manager and where it puts what it adds.
type Config struct {
	URL, APIKey      string
	QualityProfileID int
	RootFolder       string
}

// New returns the Manager for kind, "radarr" or "sonarr".
func New(kind string, c Config, h *http.Client) (Manager, error) {
	switch kind {
	case "radarr":
		return Radarr(c, h), nil
	case "sonarr":
		return Sonarr(c, h), nil
	}
	return nil, fmt.Errorf("manager: unknown kind %q", kind)
}
