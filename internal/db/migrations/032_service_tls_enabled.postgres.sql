-- 032_service_tls_enabled: per-service protocol choice from the domain
-- settings dialog. 1 = HTTPS (TLS router with Let's Encrypt), 0 = plain
-- HTTP only. Defaults to 1 (current behavior for every existing service).
ALTER TABLE services ADD COLUMN IF NOT EXISTS tls_enabled INTEGER NOT NULL DEFAULT 1;
