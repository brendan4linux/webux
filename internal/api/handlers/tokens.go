package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/brendan4linux/webux/internal/auth"
)

// TokensHandler manages scoped service tokens. Service tokens themselves can
// never reach these routes (see auth.ScopeAllows); only logged-in users and
// the SSO bypass token can.
type TokensHandler struct {
	store *auth.TokenStore
}

func NewTokensHandler(store *auth.TokenStore) *TokensHandler {
	return &TokensHandler{store: store}
}

func (h *TokensHandler) available(w http.ResponseWriter) bool {
	if h.store == nil {
		http.Error(w, `{"error":"service tokens unavailable"}`, http.StatusServiceUnavailable)
		return false
	}
	return true
}

// List handles GET /api/tokens. Secrets are never returned.
func (h *TokensHandler) List(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	tokens, err := h.store.List()
	if err != nil {
		http.Error(w, `{"error":"could not list tokens"}`, http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]interface{}{"tokens": tokens})
}

// Create handles POST /api/tokens.
// Body: {"name":"vanguard","scope":"read|action|admin","expires_in_days":90}
// The response holds the plaintext token; it is shown once and never again.
func (h *TokensHandler) Create(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	var body struct {
		Name          string `json:"name"`
		Scope         string `json:"scope"`
		ExpiresInDays int    `json:"expires_in_days"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	if body.ExpiresInDays < 0 || body.ExpiresInDays > 3650 {
		http.Error(w, `{"error":"expires_in_days must be between 0 (never) and 3650"}`, http.StatusBadRequest)
		return
	}
	createdBy := "unknown"
	if c := auth.ClaimsFromContext(r.Context()); c != nil {
		createdBy = c.Username
	} else if r.Header.Get("X-Webux-Token") != "" {
		createdBy = "sso"
	}
	t, plain, err := h.store.Create(body.Name, auth.Scope(body.Scope), createdBy,
		time.Duration(body.ExpiresInDays)*24*time.Hour)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]interface{}{"token": plain, "info": t})
}

// Revoke handles DELETE /api/tokens/{id}.
func (h *TokensHandler) Revoke(w http.ResponseWriter, r *http.Request) {
	if !h.available(w) {
		return
	}
	err := h.store.Revoke(chi.URLParam(r, "id"))
	if errors.Is(err, auth.ErrTokenNotFound) {
		http.Error(w, `{"error":"token not found or already revoked"}`, http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, `{"error":"could not revoke token"}`, http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]interface{}{"ok": true})
}
