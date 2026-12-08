CREATE TABLE gateway_rudy_workspace_preflights (
    id text PRIMARY KEY,
    workspace_id text NOT NULL,
    requested_by text NOT NULL,
    checked_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    checks jsonb NOT NULL,
    applied_at timestamptz
);

CREATE TABLE gateway_rudy_resource_plans (
    resource_id text PRIMARY KEY REFERENCES gateway_agent_resources(id),
    version bigint NOT NULL CHECK (version > 0),
    cases_ciphertext bytea NOT NULL
);

ALTER TABLE gateway_agent_resources ADD COLUMN rudy_evidence_required boolean NOT NULL DEFAULT false;
ALTER TABLE gateway_agent_resource_versions ADD COLUMN rudy_evidence jsonb;

CREATE INDEX gateway_rudy_sandbox_evidence ON gateway_rudy_sandbox_runs
    (project_id, resource_id, created_at DESC, id DESC)
    WHERE definition ? 'case_digests';
