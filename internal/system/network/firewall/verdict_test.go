package firewall

import "testing"

func TestVerdict(t *testing.T) {
	for in, want := range map[string]string{"": "accept", "allow": "accept", "ALLOW": "accept", "deny": "drop", "reject": "reject", "accept": "accept"} {
		if got := verdict(in); got != want {
			t.Errorf("verdict(%q) = %q, want %q", in, got, want)
		}
	}
}
