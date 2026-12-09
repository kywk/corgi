-- Use the same session setting for the deployment and its preflight report.
DO $$
DECLARE
    backfill_days integer;
BEGIN
    BEGIN
        backfill_days := COALESCE(NULLIF(current_setting('gateway.legacy_expiry_backfill_days', true), ''), '90')::integer;
    EXCEPTION WHEN invalid_text_representation OR numeric_value_out_of_range THEN
        backfill_days := 0;
    END;
    IF backfill_days <= 0 THEN
        RAISE EXCEPTION 'gateway.legacy_expiry_backfill_days must be a positive integer' USING ERRCODE = '22023';
    END IF;

    WITH backfilled AS (
        UPDATE gateway_keys
        SET expires_at = CURRENT_TIMESTAMP + backfill_days * INTERVAL '24 hours'
        WHERE revoked_at IS NULL AND expires_at IS NULL
        RETURNING project_id, id
    )
    INSERT INTO gateway_audit (at, action, outcome, project_id, workspace_id, user_id, task_id, attempt_id,
        node_id, tool_id, policy_version, actor_kind, actor_id, credential_id, reason_code)
    SELECT CURRENT_TIMESTAMP, 'key.expiry_backfill', 'ok', project_id, '', '', '', '',
        '', '', 0, 'system', 'gateway', id, 'expiry_backfilled'
    FROM backfilled;
END;
$$;
