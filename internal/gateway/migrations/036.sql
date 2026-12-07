-- Gateway Manager mode (OS07): external manager nodes, worker pools, the pool and
-- slot of each attempt, and the models a company agent accepts. Additive and
-- repeatable; an older Gateway keeps writing rows without the new columns.
ALTER TABLE gateway_nodes ADD COLUMN IF NOT EXISTS worker_pools jsonb
    CHECK (worker_pools IS NULL OR jsonb_typeof(worker_pools) = 'array');

ALTER TABLE gateway_nodes DROP CONSTRAINT IF EXISTS gateway_nodes_model_route_check;
ALTER TABLE gateway_nodes ADD CONSTRAINT gateway_nodes_model_route_check CHECK (
    (mode = 'managed' AND model_route IN ('gateway', 'node_direct') AND cardinality(workspace_ids) = 0)
    OR (mode = 'self_managed' AND model_route = 'none' AND cardinality(workspace_ids) = 0)
    OR (mode = 'self_managed' AND model_route = 'external'
        AND ((kind = 'worker' AND capacity = 1) OR (kind = 'manager' AND capacity BETWEEN 1 AND 64))
        AND cardinality(project_ids) = 1 AND cardinality(workspace_ids) > 0)
);

ALTER TABLE gateway_attempts
    ADD COLUMN IF NOT EXISTS worker_pool text,
    ADD COLUMN IF NOT EXISTS worker_slot integer,
    ADD COLUMN IF NOT EXISTS worker_model text;
-- One unreclaimed attempt per worker slot.
CREATE UNIQUE INDEX IF NOT EXISTS gateway_attempts_worker_slot_idx
    ON gateway_attempts (node_id, worker_pool, worker_slot)
    WHERE reclaimed_at IS NULL AND worker_pool IS NOT NULL;

-- A claim request_id stays bound to the slot it first asked for.
ALTER TABLE gateway_claim_requests
    ADD COLUMN IF NOT EXISTS requested_worker_pool text,
    ADD COLUMN IF NOT EXISTS requested_worker_slot integer;

ALTER TABLE gateway_company_agents
    ADD COLUMN IF NOT EXISTS external_models text[] NOT NULL DEFAULT '{}';

CREATE OR REPLACE FUNCTION gateway_release_agent_settings(a gateway_company_agents) RETURNS jsonb
    LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN a.deleted_at IS NULL THEN jsonb_build_object(
        'name', a.name, 'enabled', a.enabled, 'capability', a.capability, 'model_id', a.model_id,
        'model_route', a.model_route, 'model_requests', a.model_requests, 'tools', a.tools,
        'harness', a.harness, 'skills', a.skills, 'pricing', jsonb_build_object(
            'kind', a.pricing_kind, 'amount_minor', a.price_amount_minor, 'currency', a.price_currency))
        || CASE WHEN a.agent_resources IS NULL THEN '{}'::jsonb
            ELSE jsonb_build_object('agent_resources', a.agent_resources) END
        || CASE WHEN cardinality(a.external_models) = 0 THEN '{}'::jsonb
            ELSE jsonb_build_object('external_models', a.external_models) END
    END
$$;
