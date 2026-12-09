-- 021_railpack_commands: install/build/start command overrides for the
-- railpack build pack, passed to railpack prepare as RAILPACK_INSTALL_CMD /
-- RAILPACK_BUILD_CMD / RAILPACK_START_CMD. Empty means auto-detected.
ALTER TABLE applications ADD COLUMN install_command TEXT NOT NULL DEFAULT '';
ALTER TABLE applications ADD COLUMN build_command TEXT NOT NULL DEFAULT '';
ALTER TABLE applications ADD COLUMN start_command TEXT NOT NULL DEFAULT '';
