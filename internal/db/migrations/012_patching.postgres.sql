-- 012_patching: OS package patching for the local server (postgres dialect).
--
-- patch_settings is the singleton: check schedule, automatic-security policy
-- and the latest discovery snapshot (available + held-back packages as JSON).
-- patch_runs is the execution history for checks and applies.

CREATE TABLE patch_settings (
    id                  TEXT PRIMARY KEY,
    manager             TEXT NOT NULL DEFAULT '',
    check_frequency     TEXT NOT NULL DEFAULT 'weekly',  -- manual | daily | weekly
    auto_security       BOOLEAN NOT NULL DEFAULT FALSE,
    maintenance_window  TEXT NOT NULL DEFAULT '03:00',   -- HH:MM, server-local time
    packages_json       TEXT NOT NULL DEFAULT '[]',
    held_json           TEXT NOT NULL DEFAULT '[]',
    last_checked_at     TIMESTAMPTZ,
    last_auto_date      TEXT NOT NULL DEFAULT '',        -- YYYY-MM-DD (server-local)
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE patch_runs (
    id             TEXT PRIMARY KEY,
    kind           TEXT NOT NULL,             -- check | apply
    status         TEXT NOT NULL,             -- running | completed | failed
    trigger        TEXT NOT NULL DEFAULT 'manual',  -- manual | schedule | auto-security
    packages_json  TEXT NOT NULL DEFAULT '[]',
    started_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at    TIMESTAMPTZ,
    duration_ms    INTEGER NOT NULL DEFAULT 0,
    updates_found  INTEGER NOT NULL DEFAULT 0,
    applied_count  INTEGER NOT NULL DEFAULT 0,
    output_tail    TEXT NOT NULL DEFAULT '',
    error          TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_patch_runs_started ON patch_runs(started_at DESC);
