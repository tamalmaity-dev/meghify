# Meghify Architecture

A concise map of how the frontend and backend are organized so features are easy to locate, reuse, and extend.

## Frontend (`web/src/`)

Routes stay thin and delegate feature UI, API keys, and logic to domain folders under `components/resources/`, backed by shared utilities under `shared/`:

```text
web/src/
├── routes/                        # TanStack Router pages (thin shells wired to domain modules)
│   ├── resources.tsx              # Machine-wide resources page
│   ├── services.$serviceId.tsx
│   ├── databases.$databaseId.tsx
│   ├── applications.$applicationId.tsx
│   ├── s3-storages.$storageId.tsx
│   └── projects.$projectId.tsx
├── shared/                        # Cross-feature foundations
│   ├── index.ts
│   ├── api/
│   │   ├── use-api-mutation.ts    # Shared mutation wrapper (invalidate + toast + error extraction)
│   │   └── stream.ts              # Authenticated streaming fetch helper (`fetchStream`)
│   ├── hooks/
│   │   ├── use-copy.ts            # HTTP-safe clipboard copy hook & helper (`useCopy`, `copyWithToast`)
│   │   └── use-permission.ts      # Centralized role/permission hook (`usePermission`)
│   ├── lib/
│   │   ├── format.ts              # formatBytes, formatDate, formatDuration, parseSize
│   │   ├── errors.ts              # errorMessage
│   │   └── polling.ts             # Shared polling cadence constants (`POLL`)
│   └── ui/
│       ├── copy-button.tsx
│       ├── form-field.tsx
│       └── key-value-row.tsx
├── components/
│   ├── ui/                        # Design-system primitives (Button, Card, Modal, Dropdown, Chart, Table, ...)
│   └── resources/
│       ├── index.ts               # Barrel export for shared/domain resource modules
│       ├── applications/          # api.ts (keys/hooks), helpers.ts, env-panel, networking-card, runtime-card, danger-card
│       ├── databases/             # api.ts, panels.tsx, setup.tsx, startup-logs.tsx
│       ├── services/              # api.ts, helpers.ts, compose.ts, shared-rows, compose-modal, all section tabs
│       ├── s3/                    # api.ts, s3-storage-card.tsx
│       ├── projects/              # api.ts, resource-list.tsx
│       ├── nodes/                 # system-metrics, disk-history-chart, container-usage-table, optimization-panel, patching, malware-scan
│       ├── docker/                # disk-card, cleanup-panel
│       └── shared/                # RuntimeLogs, ContainerMetrics, ContainerFiles, ResourceLimitsEditor, ResourceGuard
└── lib/                           # API client, session, theme, types, metrics & clipboard primitives
```

## Backend (`internal/`)

Each Go package owns one clear responsibility, and large domain files are split by concern:

```text
internal/
├── api/
│   ├── server.go                    # Router & middleware wiring
│   ├── application_validation.go    # Application request schema & resource constraint validation
│   ├── handlers_applications.go     # Application HTTP handlers
│   ├── database_specs.go            # Database engine defaults, image tags, env/cmd/connection URL builders
│   ├── database_ops.go              # Database operation logs, pull writer, container creation & startup probe
│   ├── handlers_databases.go        # Database HTTP CRUD, actions, logs, storage & backups
│   ├── handlers_services.go         # Managed service CRUD & lifecycle (create, update, deploy, stop, delete)
│   ├── handlers_services_runtime.go # Service credentials, compose preview/validation, deploy/runtime logs & container lookup
│   ├── handlers_s3.go               # S3 storage lifecycle, routes, logs, terminal & admin secret
│   ├── handlers_s3_buckets.go       # S3 buckets & scoped access keys
│   ├── handlers_nodes.go / handlers_metrics.go / handlers_docker*.go
│   └── teardown.go                  # Shared cleanup helpers
├── db/                              # One repository file per domain (applications, databases, services, object_storage, projects, nodes, backups, ...)
│   └── migrations/                  # Paired *.sqlite.sql and *.postgres.sql migrations
├── deploy/                          # Build pipeline, Traefik dynamic routes, compose lifecycle & purge
├── docker/                          # Docker Engine client, disk usage, volume/network/project purge
└── services/                        # Registry-driven managed service catalog & templates
    ├── catalog.go                   # Registry (`DefinitionFor`, `register`, `init`, `//go:embed`)
    ├── services.go                  # Shared renderer, secret generation & route wiring
    ├── def_appwrite.go              # Appwrite definition
    ├── def_supabase.go              # Supabase definition
    ├── def_directus.go              # Directus definition
    ├── def_pocketbase.go            # PocketBase definition
    └── templates/                   # Embedded Docker Compose templates (`*.yaml`)
```

## Adding a new managed service (template pattern)

1. Drop `internal/services/templates/<kind>.yaml` and add it to the `//go:embed` line in `internal/services/catalog.go`.
2. Add `internal/services/def_<kind>.go` returning `*Definition`.
3. Call `register(<kind>Definition())` in `catalog.go`'s `init()`.
4. Add its display label, monogram, and tile color in `web/src/components/resources/services/helpers.ts`.
