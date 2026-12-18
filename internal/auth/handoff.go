package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"sync"
	"time"
)

// Sign-in handoff lets a trusted fleet manager (Webux Vanguard) sign one of
// its operators into this Webux in their browser without a password:
//
//  1. Vanguard, authenticated with the SSO bypass token, calls
//     POST /api/auth/handoff {"username": "alice"} and gets a one-time code.
//  2. The operator's browser opens GET /auth/handoff?code=… on this host,
//     which consumes the code, sets the normal webux_session cookie for
//     "alice" and redirects to the dashboard, or to the page named by the
//     optional "next" hash route (e.g. "#/files?path=/etc").
//
// Codes are random, single-use, kept only in memory (as SHA-256 hashes) and
// expire after HandoffTTL. allowed_users is enforced when a code is minted.

// HandoffTTL is how long a handoff code stays valid.
const HandoffTTL = 60 * time.Second

const maxPendingHandoffs = 1024

const bypassContextKey contextKey = "webux_via_bypass"

// ViaBypass reports whether the request was authenticated with the SSO
// bypass token (the X-Webux-Token header), rather than a user session.
func ViaBypass(ctx context.Context) bool {
	v, _ := ctx.Value(bypassContextKey).(bool)
	return v
}

// WithBypass marks a context as authenticated by the bypass token (tests and middleware).
func WithBypass(ctx context.Context) context.Context {
	return context.WithValue(ctx, bypassContextKey, true)
}

var handoffUserRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._@-]{0,63}$`)

// ErrHandoffInvalid is returned for unknown, used or expired codes.
var ErrHandoffInvalid = errors.New("sign-in link is invalid or has expired")

type handoffEntry struct {
	username string
	actor    string
	next     string
	expires  time.Time
}

// handoffNextRe limits a handoff's landing page to an in-app hash route with
// a plain query string, so a link can never send the browser off this host.
var handoffNextRe = regexp.MustCompile(`^#/[a-z][a-z0-9-]{0,31}(\?[A-Za-z0-9._~%/=&+:@,-]{0,1000})?$`)

// ValidHandoffNext reports whether next is an acceptable landing route.
func ValidHandoffNext(next string) bool { return next == "" || handoffNextRe.MatchString(next) }

type handoffStore struct {
	mu      sync.Mutex
	pending map[string]handoffEntry // sha256(code) → entry
}

func hashCode(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

// IssueHandoff mints a one-time sign-in code for username.
func (m *Manager) IssueHandoff(username, actor string) (string, error) {
	return m.IssueHandoffTo(username, actor, "")
}

// IssueHandoffTo mints a one-time sign-in code for username that lands on
// the hash route next ("" for the dashboard).
func (m *Manager) IssueHandoffTo(username, actor, next string) (string, error) {
	if !ValidHandoffNext(next) {
		return "", fmt.Errorf("invalid landing page %q", next)
	}
	if !handoffUserRe.MatchString(username) {
		return "", fmt.Errorf("invalid username %q", username)
	}
	if username == "sso" {
		return "", errors.New(`"sso" is reserved for the bypass token`)
	}
	if len(m.allowedUsers) > 0 && !m.allowedUsers[username] {
		return "", fmt.Errorf("user %q is not in this server's allowed_users", username)
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	code := hex.EncodeToString(b)

	m.handoffs.mu.Lock()
	defer m.handoffs.mu.Unlock()
	if m.handoffs.pending == nil {
		m.handoffs.pending = map[string]handoffEntry{}
	}
	now := time.Now()
	for k, e := range m.handoffs.pending {
		if now.After(e.expires) {
			delete(m.handoffs.pending, k)
		}
	}
	if len(m.handoffs.pending) >= maxPendingHandoffs {
		return "", errors.New("too many pending sign-in links; try again in a minute")
	}
	m.handoffs.pending[hashCode(code)] = handoffEntry{username: username, actor: actor, next: next, expires: now.Add(HandoffTTL)}
	return code, nil
}

// RedeemHandoff consumes a code and returns a session token for its user.
func (m *Manager) RedeemHandoff(code string) (token, username, actor string, err error) {
	token, username, actor, _, err = m.RedeemHandoffNext(code)
	return
}

// RedeemHandoffNext is RedeemHandoff that also returns the landing route.
func (m *Manager) RedeemHandoffNext(code string) (token, username, actor, next string, err error) {
	if len(code) != 64 {
		return "", "", "", "", ErrHandoffInvalid
	}
	key := hashCode(code)
	m.handoffs.mu.Lock()
	e, ok := m.handoffs.pending[key]
	delete(m.handoffs.pending, key) // single use, even if expired
	m.handoffs.mu.Unlock()
	if !ok || time.Now().After(e.expires) {
		return "", "", "", "", ErrHandoffInvalid
	}
	// Re-check in case allowed_users changed since the code was minted.
	if len(m.allowedUsers) > 0 && !m.allowedUsers[e.username] {
		return "", "", "", "", ErrHandoffInvalid
	}
	token, err = m.issueToken(e.username)
	return token, e.username, e.actor, e.next, err
}
