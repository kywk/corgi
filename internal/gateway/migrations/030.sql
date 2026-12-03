CREATE TABLE gateway_workbench_providers (
    id text PRIMARY KEY,
    kind text NOT NULL CHECK (kind IN ('openai_compatible','mcp_manager')),
    name text NOT NULL,
    endpoint text NOT NULL,
    enabled boolean NOT NULL,
    credential bytea,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    sync_sequence bigint NOT NULL DEFAULT 0,
    sync_status text NOT NULL DEFAULT 'pending' CHECK (sync_status IN ('pending','succeeded','failed')),
    sync_error_code text NOT NULL DEFAULT '',
    last_sync_attempt_at timestamptz,
    last_sync_success_at timestamptz,
    catalog_verified boolean NOT NULL DEFAULT false,
    manager_revision bigint CHECK (manager_revision > 0),
    available_until timestamptz
);

CREATE TABLE gateway_workbench_provider_models (
    provider_id text NOT NULL REFERENCES gateway_workbench_providers(id),
    model_id text NOT NULL,
    enabled boolean NOT NULL DEFAULT true,
    present boolean NOT NULL DEFAULT true,
    PRIMARY KEY (provider_id,model_id)
);

CREATE TABLE gateway_workbench_provider_grants (
    workspace_id text NOT NULL REFERENCES gateway_workbench_workspaces(id),
    provider_id text NOT NULL REFERENCES gateway_workbench_providers(id),
    enabled boolean NOT NULL,
    PRIMARY KEY (workspace_id,provider_id)
);

CREATE VIEW gateway_workbench_provider_availability AS
SELECT id AS provider_id,available_until FROM gateway_workbench_providers
WHERE enabled AND credential IS NOT NULL AND catalog_verified
    AND (kind='openai_compatible' OR (sync_status='succeeded' AND available_until IS NOT NULL));

CREATE VIEW gateway_workbench_eligible_models AS
SELECT g.workspace_id,m.provider_id,m.model_id,a.available_until
FROM gateway_workbench_provider_grants g
JOIN gateway_workbench_provider_availability a USING (provider_id)
JOIN gateway_workbench_provider_models m USING (provider_id)
WHERE g.enabled AND m.enabled AND m.present;

ALTER TABLE gateway_models
    ADD COLUMN provider_id text,
    ADD COLUMN provider_model_id text,
    ADD FOREIGN KEY (provider_id,provider_model_id) REFERENCES gateway_workbench_provider_models(provider_id,model_id) MATCH FULL,
    ADD CHECK (provider_id IS NULL OR (routes=ARRAY['gateway'] AND endpoint='' AND credential IS NULL AND fallback IS NULL));

CREATE INDEX gateway_models_provider ON gateway_models(provider_id) WHERE provider_id IS NOT NULL;

CREATE FUNCTION gateway_workbench_provider_allows_legacy(
    legacy_project text, legacy_workspace text, provider text, model text, checked_at timestamptz
) RETURNS boolean LANGUAGE sql STABLE SET search_path FROM CURRENT AS $$
    SELECT provider IS NULL OR EXISTS (
        SELECT 1 FROM gateway_workbench_scope_mappings s
        JOIN gateway_workbench_eligible_models m ON m.workspace_id=s.workspace_id
        WHERE s.legacy_project_id=legacy_project AND s.legacy_workspace_id=legacy_workspace
            AND m.provider_id=provider AND m.model_id=model
            AND (m.available_until IS NULL OR m.available_until>checked_at)
    )
$$;
