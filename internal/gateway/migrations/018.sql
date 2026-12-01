CREATE TABLE gateway_agent_resources (
    id text PRIMARY KEY,
    project_id text REFERENCES gateway_projects(id),
    kind text NOT NULL CHECK (kind IN ('harness', 'skill')),
    latest_revision bigint CHECK (latest_revision > 0),
    draft_version bigint NOT NULL DEFAULT 1 CHECK (draft_version > 0),
    created_at timestamptz NOT NULL,
    archive jsonb CHECK (jsonb_typeof(archive) = 'object')
);
CREATE INDEX gateway_agent_resources_scope_order ON gateway_agent_resources
    ((COALESCE(project_id, '')), created_at DESC, id);

CREATE TABLE gateway_agent_resource_versions (
    resource_id text NOT NULL REFERENCES gateway_agent_resources(id),
    revision bigint NOT NULL CHECK (revision > 0),
    previous_revision bigint,
    draft_version bigint NOT NULL CHECK (draft_version > 0),
    settings jsonb NOT NULL CHECK (jsonb_typeof(settings) = 'object'),
    text_sha256 text NOT NULL CHECK (text_sha256 ~ '^[0-9a-f]{64}$'),
    text_size_bytes integer NOT NULL CHECK (text_size_bytes BETWEEN 1 AND 32768),
    author jsonb NOT NULL,
    published_by jsonb NOT NULL,
    published_at timestamptz NOT NULL,
    change_reason_code text NOT NULL,
    review jsonb,
    PRIMARY KEY (resource_id, revision),
    UNIQUE (resource_id, draft_version),
    FOREIGN KEY (resource_id, previous_revision) REFERENCES gateway_agent_resource_versions(resource_id, revision),
    CHECK (revision = COALESCE(previous_revision, 0) + 1),
    CHECK ((settings->>'content_format' = 'text/plain') IS TRUE),
    CHECK ((octet_length(convert_to(settings->>'text_body', 'UTF8')) = text_size_bytes) IS TRUE),
    CHECK ((encode(sha256(convert_to(settings->>'text_body', 'UTF8')), 'hex') = text_sha256) IS TRUE)
);

ALTER TABLE gateway_agent_resources ADD FOREIGN KEY (id, latest_revision)
    REFERENCES gateway_agent_resource_versions(resource_id, revision);

-- A later lifecycle operation can revoke a version without rewriting it.
CREATE TABLE gateway_agent_resource_revocations (
    resource_id text NOT NULL,
    revision bigint NOT NULL,
    revocation jsonb NOT NULL CHECK (jsonb_typeof(revocation) = 'object'),
    PRIMARY KEY (resource_id, revision),
    FOREIGN KEY (resource_id, revision) REFERENCES gateway_agent_resource_versions(resource_id, revision)
);

CREATE TABLE gateway_agent_resource_drafts (
    resource_id text PRIMARY KEY REFERENCES gateway_agent_resources(id),
    base_revision bigint,
    settings jsonb NOT NULL CHECK (jsonb_typeof(settings) = 'object'),
    text_sha256 text NOT NULL CHECK (text_sha256 ~ '^[0-9a-f]{64}$'),
    text_size_bytes integer NOT NULL CHECK (text_size_bytes BETWEEN 1 AND 32768),
    author jsonb NOT NULL,
    editor_ids text[] NOT NULL DEFAULT '{}',
    updated_at timestamptz NOT NULL,
    change_reason_code text NOT NULL,
    preflight jsonb,
    dependency_hash bytea,
    review jsonb,
    review_credential_id text NOT NULL DEFAULT '',
    review_oidc_client_id text NOT NULL DEFAULT '',
    review_oidc_groups text[],
    FOREIGN KEY (resource_id, base_revision) REFERENCES gateway_agent_resource_versions(resource_id, revision),
    CHECK ((settings->>'content_format' = 'text/plain') IS TRUE),
    CHECK ((octet_length(convert_to(settings->>'text_body', 'UTF8')) = text_size_bytes) IS TRUE),
    CHECK ((encode(sha256(convert_to(settings->>'text_body', 'UTF8')), 'hex') = text_sha256) IS TRUE),
    CHECK ((preflight IS NULL) = (dependency_hash IS NULL)),
    CHECK (review IS NULL OR preflight IS NOT NULL)
);

CREATE TABLE gateway_agent_resource_operations (
    actor_kind text NOT NULL,
    actor_id text NOT NULL,
    method text NOT NULL,
    path text NOT NULL,
    idempotency_key text NOT NULL,
    resource_id text NOT NULL REFERENCES gateway_agent_resources(id),
    request_hash bytea NOT NULL CHECK (octet_length(request_hash) = 32),
    response_status integer NOT NULL CHECK (response_status IN (200, 201)),
    response_body bytea NOT NULL,
    PRIMARY KEY (actor_kind, actor_id, method, path, idempotency_key)
);

-- Lifecycle changes belong to the resource or a separate version record.
CREATE FUNCTION gateway_keep_agent_resource_version() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'published agent resource versions are immutable';
END;
$$;
CREATE TRIGGER gateway_agent_resource_versions_immutable
    BEFORE UPDATE OR DELETE ON gateway_agent_resource_versions
    FOR EACH ROW EXECUTE FUNCTION gateway_keep_agent_resource_version();

ALTER TABLE gateway_audit ADD COLUMN resource_id text NOT NULL DEFAULT '';

-- Append the resource metadata while retaining the legacy diagnostic columns.
CREATE OR REPLACE VIEW gateway_diagnostic_events AS
SELECT id, event_id, at, canonical_action AS action,
    CASE
        WHEN canonical_reason IN ('policy_denied','policy_revoked','forbidden','unauthenticated','not_found') THEN 'denied'
        WHEN canonical_reason IN ('model_not_ready','no_eligible_node','capacity_exhausted',
            'project_concurrency_exhausted','model_budget_exhausted','model_request_pending','lease_expired','stale_lease',
            'version_conflict','idempotency_conflict','invalid_state','already_exists','resource_archived','resource_revoked') THEN 'blocked'
        WHEN canonical_reason IN ('failed','execution_failed','model_provider_failed','invalid_request',
            'resource_content_too_large','internal_error') THEN 'failed'
        WHEN canonical_reason = 'unknown' THEN 'unknown'
        ELSE 'ok'
    END AS outcome, canonical_reason AS reason_code,
    project_id, workspace_id, actor_kind, actor_id, actor_role,
    agent_id, task_id, attempt_id, node_id, tool_id, request_id, credential_id, model_id, model_route,
    policy_version, decision_policy_version, agent_revision, assignment_revision, model_version, lease_version,
    draft_id, draft_version, change_reason_code, revision, previous_revision, restored_from_revision,
    duration_ms, retention_class, batch_id, cutoff_at, window_start_at, purged_count, audit_retained, export_retained,
    resource_id
FROM gateway_audit a
CROSS JOIN LATERAL (
    SELECT
        CASE a.action
            WHEN 'session.login' THEN 'auth.login'
            WHEN 'key.rotate' THEN 'credential.rotate'
            WHEN 'key.revoke' THEN 'credential.revoke'
            WHEN 'task.cancel' THEN 'task.stop'
            ELSE a.action
        END AS canonical_action,
        CASE
            WHEN a.reason_code <> '' THEN a.reason_code
            WHEN a.outcome = 'ok' THEN CASE a.action
                WHEN 'task.create' THEN 'accepted'
                WHEN 'task.resume' THEN 'accepted'
                WHEN 'task.cancel' THEN 'cancelled'
                WHEN 'attempt.claim' THEN 'claimed'
                WHEN 'session.login' THEN 'authenticated'
                WHEN 'auth.login' THEN 'authenticated'
                WHEN 'key.rotate' THEN 'rotated'
                WHEN 'key.revoke' THEN 'revoked'
                WHEN 'tool.grant' THEN 'policy_allowed'
                WHEN 'tool.consume' THEN 'policy_allowed'
                ELSE 'ok'
            END
            WHEN a.outcome = 'waiting_input' THEN 'input_required'
            WHEN a.outcome = 'failed' AND a.action = 'attempt.finish' THEN 'execution_failed'
            WHEN a.outcome IN ('accepted','claimed','succeeded','execution_failed','cancelled','policy_allowed',
                'reserved','pending','failed','unknown','policy_revoked','lease_expired','expired','policy_denied',
                'model_not_ready','no_eligible_node','capacity_exhausted','project_concurrency_exhausted',
                'model_budget_exhausted','model_provider_failed','model_request_pending','stale_lease',
                'forbidden','unauthenticated','not_found','invalid_request','idempotency_conflict',
                'invalid_state','version_conflict','already_exists','internal_error',
                'resource_archived','resource_revoked','resource_content_too_large') THEN a.outcome
            ELSE 'unknown'
        END AS canonical_reason
) projected;
