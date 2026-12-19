-- 023_resource_constraints: Docker resource constraints beyond CPU/memory
-- limits (CPU shares, cpuset, memory reservation, memory+swap, swappiness)
-- on applications and databases, edited from the detail pages' Resource
-- limits sections (postgres dialect). Zero/empty means the engine default;
-- swappiness -1 means unset. Databases also gain cpu_limit/memory_limit_bytes
-- (previously only applications had limits).
ALTER TABLE applications ADD COLUMN cpu_shares INTEGER NOT NULL DEFAULT 0;
ALTER TABLE applications ADD COLUMN cpuset_cpus TEXT NOT NULL DEFAULT '';
ALTER TABLE applications ADD COLUMN memory_reservation_bytes BIGINT NOT NULL DEFAULT 0;
ALTER TABLE applications ADD COLUMN memory_swap_bytes BIGINT NOT NULL DEFAULT 0;
ALTER TABLE applications ADD COLUMN swappiness INTEGER NOT NULL DEFAULT -1;
ALTER TABLE databases ADD COLUMN cpu_limit DOUBLE PRECISION NOT NULL DEFAULT 0;
ALTER TABLE databases ADD COLUMN memory_limit_bytes BIGINT NOT NULL DEFAULT 0;
ALTER TABLE databases ADD COLUMN cpu_shares INTEGER NOT NULL DEFAULT 0;
ALTER TABLE databases ADD COLUMN cpuset_cpus TEXT NOT NULL DEFAULT '';
ALTER TABLE databases ADD COLUMN memory_reservation_bytes BIGINT NOT NULL DEFAULT 0;
ALTER TABLE databases ADD COLUMN memory_swap_bytes BIGINT NOT NULL DEFAULT 0;
ALTER TABLE databases ADD COLUMN swappiness INTEGER NOT NULL DEFAULT -1;
