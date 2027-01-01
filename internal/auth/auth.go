// Package auth provides authentication for Webux.
// Supports PAM (with -tags pam + CGO), /etc/shadow fallback (default),
// JWT session tokens, server-side revocation, and a configurable SSO bypass token.
package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	osuser "os/user"
	"strconv"
	"strings"
	"sync"
	"time"
)

type contextKey string

const claimsContextKey contextKey = "webux_claims"

// ClaimsFromContext returns the authenticated user's claims from the request context,
// or nil if the request is unauthenticated (e.g. SSO bypass or auth disabled).
func ClaimsFromContext(ctx context.Context) *Claims {
	v, _ := ctx.Value(claimsContextKey).(*Claims)
	return v
}

// ── JWT ──────────────────────────────────────────────────────────────────

const (
	jwtHeader     = `{"alg":"HS256","typ":"JWT"}`
	sessionCookie = "webux_session"
)

// Claims is the JWT payload.
type Claims struct {
	Username  string `json:"sub"`
	JTI       string `json:"jti"` // session ID — used for server-side revocation
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
}

// ManagerConfig configures the auth Manager.
type ManagerConfig struct {
	JWTSecret           []byte
	BypassToken         string
	DB                  *sql.DB  // required for server-side session revocation
	AllowedUsers        []string // if non-empty, only these usernames may authenticate
	SessionTimeoutHours int      // 0 = use DB or default 24h
	RequireLocalLogin   *bool    // nil = use DB or default true
}

// Manager handles authentication and session management.
type Manager struct {
	jwtSecret    []byte
	bypassToken  string // static value from config (may be empty)
	db           *sql.DB
	allowedUsers map[string]bool

	// SSO bypass token — re-read from DB every 30s
	tokenMu     sync.RWMutex
	tokenCache  string
	tokenExpiry time.Time

	// Session TTL — re-read from DB every 30s
	sessttlMu      sync.RWMutex
	sessttlCache   time.Duration // 0 = not yet cached
	sessttlExpiry  time.Time
	sessttlDefault time.Duration // from startup config

	// Require local login for Act-As bypass — re-read from DB every 30s
	reqLoginMu      sync.RWMutex
	reqLoginCache   bool
	reqLoginExpiry  time.Time
	reqLoginDefault bool // from startup config (default true)

	handoffs handoffStore
}

// NewManager creates an auth manager.
func NewManager(cfg ManagerConfig) *Manager {
	if len(cfg.JWTSecret) == 0 {
		cfg.JWTSecret = make([]byte, 32)
		rand.Read(cfg.JWTSecret)
		log.Printf("WARN: webux auth: no jwt_secret configured — using ephemeral key; sessions will not survive restarts and will not be shared across instances")
	}
	allowed := make(map[string]bool, len(cfg.AllowedUsers))
	for _, u := range cfg.AllowedUsers {
		allowed[u] = true
	}

	sessttlDefault := time.Duration(cfg.SessionTimeoutHours) * time.Hour
	if sessttlDefault <= 0 {
		sessttlDefault = 24 * time.Hour
	}

	reqLoginDefault := true
	if cfg.RequireLocalLogin != nil {
		reqLoginDefault = *cfg.RequireLocalLogin
	}

	return &Manager{
		jwtSecret:       cfg.JWTSecret,
		bypassToken:     cfg.BypassToken,
		db:              cfg.DB,
		allowedUsers:    allowed,
		sessttlDefault:  sessttlDefault,
		reqLoginDefault: reqLoginDefault,
	}
}

// Login authenticates the user, checks the allow-list, and returns a signed token.
func (m *Manager) Login(username, password string) (string, error) {
	if err := AuthenticatePAM(username, password); err != nil {
		return "", err
	}
	if len(m.allowedUsers) > 0 && !m.allowedUsers[username] {
		return "", fmt.Errorf("user %q is not permitted to access this panel", username)
	}
	return m.issueToken(username)
}

// issueToken creates a signed JWT and persists the session in the DB.
func (m *Manager) issueToken(username string) (string, error) {
	jti, err := generateID()
	if err != nil {
		return "", fmt.Errorf("session id: %w", err)
	}
	now := time.Now()
	exp := now.Add(m.getSessionTTL())
	claims := Claims{
		Username:  username,
		JTI:       jti,
		IssuedAt:  now.Unix(),
		ExpiresAt: exp.Unix(),
	}
	header64 := base64.RawURLEncoding.EncodeToString([]byte(jwtHeader))
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	claims64 := base64.RawURLEncoding.EncodeToString(claimsJSON)
	sig := m.sign(header64 + "." + claims64)
	token := header64 + "." + claims64 + "." + sig

	// Persist session for revocation support
	if m.db != nil {
		m.db.Exec(
			`INSERT INTO webux_sessions (jti, username, expires_at) VALUES (?, ?, datetime(?, 'unixepoch'))`,
			jti, username, exp.Unix(),
		)
		// Prune expired sessions opportunistically
		m.db.Exec(`DELETE FROM webux_sessions WHERE expires_at < datetime('now')`)
	}

	return token, nil
}

func (m *Manager) sign(payload string) string {
	mac := hmac.New(sha256.New, m.jwtSecret)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// Verify validates a JWT token string and returns the claims.
// Also checks the session is still active in the DB (not revoked by logout).
func (m *Manager) Verify(token string) (*Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("invalid token format")
	}
	expected := m.sign(parts[0] + "." + parts[1])
	if !hmac.Equal([]byte(expected), []byte(parts[2])) {
		return nil, fmt.Errorf("invalid token signature")
	}
	claimsJSON, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, err
	}
	var claims Claims
	if err := json.Unmarshal(claimsJSON, &claims); err != nil {
		return nil, err
	}
	if time.Now().Unix() > claims.ExpiresAt {
		return nil, fmt.Errorf("token expired")
	}
	// Server-side revocation check — if a session was logged out, its JTI is gone
	if m.db != nil && claims.JTI != "" {
		var count int
		m.db.QueryRow(
			`SELECT COUNT(*) FROM webux_sessions WHERE jti = ? AND expires_at > datetime('now')`,
			claims.JTI,
		).Scan(&count)
		if count == 0 {
			return nil, fmt.Errorf("session revoked or expired")
		}
	}
	return &claims, nil
}

// RevokeSession deletes the session from the DB, invalidating the token immediately.
func (m *Manager) RevokeSession(token string) {
	if m.db == nil {
		return
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return
	}
	claimsJSON, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return
	}
	var claims Claims
	if err := json.Unmarshal(claimsJSON, &claims); err != nil || claims.JTI == "" {
		return
	}
	m.db.Exec(`DELETE FROM webux_sessions WHERE jti = ?`, claims.JTI)
}

// SetCookie writes the JWT as an HttpOnly, Secure cookie on the response.
func (m *Manager) SetCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(m.getSessionTTL().Seconds()),
	})
}

// ClearCookie removes the session cookie from the browser.
func (m *Manager) ClearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})
}

// TokenFromRequest extracts the JWT from cookie or Authorization header.
func (m *Manager) TokenFromRequest(r *http.Request) string {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		return cookie.Value
	}
	a := r.Header.Get("Authorization")
	if strings.HasPrefix(a, "Bearer ") {
		return strings.TrimPrefix(a, "Bearer ")
	}
	return ""
}

// getSessionTTL returns the current session duration, re-reading from the DB every
// 30 seconds so changes saved via the Settings UI take effect without a restart.
func (m *Manager) getSessionTTL() time.Duration {
	m.sessttlMu.RLock()
	if m.sessttlCache > 0 && time.Now().Before(m.sessttlExpiry) {
		v := m.sessttlCache
		m.sessttlMu.RUnlock()
		return v
	}
	m.sessttlMu.RUnlock()

	m.sessttlMu.Lock()
	defer m.sessttlMu.Unlock()
	if m.sessttlCache > 0 && time.Now().Before(m.sessttlExpiry) {
		return m.sessttlCache
	}

	ttl := m.sessttlDefault
	if m.db != nil {
		var s string
		if err := m.db.QueryRow(`SELECT value FROM webux_settings WHERE key = 'auth.session_timeout_hours'`).Scan(&s); err == nil && s != "" {
			if h, err := strconv.Atoi(s); err == nil && h > 0 {
				ttl = time.Duration(h) * time.Hour
			}
		}
	}
	m.sessttlCache = ttl
	m.sessttlExpiry = time.Now().Add(30 * time.Second)
	return ttl
}

// getRequireLocalLogin returns whether bypass-token Act-As users must have a
// local account, re-reading from the DB every 30 seconds.
func (m *Manager) getRequireLocalLogin() bool {
	m.reqLoginMu.RLock()
	if time.Now().Before(m.reqLoginExpiry) {
		v := m.reqLoginCache
		m.reqLoginMu.RUnlock()
		return v
	}
	m.reqLoginMu.RUnlock()

	m.reqLoginMu.Lock()
	defer m.reqLoginMu.Unlock()
	if time.Now().Before(m.reqLoginExpiry) {
		return m.reqLoginCache
	}

	v := m.reqLoginDefault
	if m.db != nil {
		var s string
		if err := m.db.QueryRow(`SELECT value FROM webux_settings WHERE key = 'auth.require_local_login'`).Scan(&s); err == nil && s != "" {
			if s == "false" || s == "0" {
				v = false
			} else if s == "true" || s == "1" {
				v = true
			}
		}
	}
	m.reqLoginCache = v
	m.reqLoginExpiry = time.Now().Add(30 * time.Second)
	return v
}

// getBypassToken returns the current bypass token, re-reading from the DB every
// 30 seconds so changes saved via the Settings UI take effect without a restart.
func (m *Manager) getBypassToken() string {
	m.tokenMu.RLock()
	if time.Now().Before(m.tokenExpiry) {
		t := m.tokenCache
		m.tokenMu.RUnlock()
		return t
	}
	m.tokenMu.RUnlock()

	m.tokenMu.Lock()
	defer m.tokenMu.Unlock()
	if time.Now().Before(m.tokenExpiry) {
		return m.tokenCache
	}

	token := m.bypassToken
	if m.db != nil {
		var dbToken string
		if err := m.db.QueryRow(
			`SELECT value FROM webux_settings WHERE key = 'auth.bypass_token'`,
		).Scan(&dbToken); err == nil && dbToken != "" {
			token = dbToken
		}
	}
	m.tokenCache = token
	m.tokenExpiry = time.Now().Add(30 * time.Second)
	return token
}

// Middleware returns an HTTP middleware that enforces authentication and emits audit logs.
func (m *Manager) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path

		if isPublicPath(path) {
			next.ServeHTTP(w, r)
			return
		}

		if !strings.HasPrefix(path, "/api/") && !strings.HasPrefix(path, "/ws") {
			next.ServeHTTP(w, r)
			return
		}

		// SSO bypass token — header only, constant-time comparison
		if bypassToken := m.getBypassToken(); bypassToken != "" {
			provided := r.Header.Get("X-Webux-Token")
			if subtle.ConstantTimeCompare([]byte(provided), []byte(bypassToken)) == 1 {
				ctx := WithBypass(r.Context())
				user := "sso"
				// A fleet manager holding the bypass token may act as one of its
				// operators (it could already sign them in with a handoff), so
				// the audit log, file ownership and terminal user are theirs.
				if actAs := r.Header.Get(ActAsHeader); actAs != "" {
					if err := m.checkActAs(actAs); err != nil {
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(http.StatusForbidden)
						json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
						return
					}
					user = actAs
				}
				token, err := m.issueToken(user)
				if err == nil {
					m.SetCookie(w, token)
					if user != "sso" {
						if claims, verr := m.Verify(token); verr == nil {
							ctx = context.WithValue(ctx, claimsContextKey, claims)
						}
						w.Header().Set(ActingAsHeader, user)
					}
				}
				if user != "sso" {
					slog.Info("audit",
						"user", user,
						"via", "bypass",
						"actor", actorFrom(r),
						"method", r.Method,
						"path", path,
						"ip", r.RemoteAddr,
					)
				}
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}
		}

		// JWT validation
		token := m.TokenFromRequest(r)
		if token == "" {
			redirectToLogin(w, r)
			return
		}
		claims, err := m.Verify(token)
		if err != nil {
			m.ClearCookie(w)
			redirectToLogin(w, r)
			return
		}

		// Allow-list check
		if len(m.allowedUsers) > 0 && !m.allowedUsers[claims.Username] {
			slog.Warn("audit: access denied — user not in allowed_users",
				"user", claims.Username, "ip", r.RemoteAddr, "path", path)
			http.Error(w, `{"error":"forbidden"}`, http.StatusForbidden)
			return
		}

		// Audit log — every authenticated API/WS request
		slog.Info("audit",
			"user", claims.Username,
			"method", r.Method,
			"path", path,
			"ip", r.RemoteAddr,
		)

		ctx := context.WithValue(r.Context(), claimsContextKey, claims)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// ActAsHeader names the operator a bypass-token caller acts for.
const ActAsHeader = "X-Webux-Act-As"

// ActingAsHeader is set on responses when ActAsHeader was honoured, so a
// caller can tell this Webux supports it.
const ActingAsHeader = "X-Webux-Acting-As"

func (m *Manager) checkActAs(user string) error {
	if !handoffUserRe.MatchString(user) {
		return fmt.Errorf("invalid %s user", ActAsHeader)
	}
	if user == "sso" {
		return fmt.Errorf("cannot act as %q", user)
	}
	if len(m.allowedUsers) > 0 && !m.allowedUsers[user] {
		return fmt.Errorf("user %q is not in this server's allowed_users", user)
	}
	if m.getRequireLocalLogin() {
		if _, err := osuser.Lookup(user); err != nil {
			return fmt.Errorf("user %q does not have local login access to this host (set require_local_login: false in settings to allow remote-only users)", user)
		}
	}
	return nil
}

func actorFrom(r *http.Request) string {
	a := r.Header.Get("X-Webux-Actor")
	if len(a) > 64 {
		a = a[:64]
	}
	return a
}

// GenerateSecret generates a cryptographically random 32-byte hex secret.
func GenerateSecret() string {
	b := make([]byte, 32)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func generateID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// BuildInfo returns a string describing the active auth backend.
func BuildInfo() string { return buildInfo() }

// PAMAvailable reports whether PAM support is compiled in.
func PAMAvailable() bool { return pamAvailable() }

// ── Helpers ───────────────────────────────────────────────────────────────

func isPublicPath(path string) bool {
	public := []string{
		"/auth/login",
		"/auth/logout",
		"/auth/bypass",
		"/auth/handoff",
		"/auth/whoami",
		"/assets/",
		"/favicon",
	}
	for _, p := range public {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

func redirectToLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
}
