-- 018_volume_kinds: persistent-storage mount kinds on application volumes.
-- kind: volume (named Docker volume, legacy default) | file (panel-stored
-- content copied into the container at deploy) | host_file / host_dir
-- (bind mount from an absolute path on the engine host). source_path holds
-- the host path for bind kinds; file_content holds panel-stored file
-- content for file mounts (never returned by the list endpoint).

ALTER TABLE volumes ADD COLUMN kind TEXT NOT NULL DEFAULT 'volume';
ALTER TABLE volumes ADD COLUMN source_path TEXT NOT NULL DEFAULT '';
ALTER TABLE volumes ADD COLUMN file_content TEXT NOT NULL DEFAULT '';
