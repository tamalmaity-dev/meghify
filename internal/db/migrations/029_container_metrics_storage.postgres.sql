-- 029_container_metrics_storage: per-container storage samples (writable
-- layer + attached named volumes) so workload Metrics charts can graph
-- combined CPU, memory and storage. Rows before this migration read as 0.
ALTER TABLE container_metrics ADD COLUMN IF NOT EXISTS storage_bytes BIGINT NOT NULL DEFAULT 0;
