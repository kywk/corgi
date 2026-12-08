-- Rudy's isolated runs use their own queue and never enter production dispatch.
CREATE TABLE gateway_rudy_sandbox_runs (
    id text PRIMARY KEY,
    project_id text NOT NULL,
    workspace_id text NOT NULL,
    resource_id text NOT NULL REFERENCES gateway_agent_resources(id),
    worker_id text NOT NULL,
    model_id text NOT NULL,
    model_version bigint NOT NULL DEFAULT 0,
    requested_by text NOT NULL,
    status text NOT NULL CHECK (status IN ('prepared','not_verified','queued','running','completed','expired')),
    reason_code text NOT NULL DEFAULT '',
    definition jsonb NOT NULL,
    execution_ciphertext bytea,
    results jsonb NOT NULL,
    created_at timestamptz NOT NULL,
    deadline timestamptz NOT NULL,
    reserved_at timestamptz,
    claimed_at timestamptz,
    finished_at timestamptz,
    claim_id text,
    claim_credential_id text,
    worker_released_at timestamptz,
    loaded boolean NOT NULL DEFAULT false,
    currency text,
    exposure_micros bigint NOT NULL DEFAULT 0 CHECK (exposure_micros >= 0),
    known_micros bigint NOT NULL DEFAULT 0 CHECK (known_micros BETWEEN 0 AND exposure_micros),
    FOREIGN KEY (project_id, workspace_id) REFERENCES gateway_workspaces(project_id, id)
);

CREATE UNIQUE INDEX gateway_rudy_sandbox_active_worker ON gateway_rudy_sandbox_runs(worker_id)
    WHERE status IN ('queued','running');
CREATE UNIQUE INDEX gateway_rudy_sandbox_claim ON gateway_rudy_sandbox_runs(worker_id, claim_id)
    WHERE claim_id IS NOT NULL;
CREATE INDEX gateway_rudy_sandbox_deadline ON gateway_rudy_sandbox_runs(deadline)
    WHERE status IN ('prepared','queued','running');
CREATE INDEX gateway_rudy_sandbox_history ON gateway_rudy_sandbox_runs(project_id, resource_id, created_at DESC, id DESC);
CREATE INDEX gateway_rudy_sandbox_budget ON gateway_rudy_sandbox_runs(project_id, currency, reserved_at)
    WHERE reserved_at IS NOT NULL;

CREATE TABLE gateway_rudy_sandbox_calls (
    run_id text NOT NULL REFERENCES gateway_rudy_sandbox_runs(id),
    case_id text NOT NULL,
    round integer NOT NULL CHECK (round >= 0),
    status text NOT NULL CHECK (status IN ('started','succeeded','failed','not_sent','unknown')),
    reason_code text NOT NULL DEFAULT '',
    request_sha256 text NOT NULL,
    response_ciphertext bytea,
    input_tokens bigint CHECK (input_tokens >= 0),
    output_tokens bigint CHECK (output_tokens >= 0),
    cost_micros bigint CHECK (cost_micros >= 0),
    PRIMARY KEY (run_id, case_id, round)
);

CREATE VIEW gateway_cost_budget_exposure AS
SELECT project_id,currency,reserved_at,COALESCE(estimated_cost_micros,0) AS estimated_micros,
       CASE WHEN estimated_cost_micros IS NULL THEN COALESCE(reserved_cost_micros,0) ELSE 0 END AS held_micros
FROM gateway_model_ledger WHERE currency IS NOT NULL AND state<>'released'
UNION ALL
SELECT project_id,currency,reserved_at,known_micros,exposure_micros-known_micros
FROM gateway_rudy_sandbox_runs WHERE reserved_at IS NOT NULL;
