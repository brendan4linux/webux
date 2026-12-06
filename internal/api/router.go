package api

import (
	"database/sql"
	"encoding/json"
	"io/fs"
	"net/http"
	"strings"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/brendan4linux/webux/internal/api/handlers"
	"github.com/brendan4linux/webux/internal/auth"
	"github.com/brendan4linux/webux/internal/config"
	"github.com/brendan4linux/webux/internal/learn"
	"github.com/brendan4linux/webux/internal/system"
	"github.com/brendan4linux/webux/internal/system/initsys"
	"github.com/brendan4linux/webux/internal/ws"
)

type RouterConfig struct {
	DB       *sql.DB
	Config   *config.Config
	Hub      *ws.Hub
	HostInfo *system.HostInfo
	WebFS    fs.FS
	AuthMgr  *auth.Manager
	Build    BuildInfo
}

// BuildInfo identifies the running Webux binary (set via -ldflags in main).
type BuildInfo struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Date    string `json:"date"`
}

// APIVersion is bumped when the HTTP API changes in a way clients must detect.
const APIVersion = 1

func writeJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func NewRouter(cfg RouterConfig) http.Handler {
	r := chi.NewRouter()

	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(func(next http.Handler) http.Handler {
    compress := middleware.Compress(5)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/ws") ||
				strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
				next.ServeHTTP(w, r)
				return
			}
			compress(next).ServeHTTP(w, r)
		})
	})

	learnStore := learn.NewStore(cfg.DB)
	learnStore.Subscribe(func(e learn.EchoEntry) {
		cfg.Hub.Broadcast(ws.EventCLIEcho, e)
	})

	initSys := initsys.Detect()

	// ── Auth middleware FIRST — chi requires all Use() before any routes ──
	authH := handlers.NewAuthHandler(cfg.AuthMgr)
	if cfg.Config == nil || !cfg.Config.Auth.Disabled {
		r.Use(cfg.AuthMgr.Middleware)
	}

	// ── Public auth routes (exempted via isPublicPath in middleware) ──────
	r.Post("/auth/login", authH.Login)
	r.Post("/auth/logout", authH.Logout)
	r.Get("/auth/whoami", authH.WhoAmI)

	r.Route("/api", func(r chi.Router) {
		// Version — lets fleet managers (e.g. Vanguard) detect what a node supports
		r.Get("/version", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, map[string]interface{}{
				"name":         "webux",
				"version":      cfg.Build.Version,
				"commit":       cfg.Build.Commit,
				"build_date":   cfg.Build.Date,
				"api_version":  APIVersion,
				"features":     []string{"service_tokens", "bypass_scope", "hashed_bypass_token"},
				"token_scopes": []string{string(auth.ScopeRead), string(auth.ScopeAction), string(auth.ScopeAdmin)},
			})
		})

		// Scoped service tokens — management is human/bypass only (tokens are denied by scope policy)
		tokH := handlers.NewTokensHandler(cfg.AuthMgr.Tokens())
		r.Get("/tokens", tokH.List)
		r.Post("/tokens", tokH.Create)
		r.Delete("/tokens/{id}", tokH.Revoke)

		// System
		sysH := handlers.NewSystemHandler(cfg.HostInfo)
		r.Get("/system/info", sysH.Info)
		r.Get("/system/stats", sysH.Stats)

		// Services
		svcH := handlers.NewServicesHandler(initSys, learnStore)
		r.Get("/services", svcH.List)
		r.Get("/services/{name}", svcH.Get)
		r.Post("/services/{name}/action", svcH.Action)
		r.Get("/services/{name}/logs", svcH.Logs)

		// Processes
		procH := handlers.NewProcessesHandler(learnStore)
		r.Get("/processes", procH.List)
		r.Post("/processes/{pid}/kill", procH.Kill)

		// Health checks
		healthH := handlers.NewHealthHandler(cfg.DB)
		r.Get("/health", healthH.Run)
		r.Get("/health/detail", healthH.Detail)
		r.Get("/health/checks", healthH.GetChecks)
		r.Put("/health/checks", healthH.SaveChecks)
		r.Delete("/health/checks", healthH.ResetChecks)

		// Security hardening score
		hardeningH := handlers.NewHardeningHandler(cfg.DB)
		r.Get("/hardening", hardeningH.Get)
		r.Post("/hardening/refresh", hardeningH.Refresh)

		// Performance tuning score
		perfH := handlers.NewPerformanceHandler(cfg.DB)
		r.Get("/performance", perfH.Get)
		r.Post("/performance/refresh", perfH.Refresh)

		// Users & groups
		usersH := handlers.NewUsersHandler(learnStore)
		r.Get("/users", usersH.ListUsers)
		r.Post("/users", usersH.CreateUser)
		r.Get("/users/shells", usersH.Shells)
		r.Get("/users/{username}", usersH.GetUser)
		r.Delete("/users/{username}", usersH.DeleteUser)
		r.Post("/users/{username}/lock", usersH.LockUser)
		r.Post("/users/{username}/unlock", usersH.UnlockUser)
		r.Post("/users/{username}/groups", usersH.AddToGroup)
		r.Get("/groups", usersH.ListGroups)
		r.Post("/groups", usersH.CreateGroup)

		// Ports & sockets
		portsH := handlers.NewPortsHandler(learnStore)
		r.Get("/ports", portsH.List)
		r.Get("/ports/sockets", portsH.ListSystemdSockets)

		// Network interfaces & routes
		netH := handlers.NewNetworkHandler(learnStore)
		r.Get("/network/interfaces", netH.ListInterfaces)
		r.Get("/network/routes", netH.ListRoutes)
		r.Post("/network/interfaces/{name}/state", netH.SetState)
		r.Post("/network/interfaces/{name}/addresses", netH.AddAddress)
		r.Delete("/network/interfaces/{name}/addresses", netH.DelAddress)
		r.Post("/network/interfaces/{name}/mtu", netH.SetMTU)
		r.Get("/network/interfaces/{name}/stats/stream", handlers.StreamInterfaceStats)

		// Firewall
		fwH := handlers.NewFirewallHandler(learnStore)
		r.Get("/firewall", fwH.Status)
		r.Post("/firewall/rules", fwH.AddRule)
		r.Delete("/firewall/rules/{id}", fwH.DeleteRule)
		r.Post("/firewall/enable", fwH.Enable)
		r.Post("/firewall/disable", fwH.Disable)

		// Containers (Docker + Podman)
		ctrH := handlers.NewContainersHandler(learnStore)
		r.Get("/containers/status", ctrH.Status)
		r.Get("/containers", ctrH.List)
		r.Post("/containers/{id}/action", ctrH.Action)
		r.Get("/containers/{id}/logs", ctrH.Logs)
		r.Get("/containers/{id}/stats", ctrH.Stats)
		r.Get("/containers/images", ctrH.ListImages)
		r.Post("/containers/run", ctrH.Run)

		// Databases
		dbH := handlers.NewDatabasesHandler(learnStore)
		r.Get("/databases", dbH.Detect)
		r.Get("/databases/security", dbH.Security)
		r.Post("/databases/connect", dbH.Connect)
		r.Get("/databases/{connID}/databases", dbH.ListDatabases)
		r.Get("/databases/{connID}/tables", dbH.ListTables)
		r.Post("/databases/{connID}/query", dbH.Query)
		r.Delete("/databases/{connID}", dbH.Disconnect)

		// Webservers
		wsrvH := handlers.NewWebserversHandler(learnStore)
		r.Get("/webservers", wsrvH.List)
		r.Get("/webservers/security", wsrvH.Security)
		r.Get("/webservers/{type}/config", wsrvH.GetConfig)
		r.Put("/webservers/{type}/config", wsrvH.SaveConfig)
		r.Post("/webservers/{type}/test", wsrvH.TestConfig)
		r.Post("/webservers/{type}/reload", wsrvH.Reload)
		r.Get("/webservers/{type}/sites", wsrvH.ListSites)
		r.Post("/webservers/{type}/sites/{site}/enable", wsrvH.EnableSite)
		r.Post("/webservers/{type}/sites/{site}/disable", wsrvH.DisableSite)

		// Files
		filesH := handlers.NewFilesHandler(learnStore)
		r.Get("/files", filesH.List)
		r.Get("/files/read", filesH.Read)
		r.Put("/files/write", filesH.Write)
		r.Delete("/files", filesH.Delete)
		r.Post("/files/mkdir", filesH.Mkdir)
		r.Post("/files/rename", filesH.Rename)
		r.Post("/files/chmod", filesH.Chmod)
		r.Post("/files/upload", filesH.Upload)
		r.Get("/files/download", filesH.Download)

		// Cron
		cronH := handlers.NewCronHandler(learnStore)
		r.Get("/cron", cronH.List)
		r.Get("/cron/schedules", cronH.Schedules)
		r.Post("/cron", cronH.Add)
		r.Put("/cron", cronH.Update)
		r.Delete("/cron", cronH.Delete)
		r.Post("/cron/validate", cronH.Validate)

		// Puppet
		puppetH := handlers.NewPuppetHandler(learnStore)
		r.Get("/puppet/status", puppetH.Status)
		r.Get("/puppet/catalog", puppetH.Catalog)
		r.Get("/puppet/report", puppetH.Report)
		r.Get("/puppet/facts", puppetH.Facts)
		r.Post("/puppet/run", puppetH.Run)
		r.Post("/puppet/enable", puppetH.Enable)
		r.Post("/puppet/disable", puppetH.Disable)

		// Packages
		pkgH := handlers.NewPackagesHandler(learnStore)
		r.Get("/packages/info", pkgH.Info)
		r.Get("/packages", pkgH.ListInstalled)
		r.Get("/packages/upgradable", pkgH.ListUpgradable)
		r.Get("/packages/search", pkgH.Search)
		r.Post("/packages/install", pkgH.Install)
		r.Post("/packages/remove", pkgH.Remove)
		r.Post("/packages/upgrade", pkgH.Upgrade)
		r.Post("/packages/update-cache", pkgH.UpdateCache)
		// Repos
		r.Get("/packages/repos", pkgH.ListRepos)
		r.Post("/packages/repos", pkgH.AddRepo)
		r.Delete("/packages/repos", pkgH.RemoveRepo)
		r.Post("/packages/repos/enable", pkgH.EnableRepo)
		r.Post("/packages/repos/disable", pkgH.DisableRepo)
		r.Get("/packages/repos/flatpak", pkgH.ListFlatpakRemotes)
		r.Post("/packages/repos/flatpak", pkgH.AddFlatpakRemote)
		r.Delete("/packages/repos/flatpak", pkgH.RemoveFlatpakRemote)
		// Flatpak apps
		r.Get("/packages/flatpak", pkgH.ListFlatpaks)
		r.Post("/packages/flatpak/remove", pkgH.RemoveFlatpak)
		r.Post("/packages/flatpak/update", pkgH.UpdateFlatpaks)

		disksH := handlers.NewDisksHandler(learnStore)
		r.Get("/disks", disksH.Summary)
		r.Post("/disks/extend", disksH.Extend)
		r.Get("/disks/usage", disksH.DirUsage)
		r.Get("/disks/drilldown", disksH.DirDrillDown)

		// Ansible
		ansibleH := handlers.NewAnsibleHandler(learnStore, cfg.DB)
		r.Get("/ansible/status", ansibleH.Status)
		r.Put("/ansible/settings", ansibleH.Settings)
		r.Get("/ansible/playbooks", ansibleH.ListPlaybooks)
		r.Get("/ansible/inventory", ansibleH.ListInventory)
		r.Post("/ansible/run", ansibleH.Run)
		r.Post("/ansible/install", ansibleH.Install)

		// AI Assistant
		aiH := handlers.NewAIHandler(cfg.DB)
		r.Get("/ai/status", aiH.Status)
		r.Put("/ai/settings", aiH.SaveSettings)
		r.Get("/ai/models", aiH.ListModels)
		r.Post("/ai/models/pull", aiH.PullModel)
		r.Delete("/ai/models", aiH.DeleteModel)
		r.Post("/ai/chat", aiH.Chat)

		// Settings API
		r.Get("/settings/server", func(w http.ResponseWriter, r *http.Request) {
			var port string
			cfg.DB.QueryRow("SELECT value FROM webux_settings WHERE key='server.port'").Scan(&port)
			if port == "" {
				port = "8989"
			}
			writeJSON(w, map[string]interface{}{"port": port})
		})
		r.Put("/settings/server", func(w http.ResponseWriter, r *http.Request) {
			var body struct{ Port string `json:"port"` }
			json.NewDecoder(r.Body).Decode(&body)
			if body.Port != "" {
				cfg.DB.Exec(`INSERT INTO webux_settings (key,value) VALUES ('server.port',?)
					ON CONFLICT(key) DO UPDATE SET value=excluded.value`, body.Port)
			}
			writeJSON(w, map[string]interface{}{"ok": true})
		})
		// The bypass token is write-only: GET reports whether one is set, never its value.
		r.Get("/settings/auth", func(w http.ResponseWriter, r *http.Request) {
			set, scope := cfg.AuthMgr.BypassStatus()
			tokenSource, scopeSource := bypassSources(cfg)
			if !set {
				tokenSource = ""
			}
			writeJSON(w, map[string]interface{}{
				"bypass_token_set":    set,
				"bypass_token_source": tokenSource, // "config" (config.yaml/env), "settings" or ""
				"bypass_scope":        scope,
				"bypass_scope_source": scopeSource,
			})
		})
		// Body (all optional): {"bypass_token":"<plaintext or sha256:hex>"}, {"clear":true},
		// {"bypass_scope":"full|admin|action|read"}. Applies immediately.
		r.Put("/settings/auth", func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				BypassToken *string `json:"bypass_token"`
				Clear       bool    `json:"clear"`
				BypassScope *string `json:"bypass_scope"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
				return
			}
			tokenSource, scopeSource := bypassSources(cfg)
			fail := func(msg string) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				json.NewEncoder(w).Encode(map[string]string{"error": msg})
			}
			if (body.Clear || body.BypassToken != nil) && tokenSource == "config" {
				fail("the bypass token is set in config.yaml or WEBUX_BYPASS_TOKEN; change it there")
				return
			}
			if body.BypassScope != nil && scopeSource == "config" {
				fail("the bypass scope is set in config.yaml or WEBUX_BYPASS_SCOPE; change it there")
				return
			}
			if body.BypassScope != nil {
				sc, err := auth.ParseBypassScope(*body.BypassScope)
				if err != nil {
					fail(err.Error())
					return
				}
				saveSetting(cfg.DB, "auth.bypass_scope", string(sc))
			}
			if body.Clear {
				saveSetting(cfg.DB, "auth.bypass_token", "")
			} else if body.BypassToken != nil {
				v := strings.TrimSpace(*body.BypassToken)
				if !strings.HasPrefix(strings.ToLower(v), auth.BypassHashPrefix) && len(v) < auth.MinBypassTokenLen {
					fail("bypass token must be at least 32 characters")
					return
				}
				norm, err := auth.NormalizeBypassToken(v)
				if err != nil {
					fail(err.Error())
					return
				}
				saveSetting(cfg.DB, "auth.bypass_token", norm)
			}
			if err := cfg.AuthMgr.SetBypass(effectiveBypass(cfg)); err != nil {
				fail(err.Error())
				return
			}
			writeJSON(w, map[string]interface{}{"ok": true})
		})

		// Logs
		logsH := handlers.NewLogsHandler()
		r.Get("/logs/files", logsH.List)
		r.Get("/logs/read", logsH.Read)
		r.Get("/logs/follow", logsH.Follow)
		r.Get("/logs/systemd/units", logsH.Units)
		r.Get("/logs/systemd/follow", logsH.FollowUnit)

		// Service Map
		smH := handlers.NewServiceMapHandler(cfg.DB, learnStore)
		r.Get("/servicemap/snapshot", smH.Snapshot)
		r.Get("/servicemap/connections", smH.ConnectionStats)
		r.Get("/servicemap/topology", smH.Topology)

		// Migration
		migH := handlers.NewMigrationHandler(learnStore)
		r.Get("/migration/snapshot", migH.Snapshot)
		r.Get("/migration/template", migH.Template)

		// Learn / CLI echo history
		r.Get("/learn/recent", func(w http.ResponseWriter, r *http.Request) {
			entries := learnStore.Recent(50)
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(entries)
		})
	})

	r.Get("/ws", cfg.Hub.ServeWS)

	// Terminal PTY — separate WebSocket, not the event hub
	termH := handlers.NewTerminalHandler(cfg.DB)
	r.Get("/ws/terminal", termH.ServeTerminal)
	r.Get("/api/terminal/settings", termH.Settings)
	r.Put("/api/terminal/settings", termH.SaveSettings)

	r.Get("/*", func(w http.ResponseWriter, r *http.Request) {
		http.FileServer(http.FS(cfg.WebFS)).ServeHTTP(w, r)
	})

	return r
}

func saveSetting(db *sql.DB, key, value string) {
	db.Exec(`INSERT INTO webux_settings (key,value) VALUES (?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
}

// bypassSources reports where the bypass token and scope come from:
// "config" when config.yaml/env sets them (they override Settings), else "settings".
func bypassSources(cfg RouterConfig) (token, scope string) {
	token, scope = "settings", "settings"
	if cfg.Config != nil && cfg.Config.Auth.BypassToken != "" {
		token = "config"
	}
	if cfg.Config != nil && cfg.Config.Auth.BypassScope != "" {
		scope = "config"
	}
	return
}

// effectiveBypass returns the bypass token and scope that should be active now.
func effectiveBypass(cfg RouterConfig) (string, string) {
	var token, scope string
	if cfg.Config != nil {
		token, scope = cfg.Config.Auth.BypassToken, cfg.Config.Auth.BypassScope
	}
	if token == "" {
		cfg.DB.QueryRow("SELECT value FROM webux_settings WHERE key='auth.bypass_token'").Scan(&token)
	}
	if scope == "" {
		cfg.DB.QueryRow("SELECT value FROM webux_settings WHERE key='auth.bypass_scope'").Scan(&scope)
	}
	return token, scope
}
