package auth_test

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/brendan4linux/webux/internal/auth"
)

const fleetToken = "fleet-fleet-fleet-fleet-fleet-fleet-0001"

func TestNormalizeBypassToken(t *testing.T) {
	sum := sha256.Sum256([]byte(fleetToken))
	want := "sha256:" + hex.EncodeToString(sum[:])
	if got, err := auth.NormalizeBypassToken(fleetToken); err != nil || got != want {
		t.Fatalf("plaintext: %q %v", got, err)
	}
	upper := "SHA256:" + hex.EncodeToString(sum[:])
	if got, err := auth.NormalizeBypassToken(upper); err != nil || got != want {
		t.Fatalf("prehashed: %q %v", got, err)
	}
	for _, bad := range []string{"sha256:abc", "sha256:" + string(make([]byte, 64)), "wxt_abc"} {
		if _, err := auth.NormalizeBypassToken(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
	if got, _ := auth.NormalizeBypassToken(""); got != "" {
		t.Fatal("empty should stay empty")
	}
}

func TestBypassMiddleware(t *testing.T) {
	d := testDB(t)
	sum := sha256.Sum256([]byte(fleetToken))
	m := auth.NewManager(auth.ManagerConfig{
		JWTSecret:   []byte("k"),
		DB:          d,
		BypassToken: "sha256:" + hex.EncodeToString(sum[:]), // pre-hashed, as a fleet config would hold it
	})
	var seen *auth.Claims
	h := m.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = auth.ClaimsFromContext(r.Context())
	}))
	do := func(method, path, tok string, browser bool, cookie *http.Cookie) *httptest.ResponseRecorder {
		seen = nil
		r := httptest.NewRequest(method, "https://x"+path, nil)
		r.Header.Set("X-Webux-Token", tok)
		r.Header.Set(auth.ActorHeader, "alice")
		if browser {
			r.Header.Set("Sec-Fetch-Mode", "cors")
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	sessions := func() int {
		var n int
		d.QueryRow(`SELECT COUNT(*) FROM webux_sessions`).Scan(&n)
		return n
	}

	// Machine client: full access, no sessions, no cookies.
	for i := 0; i < 5; i++ {
		rec := do("POST", "/api/cron", fleetToken, false, nil)
		if rec.Code != 200 || len(rec.Result().Cookies()) != 0 {
			t.Fatalf("machine bypass: %d cookies=%d", rec.Code, len(rec.Result().Cookies()))
		}
	}
	if seen == nil || seen.Username != "sso" || seen.Actor != "alice" {
		t.Fatalf("claims: %+v", seen)
	}
	if n := sessions(); n != 0 {
		t.Fatalf("machine bypass created %d sessions", n)
	}
	if rec := do("GET", "/api/system/info", "wrong-wrong-wrong-wrong-wrong-wrong-wrong", false, nil); rec.Code != 401 {
		t.Fatalf("wrong token: %d", rec.Code)
	}

	// Browser behind SSO proxy: one session, reused while its cookie is valid.
	rec := do("GET", "/api/system/info", fleetToken, true, nil)
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || sessions() != 1 {
		t.Fatalf("browser bypass: cookies=%d sessions=%d", len(cookies), sessions())
	}
	for i := 0; i < 3; i++ {
		if rec := do("GET", "/api/system/info", fleetToken, true, cookies[0]); len(rec.Result().Cookies()) != 0 {
			t.Fatal("browser with valid cookie got a new one")
		}
	}
	if n := sessions(); n != 1 {
		t.Fatalf("browser sessions = %d, want 1", n)
	}

	// Scope applies live.
	if err := m.SetBypass(fleetToken, "read"); err != nil {
		t.Fatal(err)
	}
	if rec := do("POST", "/api/services/nginx/action", fleetToken, false, nil); rec.Code != 403 {
		t.Fatalf("read-scoped bypass POST: %d", rec.Code)
	}
	if rec := do("GET", "/api/system/info", fleetToken, false, nil); rec.Code != 200 {
		t.Fatalf("read-scoped bypass GET: %d", rec.Code)
	}
	if err := m.SetBypass(fleetToken, "action"); err != nil {
		t.Fatal(err)
	}
	if rec := do("POST", "/api/services/nginx/action", fleetToken, false, nil); rec.Code != 200 {
		t.Fatalf("action-scoped bypass POST: %d", rec.Code)
	}
	if rec := do("PUT", "/api/settings/auth", fleetToken, false, nil); rec.Code != 403 {
		t.Fatalf("action-scoped bypass settings: %d", rec.Code)
	}
	if err := m.SetBypass(fleetToken, "bogus"); err == nil {
		t.Fatal("bogus scope accepted")
	}

	// Disable.
	m.SetBypass("", "")
	if rec := do("GET", "/api/system/info", fleetToken, false, nil); rec.Code != 401 {
		t.Fatalf("disabled bypass: %d", rec.Code)
	}
}
