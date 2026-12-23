-- Corgi v2 · PostgreSQL
-- IDs are supplied by callers. Composite keys preserve workspace and project boundaries.
-- section: identity

CREATE TABLE identity_workspaces (
    client_revision bigint NOT NULL DEFAULT 0,
    key_revision bigint NOT NULL DEFAULT 0,
    workspace_id text NOT NULL,
    name text NOT NULL,
    enabled boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id)
);

CREATE TABLE identity_admin_users (
    user_id text NOT NULL,
    login text NOT NULL,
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
    UNIQUE (user_id, issuer),
    FOREIGN KEY (user_id) REFERENCES identity_admin_users (user_id)
);

CREATE TABLE identity_workspace_members (
    workspace_id text NOT NULL,
    user_id text NOT NULL,
    role text NOT NULL CHECK (role IN ('superadmin', 'workspace admin', 'audit', 'member')),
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
    lineage_id text,
    supersedes_key_id text,
    revoke_after timestamptz,
    suspended_reason text,
    last_used_at timestamptz,
    key_name text,
    environment text NOT NULL DEFAULT 'prod',
    owner_id text,
    owning_team text,
    description text,
    masked_key text,
    workspace_id text NOT NULL,
    client_id text NOT NULL,
    key_id text NOT NULL,
    key_hash text NOT NULL,
    rate_limit_rps integer CHECK (rate_limit_rps IS NULL OR rate_limit_rps > 0),
    max_concurrency integer CHECK (max_concurrency IS NULL OR max_concurrency > 0),
    expires_at timestamptz,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, client_id, key_id),
    UNIQUE (key_hash),
    UNIQUE (key_id),
    FOREIGN KEY (workspace_id, client_id) REFERENCES identity_access_clients (workspace_id, client_id)
);

-- section: catalog

CREATE TABLE catalog_projects (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    parent_project_id text,
    subproject_limit integer NOT NULL DEFAULT 100 CHECK (subproject_limit > 0),
    creator_client_id text,
    external_project_id text,
    slug text NOT NULL,
    name text NOT NULL,
    rate_limit_rps integer CHECK (rate_limit_rps IS NULL OR rate_limit_rps > 0),
    max_concurrency integer CHECK (max_concurrency IS NULL OR max_concurrency > 0),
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
    policy jsonb,
    grant_id uuid NOT NULL UNIQUE DEFAULT gen_random_uuid(),
    revision bigint NOT NULL DEFAULT 1,
    create_subproject boolean,
    derived boolean NOT NULL DEFAULT false,
    independent boolean NOT NULL DEFAULT true,
    denied boolean NOT NULL DEFAULT false,
    can_rename boolean NOT NULL DEFAULT true,
    can_archive boolean NOT NULL DEFAULT true,
    change_reason text,
    workspace_id text NOT NULL,
    client_id text NOT NULL,
    project_id text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, client_id, project_id),
    FOREIGN KEY (workspace_id, client_id) REFERENCES identity_access_clients (workspace_id, client_id),
    FOREIGN KEY (workspace_id, project_id) REFERENCES catalog_projects (workspace_id, project_id)
);
CREATE INDEX ON identity_project_grants (workspace_id, project_id);

CREATE VIEW identity_effective_grants AS
SELECT g.* FROM identity_project_grants g
JOIN catalog_projects child USING (workspace_id, project_id)
WHERE NOT g.denied AND (g.independent OR (g.derived AND EXISTS (
    SELECT FROM identity_project_grants parent
    WHERE parent.workspace_id = g.workspace_id AND parent.client_id = g.client_id
      AND parent.project_id = child.parent_project_id AND NOT parent.denied AND parent.independent
)));

CREATE TABLE identity_api_key_projects (
    policy jsonb,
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
    role text NOT NULL CHECK (role = 'project admin'),
    PRIMARY KEY (workspace_id, project_id, user_id),
    FOREIGN KEY (workspace_id, project_id) REFERENCES catalog_projects (workspace_id, project_id),
    FOREIGN KEY (workspace_id, user_id) REFERENCES identity_workspace_members (workspace_id, user_id)
);
CREATE INDEX ON identity_project_roles (workspace_id, user_id);

-- section: catalog

CREATE TABLE catalog_upstream_agents (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    agent_id text NOT NULL,
    alias text NOT NULL,
    name text NOT NULL,
    connection_mode text NOT NULL CHECK (connection_mode IN ('direct', 'outbound')),
    role text NOT NULL DEFAULT 'worker' CHECK (role IN ('manager', 'worker')),
    endpoint text NOT NULL DEFAULT '',
    auth_type text NOT NULL DEFAULT 'none'
        CHECK (auth_type IN ('none', 'bearer', 'api_key_header', 'oauth2_client_credentials')),
    auth_config jsonb NOT NULL DEFAULT '{}'::jsonb,
    credential_ref text,
    capacity integer NOT NULL DEFAULT 1 CHECK (capacity > 0),
    agent_card jsonb NOT NULL DEFAULT '{}'::jsonb,
    -- 上游公布 Card 的網址與讀到的原文。原文以 text 保存，避免 jsonb 正規化數字後誤判為變更。
    card_url text NOT NULL DEFAULT '',
    fetched_card text NOT NULL DEFAULT '',
    runtime_meta jsonb NOT NULL DEFAULT '{}'::jsonb,
    enabled boolean NOT NULL DEFAULT true,
    last_seen_at timestamptz,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, agent_id),
    UNIQUE (workspace_id, project_id, alias),
    CHECK (btrim(alias) <> '' AND alias NOT IN ('.', '..')),
    CHECK (connection_mode = 'outbound' OR btrim(endpoint) <> ''),
    FOREIGN KEY (workspace_id, project_id) REFERENCES catalog_projects (workspace_id, project_id)
);
CREATE INDEX ON catalog_upstream_agents (workspace_id, project_id, connection_mode, role, enabled);

CREATE TABLE catalog_upstream_agent_versions (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    agent_id text NOT NULL,
    version bigint NOT NULL CHECK (version > 0),
    connection_mode text NOT NULL CHECK (connection_mode IN ('direct', 'outbound')),
    role text NOT NULL CHECK (role IN ('manager', 'worker')),
    endpoint text NOT NULL DEFAULT '',
    agent_card jsonb NOT NULL DEFAULT '{}'::jsonb,
    -- 上游公布 Card 的網址與讀到的原文。原文以 text 保存，避免 jsonb 正規化數字後誤判為變更。
    card_url text NOT NULL DEFAULT '',
    fetched_card text NOT NULL DEFAULT '',
    runtime_meta jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, agent_id, version),
    FOREIGN KEY (workspace_id, project_id, agent_id)
        REFERENCES catalog_upstream_agents (workspace_id, project_id, agent_id)
);

-- 每個直連 Agent 一筆，記錄最近一次以上游現況比對已核准版本的結果。
CREATE TABLE catalog_upstream_card_checks (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    agent_id text NOT NULL,
    agent_version bigint NOT NULL,
    checked_at timestamptz,
    next_check_at timestamptz NOT NULL,
    digest text NOT NULL DEFAULT '',
    changes text[] NOT NULL DEFAULT '{}',
    failure text NOT NULL DEFAULT '',
    PRIMARY KEY (workspace_id, project_id, agent_id),
    FOREIGN KEY (workspace_id, project_id, agent_id, agent_version)
        REFERENCES catalog_upstream_agent_versions (workspace_id, project_id, agent_id, version)
);

CREATE TABLE catalog_agent_capabilities (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    agent_id text NOT NULL,
    capability text NOT NULL,
    value text NOT NULL DEFAULT '',
    PRIMARY KEY (workspace_id, project_id, agent_id, capability),
    FOREIGN KEY (workspace_id, project_id, agent_id) REFERENCES catalog_upstream_agents (workspace_id, project_id, agent_id)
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
    FOREIGN KEY (workspace_id, project_id, agent_id) REFERENCES catalog_upstream_agents (workspace_id, project_id, agent_id)
);
CREATE INDEX ON catalog_agent_group_members (workspace_id, project_id, agent_id);

-- Skill 與 Harness。草稿可反覆修改，發布後存成不可變的版本。
CREATE TABLE catalog_resources (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    resource_id text NOT NULL,
    kind text NOT NULL CHECK (kind IN ('skill', 'harness')),
    slug text NOT NULL,
    name text NOT NULL,
    description text NOT NULL DEFAULT '',
    draft jsonb,
    draft_version bigint NOT NULL DEFAULT 1 CHECK (draft_version > 0),
    archive jsonb,
    archive_key text,
    create_key text NOT NULL,
    create_digest text NOT NULL,
    create_result jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, resource_id),
    UNIQUE (workspace_id, project_id, create_key),
    FOREIGN KEY (workspace_id, project_id) REFERENCES catalog_projects (workspace_id, project_id)
);

-- revocation 有值代表永久停用。掛載這個版本的 Agent 不再開始新的執行。
CREATE TABLE catalog_resource_versions (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    resource_id text NOT NULL,
    version bigint NOT NULL CHECK (version > 0),
    sha256 text NOT NULL,
    publication jsonb NOT NULL,
    publish_key text NOT NULL,
    revocation jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, resource_id, version),
    UNIQUE (workspace_id, project_id, resource_id, publish_key),
    FOREIGN KEY (workspace_id, project_id, resource_id) REFERENCES catalog_resources (workspace_id, project_id, resource_id)
);

-- 掛載隸屬 Agent 版本，因此跟著版本送審，核准後才生效。
CREATE TABLE catalog_agent_version_resources (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    agent_id text NOT NULL,
    agent_version bigint NOT NULL,
    position integer NOT NULL CHECK (position BETWEEN 1 AND 16),
    resource_id text NOT NULL,
    resource_version bigint NOT NULL,
    PRIMARY KEY (workspace_id, project_id, agent_id, agent_version, resource_id),
    UNIQUE (workspace_id, project_id, agent_id, agent_version, position),
    FOREIGN KEY (workspace_id, project_id, agent_id, agent_version)
        REFERENCES catalog_upstream_agent_versions (workspace_id, project_id, agent_id, version),
    FOREIGN KEY (workspace_id, project_id, resource_id, resource_version)
        REFERENCES catalog_resource_versions (workspace_id, project_id, resource_id, version)
);
CREATE INDEX ON catalog_agent_version_resources (workspace_id, project_id, resource_id, resource_version);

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
    FOREIGN KEY (workspace_id, project_id, agent_id) REFERENCES catalog_upstream_agents (workspace_id, project_id, agent_id),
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
    priority integer NOT NULL DEFAULT 0,
    PRIMARY KEY (workspace_id, project_id, alias, revision, agent_id),
    FOREIGN KEY (workspace_id, project_id, alias, revision) REFERENCES catalog_publication_versions (workspace_id, project_id, alias, revision),
    FOREIGN KEY (workspace_id, project_id, agent_id) REFERENCES catalog_upstream_agents (workspace_id, project_id, agent_id)
);
CREATE INDEX ON catalog_publication_members (workspace_id, project_id, agent_id);

-- section: governance

CREATE TABLE governance_publish_reviews (
    review_id text NOT NULL,
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    alias text NOT NULL,
    revision bigint NOT NULL,
    action text NOT NULL DEFAULT 'publish' CHECK (action IN ('publish', 'enable', 'disable')),
    reason text NOT NULL DEFAULT '',
    requested_by text NOT NULL,
    reviewed_by text,
    decision_reason text NOT NULL DEFAULT '',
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
    actor_kind text NOT NULL DEFAULT 'human' CHECK (actor_kind IN ('human', 'consumer', 'system')),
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

CREATE TABLE billing_budget_policies (
    workspace_id text NOT NULL,
    policy_id text NOT NULL,
    project_id text,
    client_id text,
    key_id text,
    mode text NOT NULL DEFAULT 'hard' CHECK (mode IN ('none', 'hard', 'soft', 'shadow')),
    warning_amount numeric NOT NULL DEFAULT 0 CHECK (warning_amount >= 0),
    amount numeric NOT NULL CHECK (amount >= 0),
    currency text NOT NULL,
    period text NOT NULL CHECK (period IN ('day', 'month')),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    PRIMARY KEY (workspace_id, policy_id),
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

CREATE TABLE scheduler_agent_credentials (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    agent_id text NOT NULL,
    credential_id text NOT NULL,
    token_hash text NOT NULL,
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, agent_id, credential_id),
    UNIQUE (token_hash),
    FOREIGN KEY (workspace_id, project_id, agent_id)
        REFERENCES catalog_upstream_agents (workspace_id, project_id, agent_id)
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
    parent_task_id text,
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
    CHECK (parent_task_id <> task_id),
    FOREIGN KEY (workspace_id, project_id, client_id, tenant, context_id) REFERENCES scheduler_contexts (workspace_id, project_id, client_id, tenant, context_id),
    FOREIGN KEY (workspace_id, publication_project_id, alias, revision) REFERENCES catalog_publication_versions (workspace_id, project_id, alias, revision),
    FOREIGN KEY (workspace_id, project_id, parent_task_id) REFERENCES scheduler_tasks (workspace_id, project_id, task_id)
);
CREATE INDEX ON scheduler_tasks (workspace_id, project_id, client_id, tenant, context_id);
CREATE INDEX ON scheduler_tasks (workspace_id, publication_project_id, alias, revision);

CREATE INDEX scheduler_tasks_active_idx ON scheduler_tasks (status, project_id, created_at)
    WHERE status IN ('submitted', 'working');

CREATE INDEX scheduler_tasks_parent_idx ON scheduler_tasks (workspace_id, project_id, parent_task_id)
    WHERE parent_task_id IS NOT NULL;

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
        ON DELETE CASCADE DEFERRABLE INITIALLY DEFERRED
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
    part_kind text NOT NULL DEFAULT 'data' CHECK (part_kind IN ('data', 'text', 'file')),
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
    agent_id text NOT NULL,
    lease_expires_at timestamptz NOT NULL,
    finished_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, task_id, attempt_id),
    UNIQUE (workspace_id, project_id, task_id, attempt_id, agent_id),
    FOREIGN KEY (workspace_id, project_id, task_id, publication_project_id) REFERENCES scheduler_tasks (workspace_id, project_id, task_id, publication_project_id),
    FOREIGN KEY (workspace_id, publication_project_id, agent_id) REFERENCES catalog_upstream_agents (workspace_id, project_id, agent_id)
);
CREATE INDEX ON scheduler_task_attempts (workspace_id, publication_project_id, agent_id);

CREATE UNIQUE INDEX scheduler_attempts_active_idx ON scheduler_task_attempts (workspace_id, project_id, task_id) WHERE finished_at IS NULL;

CREATE INDEX scheduler_attempts_expiry_idx ON scheduler_task_attempts (lease_expires_at) WHERE finished_at IS NULL;

CREATE TABLE scheduler_execution_receipts (
    receipt_id text NOT NULL,
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    task_id text NOT NULL,
    attempt_id text NOT NULL,
    agent_id text NOT NULL,
    output_sha256 text NOT NULL,
    issued_at timestamptz NOT NULL,
    jws text NOT NULL,
    PRIMARY KEY (receipt_id),
    UNIQUE (workspace_id, project_id, task_id, attempt_id),
    FOREIGN KEY (workspace_id, project_id, task_id, attempt_id, agent_id) REFERENCES scheduler_task_attempts (workspace_id, project_id, task_id, attempt_id, agent_id)
);
CREATE INDEX ON scheduler_execution_receipts (workspace_id, project_id, task_id, attempt_id, agent_id);

-- 每次執行實際指派的 Skill 與 Harness，與執行紀錄在同一個交易寫入。
-- confirmed_at 有值代表執行端回報已載入相同內容。
CREATE TABLE scheduler_task_resources (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    task_id text NOT NULL,
    attempt_id text NOT NULL,
    position integer NOT NULL CHECK (position BETWEEN 1 AND 16),
    -- 資源所屬的專案。子專案的任務使用上層專案的資源，因此可能與 project_id 不同。
    resource_project_id text NOT NULL,
    resource_id text NOT NULL,
    resource_version bigint NOT NULL,
    sha256 text NOT NULL,
    agent_id text NOT NULL,
    assigned_at timestamptz NOT NULL DEFAULT now(),
    confirmed_at timestamptz,
    PRIMARY KEY (workspace_id, project_id, task_id, attempt_id, resource_id),
    FOREIGN KEY (workspace_id, project_id, task_id, attempt_id, agent_id) REFERENCES scheduler_task_attempts (workspace_id, project_id, task_id, attempt_id, agent_id),
    FOREIGN KEY (workspace_id, resource_project_id, resource_id, resource_version) REFERENCES catalog_resource_versions (workspace_id, project_id, resource_id, version)
);
-- 管理台查詢各 Agent 最近一次指派與載入確認的時間。
CREATE INDEX scheduler_task_resources_assigned_idx ON scheduler_task_resources (workspace_id, resource_project_id, resource_id, resource_version, agent_id, assigned_at);
CREATE INDEX scheduler_task_resources_confirmed_idx ON scheduler_task_resources (workspace_id, resource_project_id, resource_id, resource_version, agent_id, confirmed_at) WHERE confirmed_at IS NOT NULL;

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
CREATE INDEX ON billing_budget_reservations (workspace_id, policy_id, created_at);

CREATE INDEX ON billing_budget_reservations (expires_at) WHERE settled_at IS NULL;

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
    attempt_id text NOT NULL DEFAULT '',
    agent_id text,
    model_profile text,
    input_tokens bigint CHECK (input_tokens IS NULL OR input_tokens >= 0),
    output_tokens bigint CHECK (output_tokens IS NULL OR output_tokens >= 0),
    amount numeric NOT NULL CHECK (amount >= 0),
    currency text NOT NULL,
    source text NOT NULL DEFAULT 'usage_ext' CHECK (source IN ('usage_ext', 'manual')),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (entry_id),
    UNIQUE (workspace_id, project_id, task_id, attempt_id, source),
    FOREIGN KEY (workspace_id, project_id, task_id)
        REFERENCES scheduler_tasks (workspace_id, project_id, task_id)
);
CREATE INDEX ON billing_cost_ledger (workspace_id, project_id, created_at);
CREATE INDEX ON billing_cost_ledger (workspace_id, project_id, task_id);

-- section: events

CREATE TABLE events_event_subscriptions (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    subscription_id text NOT NULL,
    endpoint text NOT NULL,
    secret_ref text NOT NULL,
    previous_secret_ref text,
    secret_rotated_at timestamptz,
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
    delivery_id text NOT NULL DEFAULT gen_random_uuid()::text,
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    queued_at timestamptz NOT NULL DEFAULT now(),
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    delivered_at timestamptz,
    last_status integer,
    last_error text,
    PRIMARY KEY (workspace_id, project_id, event_id, subscription_id),
    UNIQUE (delivery_id),
    FOREIGN KEY (workspace_id, project_id, event_id) REFERENCES events_event_outbox (workspace_id, project_id, event_id),
    FOREIGN KEY (workspace_id, project_id, subscription_id) REFERENCES events_event_subscriptions (workspace_id, project_id, subscription_id)
);
CREATE INDEX ON events_event_deliveries (workspace_id, project_id, subscription_id, queued_at);

CREATE INDEX ON events_event_deliveries (next_attempt_at) WHERE delivered_at IS NULL;
