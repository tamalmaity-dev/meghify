# Meghify

A lightweight, self-hostable PaaS. Deploy applications from Git, provision
databases, and route domains on your own hardware.

The open-source alternative to Vercel, Netlify, and Heroku, built for VPS,
bare-metal servers, and Raspberry Pi.

**The point of difference is cost to your machine.** A comparable panel
Coolify or Dokploy idles at 350 MB-1.2 GB of RAM across several processes and
containers. Meghify holds about 16 MB working set as a single static binary
with the database inside the same process, and uses effectively no CPU when
idle. On a 2 GB VPS that difference is most of the machine.

```
                            idle RAM        idle CPU        processes
Coolify (PHP stack)         ~750-1200 MB     5-7%            7+
Dokploy (Node + Next.js)    ~350-450 MB      <2%             4+
Meghify (Go + SQLite)       ~16 MB           ~0%             1
```

---

## What it does

- **Deploy applications** from GitHub, GitLab, Bitbucket, or Gitea with a
  Dockerfile, Docker Compose, or an auto-detecting build pack.
- **Connect GitHub with a GitHub App** created from the panel — private
  repositories, a repository picker, and redeploys on every push.
- **Provision databases** (PostgreSQL, MySQL, MariaDB, Redis, MongoDB) with a
  generated root password that is returned once and stored encrypted.
- **Route domains** with automatic HTTPS through Traefik.
- **Manage several servers** from one dashboard over SSH.
- **Stream build and runtime logs** live.
- **Open a shell** on any server or inside any running container from the
  Terminal page, with a keepalive connection, reconnect, themes and font
  controls (admins).
- **Protect the host** with per-application CPU and memory limits plus a
  resource guard that watches applications, databases, compose services and
  the build sandbox on every server: sustained-window detection with
  throttle→stop escalation and automatic limit restore, memory-leak
  projection, and host memory/CPU/disk emergencies — including a 98%/30s
  fast path — that stop the single worst offender before it can take the
  VPS or other projects down (admins).
- **Scan for and remove malware on the host** — a signature/heuristic sweep
  (miners, reverse shells, persistence, rogue accounts, suspicious files)
  whose conclusive findings can be removed from the panel: processes killed,
  files quarantined (restorable, never blindly deleted), persistence stripped
  after backup. One switch turns on automatic removal after every scan;
  daily/weekly unattended scans are built in (admins).
- **Automate work** with a durable job queue that needs no Redis.

---

## Architecture

```
                       ┌──────────────────────────────────┐
                       │  one static Go binary            │
                       │                                  │
   browser ──HTTP────▶ │  chi router                      │
     │                 │   ├─ /api/*   REST + SSE         │
     │                 │   ├─ /stream  live deploy output │
     │                 │   └─ /*       embedded React SPA │
     │                 │                                  │
     └────WebSocket──▶ │  container terminal (xterm.js)   │
                       │                                  │
                       │  auth  ·  jobs  ·  deploy        │
                       │  realtime  ·  proxy  ·  node     │
                       │                                  │
                       │  SQLite/Postgres · Docker Engine │
                       └──────────────────────────────────┘
```

### Why these choices

**Go for the backend.** A single static binary with no CGO. The panel is a
control plane: a handful of admin users, low write throughput, reads dominating.
That is close to the worst case for an interpreted runtime and the best case for
a compiled one. The React SPA is compiled into the binary with `embed`, so
production is one file and one process.

**Pick your database on first run.** The control plane is a handful of admin
users with low write throughput, so both supported stores fit: **PostgreSQL**
(recommended for production - concurrent access, external backups,
replication/HA and running the store outside the panel) or **SQLite** (one file
in `DATA_DIR`, no extra container or memory, ideal for a small single-server
install). A fresh install asks once and stores the answer in
`DATA_DIR/database.json`; setting `DB_DRIVER`, `DB_DSN` or `DATABASE_URL` skips
the chooser, and an existing `meghify.db` is picked up automatically when
upgrading. Migrations ship for both dialects and the repository layer is
dialect-agnostic: `?` placeholders are rebound to `$n` at the pgx driver
boundary.

**No Redis.** The job queue is a table. Workers claim rows with a guarded
`UPDATE`; the queue works on both SQLite and PostgreSQL, but a single panel
instance is still the supported topology and multi-instance/HA deployment is
deferred. Cron schedules fire by enqueuing, which means a restart never loses a
schedule.

**SSE for logs, WebSocket only for the terminal.** Deployment output and status
flow one way, so a server-sent event is cheaper to hold open than a WebSocket
hub. The only bidirectional socket is the container shell, where the browser has
to send keystrokes.

**Traefik for the proxy.** It reads routing rules from container labels, so the
panel only sets labels when it creates a container and TLS then happens with no
proxy API calls.

---

## Tech stack

| Layer | Choice |
|---|---|
| Backend | Go 1.26, `net/http` + chi |
| Database | SQLite (WAL) via `modernc.org/sqlite` or PostgreSQL via `pgx` - chosen on first run |
| Queries | `database/sql` with typed repositories |
| Migrations | Plain SQL files, applied at boot, one per dialect |
| Auth | Argon2id, opaque session tokens, TOTP 2FA, `megh_`-prefixed API tokens |
| Docker | Official Engine API client, BuildKit builds over tar contexts |
| Remote nodes | `golang.org/x/crypto/ssh` + a local TLS tunnel to the remote engine |
| Queue | Database table + `robfig/cron/v3` |
| Frontend | React 19 + TypeScript + Vite 7 |
| UI | Tailwind CSS v4, radix primitives, lucide icons, Recharts, xterm.js |
| Real-time | Server-Sent Events + TanStack Query |

---

## Quick start

Requirements: Docker, and a machine with at least 512 MB of RAM. There is no
separate cache to install. On first launch the panel asks whether to use
PostgreSQL (recommended for production) or SQLite; PostgreSQL can be installed
as a managed container or you can connect an existing server.

```bash
# 1. Clone and configure
git clone https://github.com/tamalmaity-dev/meghify.git
cd meghify
cp .env.example .env

# 2. Set the secret that encrypts credentials at rest
SECRET=$(openssl rand -hex 32)
sed -i "s|^AUTH_SECRET=.*|AUTH_SECRET=$SECRET|" .env

# 3. Let the nonroot panel container use the host Docker socket
SOCKET_GID=$(stat -c '%g' /var/run/docker.sock)
sed -i "s|^DOCKER_GID=.*|DOCKER_GID=$SOCKET_GID|" .env

# 4. Run
docker compose up -d
```

Then open `http://your-server:8080`, choose the control-plane database
(PostgreSQL is recommended; SQLite needs nothing else), and create the first
admin account. That account is the owner; self-registration stays closed unless
you set `ALLOW_SIGNUP=true`.

### One-line install

On a fresh VPS (Ubuntu, Debian, Fedora, Rocky/Alma, Alpine), paste one command
as root:

```bash
curl -fsSL https://raw.githubusercontent.com/tamalmaity-dev/meghify/main/scripts/install.sh | bash
```

The installer mirrors the Coolify/Dokploy flow: it **checks the machine
first**, then installs, then prints a clickable link to the panel.

Preflight checks (reported individually, install aborts before touching
anything if one blocks):

- Linux kernel + distribution (Ubuntu, Debian, Fedora, RHEL/Rocky/Alma, Alpine,
  Arch via the Docker install path) and architecture (amd64, arm64, armv7)
- root access, and a download tool (curl or wget — no other host packages)
- memory: 512 MB floor, 700 MB+ comfortable; disk: 2 GB free
- the chosen port is not already taken
- Docker engine + compose plugin — **installed automatically when missing**
  (get.docker.com). Docker powers app deploys; the panel itself is a single
  compiled binary, so no toolchain is needed on the host.

Then it downloads the latest **release binary** from GitHub (built by the
release workflow), installs it as a `meghify` systemd service, generates
`AUTH_SECRET` into `/opt/meghify/.env`, polls `/api/health` until the API
answers, and prints the final link, e.g. `http://203.0.113.4:8080`. Click it
to create the first admin account. When no release binary exists yet, the
installer falls back to compiling the source snapshot inside Docker (this
takes a few minutes on the first run).

Commands and flags (also passable through the pipe with `bash -s --`):

```bash
install.sh          install the latest release (default; `install` works too)
  --uninstall       remove the panel, its data, the meghify CLI and every
                    Docker resource Meghify created
  --update          fetch the newest release and restart the panel
  --version         print the installer, binary and running versions
  --from-source     ignore releases: build with a host toolchain
                    (git, Go 1.26+, Node 20+) instead
  --yes             answer prompts automatically (uninstall in pipes)
  --verbose         stream every command instead of hiding its output

# options through the pipe
curl -fsSL .../install.sh | PANEL_DIR=/srv/meghify APP_PORT=8443 bash
```

Afterwards the helper command manages the install:

```bash
meghify status      service state (journalctl when running under systemd)
meghify logs        follow the panel logs
meghify restart     restart the panel
meghify version     installed binary vs running API vs latest release
meghify update --check   print whether a newer release exists
meghify update      upgrade to the latest release (binary swap with
                    automatic rollback when the health check fails; Docker
                    installs are rebuilt from source instead)
meghify uninstall --yes  remove everything
```

Re-running the installer is safe: the existing `.env` (and its `AUTH_SECRET`,
and the port it carries) is preserved.

### Releases

Pushing a tag like `v0.1.0` triggers the release workflow: it builds the
frontend, cross-compiles linux amd64/arm64/armv7 binaries with the version
baked in, packages them with `docker-compose.yml` + `.env.example`, stamps
`install.sh` with the commit, and uploads everything as release assets. You
can also grab the pinned installer from a release:

```bash
curl -fsSL https://github.com/tamalmaity-dev/meghify/releases/latest/download/install.sh | bash
```

Every push to `main` runs the CI workflow (`go vet`, `go test`, web
typecheck + build).

Full details live in the docs folder:

| Doc | Contents |
|---|---|
| [docs/install.md](docs/install.md) | every preflight check, install modes, all flags, the `meghify` helper, update + rollback, uninstall, troubleshooting |
| [docs/ci-release.md](docs/ci-release.md) | the CI gates, the release workflow, how versions get stamped into binaries |
| [docs/github-apps.md](docs/github-apps.md) | connecting GitHub: creating the app from the panel, installations, repository pickers, push-to-deploy webhooks |
| [docs/deployments.md](docs/deployments.md) | the build pipeline, the isolated build sandbox, build packs, deployment history and logs |
| [docs/railpack.md](docs/railpack.md) | Railpack builds: deploy walkthrough, builder lifecycle, command overrides, railpack.json, SPA detection, variables, troubleshooting |
| [docs/resource-usage.md](docs/resource-usage.md) | RAM/CPU/storage: per-component usage, auto-limit tables by node size, dashboard measurement, optimization checklist |
| [docs/s3-storage.md](docs/s3-storage.md) | S3-compatible object storage: SeaweedFS/Garage resources like databases, buckets per project+environment, scoped access keys, attach-to-app env injection, limits |
| [docs/concepts.md](docs/concepts.md) | Core concepts: projects, environments, applications, images vs containers, volumes, lifecycle and glossary |
| [docs/malware-removal.md](docs/malware-removal.md) | host malware scan, quarantine-first removal, the automatic-removal policy and its safety guards |
| [docs/resource-guard.md](docs/resource-guard.md) | resource protection: sustained detection windows, throttle→stop escalation, leak projection, host emergencies and workload coverage |
| [docs/email-notifications.md](docs/email-notifications.md) | email notifications via your own SMTP server: provider presets (Gmail/Outlook/custom), events and setup guides |
| [docs/update-versions/](docs/update-versions/) | release-by-release update logs — what changed and how to upgrade |

---

## Local development

You need Go 1.26+, Node 22+, and a Docker engine.

```bash
make web        # build the frontend into internal/webui/dist
make run        # build and run the panel with dev settings
make test       # Go tests
make vet        # go vet + frontend typecheck
make measure    # report the panel's steady-state memory and CPU
```

For a two-process workflow with hot reload, run `make dev`. The Vite server runs
on `:5173` and proxies `/api` and the SSE stream to the Go panel on `:8080`.

### Key endpoints

| Route | Purpose |
|---|---|
| `GET` `/api/health` | Liveness |
| `POST` `/api/auth/bootstrap` | Create the first admin |
| `POST` `/api/auth/login` | Sign in |
| `GET` `/api/stream?channel=deployment:<id>` | Live build output |
| `GET` `/api/applications/{id}/terminal` | Application container shell (WebSocket, admin) |
| `GET` `/api/nodes/{id}/terminal` | Server shell (WebSocket, admin) |
| `GET` `/api/nodes/{id}/containers/{containerId}/terminal` | Container shell (WebSocket, admin) |
| `GET/PUT` `/api/docker/cleanup` | Docker cleanup schedule and options (admin) |
| `GET` `/api/docker/cleanup/history` | Recent cleanup executions (admin) |
| `GET/PUT` `/api/resource-guard/settings` | Panel-wide resource protection policy incl. host emergencies (admin) |
| `GET` `/api/resource-guard/events` | Resource-guard action history (admin) |
| `POST` `/api/malware/scans` | Start a host malware scan (admin) |
| `POST` `/api/malware/scans/{id}/remediate` | Remove malware from a scan (`all`/`selected`/`auto`, optional `dryRun`) (admin) |
| `GET/PUT` `/api/malware/settings` | Automatic-removal policy: severity floor, schedule, action families (admin) |
| `GET` `/api/malware/removals` · `/api/malware/quarantine` | Removal audit log · quarantined files with restore/purge (admin) |
| `POST` `/api/applications/{id}/apply-limits` | Push saved CPU/memory limits to the running container (admin) |
| `GET` `/openapi.json` | API schema (planned) |

---

## Configuration

Everything is an environment variable. `.env.example` documents each one with its
default. The ones that matter:

| Variable | Default | Notes |
|---|---|---|
| `AUTH_SECRET` | (required) | Encrypts secrets at rest. Losing it means re-entering every stored credential. |
| `DB_DRIVER` | (unset) | `sqlite` or `postgres`. Unset opens the first-run database chooser (PostgreSQL recommended). |
| `DB_DSN` | `$DATA_DIR/meghify.db` (sqlite) | SQLite file path or PostgreSQL connection string. |
| `DATABASE_URL` | (empty) | PostgreSQL URL; selects PostgreSQL even without `DB_DRIVER`. |
| `DATA_DIR` | `/data` | Holds the database, build logs, and workspaces. |
| `DOCKER_HOST` | `unix:///var/run/docker.sock` | The engine the panel talks to. |
| `DOCKER_GID` | (required in Compose) | Host group that owns the Docker socket, so the nonroot container can use it. |
| `IMAGE_KEEP` | `1` | Built images retained per application; the running container's image is always protected. |
| `TRUST_PROXY` | `false` | Trust `X-Forwarded-For` only behind your own reverse proxy. |
| `WORKER_CONCURRENCY` | `4` | Concurrent jobs. |
| `REGISTRY_URL` | (empty) | When set, built images are pushed. When empty, they stay on the build node. |
| `MALWARE_AUTO_REMOVE` | `false` | Preset automatic malware removal on first boot (UI owns it afterwards) |
| `MALWARE_MIN_SEVERITY` | `critical` | Severity floor for automatic removal (`critical`/`high`/`medium`), first boot only |
| `MALWARE_SCAN_SCHEDULE` | `manual` | Unattended host scans: `manual`, `daily` or `weekly`, first boot only |

---

## Repository layout

```
cmd/meghify/        entrypoint, job registration, housekeeping
internal/
  api/              HTTP routes and handlers
  auth/             password hashing, encryption, sessions, middleware
  config/           environment configuration
  db/               migrations, repositories, job queue
  deploy/           the build and release pipeline
  docker/           Engine API client, BuildKit builds, tar contexts
  jobs/             durable worker pool and cron
  node/             SSH provisioning and engine tunnels
  proxy/            Traefik label generation
  realtime/         SSE hub
  webui/            embedded frontend assets
web/                React frontend (Vite)
scripts/            install, smoke test, measurement
```

---

## Security model

The panel controls the machines it runs on, so it is privileged by nature. What
that means practically:

- The container holding the panel has the Docker socket mounted, exactly as
  Coolify and Dokploy do. Anyone with an admin session has root on every server.
- Session tokens are opaque, hashed at rest in the database, and invalidated
  when a password changes.
- API tokens use a `megh_` prefix so they are recognisable in logs and config.
- Stored secrets, SSH private keys, and TOTP seeds are sealed with AES-256-GCM
  under `AUTH_SECRET`.
- Passwords use Argon2id (64 MB, t=2, p=4), which is affordable on a Pi.
- Registration is closed after the first admin exists.
- Set `PANEL_PUBLIC_URL` to an `https://` origin in production; the session
  cookie is then marked `Secure` and HSTS is sent.

Known gaps in the current version: database backup jobs fail with an explicit
not-implemented error (there is no dump/upload artifact or schedule runner yet),
provisioned databases are not automatically linked into application networks,
and there is no CSRF token (the API relies on cookie `SameSite=Lax`, JSON-only
requests and same-origin WebSocket checks).

SSH host keys are pinned on first connection and can be supplied up front on the
server form. Supply the fingerprint out of band when the first connection crosses
an untrusted network.

---

## Roadmap

- Git webhooks with pull-request preview deploys
- S3 backup destinations and real database dumps
- One-click service templates
- OpenAPI schema and a generated TypeScript client
- Role-based access control

---

## License

Apache 2.0. See [LICENSE](LICENSE).

## Acknowledgements

Coolify and Dokploy defined the category and shaped the feature set this project
aims at. Meghify differs mainly in the cost of running it.
