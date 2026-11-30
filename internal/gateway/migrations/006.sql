ALTER TABLE gateway_models ADD COLUMN routes text[] NOT NULL DEFAULT '{gateway}',
    ADD CONSTRAINT gateway_models_routes_check CHECK (
        cardinality(routes) > 0 AND routes <@ ARRAY['gateway', 'node_direct']
    );

-- Previous writes could encode a missing credential as an empty bytea.
UPDATE gateway_models SET credential = NULL WHERE octet_length(credential) = 0;

ALTER TABLE gateway_nodes ADD COLUMN model_route text,
    ADD COLUMN workspace_ids text[] NOT NULL DEFAULT '{}',
    ADD COLUMN ready_models jsonb NOT NULL DEFAULT '{}';

UPDATE gateway_nodes SET model_route = CASE WHEN mode = 'managed' THEN 'gateway' ELSE 'none' END;

ALTER TABLE gateway_nodes ALTER COLUMN model_route SET NOT NULL,
    ADD CONSTRAINT gateway_nodes_model_route_check CHECK (
        (mode = 'managed' AND model_route IN ('gateway', 'node_direct') AND cardinality(workspace_ids) = 0)
        OR (mode = 'self_managed' AND model_route = 'none' AND cardinality(workspace_ids) = 0)
        OR (mode = 'self_managed' AND kind = 'worker' AND model_route = 'external'
            AND capacity = 1 AND cardinality(project_ids) = 1 AND cardinality(workspace_ids) > 0)
    );

ALTER TABLE gateway_attempts ADD COLUMN model_route text;

-- A legacy model attempt used the Gateway even if its node has since changed mode.
UPDATE gateway_attempts a SET model_route = CASE WHEN a.model_version > 0 THEN 'gateway' ELSE n.model_route END
    FROM gateway_nodes n WHERE n.id = a.node_id;

ALTER TABLE gateway_attempts ALTER COLUMN model_route SET NOT NULL,
    ADD CONSTRAINT gateway_attempts_model_route_check CHECK (model_route IN ('gateway', 'node_direct', 'none', 'external'));

ALTER TABLE gateway_model_calls DROP CONSTRAINT gateway_model_calls_status_check,
    ADD CONSTRAINT gateway_model_calls_status_check CHECK (status IN ('pending', 'reserved', 'succeeded', 'failed', 'unknown'));

ALTER TABLE gateway_audit ADD COLUMN request_id text NOT NULL DEFAULT '',
    ADD COLUMN model_route text NOT NULL DEFAULT '';
