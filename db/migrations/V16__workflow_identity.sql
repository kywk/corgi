-- user_id stores the resolved principal for both host protocols.
ALTER TABLE gateway_workflow_runs
    DROP COLUMN key_lineage_id,
    ADD COLUMN consumer_id text NOT NULL,
    ADD FOREIGN KEY (workspace_id, project_id, consumer_id, user_id) REFERENCES gateway_principals,
    ADD UNIQUE (workspace_id, project_id, consumer_id, user_id, start_key);

ALTER TABLE gateway_linear_runs
    DROP COLUMN lineage_id,
    ADD COLUMN consumer_id text NOT NULL,
    ADD FOREIGN KEY (workspace_id, project_id, consumer_id, user_id) REFERENCES gateway_principals,
    ADD UNIQUE (workspace_id, project_id, consumer_id, user_id, start_key);

-- A run freezes every target before any child is dispatched. Only the
-- one-time attachment of a task to an undispatched slot is mutable.
ALTER TABLE gateway_workflow_runs ADD UNIQUE (workspace_id, project_id, consumer_id, user_id, id);
ALTER TABLE gateway_linear_runs ADD UNIQUE (workspace_id, project_id, consumer_id, user_id, id);
ALTER TABLE gateway_tasks ADD UNIQUE (workspace_id, project_id, user_id, key_lineage_id, id);

CREATE TABLE gateway_run_binding_pins (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    access_client_id text NOT NULL,
    consumer_id text NOT NULL,
    principal_id text NOT NULL,
    lineage_id text NOT NULL,
    run_kind text NOT NULL CHECK (run_kind IN ('workflow','linear')),
    run_id text NOT NULL,
    workflow_id text GENERATED ALWAYS AS (CASE WHEN run_kind='workflow' THEN run_id END) STORED,
    linear_id text GENERATED ALWAYS AS (CASE WHEN run_kind='linear' THEN run_id END) STORED,
    node_id text NOT NULL CHECK (node_id <> ''),
    binding_id text NOT NULL,
    binding_revision bigint NOT NULL,
    task_id text UNIQUE,
    PRIMARY KEY (run_kind, run_id, node_id),
    FOREIGN KEY (workspace_id, project_id, consumer_id, principal_id, workflow_id)
        REFERENCES gateway_workflow_runs(workspace_id, project_id, consumer_id, user_id, id),
    FOREIGN KEY (workspace_id, project_id, consumer_id, principal_id, linear_id)
        REFERENCES gateway_linear_runs(workspace_id, project_id, consumer_id, user_id, id),
    FOREIGN KEY (workspace_id, project_id, access_client_id, consumer_id)
        REFERENCES gateway_consumers(workspace_id, project_id, access_client_id, id),
    FOREIGN KEY (workspace_id, project_id, consumer_id, lineage_id)
        REFERENCES gateway_consumers(workspace_id, project_id, id, lineage_id),
    FOREIGN KEY (workspace_id, project_id, access_client_id, binding_id, binding_revision)
        REFERENCES gateway_binding_revisions,
    FOREIGN KEY (workspace_id, project_id, principal_id, lineage_id, task_id)
        REFERENCES gateway_tasks(workspace_id, project_id, user_id, key_lineage_id, id)
);
CREATE INDEX gateway_run_binding_tasks ON gateway_run_binding_pins
    (workspace_id, project_id, access_client_id, binding_id, binding_revision);
CREATE TRIGGER gateway_freeze_run_binding BEFORE UPDATE OF workspace_id, project_id, access_client_id,
    consumer_id, principal_id, lineage_id, run_kind, run_id, node_id, binding_id, binding_revision
    ON gateway_run_binding_pins FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();
CREATE TRIGGER gateway_freeze_run_task BEFORE UPDATE OF task_id ON gateway_run_binding_pins
    FOR EACH ROW WHEN (OLD.task_id IS NOT NULL) EXECUTE FUNCTION gateway_reject_change();

CREATE OR REPLACE VIEW gateway_execution_binding_pins AS
    SELECT workspace_id, project_id, access_client_id, binding_id, binding_revision, task_id
    FROM gateway_task_binding_pins
    UNION ALL
    SELECT workspace_id, project_id, access_client_id, binding_id, binding_revision, task_id
    FROM gateway_run_binding_pins WHERE task_id IS NOT NULL;
