# Resource Usage & Optimization

Where Meghify's RAM, CPU and disk actually go, how each part is capped, and
the knobs that trade speed for footprint on small servers. Numbers below use
a worked example node (8 GB RAM, 96 GB disk — the class of typical small
VPS) and the formulas Meghify applies on any size.

---

## At a glance

| Resource | Biggest consumer | Hard bound | Knob |
|---|---|---|---|
| 🧠 RAM during builds | Build sandbox (dockerd + BuildKit + your build) | Half the node (min 1 GB, max 8 GB) | `BUILD_MEMORY_LIMIT` |
| 🧠 RAM idle | Panel + proxy + your apps | Sandbox stops itself after 15 min idle | `BUILD_SANDBOX_IDLE_TIMEOUT` |
| 🔥 CPU during builds | Sandbox builds, one at a time | Half the cores (min 1, max 4) | `BUILD_CPU_LIMIT`, `BUILD_CONCURRENCY` |
| 💾 Disk | Build caches inside the sandbox volume | `BUILD_CACHE_KEEP` per cache (auto by node size, ≤8 GB) | `BUILD_CACHE_KEEP`, **Free up space** |
| 💾 Disk | Application images | Newest per app kept (+ running image) | `IMAGE_KEEP` |

```mermaid
flowchart LR
    subgraph HOST["Host engine (your server)"]
        P["Panel<br/>Go binary"]
        PX["Reverse proxy<br/>Traefik"]
        A["Your apps & databases"]
        VOL[("meghify-build-cache<br/>volume")]
    end
    subgraph SBX["Build sandbox (Docker-in-Docker, capped)"]
        D["dockerd"]
        BK["BuildKit builder<br/>meghify-railpack"]
        BS["Build steps<br/>npm / next build / …"]
        D --- BK --- BS
    end
    H["Helper container<br/>git · prepare · save"]
    SBX -. "image transfer" .-> HOST
    H -. "DOCKER_HOST (tcp)" .-> SBX
    BK -. "cache lives in" .-> VOL
```

---

## 🧠 RAM: where it goes

| Component | Idle | During a build | Cap |
|---|---|---|---|
| Panel (Go binary + HTTP) | ~100–400 MB typical | same (builds run in containers) | container limit if you set one; `GOMEMLIMIT` soft-caps the Go heap |
| Reverse proxy (Traefik) | ~50–150 MB | same | — |
| Build helper | ~0 (sleeps) | clone/prepare spikes come and go | **same resolved sandbox limits** (`BUILD_MEMORY_LIMIT` or auto) |
| Sandbox dockerd + BuildKit + build steps | **0 when idle-stopped** (default after 15 min) | everything below, inside one envelope | `BUILD_MEMORY_LIMIT` or auto half-node |
| └ BuildKit builder (`meghify-railpack`) | inside sandbox | layer/cache work | shares the sandbox envelope |
| └ Your build commands (npm, compilers) | — | the actual peak | shares the sandbox envelope |
| Your applications & databases | their working set | unchanged by builds | per-app limits + [resource guard](resource-guard.md) |

The important property: **builds cannot eat the server**. The sandbox
container has a hard memory ceiling, so even a runaway `npm install` or
`next build` OOMs *inside its own envelope* while the panel, proxy and
running apps keep their share. The dashboard host graph therefore spikes
during a build and settles to panel+proxy+apps afterward — that settling is
the idle sweep working, not a leak.

### Auto limits by node size (when `BUILD_*_LIMIT` is unset)

| Node RAM | Sandbox RAM cap | | Node cores | Sandbox CPU cap |
|---|---|---|---|---|
| 2 GB | 1 GB (minimum) | | 1 | 1 core |
| 4 GB | 2 GB | | 2 | 1 core |
| 8 GB | 4 GB | | 4 | 2 cores |
| 16 GB | 8 GB | | 8 | 4 cores |
| 32 GB+ | 8 GB (maximum) | | 16+ | 4 cores (maximum) |

> [!TIP]
> **Tuning RAM.** On a node that also serves busy apps, lower the sandbox:
> `BUILD_MEMORY_LIMIT=2g` (plus `BUILD_CPU_LIMIT=2`). On a dedicated build
> node, raise it: `BUILD_MEMORY_LIMIT=8g`. Small, short-lived builds on
> tiny nodes: `BUILD_SANDBOX_IDLE_TIMEOUT=5m` frees the sandbox sooner.
> Setting `BUILD_SANDBOX=on` (below) requires the sandbox — see
> [deployments](deployments.md#the-build-sandbox).

### Idle vs building (example 8 GB node, after a deploy finishes)

```text
RAM (of 8 GB)   idle        building (typical peak)
─────────────────────────   ─────────────────────────
panel + proxy   ███ ~0.3 GB ███ ~0.3 GB
your apps       ██████ ~0.9 GB █^^^^^ ~0.9 GB  (unchanged)
sandbox         ░ ~0 GB     ████████████████ ~2–3 GB (cap 4 GB)
─────────────────────────   ─────────────────────────
host total      ~1.6 GB     ~3–4 GB peak, then settles
```

(Your mileage varies with app size; the sandbox portion is the only part
that moves, and it is the capped part.)

---

## 🔥 CPU: where it goes

Builds are CPU-heavy by nature. Meghify keeps them from starving live
traffic three ways:

- **One build at a time** by default (`BUILD_CONCURRENCY=1`) — the sandbox
  gets its capped share; panel and apps keep the rest.
- **Sandbox CPU cap** (table above, or `BUILD_CPU_LIMIT`).
- **Resource guard** watches *running* workloads (apps, databases,
  services, Compose stacks — and the sandbox itself): sustained CPU/memory
  abuse is throttled, then stopped, worst-first, without touching healthy
  projects. See [Resource protection](deployments.md#resource-protection)
  and [Resource guard](resource-guard.md).

During a build you should expect the host CPU graph to peak (your build is
using its capped share); between builds it returns to idle. A build that
never finishes is bounded by `DEPLOY_TIMEOUT` — stuck builds cannot hang
the panel (see [deployments](deployments.md#stuck-builds-cannot-hang-the-panel)).

---

## 💾 Storage: where it goes

The dashboard's **Docker storage** card breaks usage down; here is what
each slice contains on a typical server after a few deploys:

```text
Docker storage (example, ~18 GB total)
Images    ██████░░░░░░░░░░░░░░░░░░░░░  5.2 GB   app images (current + rollback), sandbox image, databases, helpers
Volumes   ██████████████████████████ 12.9 GB   overwhelmingly the sandbox cache volume ↓
Cache     ░░░░░░░░░░░░░░░░░░░░░░░░░░░  0 B     host-side cache — builds run in the sandbox, not here
Containers████░░░░░░░░░░░░░░░░░░░░░░ 16.8 MB  writable layers of running containers
```

Inside the **`meghify-build-cache` volume** (the sandbox daemon's own
storage — this is the big one):

| Contents | Bounded by |
|---|---|
| Embedded builder cache (Nixpacks/Dockerfile builds) | `BUILD_CACHE_KEEP` (auto by node size) |
| Railpack builder cache (layer + cache-mount records, in the builder's state volume nested inside) | `BUILD_CACHE_KEEP` via buildctl prune, plus buildkitd GC |
| Pulled base images (railpack-builder/runtime/frontend, nixpkgs layers, `docker:29-dind`) | dangling-image prune on cleanup |
| Sandbox container filesystems & metadata | idle stop + image prune |

Host-side **images** (5.2 GB in the example) are: your apps' current +
previous images (the previous is the rollback target; `IMAGE_KEEP=1` keeps
newest-one-plus-running), database images, the `docker:29-dind` sandbox
image, and per-version helper images (cleanup keeps only the current
release's helper).

> [!NOTE]
> **Why the sandbox volume looks "wasteful".** It is a cache, and it earns
> its keep: warm rebuilds reuse layers and cache mounts (a second build of
> the same app is mostly `CACHED` steps). After `BUILD_CACHE_KEEP` pruning
> the volume is bounded — roughly `2 × BUILD_CACHE_KEEP` of cache plus
> current base images.

### Storage knobs

| Knob | Default | Effect |
|---|---|---|
| `BUILD_CACHE_KEEP` | auto (2g–8g by node RAM) | Ceiling per build cache (host, sandbox embedded, Railpack builder). Auto-sized when unset (2g on ≤4 GB nodes → 8g on large ones — your 8 GB VPS gets 4g); set explicitly to override. First build after pruning re-downloads layers. `0` = unbounded (not recommended) |
| `IMAGE_KEEP` | `1` | Built images kept per application (running image always survives) |
| **Free up space** (dashboard) | — | Manual cleanup: prunes caches back to `BUILD_CACHE_KEEP`, old images, dangling layers. The scheduled cleanup does the same unattended |

---

## 📊 How the dashboard measures

The panel's **Infrastructure → Resources** page (admin-only) shows all of
this live in one place: CPU/memory tiles and history charts, a disk-usage
history chart, the live per-container RAM/CPU table, the Docker storage
breakdown, and an optimization panel with the effective sandbox/cache
limits, a live status checklist, **Stop sandbox now** and **Free up space**
actions. The main dashboard keeps the compact version of the same cards.
**Infrastructure → Cleanup** complements it for images specifically: every
image listed as Active (a running container uses it — protected) or Unused
(selectable), with filter, a panel-built-only toggle, a
keep-newest-N-per-repository bulk select, and one-click deletion of the
selection (the server re-checks running usage before removing anything).
Panel infrastructure images (sandbox `docker:29-dind`, proxy, helper,
terminal) are grouped as protected **system** images that cannot be
selected for deletion, and every status badge carries a tooltip
explaining its state.
The same page carries the **automatic cleanup** panel: an on/off switch,
cron schedule (daily by default) or disk-threshold trigger, advanced
options and run history — the scheduler checks the saved settings every
minute and enqueues a durable cleanup job when due; the hourly GC's
baseline retention always applies underneath it.

Keeping these pages open is cheap by design:

- The Docker disk breakdown is **stale-while-revalidate**: the page gets the
  last measurement immediately and `docker system df` runs in the background
  at most once every 15 minutes (only the explicit Refresh button waits).
- The per-container table reuses the resource guard's latest ~10s sample
  (up to a minute old) instead of re-reading every container's cgroup stats
  for each open tab.
- Long chart ranges are aggregated in SQL into ~240 buckets per range (a
  30-day query returns a few hundred rows, not every sample), and container
  metric charts persist one sample every 30s instead of every guard tick.
- The dashboard and Resources page share one cached Docker-usage query and
  one node-metrics query per range, and polling intervals scale with the
  selected range.

Sandbox CPU/RAM/cache-ceiling overrides live under **Servers → Build
sandbox**: detected node facts (cores, RAM, disk), the auto values for this
node, your editable overrides (empty = auto), the effective limits, and
warnings when a setting squeezes the node (all cores, >half the RAM, cache
ceilings claiming too much disk, sub-1 GiB build RAM). Saves apply on the
next sandbox start — CPU/RAM changes recreate the sandbox container with
its cache volume kept.



- **CPU & memory graph** — host-wide samples (~15 s): everything on the
  machine, panel and proxy included. Memory is the working set (reclaimable
  page cache discounted), so a build spike that settles is real usage
  returning, not measurement noise.
- **Machine cards** — current host CPU %, total RAM used, disk used.
- **Docker storage card** — refreshed every ~15 min; the sandbox subtotal
  (its images + cache) is called out separately because the sandbox daemon
  reports its own numbers. Host **Build cache 0 B** is expected: builds run
  inside the sandbox, whose cache is the volume above.

---

## Per-workload metrics & limits

Every application, database, object-storage and managed-service page carries
the same **Metrics** charts: **combined** CPU, memory and storage history
with the same 5m–30d range list as the Resources page. For multi-container
workloads (compose applications and managed services such as Appwrite) each
chart totals every container in the stack at each sample instant before
bucketing, so a 15-container stack graphs ~1.6 GB combined RAM — not the
average container. Samples come from the resource guard's ~10s pass
(persisted every 30s, SQL-side bucket aggregation for long ranges); storage
is each container's writable layer plus its attached named volumes (a volume
shared inside one workload is charged once), re-measured by the guard every
~5 minutes so opening the page never triggers a disk walk. **Resource
limits** (the full Docker constraint set:
CPU limit, CPU weight/shares, CPU set, memory limit, memory reservation,
memory + swap limit, swappiness — each field explains itself via tooltip
and links Docker's own constraint docs).

Limits are stored on the record and applied whenever the container is
(re)created; applications can also push CPU/memory to the running
container immediately with **Apply limits** on the Runtime card, and
database saves push live best-effort. Compose stacks express the same
constraints in their YAML (`deploy.resources.limits`) — there is no
separate per-service editor, and the Resources page's per-container
table shows their live usage. Database pages mirror the application
page layout with a section sidebar — **General · Metrics · Resource
limits · Danger zone** — so metrics and limits live in their own
sections instead of one long scroll. Database pages additionally
carry **Persistent storage** (the data volume: name, destination
path, on-disk size, backup rollup, Create/View backups and
Browse-data-files actions), **Deployment logs** (recorded
create/start/stop/restart operations with a picker, status and
download) and **Runtime logs** (the container's own streamed output
with search/timestamps/download, readable even after the container
stops). Both page kinds also carry
**Terminal** (shell inside the running container) and **Files**
(browse the container filesystem with perms/owner/group, open a
text file, edit and save it back — 2 MiB text limit, writes
admin-only — plus **Upload** (max 64 MiB into the current folder),
**New file / New folder**, per-row Download (max 256 MiB) and Delete)
sections.

## ✅ Optimization checklist

**RAM**

- [ ] Leave `BUILD_SANDBOX_IDLE_TIMEOUT` at `15m` (or `5m` on tiny nodes) so the sandbox releases its RAM between deploys.
- [ ] On app-heavy nodes set `BUILD_MEMORY_LIMIT` below half the RAM; on build-only nodes raise it toward `8g`.
- [ ] Keep `BUILD_CONCURRENCY=1` unless the node has cores/RAM to spare.
- [ ] Soft-cap the panel heap with `GOMEMLIMIT` (e.g. `512MiB`) if the panel container itself is squeezed.
- [ ] Let the [resource guard](resource-guard.md) watch apps: it throttles/stops sustained offenders before they starve the node.

**CPU**

- [ ] `BUILD_CPU_LIMIT` below the auto cap if live traffic stutters during builds.
- [ ] Resource-guard CPU thresholds per application (Build & deploy-adjacent Runtime settings) for noisy neighbors.

**Disk**

- [ ] `BUILD_CACHE_KEEP=4g` (or less) on small disks; trade a slower cold build for a bounded volume.
- [ ] Press **Free up space** after big one-off builds or version upgrades (prunes caches + superseded helper images).
- [ ] `IMAGE_KEEP=1` is the default — verify old per-app images aren't being kept by manual tags outside the panel (cleanup only sweeps panel-built images).

---

## See also

- [Deployments](deployments.md) — sandbox, helper, storage & cleanup internals
- [Resource guard](resource-guard.md) — sustained-abuse detection and enforcement for running workloads
- [Railpack builds](railpack.md) — builder lifecycle and cache bounding for Railpack specifically
