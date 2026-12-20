-- 033_service_domain_status: managed-service domain parity with
-- application domains — HTTP->HTTPS redirect option plus cached DNS
-- check result for the service's public hostname.
ALTER TABLE services ADD COLUMN IF NOT EXISTS redirect_https INTEGER NOT NULL DEFAULT 1;
ALTER TABLE services ADD COLUMN IF NOT EXISTS dns_status TEXT NOT NULL DEFAULT '';
ALTER TABLE services ADD COLUMN IF NOT EXISTS dns_checked_at TIMESTAMPTZ;
