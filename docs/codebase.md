# Codebase map

How the tree is organized, so a change lands in the obvious place.

## Frontend (`web/src/`)

File-based routes (`routes/`) are deliberately thin: each route composes
components from `components/resources/<domain>/`, which holds everything
that belongs to one resource kind:

| Folder | What lives there |
|---|---|
| `resources/applications/` | Application-only panels (env panel) |
| `resources/databases/` | Database panels, first-run setup, startup logs |
| `resources/services/` | Service compose helpers (`compose.ts`: env/volume parsing + rewriting) |
| `resources/shared/` | Panels shared by several resources (metrics charts, container files, resource limits/guard, runtime logs) |
| `resources/docker/` | Engine-wide cards (disk usage, cleanup) |
| `resources/projects/` | Project resource list |
| `resources/nodes/` | Node-page panels (system metrics, malware, patching, sandbox) |
| `resources/<chart/table pieces>` | Resources *page* sections (`disk-history-chart`, `container-usage-table`, `s3-storage-card`, `optimization-panel`) |
| `ui/` | The reusable component kit (Button, Dropdown, charts, dialogs) |

Route files keep page state and section layout; pure helpers that grew
inside a route (compose parsing, credential extraction) belong in the
domain folder, not inline.

## Backend (`internal/`)

One Go package per layer, files split by domain inside each:

| Area | Where |
|---|---|
| HTTP handlers | `api/handlers_<domain>.go` (services, databases, applications/S3, docker, update, terminal…), shared metrics in `handlers_metrics.go`, application teardown in `teardown.go` |
| Managed-service catalogue | `services/` — one `Definition` per kind in `catalog.go` + `templates/<kind>.yaml` (see [managed-services.md](managed-services.md)) |
| Persistence | `db/` split by aggregate: `services.go`, `databases.go`, `backups.go`, `nodes.go`, `resources.go`-era repos per file |
| Deploy pipeline | `deploy/` (application pipeline, service stacks, sandbox, cleanup) |
| Docker client | `docker/` |
| Resource guard | `resourceguard/` |

Handlers remain one package because they share the `Server` wiring; the
split point that pays off is files-by-domain plus the domain packages
(`services`, `deploy`, `db`) that logic moves into as it grows.
