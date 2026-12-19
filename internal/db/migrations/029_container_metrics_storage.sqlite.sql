-- 029_container_metrics_storage: per-container storage samples (writable
-- layer + attached named volumes) so workload Metrics charts can graph
-- combined CPU, memory and storage. Rows before this migration read as 0.
ALTER TABLE container_metrics ADD COLUMN storage_bytes INTEGER NOT NULL DEFAULT 0;
