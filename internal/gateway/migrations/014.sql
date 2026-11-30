CREATE TABLE gateway_workflow_runs (
    id text PRIMARY KEY,
    project_id text NOT NULL,
    workspace_id text NOT NULL,
    user_id text NOT NULL,
    parent_task_id text NOT NULL UNIQUE REFERENCES gateway_tasks(id),
    workflow_id text NOT NULL,
    workflow_version bigint NOT NULL CHECK (workflow_version > 0),
    approver_id text NOT NULL CHECK (approver_id <> user_id),
    approval_deadline timestamptz NOT NULL,
    approved_version bigint CHECK (approved_version > 0),
    approved_at timestamptz,
    model_request_limit bigint NOT NULL CHECK (model_request_limit >= 0),
    model_requests_allocated bigint NOT NULL DEFAULT 0
        CHECK (model_requests_allocated BETWEEN 0 AND model_request_limit),
    reconciliation text NOT NULL DEFAULT 'not_dispatched'
        CHECK (reconciliation IN ('not_dispatched', 'pending_host', 'unknown', 'applied', 'not_applied')),
    start_key text NOT NULL,
    start_hash bytea NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    closed_at timestamptz,
    CHECK ((approved_version IS NULL) = (approved_at IS NULL)),
    UNIQUE (project_id, workspace_id, user_id, start_key),
    FOREIGN KEY (project_id, workspace_id) REFERENCES gateway_workspaces(project_id, id)
);
CREATE INDEX gateway_workflow_runs_scope ON gateway_workflow_runs(project_id, workspace_id, created_at DESC, id DESC);
CREATE INDEX gateway_workflow_runs_open ON gateway_workflow_runs(id) WHERE closed_at IS NULL;

CREATE TABLE gateway_workflow_steps (
    run_id text NOT NULL REFERENCES gateway_workflow_runs(id),
    step smallint NOT NULL CHECK (step IN (1, 2)),
    agent_id text NOT NULL,
    agent_revision bigint NOT NULL CHECK (agent_revision > 0),
    assignment_revision bigint NOT NULL CHECK (assignment_revision > 0),
    model_requests bigint NOT NULL CHECK (model_requests >= 0),
    task_id text UNIQUE REFERENCES gateway_tasks(id),
    dispatch_key text,
    dispatch_hash bytea,
    CHECK ((task_id IS NULL) = (dispatch_key IS NULL) AND (task_id IS NULL) = (dispatch_hash IS NULL)),
    PRIMARY KEY (run_id, step),
    UNIQUE (run_id, dispatch_key)
);

CREATE TABLE gateway_workflow_reports (
    run_id text NOT NULL REFERENCES gateway_workflow_runs(id),
    event_id text NOT NULL,
    report_hash bytea NOT NULL,
    outcome text NOT NULL CHECK (outcome IN ('unknown', 'applied', 'not_applied')),
    PRIMARY KEY (run_id, event_id)
);
