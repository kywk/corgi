-- Pricing and fallback approvals use version. Keep catalog concurrency separate.
ALTER TABLE gateway_provider_models ADD COLUMN change_version bigint NOT NULL DEFAULT 1 CHECK (change_version > 0);

CREATE FUNCTION gateway_model_change_version() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.change_version := OLD.change_version + 1;
    RETURN NEW;
END;
$$;

CREATE TRIGGER gateway_model_change_version BEFORE UPDATE ON gateway_provider_models
    FOR EACH ROW WHEN ((OLD.enabled, OLD.present, OLD.version) IS DISTINCT FROM
                       (NEW.enabled, NEW.present, NEW.version))
    EXECUTE FUNCTION gateway_model_change_version();

-- Keep only the digest of scoped dependencies. A successful row is also the receipt.
CREATE TABLE gateway_model_changes (
    preview_id text NOT NULL,
    actor_id text NOT NULL,
    provider_id text NOT NULL,
    model_id text NOT NULL,
    enabled boolean NOT NULL,
    observed_version bigint NOT NULL,
    impact_hash bytea NOT NULL,
    expires_at timestamptz NOT NULL,
    idempotency_key text,
    applied_version bigint,
    invalidated boolean NOT NULL DEFAULT false,
    PRIMARY KEY (preview_id, model_id),
    UNIQUE (actor_id, idempotency_key),
    CHECK (applied_version IS NULL OR idempotency_key IS NOT NULL)
);
CREATE INDEX gateway_model_changes_expiry ON gateway_model_changes (expires_at) WHERE applied_version IS NULL;
CREATE INDEX gateway_task_model_impact ON gateway_task_model_bindings (provider_id, model_id, task_id);
CREATE INDEX gateway_company_agent_model_impact ON gateway_company_agents (provider_id, model_id) WHERE deleted_at IS NULL;
CREATE INDEX gateway_project_agent_model_impact ON gateway_project_agents (provider_id, model_id);
