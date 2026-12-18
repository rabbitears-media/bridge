package httpapi_test

import (
	"log/slog"
	"regexp"
	"strings"
	"testing"

	"github.com/rabbitears-media/bridge/bridge/internal/httpapi"
)

func TestPairingCodeShapeAndMatching(t *testing.T) {
	p := httpapi.NewPairing(slog.New(slog.DiscardHandler))
	if p.Match("") || p.Match("AAAA-AAAA") {
		t.Fatal("an unset pairing matched")
	}
	code := p.Renew()
	if !regexp.MustCompile(`^[2-9A-HJKMNP-TV-Z]{4}-[2-9A-HJKMNP-TV-Z]{4}$`).MatchString(code) || code != p.Code() {
		t.Fatalf("code %q", code)
	}
	if !p.Match(code) || !p.Match(strings.ToLower(code)) {
		t.Error("the code did not match itself, in either case")
	}
	if p.Match(code[:8]) || p.Match(code+"A") {
		t.Error("a wrong code matched")
	}
	if a, b := p.Renew(), p.Renew(); a == code && b == code {
		t.Error("Renew keeps returning the same code")
	}
}
