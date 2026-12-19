<div align="center">

# Meghify

**A lightweight, self-hosted PaaS — deploy apps from Git, provision databases & S3 storage, run Appwrite/Supabase, and route domains with automatic HTTPS on your own hardware.**

*The open-source, ultra-low-memory alternative to Vercel, Netlify, Heroku, Coolify, and Dokploy — built for VPS, bare-metal servers, and Raspberry Pi.*

[![Release](https://img.shields.io/github/v/release/tamalmaity-dev/meghify?style=flat-square&color=7c3aed)](https://github.com/tamalmaity-dev/meghify/releases/latest)
[![License](https://img.shields.io/badge/license-Apache%202.0-blue?style=flat-square)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.26+-00ADD8?style=flat-square&logo=go&logoColor=white)](go.mod)
[![React](https://img.shields.io/badge/React-19-61DAFB?style=flat-square&logo=react&logoColor=black)](web/package.json)
[![Stars](https://img.shields.io/github/stars/tamalmaity-dev/meghify?style=flat-square&color=f59e0b)](https://github.com/tamalmaity-dev/meghify/stargazers)
[![Issues](https://img.shields.io/github/issues/tamalmaity-dev/meghify?style=flat-square)](https://github.com/tamalmaity-dev/meghify/issues)

[Quick Start](#quick-start) · [Features](#features) · [Benchmark](#why-meghify) · [Architecture](#architecture) · [Documentation](#documentation) · [Security](#security-model)

</div>

---

## Why Meghify?

Most self-hosted deployment panels consume **350 MB – 1.2 GB of RAM** across half a dozen background containers *before you deploy a single app*.

**Meghify is a single static Go binary** with the React dashboard compiled right in. It idles at **~16 MB working set** and **~0% CPU** — leaving your VPS RAM and CPU for the applications that actually matter.

| Platform | Stack | Idle RAM | Idle CPU | Processes |
|---|---|---|---|---|
| **Coolify** | PHP + Laravel + Redis + Postgres | ~750–1200 MB | 5–7% | 7+ |
| **Dokploy** | Node.js + Next.js + Postgres | ~350–450 MB | <2% | 4+ |
| **Meghify** | **Go + embedded React (SQLite / PostgreSQL)** | **~16 MB** | **~0%** | **1** |

> On a 1–2 GB VPS, Meghify gives you back nearly the entire machine.

---

## Features

### Deployments & Git Integration
- **Deploy from any Git source** — GitHub, GitLab, Bitbucket, or Gitea via **Railpack** (default auto-detect), **Nixpacks**, **Dockerfile**, **Docker Compose**, or **prebuilt Docker images**.
- **Native GitHub Apps** — create and install a GitHub App right from the panel for private repositories, repo pickers, and automatic push-to-deploy webhooks. Secrets (webhook secret & private key) are sealed at rest with audited eye-icon reveal.
- **Isolated Build Sandbox** — Docker-in-Docker build isolation with automatic CPU/RAM caps and build-cache bounding so builds never starve running apps.
- **Automatic HTTPS & Domains** — zero-config Traefik routing with Let's Encrypt TLS, HTTP→HTTPS redirects, WWW canonical redirects, custom path prefixes, DNS checks, and live certificate inspection.

### Databases, Object Storage & Managed Services
- **One-click Databases** — PostgreSQL (16–18, PostGIS, PGVector), MySQL (8.0/8.4), MariaDB (11.4/11.8), Redis / Valkey, KeyDB, Dragonfly, MongoDB (7/8), and ClickHouse with generated passwords and internal/external connection URLs.
- **S3-Compatible Object Storage** — deploy **SeaweedFS** or **Garage** per project with buckets, scoped access keys, secret-once reveal, and one-click attach-to-app env injection.
- **Managed Services** — one-click **Appwrite** and **Supabase** Compose stacks with generated credentials, public HTTPS routing, live container metrics, storage mounts, runtime/deploy logs, and domain management.
- **Projects & Environments** — organize apps, databases, S3 storages, and services into color-coded projects with editable names/descriptions and safe delete guards (must remove resources first + type name + password check).

### Observability, Terminal & Operations
- **30-Day Metrics & Load Average** — live CPU, **Load average (`1m`, `5m`, `15m`)**, memory, storage, disk history, network throughput, and Docker disk breakdown with `5m`–`30d` downsampled charts.
- **Interactive Web Terminal** — browser shell (xterm.js) into any server or running container with themes, font sizing, copy selection, clear buffer, fullscreen mode, auto-fit resizing, and auto-reconnect.
- **Live Logs & Container File Browser** — stream deployment and runtime logs via SSE with timestamps, search, and downloads; browse, upload, edit, and download files inside live containers.
- **Multi-Server Management** — manage multiple VPS nodes from one panel over SSH with pinned host keys.
- **Scheduled Panel Backups** — hot backups of Meghify's control-plane database (PostgreSQL `pg_dump` or SQLite `VACUUM INTO`) with cron scheduling, retention rules, one-click downloads, and restore instructions.
- **Self-Updating Panel** — in-panel update checker and one-click systemd updater with progress tracking, stall detection, and automatic rollback if health checks fail.

### Security & Host Protection
- **Resource Guard** — monitors applications, databases, services, and the build sandbox with sustained-window detection, throttle→stop escalation, leak projection, and host emergency protection.
- **Host Malware Scanner & Quarantine** — scans processes, ports, persistence, SSH/users, files, and containers for miners, reverse shells, and malware; supports quarantine-first removal and unattended scheduled scans.
- **Enterprise-Ready Auth** — Argon2id password hashing, AES-256-GCM secret sealing, opaque session tokens, TOTP 2FA, `megh_`-prefixed API tokens, password-confirmed destructive deletes, **Forgot password via Email**, and **CLI `meghify reset-password`**.
- **Email Notifications** — SMTP provider mode (Gmail/Outlook/custom) or built-in direct MX sender with DKIM signing for deploy, resource-guard, malware, and password reset emails.
- **Automatic Docker Cleanup** — scheduled or disk-threshold pruning that protects running containers and panel infrastructure volumes/images.

---

## Quick Start

### Option 1: One-Line Installer (Recommended for VPS)

On a fresh Linux VPS (Ubuntu, Debian, Fedora, Rocky/Alma, Alpine), run as root:

```bash
curl -fsSL https://github.com/tamalmaity-dev/meghify/releases/latest/download/install.sh | bash
```

The installer runs preflight checks, installs Docker if missing, downloads the latest prebuilt binary, creates a `meghify` systemd service with a generated `AUTH_SECRET`, and prints your panel URL (e.g. `http://your-server:8080`).

### Option 2: Docker Compose

Requirements: Docker and at least **512 MB RAM**.

```bash
# 1. Clone and configure
git clone https://github.com/tamalmaity-dev/meghify.git
cd meghify
cp .env.example .env

# 2. Generate AUTH_SECRET (encrypts secrets at rest)
SECRET=$(openssl rand -hex 32)
sed -i "s|^AUTH_SECRET=.*|AUTH_SECRET=$SECRET|" .env

# 3. Allow the non-root container to talk to Docker
SOCKET_GID=$(stat -c '%g' /var/run/docker.sock)
sed -i "s|^DOCKER_GID=.*|DOCKER_GID=$SOCKET_GID|" .env

# 4. Start Meghify
docker compose up -d
```

Open `http://your-server:8080`, choose **PostgreSQL** *(recommended for production)* or **SQLite** *(lightweight single-file)*, and create your owner account.

### Helpful CLI Commands

```bash
meghify status                                # service state
meghify logs                                  # follow panel logs
meghify restart                               # restart panel
meghify version                               # installed vs running vs latest
meghify update --check                        # check for a newer release
meghify update                                # upgrade with automatic rollback
meghify reset-password --email you@domain.com # recover a forgotten password over SSH
meghify uninstall --yes                       # remove panel and Meghify resources
```

---

## Architecture

```
                       ┌──────────────────────────────────┐
                       │  single static Go binary         │
                       │                                  │
   browser ──HTTP────▶ │  chi router                      │
     │                 │   ├─ /api/*   REST + SSE         │
     │                 │   ├─ /stream  live deploy logs   │
     │                 │   └─ /*       embedded React SPA │
     │                 │                                  │
     └────WebSocket──▶ │  interactive terminal (xterm.js) │
                       │                                  │
                       │  auth · jobs · deploy · notify   │
                       │  realtime · proxy · node · guard │
                       │                                  │
                       │  PostgreSQL/SQLite · Docker      │
                       └──────────────────────────────────┘
```

### Tech Stack

| Layer | Technology |
|---|---|
| **Backend** | Go 1.26, `net/http` + chi |
| **Database** | **PostgreSQL** (pgx, recommended for production) or **SQLite** (WAL, `modernc.org/sqlite`) — chosen on first run |
| **Migrations** | Plain SQL files applied automatically on boot, paired per dialect |
| **Auth & Crypto** | Argon2id, AES-256-GCM sealing, opaque hashed sessions, TOTP 2FA, `megh_` API tokens |
| **Containers & Proxy** | Official Docker Engine API, BuildKit/Railpack, Traefik dynamic routing |
| **Job Queue** | Durable database-backed worker pool + `robfig/cron/v3` *(no Redis needed)* |
| **Frontend** | React 19, TypeScript, Vite 7, Tailwind CSS v4, TanStack Router/Query, Recharts, xterm.js |
| **Typography & UI** | Inter + JetBrains Mono, dark & light themes, reusable operator component kit |

---

## Documentation

| Guide | Description |
|---|---|
| [docs/install.md](docs/install.md) | Preflight checks, install modes, CLI flags, update/rollback, uninstall, troubleshooting |
| [docs/concepts.md](docs/concepts.md) | Projects, environments, applications, containers vs images, volumes, glossary |
| [docs/github-apps.md](docs/github-apps.md) | Creating GitHub Apps from the panel, repo pickers, push-to-deploy webhooks |
| [docs/deployments.md](docs/deployments.md) | Build pipeline, isolated sandbox, build packs, deployment history and logs |
| [docs/railpack.md](docs/railpack.md) | Railpack walkthrough, command overrides, `railpack.json`, SPA detection |
| [docs/s3-storage.md](docs/s3-storage.md) | SeaweedFS & Garage S3 object storage, buckets, scoped access keys, app injection |
| [docs/resource-usage.md](docs/resource-usage.md) | RAM/CPU/disk usage, auto-limit tables by node size, optimization checklist |
| [docs/resource-guard.md](docs/resource-guard.md) | Sustained detection windows, throttle→stop escalation, host emergency protection |
| [docs/malware-removal.md](docs/malware-removal.md) | Host malware scanning, quarantine-first removal, automated policies |
| [docs/email-notifications.md](docs/email-notifications.md) | SMTP & direct MX delivery, DKIM/SPF/DMARC DNS records, event alerts |
| [docs/password-reset.md](docs/password-reset.md) | Email "Forgot password?" reset flow & CLI `meghify reset-password` recovery |
| [docs/ci-release.md](docs/ci-release.md) | CI checks, cross-platform release workflow, version stamping |
| [docs/update-versions/](docs/update-versions/) | Full release-by-release changelog |

---

## Security Model

- **Privileged by design:** Like Coolify and Dokploy, Meghify manages Docker containers on your servers. Treat admin sessions and `AUTH_SECRET` as root-equivalent credentials.
- **Passwords & secrets:** Passwords use **Argon2id** (one-way hash, never displayed). Stored credentials, SSH keys, GitHub App keys, and TOTP seeds are encrypted with **AES-256-GCM** using `AUTH_SECRET`.
- **Sessions & tokens:** Session tokens and password reset tokens are stored only as cryptographic hashes. Changing or resetting a password revokes active sessions. API tokens carry a `megh_` prefix.
- **Safe deletion:** Deleting a project requires removing all contained resources first, typing the project name, and confirming your account password.
- **TLS & cookies:** Set `PANEL_PUBLIC_URL` to an `https://` origin in production to enable `Secure` cookies and HSTS.
- **SSH pinning:** Remote node SSH host keys are pinned on first connection and can be supplied up front.

---

## Configuration

All settings are configured via environment variables (see [`.env.example`](.env.example)):

| Variable | Default | Purpose |
|---|---|---|
| `AUTH_SECRET` | *(required)* | Encrypts secrets at rest. Back it up alongside your database backups. |
| `DB_DRIVER` | *(unset)* | `postgres` or `sqlite`. Unset opens the first-run database chooser. |
| `DB_DSN` / `DATABASE_URL` | `$DATA_DIR/meghify.db` | PostgreSQL connection URL or SQLite file path. |
| `DATA_DIR` | `/data` | Stores database, backups, build logs, and workspaces. |
| `PANEL_PUBLIC_URL` | *(empty)* | Public `https://` URL for cookies, webhooks, and reset links. |
| `DOCKER_HOST` | `unix:///var/run/docker.sock` | Docker Engine endpoint. |
| `DOCKER_GID` | *(Compose only)* | Host Docker socket group ID. |
| `METRICS_RETENTION_DAYS` | `30` | Retention window for machine & container metrics. |
| `IMAGE_KEEP` | `1` | Old app images retained per application (running image always protected). |
| `TRUST_PROXY` | `false` | Trust `X-Forwarded-For` behind your reverse proxy. |
| `WORKER_CONCURRENCY` | `4` | Concurrent background job workers. |
| `REGISTRY_URL` | *(empty)* | Optional container registry for built images. |

---

## Local Development

Requires **Go 1.26+**, **Node 22+**, and **Docker**.

```bash
make web        # build React SPA into internal/webui/dist
make run        # build and run panel with dev settings
make dev        # hot-reload Vite (:5173) proxying to Go (:8080)
make test       # run Go test suite
make vet        # run go vet + TypeScript typecheck
make measure    # measure steady-state RAM and CPU usage
```

### Repository Layout

```text
cmd/meghify/        CLI entrypoint (panel, reset-password, metrics, housekeeping)
internal/
  api/              REST, SSE, and WebSocket handlers
  auth/             Argon2id, AES-256-GCM SecretBox, sessions, middleware
  config/           Environment & database selection config
  db/               SQLite & PostgreSQL migrations, typed repositories
  deploy/           Build pipeline & isolated sandbox
  docker/           Docker Engine client & BuildKit
  jobs/             Durable job runner & cron scheduler
  node/             SSH provisioning & remote engine tunnels
  notify/           SMTP & direct MX email sender with DKIM
  proxy/            Traefik routing & TLS
  resourceguard/    Host & container resource protection
  updateprogress/   Self-update progress tracking
  webui/            Embedded React frontend assets
web/                React 19 + TypeScript + Vite 7 + Tailwind CSS v4 frontend
docs/               Guides and release-by-release update logs
scripts/            Installer, smoke tests, and benchmarks
```

---

## Contributing

Contributions, bug reports, and feature ideas are welcome! See [CONTRIBUTING.md](CONTRIBUTING.md) and open an issue or pull request.

## License

Licensed under the **Apache License 2.0**. See [LICENSE](LICENSE).

## Acknowledgements

Inspired by [Coolify](https://coolify.io) and [Dokploy](https://dokploy.com), built from scratch in Go for teams and developers who want full self-hosted PaaS power with minimal server overhead.
