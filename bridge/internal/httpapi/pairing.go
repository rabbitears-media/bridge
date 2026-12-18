package httpapi

import (
	"crypto/rand"
	"crypto/subtle"
	"log/slog"
	"strings"
	"sync"
)

// codeAlphabet leaves out the characters people misread: 0 O 1 I L U.
const codeAlphabet = "23456789ABCDEFGHJKMNPQRSTVWXYZ"

// Pairing is the code a Rabbit Ears admin enters to add this bridge. It is
// empty until the first Renew.
type Pairing struct {
	log  *slog.Logger
	mu   sync.Mutex
	code string
}

// NewPairing returns a Pairing that logs each new code.
func NewPairing(log *slog.Logger) *Pairing { return &Pairing{log: log} }

// Code is the current code, as XXXX-XXXX.
func (p *Pairing) Code() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.code
}

// Renew makes a new code, logs it, and returns it.
func (p *Pairing) Renew() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // crypto/rand does not fail on a working system
	}
	var sb strings.Builder
	for i, v := range b {
		if i == 4 {
			sb.WriteByte('-')
		}
		sb.WriteByte(codeAlphabet[int(v)%len(codeAlphabet)])
	}
	p.mu.Lock()
	p.code = sb.String()
	code := p.code
	p.mu.Unlock()
	p.log.Info("pairing code", "code", code)
	return code
}

// Match reports whether s is the current code, ignoring case, in constant time.
func (p *Pairing) Match(s string) bool {
	code := p.Code()
	return code != "" && subtle.ConstantTimeCompare([]byte(strings.ToUpper(s)), []byte(code)) == 1
}
