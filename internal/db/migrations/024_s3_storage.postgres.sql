-- 024_s3_storage: S3-compatible object storage resources (like databases:
-- one row per provisioned engine container inside an environment), their
-- buckets (one per project+environment purpose), and scoped access keys
-- (postgres dialect). Key secrets and engine admin secrets are stored sealed
-- (encrypted); swappiness -1 means unset; zero/empty resource constraints mean
-- the engine default. Mirrors 024_s3_storage.sqlite.sql.

CREATE TABLE s3_storages (
    id                  TEXT PRIMARY KEY,
    environment_id      TEXT NOT NULL,
    node_id             TEXT NOT NULL DEFAULT '',
    name                TEXT NOT NULL,
    engine              TEXT NOT NULL,              -- 'seaweedfs' | 'garage'
    image               TEXT NOT NULL DEFAULT '',
    status              TEXT NOT NULL DEFAULT 'stopped',
    description         TEXT NOT NULL DEFAULT '',
    endpoint_host       TEXT NOT NULL DEFAULT '',
    region              TEXT NOT NULL DEFAULT '',
    admin_access_key    TEXT NOT NULL DEFAULT '',
    admin_secret_enc    TEXT NOT NULL DEFAULT '',
    loopback_port       INTEGER NOT NULL DEFAULT 0,
    last_operation_log  TEXT NOT NULL DEFAULT '',
    last_operation_at   TIMESTAMPTZ,
    cpu_limit           DOUBLE PRECISION NOT NULL DEFAULT 0,
    memory_limit_bytes  BIGINT NOT NULL DEFAULT 0,
    cpu_shares          INTEGER NOT NULL DEFAULT 0,
    cpuset_cpus         TEXT NOT NULL DEFAULT '',
    memory_reservation_bytes BIGINT NOT NULL DEFAULT 0,
    memory_swap_bytes   BIGINT NOT NULL DEFAULT 0,
    swappiness          INTEGER NOT NULL DEFAULT -1,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_s3_storages_env ON s3_storages(environment_id);

CREATE TABLE s3_buckets (
    id              TEXT PRIMARY KEY,
    storage_id      TEXT NOT NULL,
    project_id      TEXT NOT NULL,
    environment_id  TEXT NOT NULL,
    name            TEXT NOT NULL UNIQUE,
    engine_bucket_id TEXT NOT NULL DEFAULT '',  -- Garage UUID; SeaweedFS uses name
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_s3_buckets_storage ON s3_buckets(storage_id);

CREATE TABLE s3_access_keys (
    id              TEXT PRIMARY KEY,
    bucket_id       TEXT NOT NULL,
    application_id  TEXT,
    name            TEXT NOT NULL,
    access_key_id   TEXT NOT NULL UNIQUE,
    secret_enc      TEXT NOT NULL,
    can_read        INTEGER NOT NULL DEFAULT 1,
    can_write       INTEGER NOT NULL DEFAULT 0,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    revoked_at      TIMESTAMPTZ
);
CREATE INDEX idx_s3_access_keys_bucket ON s3_access_keys(bucket_id);
