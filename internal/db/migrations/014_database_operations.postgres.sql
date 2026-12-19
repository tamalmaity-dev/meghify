-- 014_database_operations: startup/operation log for database containers
-- (postgres dialect).
--
-- One row per create/start/stop/restart/recreate, with the tail of the
-- streamed output (image pull progress, container lifecycle lines) so the
-- panel can show "Database Startup Logs" while an operation runs.

CREATE TABLE database_operations (
    id            TEXT PRIMARY KEY,
    database_id   TEXT NOT NULL,
    action        TEXT NOT NULL,             -- create | start | stop | restart | recreate
    status        TEXT NOT NULL,             -- running | completed | failed
    started_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at   TIMESTAMPTZ,
    duration_ms   INTEGER NOT NULL DEFAULT 0,
    output_tail   TEXT NOT NULL DEFAULT '',
    error         TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_database_operations_db ON database_operations(database_id, started_at DESC);
