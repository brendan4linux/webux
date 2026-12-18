package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBypassActAsMiddleware(t *testing.T) {
	m := NewManager(ManagerConfig{JWTSecret: []byte("0123456789abcdef0123456789abcdef"), BypassToken: "tok"})
	var seen string
	var bypass bool
	h := m.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c := ClaimsFromContext(r.Context()); c != nil {
			seen = c.Username
		}
		bypass = ViaBypass(r.Context())
	}))

	req := httptest.NewRequest("GET", "/api/services", nil)
	req.Header.Set("X-Webux-Token", "tok")
	req.Header.Set(ActAsHeader, "alice")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 || seen != "alice" || !bypass || rec.Header().Get(ActingAsHeader) != "alice" {
		t.Fatalf("act-as: code=%d seen=%q bypass=%v hdr=%q", rec.Code, seen, bypass, rec.Header().Get(ActingAsHeader))
	}

	// The cookie it hands back is a normal session for alice.
	var cookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookie {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("no session cookie")
	}
	if c, err := m.Verify(cookie.Value); err != nil || c.Username != "alice" {
		t.Fatalf("cookie: %v %+v", err, c)
	}

	// Without the token the header is meaningless.
	seen = ""
	req = httptest.NewRequest("GET", "/api/services", nil)
	req.Header.Set(ActAsHeader, "alice")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 401 || seen != "" {
		t.Fatalf("no token: code=%d seen=%q", rec.Code, seen)
	}

	// Invalid names are refused, not silently downgraded to "sso".
	req = httptest.NewRequest("GET", "/api/services", nil)
	req.Header.Set("X-Webux-Token", "tok")
	req.Header.Set(ActAsHeader, "sso")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("act as sso: code=%d", rec.Code)
	}
}
