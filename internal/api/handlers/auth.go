package handlers

import (
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/brendan4linux/webux/internal/auth"
)

// loginBucket tracks failed login attempts per IP.
type loginBucket struct {
	failures int
	resetAt  time.Time
}

var (
	loginMu      sync.Mutex
	loginBuckets = map[string]*loginBucket{}
)

const (
	loginMaxFailures = 10
	loginWindow      = 15 * time.Minute
)

func loginRateLimited(r *http.Request) bool {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	if ip == "" {
		ip = r.RemoteAddr
	}
	loginMu.Lock()
	defer loginMu.Unlock()
	b := loginBuckets[ip]
	now := time.Now()
	if b == nil || now.After(b.resetAt) {
		loginBuckets[ip] = &loginBucket{failures: 0, resetAt: now.Add(loginWindow)}
		b = loginBuckets[ip]
	}
	return b.failures >= loginMaxFailures
}

func loginRecordFailure(r *http.Request) {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	if ip == "" {
		ip = r.RemoteAddr
	}
	loginMu.Lock()
	defer loginMu.Unlock()
	if b := loginBuckets[ip]; b != nil {
		b.failures++
	}
}

type AuthHandler struct {
	mgr *auth.Manager
}

func NewAuthHandler(mgr *auth.Manager) *AuthHandler {
	return &AuthHandler{mgr: mgr}
}

// Login handles POST /auth/login
// Body: {"username":"root","password":"..."}
func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	if loginRateLimited(r) {
		http.Error(w, `{"error":"too many login attempts, try again later"}`, http.StatusTooManyRequests)
		return
	}

	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Username == "" {
		http.Error(w, `{"error":"username and password required"}`, http.StatusBadRequest)
		return
	}

	token, err := h.mgr.Login(body.Username, body.Password)
	if err != nil {
		loginRecordFailure(r)
		// Generic error — don't reveal whether user exists
		http.Error(w, `{"error":"invalid credentials"}`, http.StatusUnauthorized)
		return
	}

	h.mgr.SetCookie(w, token)
	writeJSON(w, map[string]interface{}{
		"ok":       true,
		"username": body.Username,
	})
}

// Logout handles POST /auth/logout
func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	// Revoke the session server-side before clearing the cookie
	if token := h.mgr.TokenFromRequest(r); token != "" {
		h.mgr.RevokeSession(token)
	}
	h.mgr.ClearCookie(w)
	writeJSON(w, map[string]interface{}{"ok": true})
}

// WhoAmI handles GET /auth/whoami — returns current user info
func (h *AuthHandler) WhoAmI(w http.ResponseWriter, r *http.Request) {
	token := h.mgr.TokenFromRequest(r)
	if token == "" {
		http.Error(w, `{"error":"not authenticated"}`, http.StatusUnauthorized)
		return
	}
	claims, err := h.mgr.Verify(token)
	if err != nil {
		http.Error(w, `{"error":"invalid session"}`, http.StatusUnauthorized)
		return
	}
	writeJSON(w, map[string]interface{}{
		"username":      claims.Username,
		"pam_available": auth.PAMAvailable(),
		"auth_backend":  auth.BuildInfo(),
	})
}

// IssueHandoff handles POST /api/auth/handoff — a fleet manager authenticated
// with the SSO bypass token asks for a one-time sign-in link for one of its
// operators. Body: {"username":"alice","next":"#/files?path=/etc"} (next is
// optional: the hash route to land on). Returns {"code","path","expires_in"}.
func (h *AuthHandler) IssueHandoff(w http.ResponseWriter, r *http.Request) {
	if !auth.ViaBypass(r.Context()) {
		http.Error(w, `{"error":"sign-in handoff needs the SSO bypass token"}`, http.StatusForbidden)
		return
	}
	var body struct {
		Username string `json:"username"`
		Next     string `json:"next"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil || body.Username == "" {
		http.Error(w, `{"error":"username required"}`, http.StatusBadRequest)
		return
	}
	actor := r.Header.Get("X-Webux-Actor")
	if len(actor) > 64 {
		actor = actor[:64]
	}
	code, err := h.mgr.IssueHandoffTo(body.Username, actor, body.Next)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	slog.Info("audit: sign-in handoff issued", "user", body.Username, "actor", actor, "next", body.Next, "ip", r.RemoteAddr)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, map[string]interface{}{
		"code":       code,
		"path":       "/auth/handoff?code=" + code,
		"expires_in": int(auth.HandoffTTL.Seconds()),
	})
}

// RedeemHandoff handles GET /auth/handoff?code=… in the operator's browser:
// it consumes the code, sets the session cookie and redirects to the dashboard.
func (h *AuthHandler) RedeemHandoff(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if loginRateLimited(r) {
		http.Error(w, "Too many attempts, try again later.", http.StatusTooManyRequests)
		return
	}
	token, user, actor, next, err := h.mgr.RedeemHandoffNext(r.URL.Query().Get("code"))
	if err != nil {
		loginRecordFailure(r)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `<!doctype html><meta charset="utf-8"><title>Webux</title>`+
			`<body style="font-family:system-ui;background:#0a0d14;color:#dde4f5;padding:3rem">`+
			`<h2>This sign-in link is invalid or has expired.</h2>`+
			`<p>Links work once, for 60 seconds. Use Connect again, or <a style="color:#2ed898" href="/">sign in</a>.</p>`)
		return
	}
	slog.Info("audit: signed in via handoff", "user", user, "actor", actor, "ip", r.RemoteAddr)
	h.mgr.SetCookie(w, token)
	// next was validated as an in-app hash route when the code was minted.
	http.Redirect(w, r, "/"+next, http.StatusSeeOther)
}
