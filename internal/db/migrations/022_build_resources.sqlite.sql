-- 022_build_resources: operator overrides for build sandbox limits and the
-- build-cache ceiling, edited from Servers -> Build sandbox. Zero means
-- unset: sandbox CPU/memory fall back to BUILD_*_LIMIT env, then node-size
-- auto values; cache 0 = unset (env/auto), -1 = explicitly unbounded.
CREATE TABLE build_resource_settings (
    id                    TEXT PRIMARY KEY,
    sandbox_cpu           REAL    NOT NULL DEFAULT 0,
    sandbox_memory_bytes  INTEGER NOT NULL DEFAULT 0,
    cache_keep_bytes      INTEGER NOT NULL DEFAULT 0,
    updated_at            TEXT    NOT NULL DEFAULT ''
);
