-- 030_service_deployed_compose: hash of the compose definition at the last
-- successful deploy, so the panel can flag saved-but-not-deployed edits as
-- "pending redeploy". Empty on rows deployed before this migration.
ALTER TABLE services ADD COLUMN IF NOT EXISTS deployed_compose_hash TEXT NOT NULL DEFAULT '';
