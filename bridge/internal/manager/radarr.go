package manager

import (
	"context"
	"net/http"
)

type radarr struct {
	c Config
	h *http.Client
}

// Radarr returns the Manager for a Radarr at c.URL.
func Radarr(c Config, h *http.Client) Manager { return &radarr{c, h} }

func (r *radarr) Probe(ctx context.Context) (*Probe, error) { return nil, errNotImplemented }

func (r *radarr) Send(ctx context.Context, w Want) (string, error) { return "", errNotImplemented }

func (r *radarr) Imported(ctx context.Context, ref string, seasons []int) (bool, error) {
	return false, errNotImplemented
}
