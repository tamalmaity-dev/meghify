# S3-Compatible Object Storage (Design)

> **Status:** design — direction approved 2026-12-13, not yet implemented.
> This doc is the blueprint the implementation will follow. Decisions are
> marked **Decided**; open items are listed at the end.

Meghify will offer **S3-compatible object storage**: applications store
uploads, images, exports and other files in buckets on the user's own
server, addressed with the standard AWS S3 API (`aws s3 cp`, boto3,
@aws-sdk, MinIO client, …) instead of an external cloud bucket.

## Decisions (made)

| # | Decision | Choice |
|---|---|---|
| 1 | Engines | **Both SeaweedFS and Garage**, selectable per server by the user at enable time |
| 2 | Bucket model | **One bucket per project + environment** (e.g. `orchidoaks-prod-uploads`), created from the project page |
| 3 | Access keys | Per application, scoped to one bucket with read/write flags and an optional key prefix |
| 4 | Endpoints | Internal endpoint for apps on the same server + public `s3.<domain>` endpoint for everything else |
| 5 | Secrets | Engine admin secret and key secrets sealed (encrypted) at rest; key secret shown once, reveal is admin-only and audited |
| — | Not MinIO | MinIO community was archived upstream in April 2026 and receives no fixes — not a choice for new deployments |
| — | Not hand-rolled | Implementing the S3 protocol ourselves (multipart, presigned URLs, checksums, range reads) is large and bug-prone; we manage proven engines instead |

## User experience

### Servers → Object storage (S3) — engine setup

A settings card per server (mirrors the Build sandbox card):

- **Engine picker:** two option cards — **SeaweedFS** (best single
  server, Apache-2.0, versioning + policies) and **Garage** (lightest,
  built for small multi-node clusters, no versioning/policies). The
  user picks one and clicks **Enable**.
- Status (stopped/running/error), Start/Stop/Restart, endpoint
  preview (`s3.<instance-domain>`), data volume name, and the
  container's startup logs for failures.
- Switching engines stops the other engine and **keeps its volume**
  (switching back restores it). Data is *not* migrated automatically;
  the documented migration path is an S3-to-S3 copy (`rclone sync`)
  between the two endpoints.

### Resources page — summary

A small **Object storage** card: engine + status per server, bucket
count, total size when the engine reports it, and a link to the
Servers settings. Buckets stay managed from their projects.

### Project → Environment → Object storage

New section on the project page, scoped to the selected environment:

- **Buckets table:** name, server, size (when known), keys count,
  created. **Create bucket** opens a dialog that previews the
  generated name (`<project-slug>-<environment-slug>-<suffix>`,
  suffix editable, e.g. `uploads`) and picks the server (defaults to
  the server of the environment's applications).
- **Access keys table** per bucket: name, linked application,
  read/write, prefix, created, revoked state. **Create key** dialog:
  optional application link, read/write toggles, optional prefix
  (default whole bucket). The secret appears **once** in a modal with
  a copyable env snippet.
- **Attach to app:** writes `S3_ENDPOINT_URL` (internal when the app
  shares the bucket's server, public otherwise),
  `S3_PUBLIC_ENDPOINT_URL`, `S3_BUCKET`, `S3_REGION`,
  `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` into that
  application's environment — the same sealed-secret flow as database
  credentials.
- **Delete bucket** (Danger zone style): refuses non-empty buckets
  unless a typed confirmation is given; its keys are revoked first.

## Architecture

```
Apps / aws-cli ──HTTPS──▶ proxy ──▶ S3 engine container ──▶ data volume
Apps (same node) ──Docker network──▶ S3 engine container ──▶ data volume
Panel API ──▶ engine adapters ──▶ SeaweedFS (s3.json / S3 API)
                              └─▶ Garage   (garage.toml / Admin API v2)
Panel DB  ──▶ s3_engines · s3_buckets · s3_access_keys (secrets sealed)
```

- **One engine container per server**, panel-managed like databases:
  managed labels (`meghify.resource=s3-engine`), `unless-stopped`,
  startup verification (a dead engine lands in `error` state with its
  log tail, never fake-running), protected from Cleanup deletion and
  from Resource Guard stop actions.
- **Volumes:** `meghify-s3-seaweedfs-data` / `meghify-s3-garage-data`
  (per-engine, so switching engines never mixes layouts) plus a small
  `meghify-s3-config` volume holding the generated config files.
- **Networking:** the engine container joins the application network
  (internal DNS name) and is routed publicly as `s3.<domain>` through
  the existing proxy — no host ports published for the S3 API.
  Garage's Admin API (3903) binds to `127.0.0.1` on the host only, for
  panel calls; it is never exposed publicly.
- **Resource limits:** modest fixed defaults at MVP (SeaweedFS is
  happiest with ≥512 MiB–1 GiB), exposed as settings later, reusing
  the sandbox settings patterns.

### Engine adapters

One Go interface in the panel; the UI and bucket/key APIs are
engine-blind. The selected engine only changes the adapter:

```go
type Engine interface {
    Spec(settings) ContainerSpec          // image, ports, volumes, env
    Health(ctx) error
    CreateBucket(ctx, name) error
    DeleteBucket(ctx, name, force) error
    BucketUsage(ctx, name) (bytes *int64) // best effort, may be nil
    PutKey(ctx, key BucketKey) error      // register/allow identity
    RevokeKey(ctx, accessKeyID) error
}
```

| | SeaweedFS | Garage |
|---|---|---|
| Image (pin at implementation) | `chrislusf/seaweedfs:<ver>` | `dxflrs/garage:<v2.x>` |
| Run mode | all-in-one `weed server -s3 -s3.config=/config/s3.json` (master/volume/filer/S3 in one container) | `garage server --single-node`, `replication_factor = 1` |
| S3 port | 8333 | 3900 |
| Identities | generated `s3.json`: one identity per key with bucket-scoped actions (`Read:<bucket>`, `Write:<bucket>`, `List:<bucket>`, `Tagging:<bucket>`, `WriteAcp:<bucket>` — WriteAcp is required by clients that send canned ACLs) + a panel-only Admin identity | Admin API v2 with a bearer token: `CreateKey`, `AllowBucketKey` (read/write), `CreateBucket` |
| Key changes | regenerate `s3.json` and restart the engine container (MVP); filer-stored config (dynamic reload) is a later optimisation | live via Admin API, no restart |
| Region | any consistent value (`S3_REGION` env, default `us-east-1`) | `s3_region` in `garage.toml` (we use `meghify`) |

## Data model (migration 024)

Following the existing repo patterns (`internal/db/build_resources.go`,
sealed secrets via `auth.Seal`, `db.NewID()`):

```sql
CREATE TABLE s3_engines (
  id TEXT PRIMARY KEY,
  node_id TEXT NOT NULL UNIQUE,
  engine TEXT NOT NULL,                 -- 'seaweedfs' | 'garage'
  status TEXT NOT NULL DEFAULT 'stopped',
  endpoint_domain TEXT NOT NULL DEFAULT '',
  admin_access_key TEXT NOT NULL DEFAULT '',
  admin_secret_enc TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMP, updated_at TIMESTAMP
);

CREATE TABLE s3_buckets (
  id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL,
  environment_id TEXT NOT NULL,
  node_id TEXT NOT NULL,
  name TEXT NOT NULL UNIQUE,            -- global S3 bucket name
  engine TEXT NOT NULL,
  created_at TIMESTAMP, updated_at TIMESTAMP
);

CREATE TABLE s3_access_keys (
  id TEXT PRIMARY KEY,
  bucket_id TEXT NOT NULL,
  application_id TEXT,                  -- optional link
  name TEXT NOT NULL,
  access_key_id TEXT NOT NULL UNIQUE,
  secret_enc TEXT NOT NULL,             -- sealed; shown once at create
  can_read INTEGER NOT NULL DEFAULT 1,
  can_write INTEGER NOT NULL DEFAULT 0,
  prefix TEXT NOT NULL DEFAULT '',      -- '' = whole bucket
  created_at TIMESTAMP,
  revoked_at TIMESTAMP                  -- NULL = active
);
```

## API sketch

Member-readable reads; **all writes admin-only**; every mutation
audited (`s3.engine_enable`, `s3.bucket_create`, `s3.key_create`,
`s3.key_reveal`, `s3.key_attach`, …).

| Route | Purpose |
|---|---|
| `GET /object-storage/engines` | per-server engine status |
| `POST /object-storage/engines/{nodeId}/enable` `{engine}` | generate creds, create volumes/container, verify startup |
| `POST /object-storage/engines/{nodeId}/disable` | stop + remove container (volumes kept) |
| `POST /object-storage/engines/{nodeId}/restart` | recreate with current config |
| `GET /projects/{id}/s3-buckets?environmentId=` | list buckets (+ key counts) |
| `POST /projects/{id}/s3-buckets` `{environmentId, nodeId, suffix}` | create bucket on the chosen engine |
| `DELETE /s3-buckets/{bucketId}` | revoke keys, delete bucket (empty unless forced) |
| `GET /s3-buckets/{id}/keys` | list keys (**no secrets**) |
| `POST /s3-buckets/{id}/keys` `{name, applicationId?, canRead, canWrite, prefix}` | create key — response includes the secret **once** |
| `GET /s3-keys/{keyId}/secret` | admin reveal (audited) |
| `DELETE /s3-keys/{keyId}` | revoke |
| `POST /s3-keys/{keyId}/attach` `{applicationId}` | inject S3 env vars into the app |

## Phases

1. **SeaweedFS MVP** — migration 024, engine lifecycle + startup
   verification, `s3.json` generation, bucket/key APIs, Servers
   settings card, Project → Object storage UI, attach-to-app.
   Verified with `aws s3 cp/ls/rm`, a presigned URL, and a real app
   upload; restart persistence check.
2. **Garage adapter** — same APIs/UI, engine picker gains Garage;
   `garage.toml` generation + Admin API v2 client.
3. **Polish** — engine-reported bucket sizes, backup destinations
   targeting S3 buckets, public-bucket/static-hosting toggles,
   per-bucket quotas, engine resource-limit settings.

## Open questions (resolve during implementation)

- Pinned image versions for both engines (latest stable at build time).
- SeaweedFS: config-file + restart vs filer-stored dynamic config.
- Garage: how much bucket usage the Admin API actually reports.
- Whether the public endpoint is `s3.<panel-domain>` always, or a
  per-server custom domain setting.
