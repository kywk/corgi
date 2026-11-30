ALTER TABLE gateway_tasks ADD COLUMN a2a_context_id text;

CREATE INDEX gateway_tasks_a2a_order
    ON gateway_tasks(project_id, workspace_id, user_id, capability, updated_at DESC, id DESC)
    WHERE a2a_context_id IS NOT NULL;
