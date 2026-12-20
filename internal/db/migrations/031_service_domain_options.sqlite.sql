-- 031_service_domain_options: per-service proxy options shown in the
-- Domains tab / domain settings dialog. Defaults match applications:
-- gzip on, search indexing on, no www redirect.
ALTER TABLE services ADD COLUMN gzip_enabled INTEGER NOT NULL DEFAULT 1;
ALTER TABLE services ADD COLUMN search_indexing INTEGER NOT NULL DEFAULT 1;
ALTER TABLE services ADD COLUMN www_redirect TEXT NOT NULL DEFAULT '';
