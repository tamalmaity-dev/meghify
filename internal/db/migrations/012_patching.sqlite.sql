-- 012_patching: OS package patching for the local server.
--
-- patch_settings is the singleton: check schedule, automatic-security policy
-- and the latest discovery snapshot (available + held-back packages as JSON).
-- patch_runs is the execution history for checks and applies.

CREATE TABLE patch_settings (
    id                  TEXT PRIMARY KEY,
    manager             TEXT NOT NULL DEFAULT '',
    check_frequency     TEXT NOT NULL DEFAULT 'weekly',  -- manual | daily | weekly
    auto_security       INTEGER NOT NULL DEFAULT 0,
    maintenance_window  TEXT NOT NULL DEFAULT '03:00',   -- HH:MM, server-local time
    packages_json       TEXT NOT NULL DEFAULT '[]',
    held_json           TEXT NOT NULL DEFAULT '[]',
    last_checked_at     TEXT,
    last_auto_date      TEXT NOT NULL DEFAULT '',        -- YYYY-MM-DD (server-local)
    updated_at          TEXT NOT NULL
);

CREATE TABLE patch_runs (
    id             TEXT PRIMARY KEY,
    kind           TEXT NOT NULL,             -- check | apply
    status         TEXT NOT NULL,             -- running | completed | failed
    trigger        TEXT NOT NULL DEFAULT 'manual',  -- manual | schedule | auto-security
    packages_json  TEXT NOT NULL DEFAULT '[]',
    started_at     TEXT NOT NULL,
    finished_at    TEXT,
    duration_ms    INTEGER NOT NULL DEFAULT 0,
    updates_found  INTEGER NOT NULL DEFAULT 0,
    applied_count  INTEGER NOT NULL DEFAULT 0,
    output_tail    TEXT NOT NULL DEFAULT '',
    error          TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_patch_runs_started ON patch_runs(started_at DESC);
