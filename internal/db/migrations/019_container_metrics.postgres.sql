-- 019_container_metrics: historical per-workload CPU/memory samples for
-- the application Metrics charts (postgres dialect). Samples are written by
-- the resource guard's existing 10-second pass; rows are pruned with node
-- metrics under METRICS_RETENTION_DAYS.

CREATE TABLE container_metrics (
    id             TEXT PRIMARY KEY,
    workload_kind  TEXT NOT NULL DEFAULT 'application',  -- application | database | service | sandbox
    workload_id    TEXT NOT NULL DEFAULT '',
    workload_name  TEXT NOT NULL DEFAULT '',
    container_id   TEXT NOT NULL DEFAULT '',
    container_name TEXT NOT NULL DEFAULT '',
    node_id        TEXT NOT NULL DEFAULT '',
    cpu_percent    DOUBLE PRECISION NOT NULL DEFAULT 0,
    memory_bytes   BIGINT NOT NULL DEFAULT 0,
    recorded_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_container_metrics_workload ON container_metrics(workload_kind, workload_id, recorded_at DESC);
CREATE INDEX idx_container_metrics_recorded ON container_metrics(recorded_at DESC);
