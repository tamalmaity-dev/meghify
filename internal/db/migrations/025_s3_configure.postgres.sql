-- 025_s3_configure: editable engine configuration on S3 storages (the
-- Configure page): force-path-style flag for attached env vars and the
-- operator's extra environment variables (JSON array of {key,value})
-- applied to the engine container on every recreate. Mirrors the
-- sqlite dialect file.

ALTER TABLE s3_storages ADD COLUMN force_path_style INTEGER NOT NULL DEFAULT 1;
ALTER TABLE s3_storages ADD COLUMN extra_env TEXT NOT NULL DEFAULT '[]';
