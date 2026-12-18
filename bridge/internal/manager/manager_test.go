package manager_test

import (
	"net/http"
	"testing"

	"github.com/rabbitears-media/bridge/bridge/internal/manager"
)

func TestNewRejectsAnUnknownKind(t *testing.T) {
	for _, kind := range []string{"radarr", "sonarr"} {
		if m, err := manager.New(kind, manager.Config{}, http.DefaultClient); err != nil || m == nil {
			t.Errorf("New(%q) = %v, %v", kind, m, err)
		}
	}
	if _, err := manager.New("lidarr", manager.Config{}, http.DefaultClient); err == nil {
		t.Error("New(lidarr) succeeded")
	}
}
