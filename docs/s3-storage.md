# S3-Compatible Object Storage

> **Status:** implemented as a resource type (like databases) — see
> `docs/update-versions/0.39.0.md`. Originally written as the design on
> 2026-12-13; the model below is the shipped one.

Meghify will offer **S3-compatible object storage**: applications store
uploads, images, exports and other files in buckets on the user's own
server, addressed with the standard AWS S3 API (`aws s3 cp`, boto3,
@aws-sdk, MinIO client, …) instead of an external cloud bucket.

## Decisions (made)

| # | Decision | Choice |
|---|---|---|
| 1 | Engines | **Both SeaweedFS and Garage**, chosen by the user when deploying a storage resource (per storage, like picking a database image) |
| 2 | Bucket model | **Buckets per project + environment** (e.g. `orchidoaks-prod-uploads`), created inside the storage's detail page; a storage lives in one environment like a database |
| 3 | Access keys | Per application, scoped to one bucket with read/write flags and an optional key prefix |
| 4 | Endpoints | Internal endpoint for apps on the same server + public `s3.<domain>` endpoint for everything else |
| 5 | Secrets | Engine admin secret and key secrets sealed (encrypted) at rest; key secret shown once, reveal is admin-only and audited |
| — | Not MinIO | MinIO community was archived upstream in April 2026 and receives no fixes — not a choice for new deployments |
| — | Not hand-rolled | Implementing the S3 protocol ourselves (multipart, presigned URLs, checksums, range reads) is large and bug-prone; we manage proven engines instead |

## User experience

### Creating a storage (like a database)

Project → Environment → **New resource → Object storage (S3)** shows
two engine cards — **SeaweedFS** (best single server, Apache-2.0,
versioning + policies) and **Garage** (lightest, built for small
multi-node clusters). **Deploy** opens a one-click dialog (name +
server); the storage deploys immediately and lands on its detail
page. The detail page mirrors database pages section for section:
**General** (name, engine, endpoints, public host) · **Terminal** ·
**Files** · **Configure** (public endpoint host, region, loopback
port, force-path-style, auto-set env vars table and editable extra
env vars for the container) · **Buckets & keys** · **Persistent storage** (volumes) ·
**Deployment logs** · **Runtime logs** · **Metrics** · **Resource
limits** · **Danger zone**, with Start/Stop/Restart in the header.
Engine choice is fixed at creation (like a database image); moving
data between engines later is an S3-to-S3 copy (`rclone sync`).

### Resources page — summary

An **Object storage (S3)** card: every deployed storage with engine
and status, linking to its detail page. The per-container usage table
on the same page already shows their live CPU/RAM.

### Buckets & keys (storage detail page)

The **Buckets & keys** section of the storage detail page:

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
Panel DB  ──▶ s3_storages · s3_buckets · s3_access_keys (secrets sealed)
```

- **One engine container per storage resource**, panel-managed like
  databases: managed labels (`meghify.resource=s3-storage`,
  `meghify.s3_storage=<id>`), `unless-stopped`, startup verification
  (a dead engine lands in `error` state with its log tail, never
  fake-running), protected from Cleanup deletion; Resource Guard
  samples it like a database (metrics + stop protection).
- **Volumes:** per-storage `meghify-s3-<id>-data` and
  `meghify-s3-<id>-config` (generated `s3.json` / `garage.toml`), plus
  `meghify-s3-<id>-admin-data` for the SeaweedFS admin UI. Both
  engines carry Docker healthchecks (wget-spider probe for SeaweedFS,
  `garage status` for Garage). The General page shows a **Compose
  resources** table (master/admin with live state) and a read-only,
  secret-redacted **View compose file** rendering of the deployment.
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
| Image | `chrislusf/seaweedfs:latest` (env `S3_SEAWEED_IMAGE`) | `dxflrs/garage:v2.6.0` (env `S3_GARAGE_IMAGE`) |
| Run mode | **two containers** (Coolify template layout): master — all-in-one `weed server -s3 -s3.config=/etc/meghify-s3/s3.json` (master/volume/filer/S3) — plus `weed admin` UI container (port 23646, own volume, `depends_on: service_healthy`, routed at `s3-admin-…` host) | single `garage server --single-node`, `replication_factor = 1` |
| S3 port | 8333 | 3900 |
| Identities | generated `s3.json`: one identity per key with bucket-scoped actions (`Read:<bucket>`, `Write:<bucket>`, `List:<bucket>`, `Tagging:<bucket>`, `WriteAcp:<bucket>` — WriteAcp is required by clients that send canned ACLs) + a panel-only Admin identity | Admin API v2 via in-container `garage json-api` (RPC bridge, no HTTP admin exposure): `CreateKey`, `AllowBucketKey` (read/write), `CreateBucket`; also reports real bucket bytes/objects |
| Key changes | regenerate `s3.json` and restart the engine container; filer-stored config (dynamic reload) is a later optimisation | live via json-api, no restart |
| Region | any consistent value (`S3_REGION` env, default `us-east-1`) | `s3_region` in `garage.toml` (we use `meghify`) |

## Data model (migration 024)

Following the existing repo patterns (`internal/db/build_resources.go`,
sealed secrets via `auth.Seal`, `db.NewID()`):

```sql
CREATE TABLE s3_storages (           -- the deployable resource (like databases)
  id TEXT PRIMARY KEY,
  environment_id TEXT NOT NULL,
  node_id TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL,
  engine TEXT NOT NULL,              -- 'seaweedfs' | 'garage'
  image TEXT, status TEXT, description TEXT,
  endpoint_host TEXT, region TEXT,
  admin_access_key TEXT,             -- SeaweedFS admin key / Garage RPC secret
  admin_secret_enc TEXT,             -- sealed panel admin credential
  loopback_port INTEGER,             -- host loopback port for panel S3 calls
  last_operation_log TEXT, last_operation_at TIMESTAMP,
  -- + resource-constraint columns (cpu/memory limits like databases)
  created_at TIMESTAMP, updated_at TIMESTAMP
);

CREATE TABLE s3_buckets (
  id TEXT PRIMARY KEY,
  storage_id TEXT NOT NULL,
  project_id TEXT NOT NULL,
  environment_id TEXT NOT NULL,
  name TEXT NOT NULL UNIQUE,            -- global S3 bucket name
  engine_bucket_id TEXT,                -- Garage bucket UUID (SeaweedFS: the name)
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
  created_at TIMESTAMP,
  revoked_at TIMESTAMP                  -- NULL = active
);
```

Keys are bucket-scoped permissions (both engines enforce at bucket
level; prefix-scoped keys are not enforced by either engine and were
dropped from the model).

## API

Member-readable reads; **all writes admin-only**; every mutation
audited (`s3.storage_create`, `s3.bucket_create`, `s3.key_create`,
`s3.key_reveal`, `s3.key_attach`, …).

| Route | Purpose |
|---|---|
| `POST /projects/{id}/s3-storages` `{environmentId, name, engine, nodeId, endpointHost?}` | deploy a storage (pull → config → create → verify startup); blank host auto-generates one |
| `GET /s3-storages?environmentId=` / `GET /s3-storages/{id}` | list / detail (breadcrumb + endpoints enriched) |
| `PUT /s3-storages/{id}` | name, description, public endpoint host, resource limits (live-pushed) |
| `POST /s3-storages/{id}/start|stop|restart` | lifecycle |
| `DELETE /s3-storages/{id}` | container + volumes + rows removed together |
| `GET /s3-storages/{id}/logs|metrics|terminal|files…` | runtime logs, guard metrics, shell, file browser (like databases) |
| `GET/POST /s3-storages/{id}/buckets` | list (Garage reports real bytes/objects) / create from suffix |
| `DELETE /s3-storages/{id}/buckets/{bucketId}?force=1` | delete bucket (empty unless forced) |
| `GET/POST /s3-storages/{id}/buckets/{bucketId}/keys` | list (**no secrets**) / create — secret returned **once** |
| `DELETE /s3-storages/{id}/keys/{keyId}` | revoke |
| `GET /s3-storages/{id}/keys/{keyId}/secret` | admin reveal (audited) |
| `POST /s3-storages/{id}/keys/{keyId}/attach` `{applicationId}` | inject S3 env vars into the app |

## Phases

1. **MVP (shipped)** — migration 024, both engines behind one
   adapter, resource-style lifecycle with startup verification,
   detail page with all sections, buckets/keys + attach-to-app,
   public routing via Traefik dynamic config, Resources summary.
   Garage runs via the in-container `garage json-api` bridge (no
   admin HTTP surface); SeaweedFS identities regenerate + restart
   on key changes.
2. **Polish** — SeaweedFS bucket usage (no S3 call exists; would
   need filer-level accounting), filer-stored dynamic SeaweedFS
   config (no restart on key changes), backup destinations
   targeting S3 buckets, public-bucket/static-hosting toggles,
   per-bucket quotas.

## Notes & limitations

- Public endpoint host defaults to `s3-<storage>-<short-id>.<panel-host>`
  when the panel URL is a real domain; otherwise it falls back to
  `s3-<storage>-<short-id>.<public-ip>.sslip.io` (using Settings →
  General's public IPv4 when configured, or the panel URL's IP) so
  IP-only installs still get zero-DNS public S3 and Admin UI links. The
  host is editable per storage and validated as a DNS name; the short ID
  keeps storages with the same display name from colliding.
- Garage's container image may lack a POSIX shell in some builds —
  Terminal/Files sections then error gracefully; Runtime logs and
  `garage json-api` exec (which needs no shell) still work.
- Env overrides: `S3_SEAWEED_IMAGE`, `S3_GARAGE_IMAGE`.
- Generated config files are copied with mode `0644`: the SeaweedFS
  process runs as the non-root `weed` user and fatal-exits
  (`permission denied` reading `s3.json`) if the file is `0600`
  root-only. The config volume itself is panel-only storage.
