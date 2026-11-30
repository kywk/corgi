ALTER TABLE gateway_audit
    ADD COLUMN event_id uuid NOT NULL DEFAULT gen_random_uuid() UNIQUE,
    ADD COLUMN model_id text NOT NULL DEFAULT '',
    ADD COLUMN model_version bigint NOT NULL DEFAULT 0,
    ADD COLUMN lease_version bigint NOT NULL DEFAULT 0,
    ADD COLUMN decision_policy_version bigint NOT NULL DEFAULT 0,
    ADD COLUMN agent_revision bigint NOT NULL DEFAULT 0,
    ADD COLUMN assignment_revision bigint NOT NULL DEFAULT 0,
    ADD COLUMN duration_ms bigint,
    ADD COLUMN retention_class text NOT NULL DEFAULT '',
    ADD COLUMN batch_id text NOT NULL DEFAULT '',
    ADD COLUMN cutoff_at timestamptz,
    ADD COLUMN window_start_at timestamptz,
    ADD COLUMN purged_count bigint,
    ADD COLUMN audit_retained boolean NOT NULL DEFAULT true,
    ADD COLUMN export_retained boolean NOT NULL DEFAULT true;

CREATE INDEX gateway_audit_event_order ON gateway_audit(at DESC, event_id DESC) WHERE audit_retained;
CREATE INDEX gateway_audit_project_event_order ON gateway_audit(project_id, at DESC, event_id DESC) WHERE audit_retained;
CREATE INDEX gateway_audit_scope_event_order ON gateway_audit(project_id, workspace_id, at DESC, event_id DESC)
    WHERE audit_retained;
CREATE INDEX gateway_audit_task_event_order ON gateway_audit(task_id, at DESC, event_id DESC)
    WHERE audit_retained AND task_id <> '';
CREATE INDEX gateway_audit_export_order ON gateway_audit(project_id, workspace_id, id) WHERE export_retained;
CREATE INDEX gateway_audit_export_cutoff ON gateway_audit(at) WHERE export_retained;
CREATE INDEX gateway_audit_purge_order ON gateway_audit(id) WHERE NOT audit_retained AND NOT export_retained;

-- Old writers can continue inserting the v1 columns. Keep their action/outcome
-- values for the v1 API and normalize the enterprise projection separately.
-- Identity and release metadata come from migrations 009 and 010.
CREATE VIEW gateway_diagnostic_events AS
SELECT id, event_id, at, canonical_action AS action,
    CASE
        WHEN canonical_reason IN ('policy_denied','policy_revoked','forbidden','unauthenticated','not_found') THEN 'denied'
        WHEN canonical_reason IN ('model_not_ready','no_eligible_node','capacity_exhausted',
            'project_concurrency_exhausted','model_budget_exhausted','model_request_pending','lease_expired','stale_lease',
            'version_conflict','idempotency_conflict','invalid_state','already_exists') THEN 'blocked'
        WHEN canonical_reason IN ('failed','execution_failed','model_provider_failed','invalid_request','internal_error') THEN 'failed'
        WHEN canonical_reason = 'unknown' THEN 'unknown'
        ELSE 'ok'
    END AS outcome, canonical_reason AS reason_code,
    project_id, workspace_id, actor_kind, actor_id, actor_role,
    agent_id, task_id, attempt_id, node_id, tool_id, request_id, credential_id, model_id, model_route,
    policy_version, decision_policy_version, agent_revision, assignment_revision, model_version, lease_version,
    draft_id, draft_version, change_reason_code, revision, previous_revision, restored_from_revision,
    duration_ms, retention_class, batch_id, cutoff_at, window_start_at, purged_count, audit_retained, export_retained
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
                WHEN 'credential.rotate' THEN 'rotated'
                WHEN 'key.revoke' THEN 'revoked'
                WHEN 'credential.revoke' THEN 'revoked'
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
                'invalid_state','version_conflict','already_exists','internal_error') THEN a.outcome
            ELSE 'unknown'
        END AS canonical_reason
) projected;

CREATE TABLE gateway_audit_checkpoints (
    id text PRIMARY KEY,
    project_id text NOT NULL,
    workspace_id text NOT NULL,
    filters jsonb NOT NULL,
    acknowledged_id bigint NOT NULL DEFAULT 0,
    cursor text NOT NULL,
    delivered_id bigint,
    delivery_cursor text,
    expired_at timestamptz,
    CHECK (project_id <> '' OR workspace_id = ''),
    CHECK ((delivered_id IS NULL) = (delivery_cursor IS NULL)),
    CHECK (delivered_id IS NULL OR delivered_id > acknowledged_id)
);

ALTER TABLE gateway_tasks
    ADD COLUMN payload_purged_at timestamptz,
    ADD COLUMN queue_observed_at timestamptz,
    ADD COLUMN queue_observed_reason text;
CREATE INDEX gateway_tasks_queue_observation ON gateway_tasks(queue_observed_at NULLS FIRST, queue_order)
    WHERE status = 'queued';
CREATE INDEX gateway_tasks_payload_cutoff ON gateway_tasks(updated_at)
    WHERE payload_purged_at IS NULL AND status IN ('succeeded', 'failed', 'cancelled');

ALTER TABLE gateway_attempts ADD COLUMN claimed_at timestamptz;
