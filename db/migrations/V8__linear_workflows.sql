-- Version zero holds the editable head. Positive revisions are insert-only snapshots.
CREATE TABLE gateway_linear_definitions (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    definition_id text NOT NULL,
    version bigint NOT NULL CHECK (version >= 0),
    document jsonb NOT NULL,
    review_authority jsonb NOT NULL,
    PRIMARY KEY (workspace_id, project_id, definition_id, version),
    FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id)
);
CREATE TABLE gateway_linear_runs (
    id text PRIMARY KEY,
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    definition_id text NOT NULL,
    version bigint NOT NULL CHECK (version > 0),
    user_id text NOT NULL,
    lineage_id text NOT NULL,
    start_key text NOT NULL,
    start_hash bytea NOT NULL,
    input bytea,
    state jsonb NOT NULL,
    deadline timestamptz,
    UNIQUE (workspace_id, project_id, user_id, lineage_id, start_key),
    FOREIGN KEY (workspace_id, project_id, definition_id, version)
        REFERENCES gateway_linear_definitions(workspace_id, project_id, definition_id, version)
);
CREATE INDEX gateway_linear_due ON gateway_linear_runs(deadline) WHERE deadline IS NOT NULL;
CREATE TABLE gateway_linear_steps (
    run_id text NOT NULL REFERENCES gateway_linear_runs(id),
    node_id text NOT NULL,
    task_id text NOT NULL UNIQUE REFERENCES gateway_tasks(id),
    reserved_requests bigint NOT NULL CHECK (reserved_requests >= 0),
    PRIMARY KEY (run_id, node_id)
);
