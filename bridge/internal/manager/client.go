package manager

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
// Every failure is a plain error naming the manager, retried on the next pass: a 401 or 403
// wraps ErrKeyRefused, a 3xx names where it points (the caller's client follows none), and any other non-2xx answer is a *statusError the caller may turn
// into a *Refused when it is about the title.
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
		return fmt.Errorf("%s: %w (%s)", c.name, ErrKeyRefused, res.Status)
	case res.StatusCode >= 300 && res.StatusCode < 400:
		return fmt.Errorf("%s: answered %s redirect to %s; use the final address", c.name, res.Status, res.Header.Get("Location"))
	case res.StatusCode < 200 || res.StatusCode > 299:
		return &statusError{name: c.name, method: method, path: path, status: res.StatusCode, text: res.Status, message: message(b)}
	case out == nil:
		return nil
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("%s: %s %s: %w", c.name, method, path, err)
	}
	return nil
}

// statusError is a non-2xx answer other than a refused key.
type statusError struct {
	name, method, path string
	status             int
	text               string // "404 Not Found"
	message            string // from the body; may be empty
}

func (e *statusError) Error() string {
	s := fmt.Sprintf("%s: %s %s: %s", e.name, e.method, e.path, e.text)
	if e.message != "" {
		s += ": " + e.message
	}
	return s
}

// answered returns err's answer when it is a non-2xx with status.
func answered(err error, status int) (*statusError, bool) {
	var e *statusError
	return e, errors.As(err, &e) && e.status == status
}

// gone turns a 404 answer into ErrGone; other errors pass through.
func (c *client) gone(err error) error {
	if _, ok := answered(err, http.StatusNotFound); ok {
		return fmt.Errorf("%s: %w", c.name, ErrGone)
	}
	return err
}

// refusedIf turns err into a *Refused when it is an answer with status; other errors pass through.
func refusedIf(err error, status int) error {
	e, ok := answered(err, status)
	if !ok {
		return err
	}
	msg := e.message
	if msg == "" {
		msg = http.StatusText(status)
	}
	return &Refused{Status: status, Message: msg}
}

// message is an error body's {"message"}, or a validation array's joined errorMessages, or "".
func message(b []byte) string {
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
		return strings.Join(msgs, "; ")
	}
	return ""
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
