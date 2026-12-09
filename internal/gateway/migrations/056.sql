ALTER TABLE gateway_keys
    ADD COLUMN IF NOT EXISTS rate_limit_rps bigint NOT NULL DEFAULT 0 CHECK (rate_limit_rps >= 0),
    ADD COLUMN IF NOT EXISTS max_concurrency bigint NOT NULL DEFAULT 0 CHECK (max_concurrency >= 0);

CREATE INDEX IF NOT EXISTS gateway_tasks_key_lineage ON gateway_tasks(project_id, key_lineage_id)
    WHERE key_lineage_id IS NOT NULL;
