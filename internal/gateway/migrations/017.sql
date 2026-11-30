CREATE TABLE gateway_evaluation_suites (
    project_id text NOT NULL,
    workspace_id text NOT NULL,
    agent_id text NOT NULL REFERENCES gateway_company_agents(id),
    suite_id text NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    saved_by text NOT NULL,
    saved_at timestamptz NOT NULL,
    expires_at timestamptz,
    cases_ciphertext bytea,
    PRIMARY KEY (project_id, workspace_id, agent_id, revision),
    UNIQUE (suite_id, revision),
    FOREIGN KEY (project_id, workspace_id) REFERENCES gateway_workspaces(project_id, id)
);
CREATE INDEX gateway_evaluation_suites_expiring ON gateway_evaluation_suites(expires_at)
    WHERE cases_ciphertext IS NOT NULL AND expires_at IS NOT NULL;

CREATE TABLE gateway_evaluation_runs (
    id text PRIMARY KEY,
    execution_kind text NOT NULL DEFAULT 'evaluation' CHECK (execution_kind = 'evaluation'),
    project_id text NOT NULL,
    workspace_id text NOT NULL,
    agent_id text NOT NULL,
    suite_revision bigint NOT NULL,
    requested_by text NOT NULL,
    quote_hash bytea NOT NULL UNIQUE,
    definition jsonb NOT NULL,
    execution_ciphertext bytea,
    status text NOT NULL CHECK (status IN ('queued', 'running', 'completed', 'interrupted')),
    created_at timestamptz NOT NULL,
    deadline timestamptz NOT NULL,
    finished_at timestamptz,
    expires_at timestamptz NOT NULL,
    FOREIGN KEY (project_id, workspace_id, agent_id, suite_revision)
        REFERENCES gateway_evaluation_suites(project_id, workspace_id, agent_id, revision)
);
CREATE INDEX gateway_evaluation_runs_history ON gateway_evaluation_runs
    (project_id, workspace_id, agent_id, created_at DESC, id DESC);
CREATE UNIQUE INDEX gateway_evaluation_runs_active ON gateway_evaluation_runs (project_id, workspace_id)
    WHERE status IN ('queued', 'running');
CREATE INDEX gateway_evaluation_runs_queue ON gateway_evaluation_runs (created_at, id) WHERE status = 'queued';
CREATE INDEX gateway_evaluation_runs_deadline ON gateway_evaluation_runs (deadline)
    WHERE status IN ('queued', 'running');
CREATE INDEX gateway_evaluation_runs_expiring ON gateway_evaluation_runs (expires_at)
    WHERE execution_ciphertext IS NOT NULL;

CREATE TABLE gateway_evaluation_results (
    run_id text NOT NULL REFERENCES gateway_evaluation_runs(id),
    case_id text NOT NULL,
    case_order integer NOT NULL,
    side text NOT NULL CHECK (side IN ('baseline', 'candidate')),
    outcome text CHECK (outcome IN ('passed', 'failed', 'skipped', 'error')),
    reason_code text,
    summary_ciphertext bytea,
    PRIMARY KEY (run_id, case_id, side)
);

CREATE TABLE gateway_evaluation_model_calls (
    run_id text NOT NULL,
    case_id text NOT NULL,
    side text NOT NULL,
    round bigint NOT NULL CHECK (round >= 0),
    currency text NOT NULL,
    max_cost_micros bigint NOT NULL CHECK (max_cost_micros >= 0),
    started_at timestamptz NOT NULL,
    settled_at timestamptz,
    status text NOT NULL CHECK (status IN ('started', 'estimated', 'not_sent', 'unknown')),
    input_tokens bigint CHECK (input_tokens >= 0),
    output_tokens bigint CHECK (output_tokens >= 0),
    cost_micros bigint CHECK (cost_micros >= 0),
    reason_code text NOT NULL,
    PRIMARY KEY (run_id, case_id, side, round),
    FOREIGN KEY (run_id, case_id, side) REFERENCES gateway_evaluation_results(run_id, case_id, side)
);
