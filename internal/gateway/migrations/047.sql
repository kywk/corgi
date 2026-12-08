ALTER TABLE gateway_keys ADD COLUMN IF NOT EXISTS supersedes_key_id text REFERENCES gateway_keys(id);
ALTER TABLE gateway_keys ADD COLUMN IF NOT EXISTS revoke_after timestamptz;

CREATE UNIQUE INDEX IF NOT EXISTS gateway_keys_rotation_predecessor
    ON gateway_keys(supersedes_key_id) WHERE supersedes_key_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS gateway_keys_rotation_due
    ON gateway_keys(revoke_after, id) WHERE revoke_after IS NOT NULL AND revoked_at IS NULL;
