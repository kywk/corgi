ALTER TABLE gateway_models ADD COLUMN fallback jsonb;
ALTER TABLE gateway_models ADD COLUMN fallback_version bigint NOT NULL DEFAULT 0;

ALTER TABLE gateway_model_ledger ADD COLUMN route_deadline timestamptz
    CHECK (route_deadline > reserved_at);
ALTER TABLE gateway_model_ledger ADD COLUMN route_binding_sha256 text NOT NULL DEFAULT ''
    CHECK (route_binding_sha256 = '' OR route_binding_sha256 ~ '^[0-9a-f]{64}$');
CREATE TRIGGER gateway_model_route_binding_immutable
    BEFORE UPDATE OF route_deadline,route_binding_sha256 ON gateway_model_ledger
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_accounting_snapshot_update();

CREATE TABLE gateway_model_circuits (
    project_id text NOT NULL,
    model_id text NOT NULL,
    model_version bigint NOT NULL,
    model_route text NOT NULL CHECK (model_route IN ('gateway','node_direct')),
    route_key text NOT NULL,
    node_id text NOT NULL,
    retry_after timestamptz NOT NULL,
    probe_id text NOT NULL DEFAULT '',
    PRIMARY KEY (project_id,model_id,model_version,model_route,route_key,node_id),
    CHECK ((model_route = 'node_direct') = (node_id <> '')),
    FOREIGN KEY (project_id,model_id) REFERENCES gateway_models(project_id,id)
);
