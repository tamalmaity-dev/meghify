# Resource protection (resource guard)

Servers page → **Resource protection** (admin), plus per-application
overrides on each application's Runtime tab.

The guard is a backstop that keeps one runaway workload from taking down
the VPS — and every other project on it. Per-workload CPU/memory limits
(set in Runtime limits) are enforced by Docker continuously; the guard
adds *sustained-behaviour* detection on top: it watches how long a
workload burns resources, then throttles, restores, or stops **that
workload only**, and records every action in a durable history. It runs
in the panel process on a 10-second scheduler pass and needs no agents on
the servers it manages.

## What it watches

| Workload | Sustained CPU/memory | Host emergencies | How it's found |
|---|---|---|---|
| Applications (single container) | Yes, with per-app overrides | Yes | Managed name from the record ID |
| Applications (Docker Compose build pack) | Yes, whole stack | Yes | Compose project label |
| Databases | Yes (panel policy) | Yes | `meghify.database` label |
| Services (Compose stacks) | Yes, whole stack | Yes | Compose project label |
| Build sandbox | Memory vs its own limit only | Yes | `meghify.role=build-sandbox` label |

Compose stacks produce one target per container; sustained detection
fires on the abusing container, and a stop takes the **whole stack**
down together (it would be useless half-running) and marks the record
`stopped`. The build sandbox is intentionally excluded from sustained
CPU detection — builds legitimately peg CPU and its cgroup already caps
it — but it is fully eligible in host emergencies: stopping it fails an
in-flight build, which is the right trade when the host is dying.

Sampling: every pass lists running containers on each managed server and
reads one Docker stats sample per workload (CPU % of *total host*
capacity, working-set memory with page cache removed, cumulative block-I/O
write bytes). Host CPU/memory/disk come from the node metrics series
(15 s cadence locally, 60 s for remote servers); stale series (>2 min)
pause host detection instead of firing on old data.

## Sustained detection

Usage is judged over fixed windows, not consecutive samples. A window
completes when its configured duration elapses and counts as abusive
when **≥75% of the window's time** was at/above threshold **or** the
time-weighted **average** reached the threshold. Consequences:

- One dip below threshold no longer forgives ten minutes of pegged CPU.
- Short spikes never fire: 2 hot minutes in a 10-minute window is calm.
- Oscillating burners (100%/0%) fire on their average.
- A completed window (abusive *or* calm) starts a fresh one, so repeated
  abuse keeps producing verdicts — subject to cooldown (below).
- Windows expire after 2 minutes without samples. A failed stats call
  *pauses* a window instead of resetting it: on a saturated host, stats
  timeouts are most likely exactly when detection matters most.

New containers get a startup **grace period** (default 60 s, from Docker
`Created`) and deploying applications are skipped, so deploys and cold
starts settle before judgement. Cooldowns are **per metric family**
(CPU, memory, disk cool down independently per workload): a CPU
notification never delays a needed memory stop.

### CPU: throttle, escalate, restore

Default action `throttle`: when a CPU window completes abusive, the
container is capped to the configured % of host CPU (**25%** by default —
half a core on a 2-core VPS, where one pegged core reads ~50%) and an
event is recorded. Then:

- If the next full window is *still* abusive → **stop** the container
  ("even after throttling"). The cap clearly isn't relieving it.
- If a full window completes *calm* → the workload's saved CPU limit is
  **restored automatically**; the cap doesn't linger until redeploy.

`notify` re-notifies each abusive window (after cooldown); `stop` stops
on the first abusive window.

### Memory: stop, plus leak projection

Default action `stop` at ≥ threshold % of the container limit (or of
host RAM when unlimited) for the sustained window. Independently, a
**leak detector** watches steady growth: from a baseline low to a peak,
over at least 2 minutes, having grown ≥5% of the limit and sitting at
≥50% of it, with the current rate projecting to reach the limit within
10 minutes → act now, before the threshold is crossed. A material drop
(GC freeing the growth) restarts the leak window.

## Host emergencies

When the *machine itself* is saturating, per-workload thresholds are too
slow and too narrow. Three host detectors stop the single largest
offender on that server (one per satisfied window):

| Detector | Default | Candidate |
|---|---|---|
| Host memory | ≥90% for 2 min | Largest memory consumer |
| Host CPU | ≥90% for 2 min | Largest CPU consumer holding ≥20 points of host CPU |
| Host disk | ≥95% full for 60 s | Hardest disk writer (≥1 MiB/s blkio rate) |
| **Fast path** (memory & CPU) | **≥98% for 30 s** | Same candidates, cooldowns bypassed |

The CPU dominance floor and the disk writer floor exist so the guard
doesn't stop an innocent workload when saturation comes from outside the
managed set (builds, kernel, images). If no candidate qualifies, nothing
is stopped. Emergency candidates skip deploying workloads and containers
inside their grace period, and always respect a workload whose operator
disabled the guard.

## Defaults

| Setting | Default |
|---|---|
| CPU | ≥40% of host for 10 min → throttle to 25% of host |
| Memory | ≥60% of limit for 5 min → stop |
| Host memory | ≥90% for 2 min → stop largest |
| Host CPU | ≥90% for 2 min → stop largest (≥20 points) |
| Host disk | ≥95% for 60 s → stop largest writer |
| Grace / cooldown | 60 s / 15 min per metric family |

The defaults are sized for small VPSes: on a 2-core box one pegged core
is ~50% of host CPU, so 40% leaves margin below a full core while still
firing; throttling to 25% (half a core) actually relieves pressure.

Per-application overrides (Runtime tab) can disable the guard for that
app or override its CPU/memory thresholds and actions; databases and
services currently follow the panel policy only.

## Events

Every action — `notify`, `throttle`, `stop`, `restore` — on metrics
`cpu`, `memory`, `memory_growth`, `host_memory`, `host_cpu`, `host_disk`
is stored with observed/peak/average context and the workload kind
(`application`, `database`, `service`, `sandbox`), shown under
**Recent actions** and on the application's Runtime tab. Stops also
patch the workload record to `stopped` and broadcast to the app page.

## Endpoints (admin)

| Route | Purpose |
|---|---|
| `GET/PUT /api/resource-guard/settings` | Panel-wide policy |
| `GET /api/resource-guard/events?applicationId=&limit=` | Action history |

Migrations: `016_resource_guard_host_cpu` (host CPU policy),
`017_resource_guard_coverage` (host disk policy, event workload kind).

## Honest limits

- The guard only acts on workloads it can see through Docker on managed
  servers. The panel itself, the Traefik proxy, host processes outside
  Docker, and foreign containers cannot be stopped by it (by design).
- Detection windows are minutes long by design (spikes must not fire);
  an instantaneous fork-bomb can still OOM a host before any window
  completes — that is what per-workload cgroup limits are for. The one
  sub-minute reaction is the 98%/30 s fast path.
- Windows are in-memory: a panel restart resets pending windows
  (settings and event history persist). Policy changes reset windows
  deliberately via the settings API.
- It protects CPU, memory and disk-write pressure. It does not act on
  disk *capacity* growth from images/build cache (Docker cleanup's job)
  or on network saturation.
