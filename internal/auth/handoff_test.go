package auth

import (
	"testing"
	"time"
)

func TestHandoffSingleUseAndExpiry(t *testing.T) {
	m := NewManager(ManagerConfig{JWTSecret: []byte("0123456789abcdef0123456789abcdef")})
	code, err := m.IssueHandoff("alice", "vanguard")
	if err != nil {
		t.Fatal(err)
	}
	tok, user, actor, err := m.RedeemHandoff(code)
	if err != nil || user != "alice" || actor != "vanguard" {
		t.Fatalf("redeem: %v %q %q", err, user, actor)
	}
	if c, err := m.Verify(tok); err != nil || c.Username != "alice" {
		t.Fatalf("token: %v %+v", err, c)
	}
	if _, _, _, err := m.RedeemHandoff(code); err != ErrHandoffInvalid {
		t.Fatalf("second use: %v", err)
	}

	code, _ = m.IssueHandoff("bob", "")
	m.handoffs.mu.Lock()
	for k, e := range m.handoffs.pending {
		e.expires = time.Now().Add(-time.Second)
		m.handoffs.pending[k] = e
	}
	m.handoffs.mu.Unlock()
	if _, _, _, err := m.RedeemHandoff(code); err != ErrHandoffInvalid {
		t.Fatalf("expired: %v", err)
	}
	if _, _, _, err := m.RedeemHandoff("nope"); err != ErrHandoffInvalid {
		t.Fatalf("garbage: %v", err)
	}
}

func TestHandoffRejects(t *testing.T) {
	m := NewManager(ManagerConfig{JWTSecret: []byte("k"), AllowedUsers: []string{"alice"}})
	for _, u := range []string{"", "sso", "bob", "../x", "a b"} {
		if _, err := m.IssueHandoff(u, ""); err == nil {
			t.Errorf("IssueHandoff(%q) should fail", u)
		}
	}
	if _, err := m.IssueHandoff("alice", ""); err != nil {
		t.Errorf("alice: %v", err)
	}
}
