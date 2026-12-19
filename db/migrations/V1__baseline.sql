-- Corgi v2 · PostgreSQL
-- IDs are supplied by callers. Composite keys preserve workspace and project boundaries.
-- section: identity

CREATE TABLE identity_workspaces (
    workspace_id text NOT NULL,
    name text NOT NULL,
    enabled boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id)
);

CREATE TABLE identity_admin_users (
    user_id text NOT NULL,
    login text NOT NULL,
    password_hash text,
    enabled boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id),
    UNIQUE (login)
);

CREATE TABLE identity_admin_sessions (
    session_hash text NOT NULL,
    user_id text NOT NULL,
    csrf_hash text NOT NULL,
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (session_hash),
    FOREIGN KEY (user_id) REFERENCES identity_admin_users (user_id)
);
CREATE INDEX ON identity_admin_sessions (expires_at);
CREATE INDEX ON identity_admin_sessions (user_id);

CREATE TABLE identity_external_identities (
    issuer text NOT NULL,
    subject text NOT NULL,
    user_id text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (issuer, subject),
    FOREIGN KEY (user_id) REFERENCES identity_admin_users (user_id)
);
CREATE INDEX ON identity_external_identities (user_id);

CREATE TABLE identity_workspace_members (
    workspace_id text NOT NULL,
    user_id text NOT NULL,
    role text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, user_id),
    FOREIGN KEY (workspace_id) REFERENCES identity_workspaces (workspace_id),
    FOREIGN KEY (user_id) REFERENCES identity_admin_users (user_id)
);
CREATE INDEX ON identity_workspace_members (user_id);

CREATE TABLE identity_access_clients (
    workspace_id text NOT NULL,
    client_id text NOT NULL,
    name text NOT NULL,
    enabled boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, client_id),
    UNIQUE (client_id),
    FOREIGN KEY (workspace_id) REFERENCES identity_workspaces (workspace_id)
);

CREATE TABLE identity_api_keys (
    workspace_id text NOT NULL,
    client_id text NOT NULL,
    key_id text NOT NULL,
    key_hash text NOT NULL,
    expires_at timestamptz,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, client_id, key_id),
    UNIQUE (key_hash),
    UNIQUE (key_id),
    FOREIGN KEY (workspace_id, client_id) REFERENCES identity_access_clients (workspace_id, client_id)
);

CREATE TABLE identity_oauth_bindings (
    issuer text NOT NULL,
    subject text NOT NULL,
    workspace_id text NOT NULL,
    client_id text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (issuer, subject),
    FOREIGN KEY (workspace_id, client_id) REFERENCES identity_access_clients (workspace_id, client_id)
);
CREATE INDEX ON identity_oauth_bindings (workspace_id, client_id);

-- section: catalog

CREATE TABLE catalog_projects (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    parent_project_id text,
    external_project_id text,
    slug text NOT NULL,
    name text NOT NULL,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    enabled boolean NOT NULL DEFAULT true,
    archived_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id),
    UNIQUE (project_id),
    UNIQUE (workspace_id, slug),
    UNIQUE (workspace_id, parent_project_id, external_project_id),
    CHECK (parent_project_id <> project_id),
    CHECK (btrim(slug) <> ''),
    FOREIGN KEY (workspace_id) REFERENCES identity_workspaces (workspace_id),
    FOREIGN KEY (workspace_id, parent_project_id) REFERENCES catalog_projects (workspace_id, project_id)
);

-- section: identity

CREATE TABLE identity_project_grants (
    workspace_id text NOT NULL,
    client_id text NOT NULL,
    project_id text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, client_id, project_id),
    FOREIGN KEY (workspace_id, client_id) REFERENCES identity_access_clients (workspace_id, client_id),
    FOREIGN KEY (workspace_id, project_id) REFERENCES catalog_projects (workspace_id, project_id)
);
CREATE INDEX ON identity_project_grants (workspace_id, project_id);

CREATE TABLE identity_api_key_projects (
    workspace_id text NOT NULL,
    client_id text NOT NULL,
    key_id text NOT NULL,
    project_id text NOT NULL,
    PRIMARY KEY (workspace_id, client_id, key_id, project_id),
    FOREIGN KEY (workspace_id, client_id, key_id) REFERENCES identity_api_keys (workspace_id, client_id, key_id),
    FOREIGN KEY (workspace_id, client_id, project_id) REFERENCES identity_project_grants (workspace_id, client_id, project_id)
);
CREATE INDEX ON identity_api_key_projects (workspace_id, client_id, project_id);

CREATE TABLE identity_project_roles (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    user_id text NOT NULL,
    role text NOT NULL,
    PRIMARY KEY (workspace_id, project_id, user_id),
    FOREIGN KEY (workspace_id, project_id) REFERENCES catalog_projects (workspace_id, project_id),
    FOREIGN KEY (workspace_id, user_id) REFERENCES identity_workspace_members (workspace_id, user_id)
);
CREATE INDEX ON identity_project_roles (workspace_id, user_id);

-- section: catalog

CREATE TABLE catalog_project_transfers (
    transfer_id text NOT NULL,
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    destination_workspace_id text NOT NULL,
    requested_by text NOT NULL,
    status text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (transfer_id),
    CHECK (destination_workspace_id <> workspace_id),
    FOREIGN KEY (workspace_id, project_id) REFERENCES catalog_projects (workspace_id, project_id),
    FOREIGN KEY (destination_workspace_id) REFERENCES identity_workspaces (workspace_id),
    FOREIGN KEY (requested_by) REFERENCES identity_admin_users (user_id)
);
CREATE INDEX ON catalog_project_transfers (workspace_id, project_id);
CREATE INDEX ON catalog_project_transfers (destination_workspace_id);
CREATE INDEX ON catalog_project_transfers (requested_by);

CREATE TABLE catalog_agents (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    agent_id text NOT NULL,
    name text NOT NULL,
    kind text NOT NULL,
    enabled boolean NOT NULL DEFAULT true,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, agent_id),
    CHECK (kind IN ('managed', 'remote')),
    UNIQUE (workspace_id, project_id, agent_id, kind),
    FOREIGN KEY (workspace_id, project_id) REFERENCES catalog_projects (workspace_id, project_id)
);

CREATE TABLE catalog_remote_agents (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    agent_id text NOT NULL,
    kind text GENERATED ALWAYS AS ('remote'::text) STORED,
    endpoint text NOT NULL,
    credential_ref text,
    PRIMARY KEY (workspace_id, project_id, agent_id),
    FOREIGN KEY (workspace_id, project_id, agent_id, kind) REFERENCES catalog_agents (workspace_id, project_id, agent_id, kind)
);
CREATE INDEX ON catalog_remote_agents (workspace_id, project_id, agent_id, kind);

CREATE TABLE catalog_managed_agents (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    agent_id text NOT NULL,
    kind text GENERATED ALWAYS AS ('managed'::text) STORED,
    instructions text NOT NULL DEFAULT '',
    PRIMARY KEY (workspace_id, project_id, agent_id),
    FOREIGN KEY (workspace_id, project_id, agent_id, kind) REFERENCES catalog_agents (workspace_id, project_id, agent_id, kind)
);
CREATE INDEX ON catalog_managed_agents (workspace_id, project_id, agent_id, kind);

CREATE TABLE catalog_remote_agent_versions (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    agent_id text NOT NULL,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    agent_card jsonb NOT NULL,
    approved_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, agent_id, version),
    FOREIGN KEY (workspace_id, project_id, agent_id) REFERENCES catalog_remote_agents (workspace_id, project_id, agent_id)
);

CREATE TABLE catalog_agent_capabilities (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    agent_id text NOT NULL,
    capability text NOT NULL,
    value text NOT NULL DEFAULT '',
    PRIMARY KEY (workspace_id, project_id, agent_id, capability),
    FOREIGN KEY (workspace_id, project_id, agent_id) REFERENCES catalog_agents (workspace_id, project_id, agent_id)
);

CREATE TABLE catalog_agent_groups (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    group_id text NOT NULL,
    name text NOT NULL,
    enabled boolean NOT NULL DEFAULT true,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, group_id),
    FOREIGN KEY (workspace_id, project_id) REFERENCES catalog_projects (workspace_id, project_id)
);

CREATE TABLE catalog_agent_group_members (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    group_id text NOT NULL,
    agent_id text NOT NULL,
    priority integer NOT NULL DEFAULT 0,
    PRIMARY KEY (workspace_id, project_id, group_id, agent_id),
    FOREIGN KEY (workspace_id, project_id, group_id) REFERENCES catalog_agent_groups (workspace_id, project_id, group_id),
    FOREIGN KEY (workspace_id, project_id, agent_id) REFERENCES catalog_agents (workspace_id, project_id, agent_id)
);
CREATE INDEX ON catalog_agent_group_members (workspace_id, project_id, agent_id);

CREATE TABLE catalog_resources (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    resource_id text NOT NULL,
    kind text NOT NULL,
    name text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, resource_id),
    CHECK (kind IN ('skill', 'harness')),
    FOREIGN KEY (workspace_id, project_id) REFERENCES catalog_projects (workspace_id, project_id)
);

CREATE TABLE catalog_resource_versions (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    resource_id text NOT NULL,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    object_key text NOT NULL,
    sha256 text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, resource_id, version),
    FOREIGN KEY (workspace_id, project_id, resource_id) REFERENCES catalog_resources (workspace_id, project_id, resource_id)
);

CREATE TABLE catalog_agent_resources (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    agent_id text NOT NULL,
    resource_id text NOT NULL,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    PRIMARY KEY (workspace_id, project_id, agent_id, resource_id),
    FOREIGN KEY (workspace_id, project_id, agent_id) REFERENCES catalog_agents (workspace_id, project_id, agent_id),
    FOREIGN KEY (workspace_id, project_id, resource_id, version) REFERENCES catalog_resource_versions (workspace_id, project_id, resource_id, version)
);
CREATE INDEX ON catalog_agent_resources (workspace_id, project_id, resource_id, version);

CREATE TABLE catalog_resource_policies (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    resource_id text NOT NULL,
    enabled boolean NOT NULL DEFAULT true,
    inheritable boolean NOT NULL DEFAULT false,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    PRIMARY KEY (workspace_id, project_id, resource_id),
    FOREIGN KEY (workspace_id, project_id, resource_id) REFERENCES catalog_resources (workspace_id, project_id, resource_id)
);

CREATE TABLE catalog_published_targets (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    alias text NOT NULL,
    agent_id text,
    group_id text,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    enabled boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, alias),
    CHECK (num_nonnulls(agent_id, group_id) = 1),
    CHECK (btrim(alias) <> ''),
    FOREIGN KEY (workspace_id, project_id) REFERENCES catalog_projects (workspace_id, project_id),
    FOREIGN KEY (workspace_id, project_id, agent_id) REFERENCES catalog_agents (workspace_id, project_id, agent_id),
    FOREIGN KEY (workspace_id, project_id, group_id) REFERENCES catalog_agent_groups (workspace_id, project_id, group_id)
);
CREATE INDEX ON catalog_published_targets (workspace_id, project_id, agent_id);
CREATE INDEX ON catalog_published_targets (workspace_id, project_id, group_id);

CREATE TABLE catalog_publication_versions (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    alias text NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    agent_card jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, alias, revision),
    FOREIGN KEY (workspace_id, project_id, alias) REFERENCES catalog_published_targets (workspace_id, project_id, alias)
);

CREATE TABLE catalog_publication_members (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    alias text NOT NULL,
    agent_id text NOT NULL,
    revision bigint NOT NULL,
    agent_version bigint NOT NULL,
    PRIMARY KEY (workspace_id, project_id, alias, revision, agent_id),
    FOREIGN KEY (workspace_id, project_id, alias, revision) REFERENCES catalog_publication_versions (workspace_id, project_id, alias, revision),
    FOREIGN KEY (workspace_id, project_id, agent_id) REFERENCES catalog_agents (workspace_id, project_id, agent_id)
);
CREATE INDEX ON catalog_publication_members (workspace_id, project_id, agent_id);

-- section: governance

CREATE TABLE governance_publish_reviews (
    review_id text NOT NULL,
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    alias text NOT NULL,
    revision bigint NOT NULL,
    requested_by text NOT NULL,
    reviewed_by text,
    status text NOT NULL DEFAULT 'pending',
    reviewed_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (review_id),
    CHECK (requested_by <> reviewed_by),
    CHECK ((status = 'pending' AND reviewed_by IS NULL AND reviewed_at IS NULL) OR (status IN ('approved', 'rejected') AND reviewed_by IS NOT NULL AND reviewed_at IS NOT NULL)),
    FOREIGN KEY (workspace_id, project_id, alias, revision) REFERENCES catalog_publication_versions (workspace_id, project_id, alias, revision),
    FOREIGN KEY (requested_by) REFERENCES identity_admin_users (user_id),
    FOREIGN KEY (reviewed_by) REFERENCES identity_admin_users (user_id)
);
CREATE INDEX ON governance_publish_reviews (workspace_id, project_id, alias, revision);
CREATE INDEX ON governance_publish_reviews (requested_by);
CREATE INDEX ON governance_publish_reviews (reviewed_by);

CREATE TABLE governance_audit_logs (
    audit_id text NOT NULL,
    workspace_id text NOT NULL,
    project_id text,
    actor text NOT NULL,
    action text NOT NULL,
    subject text NOT NULL,
    details jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (audit_id),
    FOREIGN KEY (workspace_id) REFERENCES identity_workspaces (workspace_id),
    FOREIGN KEY (workspace_id, project_id) REFERENCES catalog_projects (workspace_id, project_id)
);
CREATE INDEX ON governance_audit_logs (workspace_id, project_id, created_at);

-- section: billing

CREATE TABLE billing_model_providers (
    workspace_id text NOT NULL,
    provider_id text NOT NULL,
    name text NOT NULL,
    endpoint text NOT NULL,
    credential_ref text NOT NULL,
    enabled boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, provider_id),
    FOREIGN KEY (workspace_id) REFERENCES identity_workspaces (workspace_id)
);

CREATE TABLE billing_provider_models (
    workspace_id text NOT NULL,
    provider_id text NOT NULL,
    model_id text NOT NULL,
    input_rate numeric NOT NULL CHECK (input_rate >= 0),
    output_rate numeric NOT NULL CHECK (output_rate >= 0),
    currency text NOT NULL,
    PRIMARY KEY (workspace_id, provider_id, model_id),
    FOREIGN KEY (workspace_id, provider_id) REFERENCES billing_model_providers (workspace_id, provider_id)
);

CREATE TABLE billing_model_routes (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    route_id text NOT NULL,
    provider_id text NOT NULL,
    model_id text NOT NULL,
    alias text NOT NULL,
    enabled boolean NOT NULL DEFAULT true,
    PRIMARY KEY (workspace_id, project_id, route_id),
    UNIQUE (workspace_id, project_id, alias),
    FOREIGN KEY (workspace_id, project_id) REFERENCES catalog_projects (workspace_id, project_id),
    FOREIGN KEY (workspace_id, provider_id, model_id) REFERENCES billing_provider_models (workspace_id, provider_id, model_id)
);
CREATE INDEX ON billing_model_routes (workspace_id, provider_id, model_id);

CREATE TABLE billing_budget_policies (
    workspace_id text NOT NULL,
    policy_id text NOT NULL,
    project_id text,
    client_id text,
    key_id text,
    amount numeric NOT NULL CHECK (amount >= 0),
    currency text NOT NULL,
    period_start timestamptz NOT NULL,
    period_end timestamptz NOT NULL,
    PRIMARY KEY (workspace_id, policy_id),
    CHECK (period_start < period_end),
    CHECK (key_id IS NULL OR client_id IS NOT NULL),
    FOREIGN KEY (workspace_id) REFERENCES identity_workspaces (workspace_id),
    FOREIGN KEY (workspace_id, project_id) REFERENCES catalog_projects (workspace_id, project_id),
    FOREIGN KEY (workspace_id, client_id) REFERENCES identity_access_clients (workspace_id, client_id),
    FOREIGN KEY (workspace_id, client_id, key_id) REFERENCES identity_api_keys (workspace_id, client_id, key_id)
);
CREATE INDEX ON billing_budget_policies (workspace_id, project_id);
CREATE INDEX ON billing_budget_policies (workspace_id, client_id);
CREATE INDEX ON billing_budget_policies (workspace_id, client_id, key_id);

-- section: scheduler

CREATE TABLE scheduler_nodes (
    workspace_id text NOT NULL,
    node_id text NOT NULL,
    name text NOT NULL,
    enabled boolean NOT NULL DEFAULT true,
    capacity integer NOT NULL DEFAULT 1 CHECK (capacity > 0),
    last_seen_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, node_id),
    FOREIGN KEY (workspace_id) REFERENCES identity_workspaces (workspace_id)
);

CREATE TABLE scheduler_node_capabilities (
    workspace_id text NOT NULL,
    node_id text NOT NULL,
    capability text NOT NULL,
    value text NOT NULL DEFAULT '',
    PRIMARY KEY (workspace_id, node_id, capability),
    FOREIGN KEY (workspace_id, node_id) REFERENCES scheduler_nodes (workspace_id, node_id)
);
CREATE INDEX ON scheduler_node_capabilities (workspace_id, capability, value, node_id);

CREATE TABLE scheduler_node_projects (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    node_id text NOT NULL,
    PRIMARY KEY (workspace_id, project_id, node_id),
    FOREIGN KEY (workspace_id, project_id) REFERENCES catalog_projects (workspace_id, project_id),
    FOREIGN KEY (workspace_id, node_id) REFERENCES scheduler_nodes (workspace_id, node_id)
);
CREATE INDEX ON scheduler_node_projects (workspace_id, node_id);

CREATE TABLE scheduler_node_credentials (
    workspace_id text NOT NULL,
    node_id text NOT NULL,
    credential_id text NOT NULL,
    token_hash text NOT NULL,
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, node_id, credential_id),
    UNIQUE (token_hash),
    FOREIGN KEY (workspace_id, node_id) REFERENCES scheduler_nodes (workspace_id, node_id)
);

CREATE TABLE scheduler_contexts (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    client_id text NOT NULL,
    tenant text NOT NULL,
    context_id text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, client_id, tenant, context_id),
    FOREIGN KEY (workspace_id, client_id, project_id) REFERENCES identity_project_grants (workspace_id, client_id, project_id)
);
CREATE INDEX ON scheduler_contexts (workspace_id, client_id, project_id);

CREATE TABLE scheduler_tasks (
    publication_project_id text NOT NULL,
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    task_id text NOT NULL,
    client_id text NOT NULL,
    tenant text NOT NULL,
    context_id text NOT NULL,
    alias text NOT NULL,
    revision bigint NOT NULL,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    status text NOT NULL DEFAULT 'submitted',
    updated_at timestamptz NOT NULL DEFAULT now(),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, task_id),
    UNIQUE (task_id),
    UNIQUE (workspace_id, project_id, task_id, publication_project_id),
    UNIQUE (workspace_id, project_id, task_id, client_id, tenant),
    CHECK (status IN ('submitted', 'working', 'input-required', 'auth-required', 'completed', 'canceled', 'failed', 'rejected')),
    FOREIGN KEY (workspace_id, project_id, client_id, tenant, context_id) REFERENCES scheduler_contexts (workspace_id, project_id, client_id, tenant, context_id),
    FOREIGN KEY (workspace_id, publication_project_id, alias, revision) REFERENCES catalog_publication_versions (workspace_id, project_id, alias, revision)
);
CREATE INDEX ON scheduler_tasks (workspace_id, project_id, client_id, tenant, context_id);
CREATE INDEX ON scheduler_tasks (workspace_id, publication_project_id, alias, revision);

CREATE INDEX scheduler_tasks_active_idx ON scheduler_tasks (status, project_id, created_at)
    WHERE status IN ('submitted', 'working');

CREATE TABLE scheduler_task_idempotency (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    client_id text NOT NULL,
    tenant text NOT NULL,
    idempotency_key text NOT NULL,
    task_id text NOT NULL,
    request_hash text NOT NULL,
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (workspace_id, project_id, client_id, tenant, idempotency_key),
    FOREIGN KEY (workspace_id, project_id, task_id, client_id, tenant) REFERENCES scheduler_tasks (workspace_id, project_id, task_id, client_id, tenant)
);
CREATE INDEX ON scheduler_task_idempotency (expires_at);
CREATE INDEX ON scheduler_task_idempotency (workspace_id, project_id, task_id, client_id, tenant);

CREATE TABLE scheduler_task_requirements (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    task_id text NOT NULL,
    capability text NOT NULL,
    value text NOT NULL DEFAULT '',
    PRIMARY KEY (workspace_id, project_id, task_id, capability),
    FOREIGN KEY (workspace_id, project_id, task_id) REFERENCES scheduler_tasks (workspace_id, project_id, task_id)
);

CREATE TABLE scheduler_task_messages (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    task_id text NOT NULL,
    message_id text NOT NULL,
    role text NOT NULL,
    parts jsonb NOT NULL,
    metadata jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, task_id, message_id),
    FOREIGN KEY (workspace_id, project_id, task_id) REFERENCES scheduler_tasks (workspace_id, project_id, task_id)
);
CREATE INDEX ON scheduler_task_messages (workspace_id, project_id, task_id, created_at);

CREATE TABLE scheduler_task_artifacts (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    task_id text NOT NULL,
    artifact_id text NOT NULL,
    object_key text,
    parts jsonb,
    sha256 text,
    media_type text,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, task_id, artifact_id),
    CHECK (object_key IS NOT NULL OR parts IS NOT NULL),
    FOREIGN KEY (workspace_id, project_id, task_id) REFERENCES scheduler_tasks (workspace_id, project_id, task_id)
);

CREATE TABLE scheduler_task_attempts (
    publication_project_id text NOT NULL,
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    task_id text NOT NULL,
    attempt_id text NOT NULL,
    node_id text NOT NULL,
    lease_expires_at timestamptz NOT NULL,
    finished_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, task_id, attempt_id),
    UNIQUE (workspace_id, project_id, task_id, attempt_id, node_id),
    FOREIGN KEY (workspace_id, project_id, task_id, publication_project_id) REFERENCES scheduler_tasks (workspace_id, project_id, task_id, publication_project_id),
    FOREIGN KEY (workspace_id, publication_project_id, node_id) REFERENCES scheduler_node_projects (workspace_id, project_id, node_id)
);
CREATE INDEX ON scheduler_task_attempts (workspace_id, publication_project_id, node_id);

CREATE UNIQUE INDEX scheduler_attempts_active_idx ON scheduler_task_attempts (workspace_id, project_id, task_id) WHERE finished_at IS NULL;

CREATE INDEX scheduler_attempts_expiry_idx ON scheduler_task_attempts (lease_expires_at) WHERE finished_at IS NULL;

CREATE TABLE scheduler_execution_receipts (
    receipt_id text NOT NULL,
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    task_id text NOT NULL,
    attempt_id text NOT NULL,
    node_id text NOT NULL,
    output_sha256 text NOT NULL,
    issued_at timestamptz NOT NULL,
    jws text NOT NULL,
    PRIMARY KEY (receipt_id),
    UNIQUE (workspace_id, project_id, task_id, attempt_id),
    FOREIGN KEY (workspace_id, project_id, task_id, attempt_id, node_id) REFERENCES scheduler_task_attempts (workspace_id, project_id, task_id, attempt_id, node_id)
);
CREATE INDEX ON scheduler_execution_receipts (workspace_id, project_id, task_id, attempt_id, node_id);

CREATE TABLE scheduler_task_resources (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    task_id text NOT NULL,
    attempt_id text NOT NULL,
    resource_id text NOT NULL,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    PRIMARY KEY (workspace_id, project_id, task_id, attempt_id, resource_id),
    FOREIGN KEY (workspace_id, project_id, task_id, attempt_id) REFERENCES scheduler_task_attempts (workspace_id, project_id, task_id, attempt_id),
    FOREIGN KEY (workspace_id, project_id, resource_id, version) REFERENCES catalog_resource_versions (workspace_id, project_id, resource_id, version)
);
CREATE INDEX ON scheduler_task_resources (workspace_id, project_id, resource_id, version);

CREATE TABLE scheduler_task_events (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    task_id text NOT NULL,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    event_type text NOT NULL,
    payload jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, task_id, version),
    FOREIGN KEY (workspace_id, project_id, task_id) REFERENCES scheduler_tasks (workspace_id, project_id, task_id)
);

-- section: billing

CREATE TABLE billing_budget_reservations (
    workspace_id text NOT NULL,
    policy_id text NOT NULL,
    reservation_id text NOT NULL,
    project_id text NOT NULL,
    task_id text NOT NULL,
    amount numeric NOT NULL CHECK (amount >= 0),
    expires_at timestamptz NOT NULL,
    settled_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, policy_id, reservation_id),
    FOREIGN KEY (workspace_id, policy_id) REFERENCES billing_budget_policies (workspace_id, policy_id),
    FOREIGN KEY (workspace_id, project_id, task_id) REFERENCES scheduler_tasks (workspace_id, project_id, task_id)
);
CREATE INDEX ON billing_budget_reservations (workspace_id, project_id, task_id);

CREATE INDEX ON billing_budget_reservations (expires_at) WHERE settled_at IS NULL;

CREATE TABLE billing_model_usage_receipts (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    receipt_id text NOT NULL,
    task_id text NOT NULL,
    route_id text NOT NULL,
    input_tokens bigint NOT NULL CHECK (input_tokens >= 0),
    output_tokens bigint NOT NULL CHECK (output_tokens >= 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, receipt_id),
    UNIQUE (workspace_id, project_id, receipt_id, task_id),
    FOREIGN KEY (workspace_id, project_id, task_id) REFERENCES scheduler_tasks (workspace_id, project_id, task_id),
    FOREIGN KEY (workspace_id, project_id, route_id) REFERENCES billing_model_routes (workspace_id, project_id, route_id)
);
CREATE INDEX ON billing_model_usage_receipts (workspace_id, project_id, task_id);
CREATE INDEX ON billing_model_usage_receipts (workspace_id, project_id, route_id);

CREATE TABLE billing_budget_settlements (
    workspace_id text NOT NULL,
    policy_id text NOT NULL,
    reservation_id text NOT NULL,
    amount numeric NOT NULL CHECK (amount >= 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, policy_id, reservation_id),
    FOREIGN KEY (workspace_id, policy_id, reservation_id) REFERENCES billing_budget_reservations (workspace_id, policy_id, reservation_id)
);

CREATE TABLE billing_cost_ledger (
    entry_id text NOT NULL,
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    task_id text NOT NULL,
    receipt_id text,
    amount numeric NOT NULL,
    currency text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (entry_id),
    FOREIGN KEY (workspace_id, project_id, task_id) REFERENCES scheduler_tasks (workspace_id, project_id, task_id),
    FOREIGN KEY (workspace_id, project_id, receipt_id, task_id) REFERENCES billing_model_usage_receipts (workspace_id, project_id, receipt_id, task_id)
);
CREATE INDEX ON billing_cost_ledger (workspace_id, project_id, created_at);
CREATE INDEX ON billing_cost_ledger (workspace_id, project_id, task_id);
CREATE INDEX ON billing_cost_ledger (workspace_id, project_id, receipt_id, task_id);

-- section: events

CREATE TABLE events_event_subscriptions (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    subscription_id text NOT NULL,
    endpoint text NOT NULL,
    secret_ref text NOT NULL,
    enabled boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, subscription_id),
    FOREIGN KEY (workspace_id, project_id) REFERENCES catalog_projects (workspace_id, project_id)
);

CREATE TABLE events_subscription_types (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    subscription_id text NOT NULL,
    event_type text NOT NULL,
    PRIMARY KEY (workspace_id, project_id, subscription_id, event_type),
    FOREIGN KEY (workspace_id, project_id, subscription_id) REFERENCES events_event_subscriptions (workspace_id, project_id, subscription_id)
);
CREATE INDEX ON events_subscription_types (workspace_id, project_id, event_type);

CREATE TABLE events_event_outbox (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    event_id text NOT NULL,
    event_type text NOT NULL,
    payload jsonb NOT NULL,
    published_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, event_id),
    FOREIGN KEY (workspace_id, project_id) REFERENCES catalog_projects (workspace_id, project_id)
);

CREATE INDEX ON events_event_outbox (created_at) WHERE published_at IS NULL;

CREATE TABLE events_event_deliveries (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    event_id text NOT NULL,
    subscription_id text NOT NULL,
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    delivered_at timestamptz,
    last_error text,
    PRIMARY KEY (workspace_id, project_id, event_id, subscription_id),
    FOREIGN KEY (workspace_id, project_id, event_id) REFERENCES events_event_outbox (workspace_id, project_id, event_id),
    FOREIGN KEY (workspace_id, project_id, subscription_id) REFERENCES events_event_subscriptions (workspace_id, project_id, subscription_id)
);
CREATE INDEX ON events_event_deliveries (workspace_id, project_id, subscription_id);

CREATE INDEX ON events_event_deliveries (next_attempt_at) WHERE delivered_at IS NULL;
