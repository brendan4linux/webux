package auth_test

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brendan4linux/webux/internal/auth"
	"github.com/brendan4linux/webux/internal/db"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "webux.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(d); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func TestScopeAllows(t *testing.T) {
	cases := []struct {
		scope  auth.Scope
		method string
		path   string
		want   bool
	}{
		{auth.ScopeRead, "GET", "/api/system/info", true},
		{auth.ScopeRead, "GET", "/api/version", true},
		{auth.ScopeRead, "GET", "/ws", true},
		{auth.ScopeRead, "GET", "/api/health/checks", true},
		{auth.ScopeRead, "POST", "/api/services/nginx/action", false},
		{auth.ScopeRead, "GET", "/api/files/read", false},
		{auth.ScopeRead, "GET", "/api/databases", false},
		{auth.ScopeRead, "GET", "/api/settings/auth", false},
		{auth.ScopeRead, "GET", "/api/tokens", false},
		{auth.ScopeRead, "GET", "/ws/terminal", false},
		{auth.ScopeRead, "GET", "/api/x/../files/read", false},
		{auth.ScopeRead, "GET", "/api//files/read", false},
		{auth.ScopeRead, "GET", "/api/filesystem", true}, // prefix match is per segment

		{auth.ScopeAction, "POST", "/api/services/nginx/action", true},
		{auth.ScopeAction, "POST", "/api/containers/abc123/action", true},
		{auth.ScopeAction, "POST", "/api/packages/upgrade", true},
		{auth.ScopeAction, "POST", "/api/users/bob/lock", true},
		{auth.ScopeAction, "POST", "/api/services//action", false},
		{auth.ScopeAction, "PUT", "/api/health/checks", false},
		{auth.ScopeAction, "POST", "/api/cron", false},
		{auth.ScopeAction, "POST", "/api/ansible/run", false},
		{auth.ScopeAction, "POST", "/api/packages/install", false},
		{auth.ScopeAction, "PUT", "/api/files/write", false},
		{auth.ScopeAction, "POST", "/api/tokens", false},

		{auth.ScopeAdmin, "PUT", "/api/health/checks", true},
		{auth.ScopeAdmin, "GET", "/api/files/read", true},
		{auth.ScopeAdmin, "POST", "/api/tokens", false},
		{auth.ScopeAdmin, "PUT", "/api/settings/auth", false},
		{auth.ScopeAdmin, "GET", "/ws/terminal", false},
		{auth.ScopeAdmin, "PUT", "/api/terminal/settings", false},

		{auth.Scope("bogus"), "GET", "/api/system/info", false},
	}
	for _, c := range cases {
		r := httptest.NewRequest(c.method, "https://x"+c.path, nil)
		if got := auth.ScopeAllows(c.scope, c.method, r); got != c.want {
			t.Errorf("%s %s %s = %v, want %v", c.scope, c.method, c.path, got, c.want)
		}
	}
	// Escaped path segments are checked too.
	r := httptest.NewRequest("GET", "https://x/api/fil%65s/read", nil)
	if auth.ScopeAllows(auth.ScopeRead, "GET", r) {
		t.Error("escaped /api/files path was allowed")
	}
}

func TestTokenLifecycle(t *testing.T) {
	d := testDB(t)
	s := auth.NewTokenStore(d)

	if _, _, err := s.Create("bad name!", auth.ScopeRead, "root", 0); err == nil {
		t.Fatal("expected invalid name error")
	}
	if _, _, err := s.Create("vanguard", auth.Scope("root"), "root", 0); err == nil {
		t.Fatal("expected invalid scope error")
	}

	info, plain, err := s.Create("vanguard", auth.ScopeRead, "root", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(plain, auth.TokenPrefix+info.ID+"_") {
		t.Fatalf("unexpected token format %q", plain)
	}

	// Plaintext is never stored.
	var n int
	d.QueryRow(`SELECT COUNT(*) FROM webux_api_tokens WHERE token_hash = ? OR token_hash LIKE ?`, plain, "%"+plain[17:]+"%").Scan(&n)
	if n != 0 {
		t.Fatal("plaintext token found in database")
	}

	got, err := s.Authenticate(plain, "10.0.0.5")
	if err != nil || got.Name != "vanguard" || got.Scope != auth.ScopeRead {
		t.Fatalf("authenticate: %v %+v", err, got)
	}

	// Wrong secret with the right id fails.
	if _, err := s.Authenticate(plain[:len(plain)-2]+"xx", ""); err == nil {
		t.Fatal("tampered token accepted")
	}
	for _, bad := range []string{"", "wxt_", "wxt_zzzzzzzzzzzz_abc", "nottoken"} {
		if _, err := s.Authenticate(bad, ""); err == nil {
			t.Fatalf("malformed token %q accepted", bad)
		}
	}

	list, err := s.List()
	if err != nil || len(list) != 1 || list[0].LastUsedAt == nil || list[0].LastUsedIP != "10.0.0.5" {
		t.Fatalf("list: %v %+v", err, list)
	}

	if err := s.Revoke(info.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(plain, ""); err == nil {
		t.Fatal("revoked token accepted")
	}
	if err := s.Revoke(info.ID); err != auth.ErrTokenNotFound {
		t.Fatalf("second revoke: %v", err)
	}
}

func TestTokenExpiry(t *testing.T) {
	d := testDB(t)
	s := auth.NewTokenStore(d)
	info, plain, err := s.Create("short", auth.ScopeRead, "root", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(plain, ""); err != nil {
		t.Fatal(err)
	}
	d.Exec(`UPDATE webux_api_tokens SET expires_at = datetime('now', '-1 minute') WHERE id = ?`, info.ID)
	if _, err := s.Authenticate(plain, ""); err == nil {
		t.Fatal("expired token accepted")
	}
}

func TestMiddlewareServiceToken(t *testing.T) {
	d := testDB(t)
	m := auth.NewManager(auth.ManagerConfig{JWTSecret: []byte("k"), DB: d})
	_, readTok, _ := m.Tokens().Create("vanguard", auth.ScopeRead, "root", 0)
	_, actTok, _ := m.Tokens().Create("vanguard-ops", auth.ScopeAction, "root", 0)

	var seen *auth.Claims
	h := m.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = auth.ClaimsFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	}))
	do := func(method, path, tok, header string) *httptest.ResponseRecorder {
		seen = nil
		r := httptest.NewRequest(method, "https://x"+path, nil)
		if header == "bearer" {
			r.Header.Set("Authorization", "Bearer "+tok)
		} else {
			r.Header.Set("X-Webux-Token", tok)
		}
		r.Header.Set(auth.ActorHeader, "alice@ops\n injected=1")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}

	for i := 0; i < 5; i++ {
		if rec := do("GET", "/api/system/info", readTok, "bearer"); rec.Code != 200 {
			t.Fatalf("read GET: %d", rec.Code)
		}
	}
	if seen == nil || !seen.IsServiceToken() || seen.Username != "token:vanguard" || seen.Actor != "alice@opsinjected1" {
		t.Fatalf("claims: %+v", seen)
	}
	if rec := do("GET", "/api/system/info", readTok, "x-webux-token"); rec.Code != 200 {
		t.Fatalf("X-Webux-Token header: %d", rec.Code)
	}
	if rec := do("POST", "/api/services/nginx/action", readTok, "bearer"); rec.Code != 403 {
		t.Fatalf("read POST: %d", rec.Code)
	}
	if rec := do("POST", "/api/services/nginx/action", actTok, "bearer"); rec.Code != 200 {
		t.Fatalf("action POST: %d", rec.Code)
	}
	if rec := do("GET", "/api/tokens", actTok, "bearer"); rec.Code != 403 {
		t.Fatalf("token admin via token: %d", rec.Code)
	}
	if rec := do("GET", "/api/system/info", readTok+"x", "bearer"); rec.Code != 401 {
		t.Fatalf("bad token: %d", rec.Code)
	}

	// No session rows and no cookies for token requests.
	var sessions int
	d.QueryRow(`SELECT COUNT(*) FROM webux_sessions`).Scan(&sessions)
	if sessions != 0 {
		t.Fatalf("service token requests created %d session rows", sessions)
	}
	rec := do("GET", "/api/system/info", readTok, "bearer")
	if len(rec.Result().Cookies()) != 0 {
		t.Fatal("service token request set a cookie")
	}
}
