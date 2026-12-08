ALTER TABLE gateway_keys ADD COLUMN IF NOT EXISTS token_format text NOT NULL DEFAULT 'v1'
    CHECK (token_format IN ('v1', 'v2'));

ALTER TABLE gateway_workbench_role_assignments ADD COLUMN IF NOT EXISTS key_leak_report boolean NOT NULL DEFAULT false
    CHECK (NOT key_leak_report OR role = 'audit');

ALTER TABLE gateway_admin_grant_revocations
    DROP CONSTRAINT IF EXISTS gateway_admin_grant_revocations_permission_check,
    ADD CONSTRAINT gateway_admin_grant_revocations_permission_check
        CHECK (permission IN ('', 'audit.export', 'agent.lifecycle.read', 'agent.lifecycle.edit', 'key.leak.report'));
