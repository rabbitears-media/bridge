package manager

import (
	"context"
	"net/http"
)

type sonarr struct {
	c Config
	h *http.Client
}

// Sonarr returns the Manager for a Sonarr at c.URL.
func Sonarr(c Config, h *http.Client) Manager { return &sonarr{c, h} }

func (s *sonarr) Probe(ctx context.Context) (*Probe, error) { return nil, errNotImplemented }

func (s *sonarr) Send(ctx context.Context, w Want) (string, error) { return "", errNotImplemented }

func (s *sonarr) Imported(ctx context.Context, ref string, seasons []int) (bool, error) {
	return false, errNotImplemented
}
