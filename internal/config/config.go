package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"

	"gopkg.in/yaml.v3"
)

const (
	defaultPort       = 8989
	defaultListenAddr = ":8989"
)

// Config holds all runtime configuration for Webux.
type Config struct {
	ListenAddr  string      `yaml:"listen_addr"`
	DataDir     string      `yaml:"data_dir"`
	TLSCertFile string      `yaml:"tls_cert_file"`
	TLSKeyFile  string      `yaml:"tls_key_file"`
	LogLevel    string      `yaml:"log_level"`
	LearnMode   bool        `yaml:"learn_mode"`
	Auth        AuthConfig  `yaml:"auth"`
	Files       FilesConfig `yaml:"files"`

	// Server is the nested `server: {host, port}` spelling of ListenAddr.
	// Read via normalize — the rest of the program uses ListenAddr.
	Server ServerConfig `yaml:"server"`

	// Log is the nested `log: {level}` spelling of LogLevel.
	// Read via normalize — the rest of the program uses LogLevel.
	Log LogConfig `yaml:"log"`
}

// ServerConfig is the nested spelling of ListenAddr. Host and port are split
// for readability; normalize joins them back into ListenAddr.
type ServerConfig struct {
	// Host is the interface to bind. Empty binds all interfaces.
	Host string `yaml:"host"`

	// Port is the TCP port to listen on. Zero means "unset" — the port from
	// listen_addr is kept, or 8989 if that is unset too.
	Port int `yaml:"port"`
}

// LogConfig is the nested spelling of LogLevel.
type LogConfig struct {
	Level string `yaml:"level"`
}

// FilesConfig restricts the file manager to a subtree.
type FilesConfig struct {
	// Root is the top-level directory the file manager may access.
	// Defaults to /home. Set to / only if you understand the implications.
	Root string `yaml:"root"`
}

// AuthConfig holds authentication settings.
type AuthConfig struct {
	// BypassToken — when set, requests with X-Webux-Token: <value> header
	// skip authentication entirely. Use a long random string (32+ chars).
	// Example: openssl rand -hex 32
	BypassToken string `yaml:"bypass_token"`

	// JWTSecret — signing key for session tokens. Auto-generated
	// and stored in the DB if left empty here.
	JWTSecret string `yaml:"jwt_secret"`

	// Disabled — set to true to turn off all authentication (development only).
	Disabled bool `yaml:"disabled"`

	// AllowedUsers — if non-empty, only these Unix usernames may log in.
	// Any PAM/shadow-authenticated account NOT in this list is rejected
	// even with correct credentials. Recommended for multi-user hosts.
	// Example: ["bdubs", "ops-team"]
	AllowedUsers []string `yaml:"allowed_users"`

	// RequireLocalLogin — when true (default), Vanguard bypass-token requests
	// that specify X-Webux-Act-As must name a user that exists locally on this
	// host. Set to false to allow remote SSO users with no local account.
	RequireLocalLogin *bool `yaml:"require_local_login"`

	// SessionTimeoutHours — how long a login session lasts before the user must
	// re-authenticate. Defaults to 24. Can also be changed live via the Settings UI.
	SessionTimeoutHours int `yaml:"session_timeout_hours"`
}

// Load reads config from a YAML file, then overlays environment variables.
func Load(path string) (*Config, error) {
	cfg := defaults()

	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if err == nil {
		// KnownFields makes a misspelled or obsolete key a startup error
		// rather than a setting that is silently ignored.
		dec := yaml.NewDecoder(bytes.NewReader(data))
		dec.KnownFields(true)
		if err := dec.Decode(cfg); err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		cfg.normalize()
	}

	// Environment overrides
	if v := os.Getenv("WEBUX_LISTEN_ADDR"); v != "" {
		cfg.ListenAddr = v
	}
	if v := os.Getenv("WEBUX_DATA_DIR"); v != "" {
		cfg.DataDir = v
	}
	if v := os.Getenv("WEBUX_BYPASS_TOKEN"); v != "" {
		cfg.Auth.BypassToken = v
	}
	if v := os.Getenv("WEBUX_AUTH_DISABLED"); v == "true" || v == "1" {
		cfg.Auth.Disabled = true
	}

	return cfg, nil
}

// normalize folds the nested server/log blocks into the flat ListenAddr and
// LogLevel fields that the rest of the program reads. Both spellings are
// accepted: the nested keys win when present, and the flat keys stay
// supported so existing /etc/webux/config.yaml files keep working.
func (c *Config) normalize() {
	if c.Server.Host != "" || c.Server.Port != 0 {
		port := c.Server.Port
		if port == 0 {
			// Host given without a port — keep the port listen_addr carries.
			if _, p, err := net.SplitHostPort(c.ListenAddr); err == nil {
				port, _ = strconv.Atoi(p)
			}
			if port == 0 {
				port = defaultPort
			}
		}
		c.ListenAddr = net.JoinHostPort(c.Server.Host, strconv.Itoa(port))
	}

	if c.Log.Level != "" {
		c.LogLevel = c.Log.Level
	}
}

func defaults() *Config {
	return &Config{
		ListenAddr: defaultListenAddr,
		DataDir:    "/var/lib/webux",
		LogLevel:   "info",
		LearnMode:  true,
		Files:      FilesConfig{Root: "/home"},
	}
}
