package rabbitears_test

import (
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/rabbitears-media/bridge/bridge/internal/rabbitears"
)

// The pinned server spec (make spec) must hold every operation, field and
// event kind the bridge relies on.
func TestPinnedSpecHasWhatTheBridgeUses(t *testing.T) {
	raw, err := os.ReadFile("openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths      map[string]map[string]any
		Components struct {
			Schemas map[string]struct {
				Properties map[string]any
				Enum       []string
			}
		}
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}

	for _, op := range []struct{ path, method, id string }{
		{"/requests", "get", "listRequests"},
		{"/requests/{requestId}", "get", "getRequest"},
		{"/requests/{requestId}", "patch", "updateRequest"},
	} {
		if got, _ := spec.Paths[op.path][op.method].(map[string]any); got["operationId"] != op.id {
			t.Errorf("%s %s is not %s", op.method, op.path, op.id)
		}
	}

	for schema, v := range map[string]any{
		"MediaRequest":       rabbitears.Request{},
		"MediaRequestUpdate": rabbitears.Update{},
		"MediaRequestSeason": rabbitears.Season{},
	} {
		typ := reflect.TypeOf(v)
		for i := range typ.NumField() {
			name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
			if _, ok := spec.Components.Schemas[schema].Properties[name]; !ok {
				t.Errorf("%s has no %q", schema, name)
			}
		}
	}

	if !slices.Contains(spec.Components.Schemas["EventKind"].Enum, "request") {
		t.Error(`EventKind has no "request"`)
	}
}
