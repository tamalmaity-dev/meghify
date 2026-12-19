-- 017_resource_guard_coverage: host-disk emergency policy plus a workload
-- kind on guard events. The guard now also covers databases, services
-- (compose stacks) and the build sandbox (host emergencies); events record
-- which kind of workload was acted on. Existing rows are applications.

ALTER TABLE resource_guard_settings ADD COLUMN host_disk_enabled BOOLEAN NOT NULL DEFAULT TRUE;
ALTER TABLE resource_guard_settings ADD COLUMN host_disk_percent INTEGER NOT NULL DEFAULT 95;
ALTER TABLE resource_guard_settings ADD COLUMN host_disk_duration_seconds INTEGER NOT NULL DEFAULT 60;

ALTER TABLE resource_guard_events ADD COLUMN workload_kind TEXT NOT NULL DEFAULT 'application';
