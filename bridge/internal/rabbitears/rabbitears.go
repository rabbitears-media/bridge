// Package rabbitears is the client of the Rabbit Ears server's API v2, and the
// signature its webhooks carry.
package rabbitears

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var (
	// ErrUnauthorized is a 401: the server revoked the bridge's credentials.
	ErrUnauthorized = errors.New("rabbitears: unauthorized")
	// ErrRequestsOff is a 403 requests_off: requests are off on the server.
	ErrRequestsOff = errors.New("rabbitears: requests are off")
	// ErrNeedsUpdate is any other 403: the manifest asks for an operation the
	// server has not approved.
	ErrNeedsUpdate = errors.New("rabbitears: operation not approved")
	// ErrNotFound is a 404: the request no longer exists.
	ErrNotFound = errors.New("rabbitears: not found")

	errBadSignature = errors.New("rabbitears: bad signature")
)

// Request is a media request as the bridge reads it.
type Request struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind"`
	TMDBID      int64      `json:"tmdbId"`
	TVDBID      *int64     `json:"tvdbId"`
	Title       string     `json:"title"`
	Status      string     `json:"status"`
	Reason      string     `json:"reason"`
	ExternalRef string     `json:"externalRef"`
	ImportedAt  *time.Time `json:"importedAt"`
	Seasons     []Season   `json:"seasons"`
}

// Season is one season of a show request.
type Season struct {
	Number    int  `json:"number"`
	Available bool `json:"available"`
}

// Update is the part of a request the bridge changes; nil fields are left.
type Update struct {
	Status      *string    `json:"status,omitempty"`
	Reason      *string    `json:"reason,omitempty"`
	ExternalRef *string    `json:"externalRef,omitempty"`
	ImportedAt  *time.Time `json:"importedAt,omitempty"`
}

// Client calls the server's API with the bridge's key.
type Client struct {
	BaseURL, APIKey string
	HTTP            *http.Client
}

// do sends one API call and decodes a 2xx JSON answer into out.
func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+"/api/v2"+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 == 3 {
		return fmt.Errorf("rabbitears: answered %s redirect to %s; use the final address", resp.Status, resp.Header.Get("Location"))
	}
	if resp.StatusCode/100 != 2 {
		return apiError(resp.StatusCode, raw)
	}
	return json.Unmarshal(raw, out)
}

func apiError(status int, raw []byte) error {
	var e struct{ Code, Message string }
	_ = json.Unmarshal(raw, &e)
	switch {
	case status == http.StatusUnauthorized:
		return ErrUnauthorized
	case status == http.StatusForbidden && e.Code == "requests_off":
		return ErrRequestsOff
	case status == http.StatusForbidden:
		return ErrNeedsUpdate
	case status == http.StatusNotFound:
		return ErrNotFound
	}
	msg := e.Message
	if msg == "" {
		msg = strings.TrimSpace(string(raw))
	}
	return fmt.Errorf("rabbitears: server answered %d: %s", status, msg)
}

// ListRequests returns the requests in status.
func (c *Client) ListRequests(ctx context.Context, status string) ([]Request, error) {
	var raw json.RawMessage
	if err := c.do(ctx, http.MethodGet, "/requests?status="+url.QueryEscape(status), nil, &raw); err != nil {
		return nil, err
	}
	var list []Request
	if raw = bytes.TrimSpace(raw); len(raw) > 0 && raw[0] == '{' {
		var page struct{ Items []Request }
		err := json.Unmarshal(raw, &page)
		return page.Items, err
	}
	err := json.Unmarshal(raw, &list)
	return list, err
}

// GetRequest returns one request.
func (c *Client) GetRequest(ctx context.Context, id string) (*Request, error) {
	var r Request
	if err := c.do(ctx, http.MethodGet, "/requests/"+url.PathEscape(id), nil, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// UpdateRequest changes a request and returns it as it now stands.
func (c *Client) UpdateRequest(ctx context.Context, id string, u Update) (*Request, error) {
	var r Request
	if err := c.do(ctx, http.MethodPatch, "/requests/"+url.PathEscape(id), u, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

func mac(secret string, t int64, body []byte) []byte {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(strconv.FormatInt(t, 10) + "."))
	m.Write(body)
	return m.Sum(nil)
}

// Sign returns the X-Rabbit-Ears-Signature header value for body at t.
func Sign(secret string, t time.Time, body []byte) string {
	return fmt.Sprintf("t=%d,v1=%s", t.Unix(), hex.EncodeToString(mac(secret, t.Unix(), body)))
}

// Verify checks header against body and secret, and that t is within five
// minutes of now. Parts other than t and v1 are ignored; any v1 may match.
func Verify(secret, header string, body []byte, now time.Time) error {
	var t int64
	var sigs [][]byte
	haveT := false
	for _, part := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		switch {
		case !ok:
		case k == "t" && !haveT:
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				return fmt.Errorf("%w: malformed timestamp", errBadSignature)
			}
			t, haveT = n, true
		case k == "v1":
			if sig, err := hex.DecodeString(v); err == nil {
				sigs = append(sigs, sig)
			}
		}
	}
	if !haveT || len(sigs) == 0 {
		return fmt.Errorf("%w: malformed header", errBadSignature)
	}
	if d := now.Sub(time.Unix(t, 0)); d > 5*time.Minute || d < -5*time.Minute {
		return fmt.Errorf("%w: timestamp outside the five-minute window", errBadSignature)
	}
	want := mac(secret, t, body)
	for _, sig := range sigs {
		if hmac.Equal(sig, want) {
			return nil
		}
	}
	return fmt.Errorf("%w: mismatch", errBadSignature)
}
