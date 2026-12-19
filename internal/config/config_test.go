package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// write drops body into a temp config file and returns its path.
func write(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestLoadListenAddrAndLogLevel(t *testing.T) {
	tests := []struct {
		name     string
		yaml     string
		wantAddr string
		wantLog  string
	}{
		{
			name:     "nested server block is honoured",
			yaml:     "server:\n  host: \"0.0.0.0\"\n  port: 8989\n",
			wantAddr: "0.0.0.0:8989",
			wantLog:  "info",
		},
		{
			name:     "flat listen_addr still works",
			yaml:     "listen_addr: \"127.0.0.1:9000\"\n",
			wantAddr: "127.0.0.1:9000",
			wantLog:  "info",
		},
		{
			name:     "nested server wins over flat listen_addr",
			yaml:     "listen_addr: \":9000\"\nserver:\n  host: \"10.0.0.5\"\n  port: 7000\n",
			wantAddr: "10.0.0.5:7000",
			wantLog:  "info",
		},
		{
			name:     "port without host binds all interfaces",
			yaml:     "server:\n  port: 9090\n",
			wantAddr: ":9090",
			wantLog:  "info",
		},
		{
			name:     "host without port keeps the listen_addr port",
			yaml:     "listen_addr: \":9000\"\nserver:\n  host: \"127.0.0.1\"\n",
			wantAddr: "127.0.0.1:9000",
			wantLog:  "info",
		},
		{
			name:     "host without port falls back to the default port",
			yaml:     "server:\n  host: \"127.0.0.1\"\n",
			wantAddr: "127.0.0.1:8989",
			wantLog:  "info",
		},
		{
			name:     "ipv6 host is bracketed",
			yaml:     "server:\n  host: \"::1\"\n  port: 9090\n",
			wantAddr: "[::1]:9090",
			wantLog:  "info",
		},
		{
			name:     "nested log block is honoured",
			yaml:     "log:\n  level: \"debug\"\n",
			wantAddr: defaultListenAddr,
			wantLog:  "debug",
		},
		{
			name:     "flat log_level still works",
			yaml:     "log_level: \"warn\"\n",
			wantAddr: defaultListenAddr,
			wantLog:  "warn",
		},
		{
			name:     "nested log wins over flat log_level",
			yaml:     "log_level: \"warn\"\nlog:\n  level: \"error\"\n",
			wantAddr: defaultListenAddr,
			wantLog:  "error",
		},
		{
			name:     "comment-only config yields defaults",
			yaml:     "# nothing set here\n",
			wantAddr: defaultListenAddr,
			wantLog:  "info",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := Load(write(t, tc.yaml))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.ListenAddr != tc.wantAddr {
				t.Errorf("ListenAddr = %q, want %q", cfg.ListenAddr, tc.wantAddr)
			}
			if cfg.LogLevel != tc.wantLog {
				t.Errorf("LogLevel = %q, want %q", cfg.LogLevel, tc.wantLog)
			}
		})
	}
}

func TestLoadMissingFileUsesDefaults(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "absent.yaml"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ListenAddr != defaultListenAddr {
		t.Errorf("ListenAddr = %q, want %q", cfg.ListenAddr, defaultListenAddr)
	}
	if cfg.DataDir != "/var/lib/webux" {
		t.Errorf("DataDir = %q, want /var/lib/webux", cfg.DataDir)
	}
	if cfg.Files.Root != "/home" {
		t.Errorf("Files.Root = %q, want /home", cfg.Files.Root)
	}
	if !cfg.LearnMode {
		t.Error("LearnMode = false, want true")
	}
}

// An unknown key means a setting the admin believes is active but which does
// nothing. Fail loudly rather than ignoring it.
func TestLoadRejectsUnknownKeys(t *testing.T) {
	_, err := Load(write(t, "listen_addr: \":8989\"\nlisten_port: 9090\n"))
	if err == nil {
		t.Fatal("Load accepted an unknown key, want error")
	}
	if !strings.Contains(err.Error(), "listen_port") {
		t.Errorf("error %q does not name the offending key", err)
	}
}

func TestEnvOverridesNestedServerBlock(t *testing.T) {
	t.Setenv("WEBUX_LISTEN_ADDR", ":9999")
	cfg, err := Load(write(t, "server:\n  host: \"0.0.0.0\"\n  port: 8989\n"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ListenAddr != ":9999" {
		t.Errorf("ListenAddr = %q, want :9999 (env must win)", cfg.ListenAddr)
	}
}

// The config shipped to /etc/webux/config.yaml must actually parse, and every
// key in it must take effect. This is the regression that motivated the
// nested server/log support: the example used a shape the parser ignored.
func TestShippedExampleConfigParses(t *testing.T) {
	path := filepath.Join("..", "..", "scripts", "config.yaml")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("shipped example config not found: %v", err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("shipped %s does not parse: %v", path, err)
	}
	if cfg.ListenAddr != "0.0.0.0:8989" {
		t.Errorf("ListenAddr = %q, want 0.0.0.0:8989", cfg.ListenAddr)
	}
	if cfg.LogLevel != "info" {
		t.Errorf("LogLevel = %q, want info", cfg.LogLevel)
	}
	if cfg.DataDir != "/var/lib/webux" {
		t.Errorf("DataDir = %q, want /var/lib/webux", cfg.DataDir)
	}
}
