-- 013_database_image: remember the exact container image (and operator
-- description) chosen when a database was provisioned. Older rows keep an
-- empty image and reconstruct from kind + version.

ALTER TABLE databases ADD COLUMN image TEXT NOT NULL DEFAULT '';
ALTER TABLE databases ADD COLUMN description TEXT NOT NULL DEFAULT '';
