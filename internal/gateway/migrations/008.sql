CREATE TABLE gateway_task_charges (
    task_id text PRIMARY KEY REFERENCES gateway_tasks(id),
    amount_minor bigint NOT NULL CHECK (amount_minor > 0),
    currency text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    charged_at timestamptz NOT NULL
);

DROP INDEX gateway_tasks_a2a_order;
CREATE INDEX gateway_tasks_a2a_order
    ON gateway_tasks(project_id, workspace_id, user_id, agent_id, updated_at DESC, id DESC)
    WHERE a2a_context_id IS NOT NULL;
