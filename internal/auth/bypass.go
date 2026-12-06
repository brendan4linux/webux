package auth

// The SSO bypass token is a single shared secret that can be deployed to
// many Webux servers at once (config.yaml, WEBUX_BYPASS_TOKEN or Settings)
// so a fleet manager such as Webux Vanguard can enrol them in bulk.
//
// Only a SHA-256 hash is kept in memory and in the settings table. Config and
// env may hold either the plaintext or "sha256:<64 hex>", so fleet configs
// need not contain the token itself. An optional scope (read, action, admin)
// limits what it can do; the default "full" keeps the historic behaviour.

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
)

// BypassHashPrefix marks a stored or configured bypass token as already hashed.
const BypassHashPrefix = "sha256:"

// ScopeFull is the bypass-only scope with no restrictions (the default).
const ScopeFull Scope = "full"

// MinBypassTokenLen is the shortest plaintext bypass token Webux accepts from
// the Settings API.
const MinBypassTokenLen = 32

// NormalizeBypassToken converts a plaintext token or "sha256:<hex>" into the
// stored form "sha256:<lowercase hex>". An empty value returns "".
func NormalizeBypassToken(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	if strings.HasPrefix(strings.ToLower(v), BypassHashPrefix) {
		h := strings.ToLower(v[len(BypassHashPrefix):])
		if b, err := hex.DecodeString(h); err != nil || len(b) != sha256.Size {
			return "", fmt.Errorf("hashed bypass token must be sha256: followed by 64 hex characters")
		}
		return BypassHashPrefix + h, nil
	}
	if strings.HasPrefix(v, TokenPrefix) {
		return "", fmt.Errorf("bypass token must not start with %s", TokenPrefix)
	}
	sum := sha256.Sum256([]byte(v))
	return BypassHashPrefix + hex.EncodeToString(sum[:]), nil
}

// ParseBypassScope validates a bypass scope; "" means full.
func ParseBypassScope(s string) (Scope, error) {
	switch Scope(strings.ToLower(strings.TrimSpace(s))) {
	case "", ScopeFull:
		return ScopeFull, nil
	case ScopeRead:
		return ScopeRead, nil
	case ScopeAction:
		return ScopeAction, nil
	case ScopeAdmin:
		return ScopeAdmin, nil
	}
	return "", fmt.Errorf("bypass scope must be full, admin, action or read")
}

type bypassState struct {
	hash  []byte // raw SHA-256, nil when disabled
	scope Scope
}

// SetBypass replaces the active bypass token (plaintext or sha256:<hex>, ""
// to disable) and scope. Takes effect immediately.
func (m *Manager) SetBypass(token, scope string) error {
	norm, err := NormalizeBypassToken(token)
	if err != nil {
		return err
	}
	sc, err := ParseBypassScope(scope)
	if err != nil {
		return err
	}
	st := bypassState{scope: sc}
	if norm != "" {
		st.hash, _ = hex.DecodeString(norm[len(BypassHashPrefix):])
	}
	m.bypassMu.Lock()
	m.bypass = st
	m.bypassMu.Unlock()
	return nil
}

// BypassStatus reports whether a bypass token is active and its scope.
func (m *Manager) BypassStatus() (bool, Scope) {
	m.bypassMu.RLock()
	defer m.bypassMu.RUnlock()
	return m.bypass.hash != nil, m.bypass.scope
}

// checkBypass reports whether the X-Webux-Token header matches the bypass
// token, and returns the active scope.
func (m *Manager) checkBypass(r *http.Request) (bool, Scope) {
	provided := r.Header.Get("X-Webux-Token")
	if provided == "" {
		return false, ""
	}
	m.bypassMu.RLock()
	st := m.bypass
	m.bypassMu.RUnlock()
	if st.hash == nil {
		return false, ""
	}
	sum := sha256.Sum256([]byte(provided))
	if subtle.ConstantTimeCompare(sum[:], st.hash) != 1 {
		return false, ""
	}
	return true, st.scope
}

// isBrowserRequest reports whether the request comes from a web browser
// (modern browsers always send Sec-Fetch-Mode). API clients do not.
func isBrowserRequest(r *http.Request) bool {
	return r.Header.Get("Sec-Fetch-Mode") != ""
}

// serveBypass handles a request that presented the correct bypass token.
// Machine clients get no session row or cookie. Browsers behind an SSO proxy
// get one session cookie, minted only when they do not already hold a valid one.
func (m *Manager) serveBypass(w http.ResponseWriter, r *http.Request, next http.Handler, scope Scope) {
	actor := sanitizeActor(r.Header.Get(ActorHeader))
	if scope != ScopeFull && !ScopeAllows(scope, r.Method, r) {
		slog.Warn("audit: bypass token scope denied",
			"user", "sso", "scope", scope, "actor", actor,
			"method", r.Method, "path", r.URL.Path, "ip", r.RemoteAddr)
		writeAuthError(w, http.StatusForbidden, "forbidden: bypass token scope does not allow this request")
		return
	}
	if isBrowserRequest(r) {
		if c, err := r.Cookie(sessionCookie); err != nil || c.Value == "" || m.verifyQuiet(c.Value) != nil {
			if token, err := m.issueToken("sso"); err == nil {
				m.SetCookie(w, token)
			}
		}
	}
	slog.Info("audit",
		"user", "sso",
		"via", "bypass",
		"scope", scope,
		"actor", actor,
		"method", r.Method,
		"path", r.URL.Path,
		"ip", r.RemoteAddr,
	)
	claims := &Claims{Username: "sso", Scope: scope, Actor: actor}
	ctx := context.WithValue(r.Context(), claimsContextKey, claims)
	next.ServeHTTP(w, r.WithContext(ctx))
}

func (m *Manager) verifyQuiet(token string) error {
	_, err := m.Verify(token)
	return err
}
