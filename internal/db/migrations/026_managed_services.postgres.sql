-- 026_managed_services: one-click managed services (Appwrite and Supabase) on
-- top of the services table. Keeps the generated Compose definition in
-- `compose`, the sealed credential payload in `credentials_enc`, and the
-- rendered config-file bundle (JSON) in `assets`. Existing raw Compose
-- services keep their defaults. Mirrors 026_managed_services.sqlite.sql.

ALTER TABLE services ADD COLUMN description TEXT NOT NULL DEFAULT '';
ALTER TABLE services ADD COLUMN endpoint_host TEXT NOT NULL DEFAULT '';
ALTER TABLE services ADD COLUMN credentials_enc TEXT NOT NULL DEFAULT '';
ALTER TABLE services ADD COLUMN assets TEXT NOT NULL DEFAULT '';
ALTER TABLE services ADD COLUMN last_operation_log TEXT NOT NULL DEFAULT '';
