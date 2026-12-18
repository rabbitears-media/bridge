package manager

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// client speaks the v3 API that Radarr and Sonarr share.
type client struct {
	name string // "radarr" or "sonarr": prefixes errors and refs
	c    Config
	h    *http.Client
}

// do sends in as JSON when it is not nil and decodes a 2xx answer into out when it is not nil.
// A 4xx answer is a *Refused, except 401 and 403: a refused API key fails every call, so it
// stays a plain error, retried until the key is fixed. Anything else that fails is a plain
// error naming the manager.
func (c *client) do(ctx context.Context, method, path string, q url.Values, in, out any) error {
	u := strings.TrimRight(c.c.URL, "/") + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("%s: %w", c.name, err)
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return fmt.Errorf("%s: %w", c.name, err)
	}
	req.Header.Set("X-Api-Key", c.c.APIKey)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.h.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", c.name, err)
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return fmt.Errorf("%s: %s %s: %w", c.name, method, path, err)
	}
	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%s: the API key was refused (%s)", c.name, res.Status)
	case res.StatusCode >= 400 && res.StatusCode < 500:
		return &Refused{Status: res.StatusCode, Message: refusal(res.StatusCode, b)}
	case res.StatusCode < 200 || res.StatusCode > 299:
		return fmt.Errorf("%s: %s %s: %s", c.name, method, path, res.Status)
	case out == nil:
		return nil
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("%s: %s %s: %w", c.name, method, path, err)
	}
	return nil
}

// refusal is a 4xx body's message: {"message"}, or a validation array's joined errorMessages.
func refusal(status int, b []byte) string {
	var m struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(b, &m) == nil && m.Message != "" {
		return m.Message
	}
	var v []struct {
		ErrorMessage string `json:"errorMessage"`
	}
	if json.Unmarshal(b, &v) == nil {
		var msgs []string
		for _, e := range v {
			if e.ErrorMessage != "" {
				msgs = append(msgs, e.ErrorMessage)
			}
		}
		if len(msgs) > 0 {
			return strings.Join(msgs, "; ")
		}
	}
	return http.StatusText(status)
}

func (c *client) probe(ctx context.Context) (*Probe, error) {
	var status struct {
		Version string `json:"version"`
	}
	p := &Probe{}
	if err := c.do(ctx, http.MethodGet, "/api/v3/system/status", nil, nil, &status); err != nil {
		return nil, err
	}
	p.Version = status.Version
	// Profile and Folder decode by case-insensitive field names; a null freeSpace stays 0.
	if err := c.do(ctx, http.MethodGet, "/api/v3/qualityprofile", nil, nil, &p.QualityProfiles); err != nil {
		return nil, err
	}
	if err := c.do(ctx, http.MethodGet, "/api/v3/rootfolder", nil, nil, &p.RootFolders); err != nil {
		return nil, err
	}
	return p, nil
}

func (c *client) ref(id int64) string { return c.name + ":" + strconv.FormatInt(id, 10) }

func (c *client) refID(ref string) (int64, error) {
	s, ok := strings.CutPrefix(ref, c.name+":")
	id, err := strconv.ParseInt(s, 10, 64)
	if !ok || err != nil || id <= 0 {
		return 0, fmt.Errorf("%s: not a %s ref: %q", c.name, c.name, ref)
	}
	return id, nil
}

// object is a resource kept whole, so what is sent back keeps the fields the bridge does not model.
type object map[string]json.RawMessage

func (o object) set(key string, v any) {
	b, _ := json.Marshal(v) // only plain values are set
	o[key] = b
}
