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
