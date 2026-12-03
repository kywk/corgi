CREATE TABLE gateway_workbench_rehearsal_runs (
    id text PRIMARY KEY,
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    target_type text NOT NULL CHECK (target_type IN ('agent','group')),
    target_id text NOT NULL,
    publication_revision bigint NOT NULL CHECK (publication_revision > 0),
    strategy text NOT NULL CHECK (strategy IN ('ordered','round_robin')),
    fault text NOT NULL CHECK (fault IN ('normal','first_connect_timeout','all_connect_timeout','response_timeout')),
    status text NOT NULL CHECK (status IN ('succeeded','failed','blocked','unknown')),
    reason_code text NOT NULL,
    requested_by text NOT NULL,
    idempotency_key text NOT NULL,
    created_at timestamptz NOT NULL,
    candidates jsonb NOT NULL CHECK (jsonb_typeof(candidates) = 'array'),
    UNIQUE (workspace_id,project_id,requested_by,idempotency_key),
    FOREIGN KEY (workspace_id,project_id) REFERENCES gateway_workbench_projects(workspace_id,id)
);

CREATE INDEX gateway_workbench_rehearsal_history ON gateway_workbench_rehearsal_runs
    (workspace_id,project_id,created_at DESC,id DESC);

CREATE TABLE gateway_workbench_rehearsal_round_robin (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    group_id text NOT NULL,
    publication_revision bigint NOT NULL CHECK (publication_revision > 0),
    next_index integer NOT NULL CHECK (next_index >= 0),
    PRIMARY KEY (workspace_id,project_id,group_id,publication_revision),
    FOREIGN KEY (workspace_id,project_id) REFERENCES gateway_workbench_projects(workspace_id,id)
);
