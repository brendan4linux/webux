package auth

// Scoped service tokens for machine clients such as Webux Vanguard.
//
// A service token looks like:  wxt_<12 hex id>_<43 char base64url secret>
// It is sent as "Authorization: Bearer <token>" (or the legacy X-Webux-Token
// header). Only a SHA-256 hash of the token is stored; the plaintext is
// returned once, at creation. Token requests never mint a JWT or insert a
// webux_sessions row. Each request is audit-logged with the token's name and,
// optionally, the human operator named in the X-Webux-Actor header.

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
)

// TokenPrefix marks a string as a Webux service token.
const TokenPrefix = "wxt_"

// ActorHeader lets a token-authenticated client name the human operator on
// whose behalf a request is made. It is recorded in the audit log only.
const ActorHeader = "X-Webux-Actor"

const (
	tokenIDBytes     = 6  // 12 hex chars
	tokenSecretBytes = 32 // 43 base64url chars
	lastUsedInterval = time.Minute
)

// Scope controls what a service token may do.
type Scope string

const (
	// ScopeRead allows GET/HEAD on the API and the /ws event stream, except
	// sensitive endpoints (file contents, databases, AI, settings, terminal).
	ScopeRead Scope = "read"
	// ScopeAction adds a fixed list of operational actions: service and
	// container actions, package upgrades, Puppet runs, hardening/performance
	// refresh, and user lock/unlock.
	ScopeAction Scope = "action"
	// ScopeAdmin allows every API route except token management, settings and
	// the terminal. It is root-equivalent: health checks, cron, files and
	// Ansible can all run arbitrary commands.
	ScopeAdmin Scope = "admin"
)

// ValidScope reports whether s names a known scope.
func ValidScope(s string) bool {
	switch Scope(s) {
	case ScopeRead, ScopeAction, ScopeAdmin:
		return true
	}
	return false
}

// Routes no service token may ever reach, whatever its scope.
var tokenNeverPaths = []string{
	"/api/tokens",
	"/api/settings",
	"/api/terminal",
	"/ws/terminal",
}

// Routes a read-scoped (or action-scoped) token may not GET, because their
// responses expose secrets or arbitrary file contents.
var tokenSensitiveReadPaths = []string{
	"/api/files",
	"/api/databases",
	"/api/ai",
}

// Non-GET routes the action scope adds. "*" matches exactly one path segment.
var actionScopeRoutes = []struct{ method, pattern string }{
	{"POST", "/api/services/*/action"},
	{"POST", "/api/containers/*/action"},
	{"POST", "/api/packages/upgrade"},
	{"POST", "/api/packages/update-cache"},
	{"POST", "/api/packages/flatpak/update"},
	{"POST", "/api/puppet/run"},
	{"POST", "/api/puppet/enable"},
	{"POST", "/api/puppet/disable"},
	{"POST", "/api/hardening/refresh"},
	{"POST", "/api/performance/refresh"},
	{"POST", "/api/users/*/lock"},
	{"POST", "/api/users/*/unlock"},
}

func underPrefix(p, prefix string) bool {
	return p == prefix || strings.HasPrefix(p, prefix+"/")
}

func matchPattern(p, pattern string) bool {
	ps := strings.Split(strings.Trim(p, "/"), "/")
	qs := strings.Split(strings.Trim(pattern, "/"), "/")
	if len(ps) != len(qs) {
		return false
	}
	for i := range qs {
		if qs[i] == "*" {
			if ps[i] == "" {
				return false
			}
			continue
		}
		if ps[i] != qs[i] {
			return false
		}
	}
	return true
}

// ScopeAllows reports whether a token with the given scope may call method on
// the request path. Both the decoded path and the raw (escaped) path are
// checked, after cleaning, so encoding tricks cannot slip past a deny rule.
func ScopeAllows(scope Scope, method string, r *http.Request) bool {
	paths := []string{r.URL.Path}
	if r.URL.RawPath != "" {
		paths = append(paths, r.URL.RawPath)
	}
	for _, p := range paths {
		if !scopeAllowsPath(scope, method, path.Clean("/"+p)) {
			return false
		}
	}
	return true
}

func scopeAllowsPath(scope Scope, method, p string) bool {
	for _, deny := range tokenNeverPaths {
		if underPrefix(p, deny) {
			return false
		}
	}
	if scope == ScopeAdmin {
		return true
	}
	if scope != ScopeRead && scope != ScopeAction {
		return false
	}
	if method == http.MethodGet || method == http.MethodHead {
		for _, deny := range tokenSensitiveReadPaths {
			if underPrefix(p, deny) {
				return false
			}
		}
		return true
	}
	if scope == ScopeAction {
		for _, rt := range actionScopeRoutes {
			if method == rt.method && matchPattern(p, rt.pattern) {
				return true
			}
		}
	}
	return false
}

// ServiceToken is the stored (non-secret) view of a token.
type ServiceToken struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Scope      Scope      `json:"scope"`
	CreatedBy  string     `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	LastUsedIP string     `json:"last_used_ip"`
	RevokedAt  *time.Time `json:"revoked_at"`
}

// Errors returned by TokenStore.
var (
	ErrTokenInvalid  = errors.New("invalid service token")
	ErrTokenNotFound = errors.New("token not found")
)

var tokenNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ValidTokenName reports whether name is usable as a token name. Names appear
// in audit logs, so they are restricted to a safe character set.
func ValidTokenName(name string) bool { return tokenNameRe.MatchString(name) }

// TokenStore persists service tokens in SQLite.
type TokenStore struct {
	db *sql.DB

	mu       sync.Mutex
	lastSeen map[string]time.Time // id -> last time last_used_at was written
}

// NewTokenStore returns a store backed by db (migration 013 must be applied).
func NewTokenStore(db *sql.DB) *TokenStore {
	return &TokenStore{db: db, lastSeen: map[string]time.Time{}}
}

func hashToken(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

// parseToken splits a token into its id, or returns false if malformed.
func parseToken(tok string) (string, bool) {
	if !strings.HasPrefix(tok, TokenPrefix) {
		return "", false
	}
	rest := tok[len(TokenPrefix):]
	idLen := tokenIDBytes * 2
	if len(rest) < idLen+2 || rest[idLen] != '_' {
		return "", false
	}
	id := rest[:idLen]
	if _, err := hex.DecodeString(id); err != nil {
		return "", false
	}
	return id, true
}

// Create makes a new token and returns its record and the plaintext, which is
// never stored and cannot be retrieved again. ttl of 0 means no expiry.
func (s *TokenStore) Create(name string, scope Scope, createdBy string, ttl time.Duration) (*ServiceToken, string, error) {
	if !ValidTokenName(name) {
		return nil, "", fmt.Errorf("name must be 1-64 characters: letters, digits, '.', '_' or '-'")
	}
	if !ValidScope(string(scope)) {
		return nil, "", fmt.Errorf("scope must be read, action or admin")
	}
	idb := make([]byte, tokenIDBytes)
	secret := make([]byte, tokenSecretBytes)
	if _, err := rand.Read(idb); err != nil {
		return nil, "", err
	}
	if _, err := rand.Read(secret); err != nil {
		return nil, "", err
	}
	id := hex.EncodeToString(idb)
	plain := TokenPrefix + id + "_" + base64.RawURLEncoding.EncodeToString(secret)

	now := time.Now().UTC().Truncate(time.Second)
	t := &ServiceToken{ID: id, Name: name, Scope: scope, CreatedBy: createdBy, CreatedAt: now}
	var expires any
	if ttl > 0 {
		e := now.Add(ttl)
		t.ExpiresAt = &e
		expires = e.Unix()
	}
	_, err := s.db.Exec(`INSERT INTO webux_api_tokens (id, name, scope, token_hash, created_by, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, datetime(?, 'unixepoch'), CASE WHEN ? IS NULL THEN NULL ELSE datetime(?, 'unixepoch') END)`,
		id, name, string(scope), hashToken(plain), createdBy, now.Unix(), expires, expires)
	if err != nil {
		return nil, "", fmt.Errorf("store token: %w", err)
	}
	return t, plain, nil
}

const tokenCols = `id, name, scope, created_by, created_at, expires_at, last_used_at, last_used_ip, revoked_at`

func scanToken(sc interface{ Scan(...any) error }) (*ServiceToken, error) {
	var t ServiceToken
	var scope, created string
	var expires, lastUsed, revoked sql.NullString
	if err := sc.Scan(&t.ID, &t.Name, &scope, &t.CreatedBy, &created, &expires, &lastUsed, &t.LastUsedIP, &revoked); err != nil {
		return nil, err
	}
	t.Scope = Scope(scope)
	t.CreatedAt = parseSQLiteTime(created)
	t.ExpiresAt = nullTime(expires)
	t.LastUsedAt = nullTime(lastUsed)
	t.RevokedAt = nullTime(revoked)
	return &t, nil
}

func parseSQLiteTime(s string) time.Time {
	for _, layout := range []string{"2006-01-02 15:04:05", time.RFC3339, "2006-01-02T15:04:05Z"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func nullTime(ns sql.NullString) *time.Time {
	if !ns.Valid || ns.String == "" {
		return nil
	}
	t := parseSQLiteTime(ns.String)
	return &t
}

// List returns all tokens, newest first. Secrets are never included.
func (s *TokenStore) List() ([]ServiceToken, error) {
	rows, err := s.db.Query(`SELECT ` + tokenCols + ` FROM webux_api_tokens ORDER BY created_at DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ServiceToken{}
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// Revoke marks a token revoked. Revoked tokens stop working immediately.
func (s *TokenStore) Revoke(id string) error {
	res, err := s.db.Exec(`UPDATE webux_api_tokens SET revoked_at = datetime('now') WHERE id = ? AND revoked_at IS NULL`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrTokenNotFound
	}
	return nil
}

// Authenticate checks a presented token and returns its record. It never
// creates a session; last_used_at is written at most once a minute per token.
func (s *TokenStore) Authenticate(tok, remoteIP string) (*ServiceToken, error) {
	id, ok := parseToken(tok)
	if !ok {
		return nil, ErrTokenInvalid
	}
	var hash string
	row := s.db.QueryRow(`SELECT `+tokenCols+`, token_hash FROM webux_api_tokens
		WHERE id = ? AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > datetime('now'))`, id)
	t, err := scanToken(scanWithExtra{row, &hash})
	if err != nil {
		// Burn a comparison so missing ids cost about the same as bad secrets.
		subtle.ConstantTimeCompare([]byte(hashToken(tok)), []byte(strings.Repeat("0", 64)))
		return nil, ErrTokenInvalid
	}
	if subtle.ConstantTimeCompare([]byte(hashToken(tok)), []byte(hash)) != 1 {
		return nil, ErrTokenInvalid
	}
	s.touch(id, remoteIP)
	return t, nil
}

// scanWithExtra appends one destination to a scanToken call.
type scanWithExtra struct {
	row   *sql.Row
	extra any
}

func (s scanWithExtra) Scan(dest ...any) error { return s.row.Scan(append(dest, s.extra)...) }

func (s *TokenStore) touch(id, ip string) {
	if host, _, err := net.SplitHostPort(ip); err == nil {
		ip = host
	}
	now := time.Now()
	s.mu.Lock()
	if last, ok := s.lastSeen[id]; ok && now.Sub(last) < lastUsedInterval {
		s.mu.Unlock()
		return
	}
	s.lastSeen[id] = now
	s.mu.Unlock()
	s.db.Exec(`UPDATE webux_api_tokens SET last_used_at = datetime('now'), last_used_ip = ? WHERE id = ?`, ip, id)
}

var actorRe = regexp.MustCompile(`[^A-Za-z0-9@._+-]`)

// sanitizeActor makes an operator name safe to put in a log line.
func sanitizeActor(a string) string {
	a = actorRe.ReplaceAllString(strings.TrimSpace(a), "")
	if len(a) > 64 {
		a = a[:64]
	}
	return a
}
