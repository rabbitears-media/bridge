// Package rabbitears is the client of the Rabbit Ears server's API v2, and the
// signature its webhooks carry.
package rabbitears

import (
	"context"
	"errors"
	"net/http"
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

	errNotImplemented = errors.New("not implemented")
)

// Request is a media request as the bridge reads it.
type Request struct {
	ID, Kind              string
	TMDBID                int64
	TVDBID                *int64
	Title, Status, Reason string
	ExternalRef           string
	ImportedAt            *time.Time
	Seasons               []Season
}

// Season is one season of a show request.
type Season struct {
	Number    int
	Available bool
}

// Update is the part of a request the bridge changes; nil fields are left.
type Update struct {
	Status, Reason, ExternalRef *string
	ImportedAt                  *time.Time
}

// Client calls the server's API with the bridge's key.
type Client struct {
	BaseURL, APIKey string
	HTTP            *http.Client
}

// ListRequests returns the requests in status.
func (c *Client) ListRequests(ctx context.Context, status string) ([]Request, error) {
	return nil, errNotImplemented
}

// GetRequest returns one request.
func (c *Client) GetRequest(ctx context.Context, id string) (*Request, error) {
	return nil, errNotImplemented
}

// UpdateRequest changes a request and returns it as it now stands.
func (c *Client) UpdateRequest(ctx context.Context, id string, u Update) (*Request, error) {
	return nil, errNotImplemented
}

// Sign returns the X-Rabbit-Ears-Signature header value for body at t.
func Sign(secret string, t time.Time, body []byte) string { return "" }

// Verify checks header against body and secret, and that t is within five
// minutes of now.
func Verify(secret, header string, body []byte, now time.Time) error { return errNotImplemented }
