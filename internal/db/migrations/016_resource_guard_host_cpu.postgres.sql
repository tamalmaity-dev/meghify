-- 016_resource_guard_host_cpu: host CPU emergency policy for the resource
-- guard, mirroring the existing host-memory emergency. When total host CPU
-- stays above the threshold for the sustained window, the guard stops the
-- largest CPU consumer among protected applications on that server.

ALTER TABLE resource_guard_settings ADD COLUMN host_cpu_enabled BOOLEAN NOT NULL DEFAULT TRUE;
ALTER TABLE resource_guard_settings ADD COLUMN host_cpu_percent INTEGER NOT NULL DEFAULT 90;
ALTER TABLE resource_guard_settings ADD COLUMN host_cpu_duration_seconds INTEGER NOT NULL DEFAULT 120;
