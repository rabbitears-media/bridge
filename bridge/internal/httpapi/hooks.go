package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/rabbitears-media/bridge/bridge/api"
	"github.com/rabbitears-media/bridge/bridge/internal/db"
	"github.com/rabbitears-media/bridge/bridge/internal/rabbitears"
	"github.com/rabbitears-media/bridge/bridge/internal/store"
)

func (s *server) register(w http.ResponseWriter, r *http.Request) {
	if _, err := s.Store.Registration(); err == nil {
		// A server that revoked the bridge cannot say so; ask it before refusing,
		// at most once a minute since anyone may call this.
		if !s.dueCheck() {
			writeError(w, http.StatusConflict, api.ErrorCodeBadRequest, "already registered")
			return
		}
		registered, err := s.check(r.Context())
		if err != nil {
			s.Log.Warn("register: checking the current registration", "error", err)
		}
		if !registered {
			writeError(w, http.StatusConflict, api.ErrorCodeBadRequest,
				"This bridge's previous registration was revoked; it has a new pairing code. Add it again with that code.")
			return
		}
		writeError(w, http.StatusConflict, api.ErrorCodeBadRequest, "already registered")
		return
	} else if !errors.Is(err, db.ErrNotFound) {
		s.Log.Error("register", "error", err)
		writeError(w, http.StatusInternalServerError, api.ErrorCodeInternal, "internal error")
		return
	}
	var in struct {
		PairingCode   string `json:"pairingCode"`
		ExtensionID   string `json:"extensionId"`
		ServerURL     string `json:"serverUrl"`
		APIKey        string `json:"apiKey"`
		WebhookSecret string `json:"webhookSecret"`
		ProxySecret   string `json:"proxySecret"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, api.ErrorCodeBadRequest, "malformed JSON body")
		return
	}
	if in.PairingCode == "" || in.ExtensionID == "" || in.APIKey == "" || in.WebhookSecret == "" ||
		in.ProxySecret == "" || !validHTTPURL(in.ServerURL) {
		writeError(w, http.StatusBadRequest, api.ErrorCodeBadRequest, "every field is required and serverUrl must be an http or https URL")
		return
	}
	if s.Pairing == nil || !s.Pairing.Match(in.PairingCode) {
		writeError(w, http.StatusForbidden, api.ErrorCodeUnauthorized, "wrong pairing code")
		return
	}
	err := s.Store.SaveRegistration(&store.Registration{
		ExtensionID: in.ExtensionID, ServerURL: in.ServerURL, APIKey: in.APIKey,
		WebhookSecret: in.WebhookSecret, ProxySecret: in.ProxySecret, CreatedAt: db.Now(),
	})
	switch {
	case errors.Is(err, db.ErrConflict):
		writeError(w, http.StatusConflict, api.ErrorCodeBadRequest, "already registered")
		return
	case err != nil:
		s.Log.Error("register", "error", err)
		writeError(w, http.StatusInternalServerError, api.ErrorCodeInternal, "internal error")
		return
	}
	s.poke()
	w.WriteHeader(http.StatusNoContent)
}

// dueCheck reports whether a minute has passed since /register last checked
// the old registration, and if so starts the next minute.
func (s *server) dueCheck() bool {
	s.checkMu.Lock()
	defer s.checkMu.Unlock()
	now := s.now()
	if !s.lastCheck.IsZero() && now.Sub(s.lastCheck) < time.Minute {
		return false
	}
	s.lastCheck = now
	return true
}

func validHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func (s *server) webhook(w http.ResponseWriter, r *http.Request) {
	reg, err := s.Store.Registration()
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusUnauthorized, api.ErrorCodeUnauthorized, "not registered")
		return
	case err != nil:
		s.Log.Error("webhook", "error", err)
		writeError(w, http.StatusInternalServerError, api.ErrorCodeInternal, "internal error")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, api.ErrorCodeBadRequest, "body too large")
		} else {
			writeError(w, http.StatusBadRequest, api.ErrorCodeBadRequest, "unreadable body")
		}
		return
	}
	if err := rabbitears.Verify(reg.WebhookSecret, r.Header.Get("X-Rabbit-Ears-Signature"), body, time.Now()); err != nil {
		writeError(w, http.StatusUnauthorized, api.ErrorCodeUnauthorized, "bad signature")
		return
	}
	var ev struct {
		Test bool `json:"test"`
	}
	_ = json.Unmarshal(body, &ev) // a signed body that is not JSON is still a delivery
	id := r.Header.Get("X-Rabbit-Ears-Delivery")
	if (id != "" && s.seen.seen(id)) || ev.Test {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.poke()
	w.WriteHeader(http.StatusNoContent)
}

const seenCap = 1024

// deliveries remembers the last seenCap delivery ids.
type deliveries struct {
	mu   sync.Mutex
	ring [seenCap]string
	next int
	set  map[string]struct{}
}

func (d *deliveries) init() { d.set = make(map[string]struct{}, seenCap) }

// seen reports whether id was already recorded, and records it if not.
func (d *deliveries) seen(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.set[id]; ok {
		return true
	}
	delete(d.set, d.ring[d.next])
	d.ring[d.next] = id
	d.set[id] = struct{}{}
	d.next = (d.next + 1) % seenCap
	return false
}
