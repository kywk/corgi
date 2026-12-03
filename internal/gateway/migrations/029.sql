-- Workbench grants use Workspace IDs from PW02. A scope is checked against
-- the confirmed Workbench catalog on assignment and authorization.
CREATE TABLE gateway_workbench_role_assignments (
    id text PRIMARY KEY,
    role text NOT NULL CHECK (role IN ('superadmin', 'ai manager', 'workspace admin', 'workspace manager', 'business manager', 'audit')),
    actor_id text REFERENCES gateway_admin_actors(id),
    issuer text,
    group_id text,
    workspace_id text NOT NULL DEFAULT '',
    audit_export boolean NOT NULL DEFAULT false,
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    revoked_at timestamptz,
    CHECK ((actor_id IS NOT NULL AND issuer IS NULL AND group_id IS NULL) OR
        (actor_id IS NULL AND issuer IS NOT NULL AND group_id IS NOT NULL)),
    CHECK (role <> 'superadmin' OR workspace_id = ''),
    CHECK (role NOT IN ('workspace admin', 'workspace manager') OR workspace_id <> ''),
    CHECK (NOT audit_export OR role = 'audit')
);
CREATE INDEX gateway_workbench_assignments_actor ON gateway_workbench_role_assignments(actor_id) WHERE revoked_at IS NULL;
CREATE INDEX gateway_workbench_assignments_group ON gateway_workbench_role_assignments(issuer, group_id) WHERE revoked_at IS NULL;

CREATE TABLE gateway_workbench_assignment_revocations (
    assignment_id text NOT NULL REFERENCES gateway_workbench_role_assignments(id),
    actor_id text NOT NULL REFERENCES gateway_admin_actors(id),
    PRIMARY KEY (assignment_id, actor_id)
);

ALTER TABLE gateway_admin_actors
    ADD COLUMN workbench_groups text[] NOT NULL DEFAULT '{}',
    ADD COLUMN workbench_client_id text NOT NULL DEFAULT '',
    ADD COLUMN workbench_groups_issued_at timestamptz,
    ADD COLUMN workbench_pending_identity boolean NOT NULL DEFAULT false;

-- Legacy checkpoints retain their original scope and cursor format. A scoped
-- Workbench checkpoint additionally pins the confirmed legacy pair selection.
ALTER TABLE gateway_audit_checkpoints ADD COLUMN workbench_selection jsonb;

ALTER TABLE gateway_release_reviews ADD COLUMN workbench_grant boolean NOT NULL DEFAULT false;
ALTER TABLE gateway_agent_resource_drafts ADD COLUMN review_workbench_grant boolean NOT NULL DEFAULT false;
