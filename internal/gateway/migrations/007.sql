CREATE TABLE gateway_company_agents (
    id text PRIMARY KEY,
    name text NOT NULL,
    enabled boolean NOT NULL,
    capability text NOT NULL,
    model_id text NOT NULL,
    model_route text NOT NULL,
    model_requests bigint NOT NULL,
    tools text[] NOT NULL,
    harness text NOT NULL,
    skills text[] NOT NULL,
    pricing_kind text NOT NULL,
    price_amount_minor bigint NOT NULL,
    price_currency text NOT NULL,
    deleted_at timestamptz,
    CHECK ((model_route IN ('gateway', 'node_direct') AND model_id <> '' AND model_requests > 0)
        OR (model_route IN ('none', 'external') AND model_id = '' AND model_requests = 0)),
    CHECK ((pricing_kind = 'free' AND price_amount_minor = 0 AND price_currency = '')
        OR (pricing_kind = 'fixed' AND price_amount_minor > 0 AND price_currency ~ '^[A-Z]{3}$'))
);

CREATE TABLE gateway_workspace_agents (
    project_id text NOT NULL,
    workspace_id text NOT NULL,
    agent_id text NOT NULL REFERENCES gateway_company_agents(id),
    allow_project_customization boolean NOT NULL,
    domain_instructions text NOT NULL DEFAULT '',
    skills text[],
    PRIMARY KEY (project_id, workspace_id, agent_id),
    FOREIGN KEY (project_id, workspace_id) REFERENCES gateway_workspaces(project_id, id),
    CHECK (allow_project_customization OR (domain_instructions = '' AND skills IS NULL))
);
CREATE INDEX gateway_workspace_agents_agent ON gateway_workspace_agents(agent_id);

ALTER TABLE gateway_tasks ADD COLUMN agent_id text NOT NULL DEFAULT '',
    ADD COLUMN agent_snapshot jsonb,
    ADD CONSTRAINT gateway_tasks_agent_snapshot_check CHECK (
        (agent_id = '' AND agent_snapshot IS NULL)
        OR (agent_id <> '' AND agent_snapshot IS NOT NULL AND jsonb_typeof(agent_snapshot) = 'object'
            AND (agent_snapshot->>'agent_id') IS NOT DISTINCT FROM agent_id)
    );

ALTER TABLE gateway_audit ADD COLUMN agent_id text NOT NULL DEFAULT '';
