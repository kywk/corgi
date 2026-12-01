ALTER TABLE gateway_nodes ADD COLUMN agent_resource_capabilities jsonb
    CHECK (jsonb_typeof(agent_resource_capabilities) = 'object');

ALTER TABLE gateway_attempts
    ADD COLUMN agent_resource_manifest_sha256 text
        CHECK (agent_resource_manifest_sha256 IS NULL OR (
            agent_resource_manifest_sha256 ~ '^[0-9a-f]{64}$' AND claimed_at IS NOT NULL)),
    ADD COLUMN agent_resource_load_receipt jsonb
        CHECK (agent_resource_load_receipt IS NULL OR (
            agent_resource_manifest_sha256 IS NOT NULL
            AND jsonb_typeof(agent_resource_load_receipt) = 'object'));

-- Preserve entry order and digests for scheduling and administrative reads.
CREATE FUNCTION gateway_agent_resource_metadata(manifest jsonb) RETURNS jsonb
LANGUAGE sql IMMUTABLE STRICT AS $$
    SELECT CASE WHEN jsonb_typeof(manifest) = 'object' THEN
        jsonb_set(manifest, '{entries}', COALESCE((
            SELECT jsonb_agg(
                CASE WHEN jsonb_typeof(entry.value->'package') = 'object' THEN
                    jsonb_set(entry.value - 'text_body', '{package,attachments}', COALESCE((
                        SELECT jsonb_agg(attachment.value - 'asset_id' ORDER BY attachment.ordinal)
                        FROM jsonb_array_elements(entry.value #> '{package,attachments}')
                            WITH ORDINALITY AS attachment(value, ordinal)
                    ), '[]'::jsonb))
                ELSE entry.value - 'text_body' END ORDER BY entry.ordinal)
            FROM jsonb_array_elements(manifest->'entries') WITH ORDINALITY AS entry(value, ordinal)
        ), '[]'::jsonb))
    END
$$;

-- Keep the resource column introduced in 018 and classify the new queue reason.
CREATE OR REPLACE VIEW gateway_diagnostic_events AS
SELECT id, event_id, at, canonical_action AS action,
    CASE
        WHEN canonical_reason IN ('policy_denied','policy_revoked','forbidden','unauthenticated','not_found') THEN 'denied'
        WHEN canonical_reason IN ('model_not_ready','no_eligible_node','capacity_exhausted',
            'project_concurrency_exhausted','model_budget_exhausted','model_request_pending','lease_expired','stale_lease',
            'version_conflict','idempotency_conflict','invalid_state','already_exists','resource_archived','resource_revoked',
            'agent_resources_not_ready','resource_digest_mismatch') THEN 'blocked'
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
                'resource_archived','resource_revoked','resource_content_too_large','resource_digest_mismatch') THEN a.outcome
            ELSE 'unknown'
        END AS canonical_reason
) projected;
