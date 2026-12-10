# Deployments

How Meghify turns a repository into a running container, and what the
application page shows while it happens.

---

## The pipeline

A deployment is one durable job:

1. **Prepare** — start a one-shot **build helper container** on the target
   engine and clone the repository inside it (`git clone --depth 1` of the
   tracked branch).
2. **Build** an image according to the application's build pack.
3. **Push** to the registry when one is configured (optional).
4. **Release** — a rolling swap: the replacement container is created beside
   the running one under a temporary name, started and health-checked, the old
   container is retired, and the new one is renamed into the application's
   name. There is no window without a running container, and a replacement
   that fails its health check never replaces anything. (An application that
   publishes host ports must release them first, so for those the old
   container stops just before the new one starts.)
5. **Hooks** — when configured, the pre-deployment command runs inside the
   previous container before the swap and the post-deployment command runs
   inside the new one once it is live. A failing hook fails the deployment.

Progress streams to the deployment log (durable, replayable) and to open
browsers over SSE.

## The build sandbox

A build executes arbitrary repository code (`npm ci`, compilers, arbitrary
`RUN` steps), and that code is what can take a small server down. Meghify
therefore runs Dockerfile, nixpacks and railpack builds inside an **isolated
Docker-in-Docker daemon** — the build sandbox — and not against the engine
that runs the panel and the applications:

```
panel ──> helper container ──> build sandbox (meghify-buildd, limited CPU/RAM)
                                     │  builds the image
                                     ▼
                              save + load ──> host engine ──> release
```

- The sandbox is a `docker:29-dind` container (override with
  `BUILD_SANDBOX_IMAGE`) holding a private image cache in the
  `meghify-build-cache` volume, on its own `meghify-build` network.
- It is **resource-limited**: `BUILD_CPU_LIMIT` and `BUILD_MEMORY_LIMIT`.
  When unset, the limits adapt to the node: builds get **half of the node** —
  CPU clamped to 1–4 cores (a 2-core VPS gives builds one core so the panel
  and apps keep the other) and RAM clamped to 1–8 GiB (half). Explicit
  overrides are enforced: when a running sandbox no longer matches
  `BUILD_CPU_LIMIT`/`BUILD_MEMORY_LIMIT`, the next deployment recreates it
  (the `meghify-build-cache` volume survives, so nothing cold-builds). Limits
  are logged at sandbox creation. Operators can also pin overrides from
  **Servers → Build sandbox**, which sit *above* the env values in
  precedence (panel override → env → auto) and apply the same way; that
  section shows detected node facts, auto values, overrides and effective
  limits side by side, with warnings. The cache ceiling follows the same
  precedence via `EffectiveCacheKeep`.
- The built image is transferred to the host engine with a compressed
  `docker save`/`docker load` before the release step.
- Docker Compose stacks are the exception: `docker compose up` must create
  the application containers on the host engine, so compose deployments keep
  the mounted engine socket.
- `BUILD_SANDBOX` selects the behavior: `auto` (default) falls back to
  the legacy socket-mounted helper when nested Docker is not permitted, `on`
  makes a sandbox failure an error, `off` disables the sandbox entirely.
- **An idle sandbox is stopped automatically.** `BUILD_SANDBOX_IDLE_TIMEOUT`
  (default **15m**) measures build inactivity; after that the panel stops the
  sandbox container, releasing the Docker daemon's memory. The panel also stops
  it at startup, when no build can be running. The next deployment starts it
  again and reuses the `meghify-build-cache` volume, so the first build after
  an idle period is not a cold build. Set `0` to keep it running continuously.
  Restarting is the normal path — the deployment detects the stopped sandbox
  and starts the **same container** again (`restarting idle build sandbox` in
  the log); it is recreated only when it cannot start at all (next bullet).
- **The sandbox heals itself at deploy time.** If a stopped sandbox cannot
  start — e.g. its network was pruned while it slept, stranding its
  endpoints — the deployment recreates the container automatically (the
  build-cache volume survives) instead of failing every build until an
  operator intervenes. Network cleanup likewise never removes a network a
  stopped container is still attached to, and the host-engine fallback
  mounts the engine socket so builds can still proceed there.
- **Builds can reach sibling services by name.** A build process cannot use
  user-defined-network DNS (there is no network attached to a build), so
  `next build` running against a database service would fail to resolve its
  host. Before every Dockerfile and nixpacks build the panel assembles the
  `--add-host name:ip` entries of the application's private network — the
  same mapping Coolify passes to each build — so code that renders against a
  real service during prerendering works.
- Nixpacks builds go through the same two steps Coolify uses:
  `nixpacks build --out` only generates the Dockerfile, and the panel then
  runs `docker build` itself — that is why the host entries and the image
  labels above are possible at all.

## The build helper container

The panel itself is deliberately minimal: its image is distroless and carries
neither git nor nixpacks. Every git, buildpack and compose command runs inside
a disposable helper container — the same model Coolify uses. Two consequences:

- the host running the panel needs only Docker; and
- build tools never bloat the panel's own image or host.

The image is Meghify's own — `ghcr.io/tamalmaity-dev/meghify-helper:<version>`,
published by every release (Alpine plus git, nixpacks, railpack, and the
docker CLI with buildx and compose). `BUILD_HELPER_IMAGE` overrides it if you
want to pin your own image; it needs `git`, `nixpacks`, `railpack` and the
`docker` CLI on `PATH`. Helper containers are named `meghify-builder-…` and
are removed when the deployment ends, when it is killed, when it times out,
and when the panel restarts. If the image cannot be pulled, the panel
falls back to running the tools on its own host, which keeps older installs
with those tools working.

### Keeping builds light

Builds are CPU-heavy, so at most `BUILD_CONCURRENCY` deployments (default
**1**) build at the same time — a deployment that has to wait says so in its
log. The sandbox caps every build's CPU and memory (see above); the helper
container inherits the same caps.

### Stuck builds cannot hang the panel

A deployment is bounded by `DEPLOY_TIMEOUT` (default **45m**, covering build,
image transfer, release and health checks). Coolify uses the same idea (a
one-hour queue job timeout, configurable per server). When the deadline hits,
the helper container is removed — which kills the build process with it — and
the deployment fails with a message in its log. A running build can also be
killed from the UI: open the deployment's build output and press
**Kill build** (the endpoint is `DELETE /api/deployments/{id}`).

If the panel itself is killed mid-deployment (OOM, reboot, `systemctl
restart`), startup recovery marks the in-flight deployment **canceled**
("interrupted by a panel restart"), restores the application's status from its
container, removes orphaned helpers and deletes half-created rolling-release
containers — so the next deploy is never blocked by a stuck row. Dokploy does
the same at boot (`initCancelDeployments`).

## Storage: images, build cache and cleanup

Every build tags a fresh image stamp, so without care small VPS disks fill up
quietly. These guards keep it in check:

- **Release trim** - right after a successful release the application's image
  repository is cut down to the `IMAGE_KEEP` (default **1**) newest tags. The
  image the running container serves from is always protected; only running
  containers protect an image from retention. Stopped leftover containers of
  the same application (left behind by interrupted releases) are removed
  first, since the engine refuses to delete an image any container was
  created from and they would otherwise pin their images forever. Only images
  stamped by this panel (`meghify.application`) or tags in an application
  repository the panel has already stamped are swept, so an unrelated image
  on the same engine is left alone. Tags under the panel's own
  `meghify.local/` registry namespace count as panel-stamped even when the
  image list carries no labels.
- **Bounded build cache** — `BUILD_CACHE_KEEP` (auto-sized by node RAM when
  unset: 2 GB on ≤4 GB nodes, 4 GB at 8 GB, 6 GB at 16 GB, 8 GB above) caps the
  Docker build cache, on the engine and inside the build sandbox — including
  the railpack docker-container builder's cache, pruned through buildctl in
  the builder container (the embedded-builder prune cannot reach it). The
  bound is enforced right after every release, not only at cleanup time, and
  a prune keeps the most recently used records first (nixpacks' `--cache-key`
  mounts survive as long as they fit the bound). `0` disables the bound.
- **Orphaned application state is reclaimed** - cleanup removes application
  containers whose `meghify.application` label points at a deleted record. It
  does this before the image sweep, so a stopped container cannot protect its
  old image forever. A nil application list (database unavailable) skips the
  pass instead of treating everything as deleted.
- **Superseded helpers die with the release** — images from the helper
  repository that do not match the running panel's helper (older
  `meghify-helper:v0.6.x` tags after an upgrade) are removed by every cleanup
  pass. A pinned `BUILD_HELPER_IMAGE` is exactly what survives; application
  repositories and images the operator brought themselves are out of scope.
- **Superseded proxy images** - cleanup keeps only the configured
  `PROXY_IMAGE` tag. After an upgrade from `traefik:v3.3` to `v3.7`, the old
  version is removed unless a container still references it.
- **Hourly gc** — the panel's `gc` job also sweeps dangling images on both
  engines, the same pass that prunes old metrics rows.
- **Scheduled cleanup on the server page** — the local server's **Docker
  cleanup** section stores a five-field cron schedule, an optional host-disk
  threshold, and opt-in volume/network removal in SQLite. A minute tick
  enqueues a durable `docker_cleanup` job when the schedule is due, so the
  schedule survives panel restarts. Application images keep the `IMAGE_KEEP`
  rollback window, or only the images current containers reference when
  **Remove retained images** is selected. Unused-volume and unused-network
  removal is label-scoped to `meghify.managed=true`; unrelated Docker
  resources never participate. Every scheduled and manual run is recorded
  with its status, duration, reclaimed bytes and error in the server page's
  **Recent executions** list.

The dashboard's **Docker disk usage** card shows the four `docker system df`
categories (images, build cache, volumes, containers), what the sandbox's own
daemon holds, and the largest objects. **Free up space** runs a safe cleanup
pass on demand (`POST /api/docker/cleanup`): it never applies the opt-in
volume/network removal or the aggressive image-retention setting. The server
page's **Run cleanup** button sends `?applyOptions=1` so the configured
advanced options do apply there, and the same settings drive scheduled runs.

## Every release is confirmed

The rolling release starts the replacement first, health checks it (when the
application has a health check, for 90s), retires the old container only
afterwards, and reverts on failure — the domain never serves a half-released
application. Containers **without** a health check get a short startup
confirmation instead: a container that exits inside the first seconds (a
missing environment variable, an OOM kill, a broken start command), or one
whose restart policy is already counting restarts, fails the deployment. The
container's own recent output is copied into the deployment log, so the
failure explains itself without a trip to the server shell — and the previous
deployment keeps running.

## Build packs

| Pack | What runs |
|---|---|
| **Railpack** (default for auto-detect) | Railway's successor to nixpacks: native (Mise) builders instead of Nix layers — smaller images, faster warm rebuilds. Two-step inside the helper+sandbox like nixpacks (prepare → frontend build on the persistent `meghify-railpack` builder), so labels, `--add-host`, secrets and caching all work; see [How Railpack builds work in Meghify](#how-railpack-builds-work-in-meghify) |
| **Nixpacks** | `nixpacks build` detects the stack and produces the image; two-step plan + panel-controlled `docker build`, so it additionally supports build-time `--add-host` entries and image labels |
| **Dockerfile** | `docker build` with the repository's Dockerfile; build args come from `build`-scope environment variables |
| **Docker Compose** | the compose definition stored on the application is applied with `docker compose up -d` |
| **Docker Image** | the reference in the repository field is pulled and released as-is |

The **Base directory** setting scopes the build to a subdirectory for every
pack.

Nixpacks gets every `build`-scope environment variable as `--env`, and
defaults `NIXPACKS_NODE_VERSION` to **22** (`BUILD_DEFAULT_NODE_VERSION`)
unless the application sets it. Without that default nixpacks falls back to
the end-of-life Node 18 whenever `package.json` has no `engines` field, which
breaks current Next.js dependencies.

### How Railpack builds work in Meghify

> User guide: [Railpack Builds](railpack.md) covers selecting the pack,
> command overrides, `RAILPACK_*` variables, `railpack.json`, static-site
> detection and troubleshooting. This section is the implementation detail.

Railpack is Railway's successor to Nixpacks. Instead of generating a
Dockerfile around a Nix store, it analyzes the repo, writes a **build
plan**, and executes that plan as a BuildKit frontend graph: tools are
installed by Mise as prebuilt binaries (exact versions from your
lockfiles and `engines`), each step is its own layer, and the solver
runs independent steps in parallel. Base images land ~38% smaller
than Nixpacks' for Node, and rebuilds hit far more cache because
invalidation is per-step. In Meghify the build is **two-step** — like
nixpacks, the plan is generated first and the panel then owns the
`docker buildx build` invocation, which is what makes image labels,
build-time `--add-host` entries, `--secret` mounts, the shared cache
key and `--no-cache` possible (the one-step `railpack build` CLI
offers none of those controls). Everything runs inside the build
helper against the build sandbox (see above); the finished image is
transferred to the host engine at the end.

The deployment runs these stages, in order:

1. **Preflight.** The railpack binary must exist in the helper (it
   does not on arm/v7 — there the build falls back to nixpacks with a
   log line), and `docker buildx version` must answer. A helper
   without buildx fails here with a clear message instead of a
   mid-build CLI error.
2. **Prepare.** `railpack prepare` inspects the base directory and
   writes `railpack-plan.json` plus `railpack-info.json`. Every
   build-scope variable is passed with `--env`, which registers its
   *name* as a secret in the plan; the *value* only reaches the build
   later, as a BuildKit secret. A `railpack.json` in the base
   directory is picked up automatically. Exit code 75 (Railpack's
   "transient") is retried once.
3. **Builder ensure.** The build runs on a named docker-container
   builder, `meghify-railpack`, living in the sandbox daemon (Coolify
   and Dokploy use the same pattern). Before building, stale state is
   reconciled (a builder container this helper doesn't know, or one
   whose buildkitd died, is removed — its state volume, i.e. the
   build cache, is kept), the builder is created/reused, and
   `docker buildx inspect --bootstrap` must succeed (three attempts)
   before the build starts. The builder persists across deployments;
   its buildx metadata lives in the `meghify-buildx-config` volume so
   each ephemeral helper can address it, and the sandbox idle sweep
   stops the whole daemon (releasing its RAM) when nothing builds.
4. **Frontend build.** `docker buildx build --builder meghify-railpack
   --network host --load` with
   `BUILDKIT_SYNTAX=ghcr.io/railwayapp/railpack-frontend:v<version>`,
   `--build-arg cache-key=<application id>`,
   `--build-arg secrets-hash=<hash of the build vars>` (secret
   rotation invalidates layers), one `--secret id=<name>,env=<name>`
   per build variable, panel labels (`meghify.application`,
   `meghify.environment`), `--add-host` entries for the application
   network, and `--no-cache` on forced rebuilds. The frontend
   version always matches the CLI that wrote the plan: the helper
   image pins `RAILPACK_VERSION` and exports it, and GHCR tags carry
   the `v` prefix.
5. **Static-plan recovery.** A plan whose deploy command runs Caddy
   is a static (SPA) plan. If such a build fails because the app
   produced no static output directory — Railpack regex-detects
   Next.js exports (`output: 'export'` anywhere in `next.config`),
   so conditional configs on server apps mis-detect — and the user
   did not explicitly force static mode with
   `RAILPACK_SPA_OUTPUT_DIR`, Meghify re-prepares once with
   `RAILPACK_NO_SPA=1` and rebuilds as a server deployment. A cheaper
   pre-check runs before the first prepare: a Next.js app with API
   routes (`app/api`, `pages/api`, also under `src/`) or middleware
   can never be a pure static export, so SPA mode is disabled up
   front for it and the doomed static pass (minutes of install +
   build) never runs. The pre-check is skipped when the user set
   `RAILPACK_NO_SPA` or `RAILPACK_SPA_OUTPUT_DIR` themselves.
6. **One-step fallback.** If the frontend build still fails, the
   builder container's logs are dumped into the deployment log and
   the one-step `railpack build` CLI runs against a freshly booted
   plain builder via
   `BUILDKIT_HOST=docker-container://buildx_buildkit_meghify-railpack0`
   (the URI's last component must be the builder *container* name,
   not the instance name). This path cannot apply panel labels or
   `--add-host` entries.
7. **Transfer.** The image is saved out of the sandbox and loaded
   into the host engine; the sandbox copy is deleted, while the
   builder and its cache stay for the next deploy.

Two builder details matter operationally. The builder is first
created with GC flags in the form buildkitd actually accepts —
`--oci-worker-gc=true --oci-worker-gc-keepstorage=2000,10000,20480`
(reserved/free/maximum in **bare MB integers**; buildkitd `ParseInt`s
each part, so a unit suffix like `20GB` is a fatal startup error and
the container restart-loops, and `--oci-worker-gc-keepduration` does
not exist in buildkitd v0.35 at all). If that builder still refuses
to boot, its logs are dumped and it is retried completely plain, the
way Coolify and Dokploy create theirs. And the builder's cache is
bounded by the same `BUILD_CACHE_KEEP` ceiling as every other cache:
sandbox cleanup prunes it through `buildctl` inside the builder
container after each release and on cleanup runs — the embedded
`docker builder prune` cannot reach a docker-container builder's
cache.

Configuration, in precedence order (panel fields beat variables,
variables beat auto-detection):

| Knob | Where | Effect |
|---|---|---|
| Install / Build / Start command | Build & deploy card (Railpack strategy) | Passed to prepare as `RAILPACK_INSTALL_CMD` / `RAILPACK_BUILD_CMD` / `RAILPACK_START_CMD`. A custom start command also disables SPA detection |
| `RAILPACK_NO_SPA=1` | Build variable | Disable static-site handling for this app (first-pass alternative to the automatic recovery in stage 5) |
| `RAILPACK_SPA_OUTPUT_DIR=<dir>` | Build variable | Force static mode serving that directory; also-explicit enough that the stage-5 recovery leaves the plan alone |
| `RAILPACK_PACKAGES`, `RAILPACK_BUILD_APT_PACKAGES`, `RAILPACK_DEPLOY_APT_PACKAGES`, `RAILPACK_DISABLE_CACHES`, `RAILPACK_NODE_VERSION` | Build variables | Extra Mise packages, apt packages for build/final image, cache control, Node version pin |
| `railpack.json` | Repository root of the base directory | Provider override, packages, custom steps/caches, deploy start command and apt packages — see Railpack's configuration-file reference |

Reserved Docker client variables (`DOCKER_HOST`, `DOCKER_CONFIG`,
`BUILDKIT_HOST`, `BUILDX_CONFIG`, `DOCKER_CONTEXT`,
`DOCKER_BUILDKIT`, `DOCKER_CERT_PATH`, `DOCKER_TLS*`,
`DOCKER_API_VERSION`, `BUILDX_BUILDER`) are filtered out of the
Railpack build env — exported into the build script they would
redirect the docker CLI/buildx away from the sandbox daemon — and
the nixpacks-only `NIXPACKS_NODE_VERSION` default is not passed.

Troubleshooting from the deployment log alone:

| Symptom | Meaning |
|---|---|
| `railpack-frontend:<tag>: not found` | Frontend/CLI version mismatch — the helper image is not the one the panel release expects; update/redeploy so the matching helper is pulled |
| `Container … is restarting, wait until the container is running` | buildkitd is exiting at startup; the builder container's last log lines are dumped directly above the failure |
| `copy /app/out: not found` | Static-plan mis-detection; Next.js servers with API routes/middleware are caught by the pre-check before the first build, and stage 5 re-plans as a server automatically otherwise (or set `RAILPACK_NO_SPA=1`, or a Start command) |
| `failed to get buildkit information` in the one-step fallback | `BUILDKIT_HOST` doesn't name a running builder container; Meghify sets the container name — check the dumped builder logs for the underlying boot failure |
| `railpack is not available in the build helper … falling back to nixpacks` | arm/v7 (no Railpack release); the deployment continues on Nixpacks |

## Automatic domains

An application created without a domain gets one:
`<name>-<id>.<server-ip>.sslip.io`, served over plain HTTP. sslip.io resolves
any subdomain that carries an IP back to that IP, so the app is reachable
immediately with no DNS work — replace it with a real domain any time from
the application's **Domains** card.

## Domains

Each domain carries its own routing options, edited from the Domains card:

| Option | Meaning |
|---|---|
| **Protocol** | `https` generates a TLS router plus a plain-HTTP companion; `http` routes plain traffic only |
| **Internal port** | overrides the application port for this domain |
| **Path** | a path prefix (e.g. `/api/v3`) the domain routes |
| **Protocol redirect** | for TLS domains: send `http://` to `https://` (the app-level **Redirect HTTP to HTTPS** switch sets the default and applies to existing domains) |
| **WWW redirect** | no redirect, redirect the apex to `www`, or redirect `www` to the apex. The router matches both names and permanently redirects the alternate; both names need DNS records |
| **Search indexing** | indexable, or no index to add an `X-Robots-Tag: none` middleware |
| **TLS certificate** | the shield action inspects the live certificate on port 443 and shows issuer, validity, DNS names and whether the chain is trusted |
| **DNS status** | **Check All DNS** (or the row's check) resolves the host and compares it with the server's public address: *DNS matches*, *DNS mismatch* or *Not checked* |

Leaving **Internal port** empty follows the application's **Container port**.
When the application port changes, domain overrides that merely repeated the
old value are returned to inherited mode; a deliberately different per-domain
port is kept.

Each application has its own network namespace, so **different applications can
all listen on the same internal port** (for example 3000). Change **Container
port** only when the process inside that container really listens elsewhere.
Meghify passes its value as `PORT` unless the application defines `PORT`
itself, which keeps common Node, Next.js, Rails and .NET runtimes aligned with
the proxy. A hard-coded port in the app must still match the value in the
Networking card.

Routing is a **dynamic configuration file per application**, served through
Traefik's file provider — the architecture Dokploy uses. The panel drafts the
file from the Domains card's rows and copies it into the running proxy through
the Docker API: paired `https-<app>-<n>` / `http-<app>-<n>` routers with
per-domain services that address the application container by its stable name
(`meghify-<app>:<port>`), `gzip`, the per-domain redirect middleware, the
optional `X-Robots-Tag: none` header and — when `ACME_EMAIL` is configured —
the `letsencrypt` certificate resolver.

Two consequences worth knowing:

- **Domain edits apply immediately**, without redeploying: change a path,
  port, protocol or redirect and the route flips in place while the container
  keeps running.
- Routing also **does not depend on a deploy finishing**. Until the replacement
  container is confirmed, the old release (or nothing at all) sits behind the
  route, so a missing container answers Traefik's `502 Bad Gateway` rather than
  the bare "404 page not found" the old label-based routing produced.

Adding a domain is therefore hot too: no redeploy is needed for the new host,
path, port or TLS choice. Redeploy only when the **container port**, image or
runtime environment changes.

**Search indexing** is a real routing option, not only a table checkbox. When
it is off, the generated router carries an `X-Robots-Tag: none` middleware;
compliant crawlers see that header. It is a request to crawlers, not a firewall,
so it does not stop scrapers that ignore it.

`ACME_EMAIL` is part of the proxy container's command. When it is empty, the
panel falls back to the first admin account's signup email, so a fresh install
does not need a second environment edit before trusted HTTPS works. An explicit
`ACME_EMAIL` always wins. Changing the effective address recreates the proxy on
the next panel restart or route reconcile, while the `traefik-letsencrypt`
volume keeps the certificates. A TLS domain can only get a trusted certificate
when the effective address is set, DNS matches and ports 80/443 are reachable;
without it Traefik serves its fallback certificate.

The **Regenerate hostname** action in the domain dialog creates a fresh random
`sslip.io` name for applications that use the automatic address. Saving the new
host updates the application's primary link and the route immediately.

Routers and middlewares live in the proxy's `meghify-proxy-cfg` volume, so the
files survive proxy recreations and restarts.

## The reverse proxy

Domains are served by a Traefik instance the panel deploys on demand: the
first deployment of an application that has domains ensures `meghify-proxy`
runs with the file provider watching `/etc/traefik/dynamic` (the routing
volume), joins the application to the shared `meghify` network, and uploads
the routing snapshot. Docker-compose installs ship Traefik with the panel;
systemd installs get it created here on first use. A proxy from an older
panel generation is recreated automatically on the next deploy or panel
restart.

| Variable | Default | Effect |
|---|---|---|
| `PROXY_IMAGE` | `traefik:v3.7` | the proxy image; empty disables proxy management. Needs Traefik v3.6+ (older releases cannot talk to Docker Engine 29) |
| `PROXY_HTTP_PORT` / `PROXY_HTTPS_PORT` | `80` / `443` | host ports the proxy binds — change them when another proxy already owns those ports |
| `ACME_EMAIL` | empty (falls back to the first admin's signup email) | registers a Let's Encrypt account; without an effective address, HTTP routing still works and HTTPS serves Traefik's fallback certificate |

If the proxy cannot start (both ports taken by something else, for example),
the deployment still succeeds and says so in the log; the application keeps
its published ports.

The proxy's entrypoints are named `http` (port 80) and `https` (port 443),
matching the router definitions in each application's dynamic file.

## Credentials

Private repositories clone with a short-lived GitHub App installation token
minted per build (see [github-apps.md](github-apps.md)). The token never lands
in `.git/config` or the deployment log — build output is redacted — and the
helper container, with everything inside it, is destroyed when the build
finishes.

## What the application page shows

- **Deployments** — a searchable history: status, source (manual or webhook),
  commit and message, when the build started, how long it took, and the server
  it ran on. Pick a row to open its log.
- **Deployment logs** — build output for the selected (or latest) deployment,
  live over SSE while the build runs, with find-in-logs, download and refresh
  controls.
- **Runtime logs** — the container's stdout/stderr, streaming live with
  **Stream live**, a tail selector (100 / 500 / 2000 / all), find-in-logs and
  download.
- **Networking** — the container port the proxy routes to, published
  `hostPort:containerPort` mappings, and the routing configuration the proxy
  serves (read-only; it updates immediately when the Domains card changes).
- **Runtime** — CPU and memory ceilings for the container, the
  pre/post-deployment command hooks, and per-application resource-guard
  overrides. Saved limits are pushed to a running container immediately where
  the engine is reachable; **Apply limits now** forces them onto the current
  container without a redeploy.
- **Danger zone** — a two-step delete: pick the cleanup options (volumes,
  networks, server configuration files, Docker cleanup of unused images and
  the builder cache), then type the resource name to confirm. The container is
  stopped and removed, the volume records go with the application, and the
  selected resources are cleaned up.
- The header's **Actions** menu redeploys with or without cache, restarts and
  stops the application.

## Resource protection

The panel-wide policy lives on the **local server page → Resource protection**
and applies to application containers on every managed server. It is a
backstop for applications whose own CPU or memory ceilings are missing or too
generous:

- **CPU** is measured as a percentage of total host CPU and must remain above
  the threshold for the whole duration. The default is 90% for 10 minutes,
  which throttles the container and records a notification. Per-application
  overrides can choose notify, throttle or stop.
- **Memory** is measured against the container limit, or host RAM when no
  limit is set. The default is 90% of the limit for 5 minutes, which stops the
  container. A stopped-by-guard application stays stopped; it is not
  auto-restarted.
- **Host memory emergency** watches the whole machine. At 95% for 2 minutes it
  stops the largest protected application on that server, even if that
  application was below its own threshold.
- New containers get a five-minute start grace period. After an action the
  application enters a cooldown before the guard can act again.
- The guard skips applications during deployment. Services, databases, the
  panel, proxy, build sandbox and terminal helpers are never targets.
- The guard samples every 30 seconds. It is not a replacement for hard
  per-container limits: cgroups act every instant, while the guard confirms
  sustained pressure first.

CPU throttling changes the live container only. The saved limit returns on the
next deployment, or immediately with **Apply limits now**. Compose stacks are
currently managed as a stack and are not individually guarded.

## See also

An in-depth study of how Coolify and Dokploy build and route — proxies,
domains, nixpacks/railpack/Dockerfile/static builds, health gating — with
side-by-side comparisons against Meghify, lives in
[coolify-dokploy-analysis.md](coolify-dokploy-analysis.md).
