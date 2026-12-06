<div align="center">

```
        ██╗    ██╗███████╗██████╗ ██╗   ██╗██╗  ██╗
        ██║    ██║██╔════╝██╔══██╗██║   ██║╚██╗██╔╝
        ██║ █╗ ██║█████╗  ██████╔╝██║   ██║ ╚███╔╝ 
        ██║███╗██║██╔══╝  ██╔══██╗██║   ██║ ██╔██╗ 
        ╚███╔███╔╝███████╗██████╔╝╚██████╔╝██╔╝ ██╗
         ╚══╝╚══╝ ╚══════╝╚═════╝  ╚═════╝ ╚═╝  ╚═╝
```

**A lightweight, zero-dependency web-based Linux management panel.**  
One binary. No agents. No containers. Works on any distro.

[![License: AGPL-3.0](https://img.shields.io/badge/License-AGPL--3.0-green.svg)](LICENSE)
[![Go 1.22+](https://img.shields.io/badge/Go-1.22+-blue.svg)](https://go.dev)
[![Svelte 5](https://img.shields.io/badge/Svelte-5-orange.svg)](https://svelte.dev)

</div>

---

## Screenshots

<table>
  <tr>
    <td align="center">
      <img src="docs/screenshots/dashboard.png" alt="Dashboard" width="480"><br>
      <sub><b>Dashboard</b> — live CPU, memory, disk and uptime</sub>
    </td>
    <td align="center">
      <img src="docs/screenshots/services.png" alt="Services" width="480"><br>
      <sub><b>Services</b> — systemd unit management</sub>
    </td>
  </tr>
  <tr>
    <td align="center">
      <img src="docs/screenshots/processes.png" alt="Processes" width="480"><br>
      <sub><b>Processes</b> — live /proc scanner</sub>
    </td>
    <td align="center">
      <img src="docs/screenshots/interfaces.png" alt="Network Interfaces" width="480"><br>
      <sub><b>Network Interfaces</b> — live bandwidth sparklines</sub>
    </td>
  </tr>
  <tr>
    <td align="center">
      <img src="docs/screenshots/terminal.png" alt="Terminal" width="480"><br>
      <sub><b>Terminal</b> — full PTY browser terminal with quick commands</sub>
    </td>
    <td align="center">
      <img src="docs/screenshots/containers.png" alt="Containers" width="480"><br>
      <sub><b>Containers</b> — Docker and Podman management</sub>
    </td>
  </tr>
  <tr>
    <td align="center">
      <img src="docs/screenshots/webservers.png" alt="Webservers" width="480"><br>
      <sub><b>Webservers</b> — Nginx, Apache, Caddy status and config</sub>
    </td>
    <td align="center">
      <img src="docs/screenshots/migrationtemplate.png" alt="Migration Template" width="480"><br>
      <sub><b>Migration Template</b> — full server snapshot export</sub>
    </td>
  </tr>
  <tr>
    <td align="center">
      <img src="docs/screenshots/servicemap_services.png" alt="Service Map — Services" width="480"><br>
      <sub><b>Service Map</b> — live fingerprinted services with process details</sub>
    </td>
    <td align="center">
      <img src="docs/screenshots/servicemap_topology.png" alt="Service Map — Topology" width="480"><br>
      <sub><b>Service Map Topology</b> — outbound connection graph from conntrack</sub>
    </td>
  </tr>
</table>

---

## What is Webux?

Webux is a self-hosted Linux server management panel that runs as a **single static binary** with an embedded web UI, embedded SQLite database, and no external runtime dependencies. Install it in seconds on any Linux server — from RHEL 6 to the latest Arch — and get a full management panel immediately.

It is opinionated about being lightweight: no Docker required to run it, no systemd mandatory, no cloud account, no telemetry, no license server. Just a binary.

**Webux also teaches you Linux as you use it.** Every action — starting a service, extending a disk, running an Ansible playbook — emits the equivalent shell command to a Learn Mode drawer at the bottom of the page. A ▶ play button runs any command directly in the built-in terminal. It's a practical way to get comfortable with Linux administration without leaving the UI.

---

## Features

### System
| Feature | Description |
|---------|-------------|
| **Dashboard** | Live CPU, memory, disk, load average, uptime — updates in real time over WebSocket. Includes a **health check panel** showing the server's current status at a glance |
| **Health Checks** | Six configurable pass/fail checks run on every dashboard load: kernel age, failed services, swap pressure, disk usage, CPU load, and pending security updates. Each check expands to show detail output. Fully customisable — add, edit, or remove checks via the Settings page using any shell command |
| **Services** | systemd/OpenRC unit management — start, stop, enable, disable, view logs. Shows all units including disabled ones |
| **Processes** | Live `/proc` scanner — CPU%, memory, PID, user, full command line |
| **Disks** | Block device tree, partition layout, mount usage bars. LVM-aware: shows Volume Groups, free space, and offers **online filesystem extension** (ext3/4, XFS, Btrfs) when VG free space is available — no reboot required |
| **Users & Groups** | Full CRUD for Linux users and groups via `useradd`/`usermod`/`groupadd` |

### Network
| Feature | Description |
|---------|-------------|
| **Ports & Sockets** | Reads `/proc/net/tcp*`, `/proc/net/udp*` directly — no `ss` or `netstat` needed. Cross-references `/proc/<pid>/fd` to show owning process. Enriches with systemd socket unit names |
| **Interfaces** | Network interface list with live bandwidth sparklines (SSE streaming) |
| **Firewall** | ufw, nftables, and iptables rule viewer and management |
| **Service Map** | Live service fingerprinting from `/proc/net/tcp*` and `/proc/<pid>/fd`. Identifies process name, user, binary path, and known service type (nginx, postgres, redis, etc.) for every listening port. **Connections** tab shows historical outbound connection stats accumulated from `nf_conntrack`. **Topology** view renders a live graph of local services and the remote hosts they talk to |

### Applications
| Feature | Description |
|---------|-------------|
| **Containers** | Docker and Podman via their Unix sockets — list, start, stop, remove |
| **Databases** | Auto-detect MySQL/MariaDB, PostgreSQL, Redis. Inline query panel |
| **Webservers** | Nginx, Apache, Caddy — status, config editor, reload, virtual host list |
| **Packages** | pacman, apt, dnf/yum — install, remove, upgrade, search. Flatpak support. **Repository management**: add/remove/enable/disable repos, manage Flatpak remotes |
| **Files** | Full file browser with inline editor and save-to-disk |
| **Cron** | System and per-user crontab viewer and editor |

### Automation
| Feature | Description |
|---------|-------------|
| **Ansible** | Scans a configurable playbook directory. Parses declared variables (`vars:`, `vars_prompt:`) and renders input boxes. Runs playbooks with live SSE output streaming. If Ansible is not installed, offers one-click install via the native package manager |
| **Puppet** | Reads puppet.conf, views facts, catalog status, last run report. Supports AIO (`/opt/puppetlabs/bin/puppet`) and distro package installs |

### Tools
| Feature | Description |
|---------|-------------|
| **Migration Template** | Snapshots everything needed to replicate a server: ports, services, databases, webserver vhosts, cron, users, firewall rules, env vars, Puppet facts. Exports as Markdown checklist, annotated YAML, or Ansible playbook skeleton |
| **Terminal** | Full PTY terminal in the browser (xterm.js). Spawns the user's login shell. Quick-command chips configurable in settings. **Play button** in Learn Mode runs any CLI-equivalent command directly in the terminal |
| **AI Assistant** | Ollama-first (self-hosted, no API key needed). Includes a setup wizard, model browser with RAM requirements, and one-click model pull with progress streaming. Also supports OpenAI, Anthropic, and any OpenAI-compatible endpoint. Every chat message automatically injects live system context (CPU, RAM, failed services, open ports) |
| **Learn Mode** | Every action emits its CLI shell equivalent to a collapsible pane at the bottom of every page. Each command has a **▶ play button** that runs it in the terminal — navigate to the terminal automatically if needed |

---

## Health Checks

The dashboard includes a real-time health panel that runs six checks on every load:

| Check | Pass condition | Detail on expand |
|-------|---------------|------------------|
| Kernel / uptime | Uptime under 90 days | Shows uptime, kernel version |
| System services | No failed systemd units | Lists any failed unit names |
| Memory / swap | Swap usage under 75% | Shows RAM and swap used/total |
| Disk usage | All real filesystems under 80% | Lists over-threshold mounts |
| CPU load | 15-min load under CPU core count | Shows load avg and core count |
| Security updates | No pending security patches | Runs distro-appropriate check |

Checks are fully configurable in **Settings → Health Checks**. Each check is a shell command where exit code 0 = pass and non-zero = fail. Add your own checks for anything that matters on your servers — a running daemon, a reachable endpoint, a file's existence, a certificate's expiry date.

---

## Authentication

Webux supports **PAM authentication** (full system auth including LDAP, SSSD, 2FA) when built with `-tags pam`, or `/etc/shadow` + `crypt(3)` verification (supports yescrypt, SHA-512, SHA-256, bcrypt) in the default build.

Sessions are **JWT** (HS256, 24-hour HttpOnly cookie). The JWT secret is auto-generated on first run and stored in SQLite.

### SSO bypass token

For integration with internal SSO systems, set a bypass token in `config.yaml` or the Settings page:

```yaml
auth:
  bypass_token: "your-long-random-token-here"
```

Clients pass it in the `X-Webux-Token` request header and act as user `sso`. Because it is one shared value, you can deploy the same token to a whole fleet and enrol every server in Webux Vanguard with it.

- **Stored hashed.** Webux keeps only `sha256:<hex>` in its settings, and `GET /api/settings/auth` reports whether a token is set, never its value. Older plaintext values are hashed on startup. `config.yaml` and `WEBUX_BYPASS_TOKEN` also accept the hashed form, so fleet configs need not contain the token:
  ```yaml
  auth:
    bypass_token: "sha256:<output of: printf %s \"$TOKEN\" | sha256sum>"
    bypass_scope: action    # optional: full (default), admin, action or read
  ```
- **Optional scope.** `bypass_scope` (or `WEBUX_BYPASS_SCOPE`, or Settings) limits it to the same `admin` / `action` / `read` rules as service tokens below. `full` keeps the old unrestricted behaviour.
- **No session per API request.** API clients get no cookie and no session row. Browsers behind an SSO proxy get one session cookie, minted only when they don't already hold a valid one.
- **Audit.** Each request is logged as `user=sso via=bypass scope=… actor=…`, where `actor` comes from the optional `X-Webux-Actor` header.
- Changes made in Settings apply immediately. Values in `config.yaml` or env override Settings.

### Service tokens (machine clients)

For fleet managers such as Webux Vanguard, scripts and monitoring, create a **service token** in Settings → Service tokens (or `POST /api/tokens` with `{"name":"vanguard","scope":"read","expires_in_days":90}`). The token (`wxt_…`) is shown once; only its SHA-256 hash is stored.

```bash
curl -H "Authorization: Bearer wxt_..." -H "X-Webux-Actor: alice" https://yourserver:8989/api/system/info
```

| Scope | Allows |
|---|---|
| `read` | `GET` on the API and the `/ws` event stream, except file contents, databases, AI, settings and terminal |
| `action` | `read`, plus service and container actions, package upgrade / update-cache / flatpak update, Puppet run/enable/disable, hardening and performance refresh, user lock/unlock |
| `admin` | Every route except settings, token management and the terminal. Root-equivalent (health checks, cron, files and Ansible run commands) |

Service token requests do not create sessions or cookies. Every request is audit-logged as `user=token:<name>` with the token id, scope, and the operator named in the optional `X-Webux-Actor` header. Revoke a token in Settings or with `DELETE /api/tokens/{id}`; it stops working immediately. `GET /api/version` reports the build version, API version and supported features.

---

## Quick start

```bash
# Download and run (installs binary + detects init system automatically)
curl -fsSL https://github.com/brendan4linux/webux/releases/latest/download/install.sh | sudo sh

# Or with a specific version
sudo sh install.sh --version 1.1.3

# Skip service setup (binary only)
sudo sh install.sh --no-service
```

The installer auto-detects:
- CPU architecture (`uname -m`)
- OS and package manager (`/etc/os-release`)
- Init system (systemd → OpenRC → SysV)

---

## Package installation

```bash
# Debian / Ubuntu
dpkg -i webux_1.0.0_amd64.deb
# Service is enabled and started automatically via post-install hook

# RHEL / Fedora / CentOS
rpm -i webux-1.0.0-1.x86_64.rpm

# Arch / Manjaro / CachyOS
pacman -U webux-1.0.0-1-x86_64.pkg.tar.zst

# Universal tarball
tar xzf webux-1.0.0-linux-amd64.tar.gz
sudo sh usr/local/share/webux/install.sh
```

---

## Build targets

```bash
make build          # Current arch, no DB drivers, CGO_ENABLED=1
make build-full     # All DB drivers (mysql + postgres), CGO_ENABLED=1
make build-pam      # Full PAM auth + all DB drivers (requires libpam-dev)

make release        # Cross-compile for amd64, arm64, armv7, 386
make release-full   # Cross-compile with all DB drivers

make package        # Build .deb, .rpm, .tar.gz (requires fpm: gem install fpm)
make checksums      # SHA256 checksums for release binaries

VERSION=1.0.0 make release   # Override version (strips leading v for packages)
```

### PAM build requirements

```bash
# Arch/CachyOS
sudo pacman -S pam

# Debian/Ubuntu
sudo apt install libpam0g-dev

# RHEL/Fedora
sudo dnf install pam-devel
```

### Package runtime dependency

The default build (`build-full`) uses `crypt(3)` from the system libxcrypt. This is pre-installed on every modern Linux distro. The generated `.deb` and `.rpm` declare `libxcrypt2 | libcrypt1` as a dependency — `apt install` and `dnf install` will never need to pull it because it's always already present.

---

## Architecture

```
cmd/webux/
  main.go             # Startup, config, auth wiring, graceful shutdown
  embed.go            # //go:embed dist — entire web UI in the binary

internal/
  api/
    router.go         # chi router — all routes, middleware, auth
    handlers/         # One file per feature: services, disks, packages, ...
  auth/
    auth.go           # JWT (HS256), SSO bypass, shadow verification
    pam.go            # PAM via CGO (-tags pam)
    pam_stub.go       # Shadow fallback (no CGO)
    crypt_cgo.go      # crypt(3) via libxcrypt (yescrypt, SHA-512, etc.)
    crypt_stub.go     # Pure Go SHA-512/256/MD5 crypt for static builds
  config/config.go    # YAML + environment variable config
  db/
    db.go             # SQLite open + migration runner
    migrations/       # 001_init … 007_health SQL files
  learn/              # CLI echo ring buffer + WebSocket broadcast
  system/
    detect.go         # Distro/init system detection
    initsys/          # systemd (dbus) + OpenRC + SysV interfaces
    processes/        # /proc scanner
    users/            # /etc/passwd + shadow + group
    network/
      ports/          # /proc/net scanner
      interfaces/     # Network interface info + bandwidth
      firewall/       # ufw / nftables / iptables
    containers/       # Docker + Podman socket clients
    databases/        # MySQL, PostgreSQL detection + query
    webservers/       # Nginx, Apache, Caddy
    packages/         # pacman, apt, dnf/yum + Flatpak + repo management
    files/            # File browser + editor
    cron/             # Crontab parser + editor
    disks/            # lsblk, df, LVM (pvs/vgs/lvs), filesystem resize
    health/           # Configurable pass/fail system checks
    ansible/          # Playbook scanner, variable extractor, runner
    ai/               # Ollama + OpenAI-compatible chat client
  ws/hub.go           # WebSocket hub — real-time metrics, CLI echoes

web/src/
  App.svelte          # SPA shell, auth check, hash router
  routes/             # One .svelte file per page (20+ pages)
  components/
    Sidebar.svelte    # Navigation
    Topbar.svelte     # Hostname, live indicator, logout
    HealthChecks.svelte # Dashboard health panel with expandable checks
    CLIEchoPane.svelte  # Learn mode — fixed bottom drawer with ▶ play buttons
  lib/
    api.ts            # Typed fetch wrapper
    ws.ts             # WebSocket store
```

---

## Dependency philosophy

Webux aims for the minimum viable set of Go dependencies at runtime:

| Concern | Solution | CGO? |
|---------|----------|------|
| HTTP routing | `go-chi/chi` | No |
| WebSocket | `gorilla/websocket` | No |
| SQLite | `ncruces/go-sqlite3` (WASM driver) | **No** |
| systemd | `godbus/dbus` (no forking `systemctl`) | No |
| PTY (terminal) | `creack/pty` | No |
| Password hashing | `golang.org/x/crypto` (bcrypt) | No |
| crypt(3) — yescrypt, SHA-512 | system libxcrypt via CGO | **Yes** |
| PAM (optional) | `libpam` via CGO (`-tags pam`) | **Yes** |
| YAML config | `gopkg.in/yaml.v3` | No |
| Frontend | Vite + Svelte 5, embedded at build time | Dev only |

Runtime: **one binary + one SQLite file**. The binary is ~20–30 MB depending on build flags.

---

## Configuration

`/etc/webux/config.yaml` (created by installer, or pass `--config /path/to/config.yaml`):

```yaml
listen_addr: ":8989"          # Default port — change here or in Settings UI
data_dir: "/var/lib/webux"    # SQLite DB and other runtime data

tls_cert_file: ""             # Leave blank for auto-generated self-signed cert
tls_key_file:  ""             # Or set paths to your own cert/key (Let's Encrypt etc.)

log:
  level: "info"               # debug | info | warn | error

auth:
  bypass_token: ""            # SSO bypass — leave blank to disable
  jwt_secret: ""              # Leave blank — auto-generated on first run
  disabled: false             # Set to true for dev (or use --no-auth flag)
```

All settings can also be set via environment variables:

```bash
WEBUX_LISTEN_ADDR=":9000"
WEBUX_DATA_DIR="/opt/webux/data"
WEBUX_BYPASS_TOKEN="your-token"
WEBUX_AUTH_DISABLED="true"
```

Settings editable in the UI (persisted to SQLite):
- Web UI port
- Ansible playbook directory and inventory file
- Puppet config directory
- SSO bypass token (write-only)
- Service tokens (create, list, revoke)
- AI provider (Ollama URL, model, API keys)
- Terminal shell override and quick commands
- Health check definitions (shell commands, labels, enable/disable)

---

## LVM disk extension

When the Disks page detects LVM and a Volume Group has free space, mounted logical volumes show a **+ Extend** button. The wizard:

1. Shows the LV path, current usage, filesystem type, and available VG free space
2. Accepts a size in GB (capped at VG free space)
3. Previews the exact commands before running
4. Streams `lvextend` + filesystem resize output live

Supported filesystems for online (no unmount) extension:

| Filesystem | Resize tool | Requires mount? |
|------------|-------------|-----------------|
| ext3 | `resize2fs` | No — works on unmounted too |
| ext4 | `resize2fs` | No — works on unmounted too |
| XFS | `xfs_growfs <mountpoint>` | **Yes** — must be mounted |
| Btrfs | `btrfs filesystem resize max <mountpoint>` | **Yes** — must be mounted |

---

## Supported distributions

Webux is a static binary — it runs on any Linux with kernel 3.10+.

| Distro family | Package manager | Init system | Notes |
|--------------|----------------|-------------|-------|
| Arch / CachyOS / Manjaro | pacman | systemd | Fully tested |
| Debian / Ubuntu 18+ | apt | systemd | .deb available |
| RHEL / CentOS / Fedora | dnf / yum | systemd | .rpm available |
| Alpine | apk | OpenRC | Binary works; no .apk yet |
| Any SysV distro | any | SysV | Universal installer handles init |

Cross-compiled architectures: **amd64, arm64, armv7, 386**

---

## PAM configuration

When built with `-tags pam`, Webux uses `/etc/pam.d/webux`:

```
# /etc/pam.d/webux
auth       required     pam_unix.so
auth       optional     pam_sss.so          # SSSD / LDAP
# auth    required     pam_google_authenticator.so  # TOTP 2FA

account    required     pam_unix.so
account    optional     pam_sss.so
```

Install: `sudo cp scripts/webux.pam /etc/pam.d/webux`

Without the PAM build tag, Webux reads `/etc/shadow` directly using `crypt(3)` — supporting yescrypt (`$y$`), SHA-512 (`$6$`), SHA-256 (`$5$`), and bcrypt (`$2b$`). SHA-512 and SHA-256 are implemented in pure Go so static cross-compiled binaries work without libxcrypt. Yescrypt (Arch, Ubuntu 24+) requires the CGO build.

---

## Security notes

- Webux requires root (or equivalent) to access `/etc/shadow`, manage services, run LVM commands, and read `/proc`. Run it as root or with appropriate capabilities.
- Webux always runs HTTPS. A self-signed ECDSA certificate is auto-generated on first run (stored in `data_dir`, valid 2 years, includes all interface IPs as SANs). Set `tls_cert_file` and `tls_key_file` in config to use your own certificate.
- The JWT secret is stored in SQLite. Back up `/var/lib/webux/webux.db` to preserve sessions across reinstalls.
- The SSO bypass token grants full admin access — treat it like a root password. For machine clients, prefer a scoped service token.
- All API endpoints (except `/auth/login` and static assets) require a valid JWT. WebSocket connections are also gated.
- No data is sent to external services unless you configure an AI provider API key.

---

## License

**AGPL-3.0-or-later**

If you run a modified version of Webux as a network service, you must make the source available to users of that service.
