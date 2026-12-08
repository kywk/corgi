ALTER TABLE gateway_keys ADD COLUMN IF NOT EXISTS lineage_id text;
UPDATE gateway_keys SET lineage_id = id WHERE lineage_id IS NULL;

ALTER TABLE gateway_projects ADD COLUMN IF NOT EXISTS legacy_visibility_until timestamptz;
ALTER TABLE gateway_resource_leases ADD COLUMN IF NOT EXISTS key_lineage_id text;
ALTER TABLE gateway_tasks ADD COLUMN IF NOT EXISTS key_lineage_id text;

-- Pre-upgrade tasks and tasks submitted by an embedded identity share the
-- unscoped bucket. Keep project and request key first for legacy lookups.
CREATE UNIQUE INDEX IF NOT EXISTS gateway_tasks_lineage_idempotency
    ON gateway_tasks(project_id, idempotency_key, (COALESCE(key_lineage_id, '')));
ALTER TABLE gateway_tasks DROP CONSTRAINT IF EXISTS gateway_tasks_project_id_idempotency_key_key;
