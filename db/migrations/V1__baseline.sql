-- Corgi 基線 schema（單軌重建）。
-- 以 Flyway 套用；各分區 (`-- section: <領域>`) 只由 docs/requirements/single-track/delegation.md 指定的 ticket 修改。
-- 每個領域有兩段：`-- section: <領域>` 為表、索引、函式；`-- section: <領域>/links` 為外鍵、觸發器與檢視
-- （放在所有表之後，避免跨分區建立順序問題）。


-- section: scope

CREATE TABLE gateway_workspaces (
    id text NOT NULL,
    name text NOT NULL,
    status text DEFAULT 'active' NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    availability_revision bigint NOT NULL DEFAULT 0 CHECK (availability_revision >= 0),
    CONSTRAINT gateway_workspaces_pkey PRIMARY KEY (id),
    CONSTRAINT gateway_workspaces_id_check CHECK (id <> ''),
    CONSTRAINT gateway_workspaces_status_check CHECK (status IN ('active', 'archived'))
);

CREATE TABLE gateway_projects (
    workspace_id text NOT NULL,
    id text NOT NULL DEFAULT 'prj_' || gen_random_uuid()::text,
    name text NOT NULL,
    background text NOT NULL,
    status text DEFAULT 'active' NOT NULL,
    status_reason text,
    status_changed_at timestamp with time zone,
    policy jsonb NOT NULL,
    policy_version bigint NOT NULL,
    limits jsonb NOT NULL,
    rps_limit bigint DEFAULT 0 NOT NULL,
    model_used bigint DEFAULT 0 NOT NULL,
    model_reserved bigint DEFAULT 0 NOT NULL,
    release_version bigint DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT gateway_projects_pkey PRIMARY KEY (workspace_id, id),
    slug text CHECK (length(slug) BETWEEN 3 AND 63 AND slug COLLATE "C" ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
    CONSTRAINT gateway_projects_id_check CHECK (id COLLATE "C" ~ '^prj_[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$'),
    CONSTRAINT gateway_projects_status_check CHECK (status IN ('active', 'suspended', 'archived')),
    CONSTRAINT gateway_projects_rps_limit_check CHECK (rps_limit >= 0),
    CONSTRAINT gateway_projects_model_used_check CHECK (model_used >= 0),
    CONSTRAINT gateway_projects_model_reserved_check CHECK (model_reserved >= 0),
    CONSTRAINT gateway_projects_release_version_check CHECK (release_version > 0)
);

CREATE UNIQUE INDEX gateway_project_slug ON gateway_projects(workspace_id, slug) WHERE slug IS NOT NULL;

CREATE FUNCTION gateway_version_project() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    NEW.release_version := OLD.release_version + 1;
    RETURN NEW;
END;
$$;

CREATE TRIGGER gateway_project_release_version BEFORE UPDATE OF status ON gateway_projects
    FOR EACH ROW WHEN (OLD.status IS DISTINCT FROM NEW.status) EXECUTE FUNCTION gateway_version_project();


-- section: authz

CREATE TABLE gateway_admin_actors (
    id text NOT NULL,
    issuer text NOT NULL,
    subject text NOT NULL,
    oidc_groups text[] DEFAULT '{}'::text[] NOT NULL,
    oidc_client_id text DEFAULT ''::text NOT NULL,
    oidc_groups_issued_at timestamp with time zone,
    pending_identity boolean DEFAULT false NOT NULL
);

CREATE TABLE gateway_admin_grant_revocations (
    actor_id text NOT NULL,
    permission text NOT NULL,
    workspace_id text DEFAULT ''::text NOT NULL,
    project_id text DEFAULT ''::text NOT NULL,
    CONSTRAINT gateway_admin_grant_revocations_permission_check CHECK ((permission <> ''::text)),
    CONSTRAINT gateway_admin_grant_revocations_scope_check CHECK (((project_id = ''::text) OR (workspace_id <> ''::text)))
);

CREATE TABLE gateway_bootstrap_credentials (
    id text NOT NULL,
    purpose text NOT NULL,
    actor_id text NOT NULL,
    token_hash bytea NOT NULL,
    issued_at timestamp with time zone NOT NULL,
    expires_at timestamp with time zone,
    revoked_at timestamp with time zone,
    last_used_at timestamp with time zone,
    CONSTRAINT gateway_bootstrap_credentials_purpose_check CHECK ((purpose = ANY (ARRAY['bootstrap'::text, 'emergency'::text])))
);

CREATE TABLE gateway_oidc_transactions (
    state_hash bytea NOT NULL,
    browser_hash bytea NOT NULL,
    nonce text NOT NULL,
    verifier text NOT NULL,
    return_to text NOT NULL,
    expires_at timestamp with time zone NOT NULL
);

CREATE TABLE gateway_sessions (
    token_hash bytea NOT NULL,
    bootstrap_hash bytea,
    expires_at timestamp with time zone NOT NULL,
    source text DEFAULT 'bootstrap'::text NOT NULL,
    actor_id text DEFAULT ''::text NOT NULL,
    oidc_client_id text DEFAULT ''::text NOT NULL,
    approved_groups text[] DEFAULT '{}'::text[] NOT NULL,
    CONSTRAINT gateway_session_identity CHECK ((((source = 'bootstrap'::text) AND (actor_id = ''::text) AND (bootstrap_hash IS NOT NULL)) OR ((source = 'emergency'::text) AND (actor_id <> ''::text) AND (bootstrap_hash IS NOT NULL)) OR ((source = 'oidc'::text) AND (actor_id <> ''::text) AND (oidc_client_id <> ''::text) AND (bootstrap_hash IS NULL))))
);

CREATE TABLE gateway_role_assignment_revocations (
    assignment_id text NOT NULL,
    actor_id text NOT NULL
);

CREATE TABLE gateway_role_assignments (
    id text NOT NULL,
    role text NOT NULL,
    actor_id text,
    issuer text,
    group_id text,
    workspace_id text DEFAULT ''::text NOT NULL,
    audit_export boolean DEFAULT false NOT NULL,
    revision bigint DEFAULT 1 NOT NULL,
    revoked_at timestamp with time zone,
    key_leak_report boolean DEFAULT false NOT NULL,
    CONSTRAINT gateway_role_assignments_check CHECK ((((actor_id IS NOT NULL) AND (issuer IS NULL) AND (group_id IS NULL)) OR ((actor_id IS NULL) AND (issuer IS NOT NULL) AND (group_id IS NOT NULL)))),
    CONSTRAINT gateway_role_assignments_check1 CHECK (((role <> 'superadmin'::text) OR (workspace_id = ''::text))),
    CONSTRAINT gateway_role_assignments_check2 CHECK (((role <> ALL (ARRAY['workspace admin'::text, 'workspace manager'::text])) OR (workspace_id <> ''::text))),
    CONSTRAINT gateway_role_assignments_check3 CHECK (((NOT audit_export) OR (role = 'audit'::text))),
    CONSTRAINT gateway_role_assignments_check4 CHECK (((NOT key_leak_report) OR (role = 'audit'::text))),
    CONSTRAINT gateway_role_assignments_revision_check CHECK ((revision > 0)),
    CONSTRAINT gateway_role_assignments_role_check CHECK ((role = ANY (ARRAY['superadmin'::text, 'ai manager'::text, 'workspace admin'::text, 'workspace manager'::text, 'business manager'::text, 'audit'::text])))
);

ALTER TABLE ONLY gateway_admin_actors
    ADD CONSTRAINT gateway_admin_actors_issuer_subject_key UNIQUE (issuer, subject);

ALTER TABLE ONLY gateway_admin_actors
    ADD CONSTRAINT gateway_admin_actors_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_admin_grant_revocations
    ADD CONSTRAINT gateway_admin_grant_revocations_pkey PRIMARY KEY (actor_id, permission, workspace_id, project_id);

ALTER TABLE ONLY gateway_bootstrap_credentials
    ADD CONSTRAINT gateway_bootstrap_credentials_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_bootstrap_credentials
    ADD CONSTRAINT gateway_bootstrap_credentials_token_hash_key UNIQUE (token_hash);

ALTER TABLE ONLY gateway_oidc_transactions
    ADD CONSTRAINT gateway_oidc_transactions_pkey PRIMARY KEY (state_hash);

ALTER TABLE ONLY gateway_sessions
    ADD CONSTRAINT gateway_sessions_pkey PRIMARY KEY (token_hash);

ALTER TABLE ONLY gateway_role_assignment_revocations
    ADD CONSTRAINT gateway_role_assignment_revocations_pkey PRIMARY KEY (assignment_id, actor_id);

ALTER TABLE ONLY gateway_role_assignments
    ADD CONSTRAINT gateway_role_assignments_pkey PRIMARY KEY (id);

CREATE INDEX gateway_oidc_transactions_expiry ON gateway_oidc_transactions USING btree (expires_at);

CREATE INDEX gateway_sessions_actor ON gateway_sessions USING btree (actor_id) WHERE (actor_id <> ''::text);

CREATE INDEX gateway_role_assignments_actor ON gateway_role_assignments USING btree (actor_id) WHERE (revoked_at IS NULL);

CREATE INDEX gateway_role_assignments_group ON gateway_role_assignments USING btree (issuer, group_id) WHERE (revoked_at IS NULL);


-- section: keys

CREATE TABLE gateway_actor_offboardings (
    actor_id text NOT NULL,
    revoked_sessions bigint NOT NULL,
    revoked_assignments bigint NOT NULL,
    handover_keys bigint NOT NULL,
    CONSTRAINT gateway_actor_offboardings_handover_keys_check CHECK ((handover_keys >= 0)),
    CONSTRAINT gateway_actor_offboardings_revoked_assignments_check CHECK ((revoked_assignments >= 0)),
    CONSTRAINT gateway_actor_offboardings_revoked_sessions_check CHECK ((revoked_sessions >= 0))
);

CREATE TABLE gateway_cost_budgets (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    currency text NOT NULL,
    period text NOT NULL,
    mode text NOT NULL,
    warning_micros bigint NOT NULL,
    limit_micros bigint NOT NULL,
    CONSTRAINT gateway_cost_budgets_check CHECK ((limit_micros >= warning_micros)),
    CONSTRAINT gateway_cost_budgets_currency_check CHECK ((currency ~ '^[A-Z]{3}$'::text)),
    CONSTRAINT gateway_cost_budgets_mode_check CHECK ((mode = ANY (ARRAY['shadow'::text, 'hard'::text]))),
    CONSTRAINT gateway_cost_budgets_period_check CHECK ((period = ANY (ARRAY['day'::text, 'month'::text]))),
    CONSTRAINT gateway_cost_budgets_warning_micros_check CHECK ((warning_micros >= 0))
);

CREATE TABLE gateway_governance_settings (
    singleton boolean DEFAULT true NOT NULL,
    settings jsonb NOT NULL,
    CONSTRAINT gateway_governance_settings_singleton_check CHECK (singleton)
);

CREATE TABLE gateway_key_cost_alerts (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    lineage_id text NOT NULL,
    currency text NOT NULL,
    period text NOT NULL,
    warning_micros text NOT NULL,
    CONSTRAINT gateway_key_cost_alerts_currency_check CHECK ((currency ~ '^[A-Z]{3}$'::text)),
    CONSTRAINT gateway_key_cost_alerts_period_check CHECK ((period = ANY (ARRAY['day'::text, 'month'::text]))),
    CONSTRAINT gateway_key_cost_alerts_warning_micros_check CHECK ((warning_micros ~ '^[0-9]+$'::text))
);

CREATE TABLE gateway_key_lifecycle_actions (
    key_id text NOT NULL,
    action text NOT NULL,
    days_before_expiry integer NOT NULL,
    reference_at timestamp with time zone NOT NULL,
    CONSTRAINT gateway_key_lifecycle_actions_check CHECK ((((action = ANY (ARRAY['key.idle'::text, 'key.suspended'::text])) AND (days_before_expiry = 0)) OR ((action = 'key.expiring'::text) AND (days_before_expiry = ANY (ARRAY[30, 7, 1])))))
);

CREATE TABLE gateway_key_requests (
    access_client_id text,
    id text NOT NULL,
    workspace_id text NOT NULL,
    name text NOT NULL,
    owner_actor_id text NOT NULL,
    owning_team text NOT NULL,
    description text NOT NULL,
    expires_at timestamp with time zone,
    replaces_lineage_id text,
    status text NOT NULL,
    requested_by text NOT NULL,
    requester_kind text NOT NULL,
    requested_at timestamp with time zone NOT NULL,
    decided_by text,
    decided_at timestamp with time zone,
    reason text,
    request_expires_at timestamp with time zone NOT NULL,
    key_id text,
    CONSTRAINT gateway_key_requests_reviewer CHECK (status NOT IN ('approved','issued') OR
        (decided_at IS NOT NULL AND decided_by IS NOT NULL AND decided_by <> requested_by)),
    CONSTRAINT gateway_key_requests_check CHECK (((status = 'issued'::text) = (key_id IS NOT NULL))),
    CONSTRAINT gateway_key_requests_status_check CHECK ((status = ANY (ARRAY['pending'::text, 'approved'::text, 'rejected'::text, 'expired'::text, 'issued'::text])))
);

CREATE TABLE gateway_key_reviews (
    id text NOT NULL,
    workspace_id text NOT NULL,
    lineage_id text NOT NULL,
    due_at timestamp with time zone NOT NULL,
    reminded_at timestamp with time zone,
    overdue_at timestamp with time zone,
    attested_by text,
    attested_at timestamp with time zone,
    outcome text,
    note text,
    CONSTRAINT gateway_key_reviews_check CHECK ((((attested_at IS NULL) AND (attested_by IS NULL) AND (outcome IS NULL) AND (note IS NULL)) OR ((attested_at IS NOT NULL) AND (attested_by IS NOT NULL) AND (outcome IS NOT NULL) AND (note IS NOT NULL)))),
    CONSTRAINT gateway_key_reviews_outcome_check CHECK ((outcome = ANY (ARRAY['keep'::text, 'revoke'::text])))
);

CREATE TABLE gateway_access_clients (
    workspace_id text NOT NULL REFERENCES gateway_workspaces(id),
    id text NOT NULL CHECK (id COLLATE "C" ~ '^ac_[A-Za-z0-9_-]{1,125}$'),
    enabled boolean NOT NULL DEFAULT false,
    name text NOT NULL CHECK (btrim(name) <> ''),
    created_at timestamptz NOT NULL DEFAULT now(),
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    PRIMARY KEY (workspace_id, id)
);

CREATE TABLE gateway_access_client_projects (
    workspace_id text NOT NULL,
    access_client_id text NOT NULL,
    project_id text NOT NULL,
    enabled boolean NOT NULL DEFAULT false,
    actions text[] NOT NULL DEFAULT '{}',
    targets text[] NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL DEFAULT now(),
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    PRIMARY KEY (workspace_id, access_client_id, project_id),
    FOREIGN KEY (workspace_id, access_client_id) REFERENCES gateway_access_clients,
    FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects
);
CREATE INDEX gateway_project_clients ON gateway_access_client_projects(workspace_id, project_id, access_client_id);

CREATE TABLE gateway_key_lineages (
    access_client_id text NOT NULL,
    UNIQUE (workspace_id, lineage_id, access_client_id),
    FOREIGN KEY (workspace_id, access_client_id) REFERENCES gateway_access_clients,
    workspace_id text NOT NULL REFERENCES gateway_workspaces(id),
    lineage_id text NOT NULL CHECK (btrim(lineage_id) <> ''),
    PRIMARY KEY (workspace_id, lineage_id),
    name text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    revoked_at timestamptz,
    environment text NOT NULL,
    owner_actor_id text NOT NULL,
    owning_team text NOT NULL,
    description text,
    suspended_at timestamp with time zone,
    suspended_reason text,
    suspended_reason_code text,
    rate_limit_rps bigint DEFAULT 0 NOT NULL,
    max_concurrency bigint DEFAULT 0 NOT NULL,
    handover_state text DEFAULT 'none'::text NOT NULL,
    handover_due_at timestamp with time zone,
    handover_suspended_at timestamp with time zone,
    CONSTRAINT gateway_key_lineages_environment_check CHECK ((environment = ANY (ARRAY['prod'::text, 'non_prod'::text]))),
    CONSTRAINT gateway_key_lineages_handover_state_check CHECK ((handover_state = ANY (ARRAY['none'::text, 'pending'::text, 'suspended_pending'::text]))),
    CONSTRAINT gateway_key_lineages_max_concurrency_check CHECK ((max_concurrency >= 0)),
    CONSTRAINT gateway_key_lineages_metadata_check CHECK (owner_actor_id <> '' AND owning_team <> ''),
    CONSTRAINT gateway_key_lineages_rate_limit_rps_check CHECK ((rate_limit_rps >= 0))
);

CREATE TABLE gateway_keys (
    id text NOT NULL CHECK (btrim(id) <> ''),
    workspace_id text NOT NULL,
    lineage_id text NOT NULL,
    token_hash bytea NOT NULL,
    token_mask text NOT NULL CHECK (btrim(token_mask) <> ''),
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    last_used_at timestamptz,
    revoked_at timestamptz,
    supersedes_key_id text CHECK (supersedes_key_id <> id),
    revoke_after timestamptz,
    UNIQUE (workspace_id, lineage_id, id)
);
CREATE UNIQUE INDEX gateway_keys_root ON gateway_keys(workspace_id, lineage_id) WHERE supersedes_key_id IS NULL;

CREATE TABLE gateway_policy_versions (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    version bigint NOT NULL,
    limits jsonb NOT NULL,
    policy jsonb NOT NULL
);

ALTER TABLE ONLY gateway_actor_offboardings
    ADD CONSTRAINT gateway_actor_offboardings_pkey PRIMARY KEY (actor_id);

ALTER TABLE ONLY gateway_cost_budgets
    ADD CONSTRAINT gateway_cost_budgets_pkey PRIMARY KEY (workspace_id, project_id, currency);

ALTER TABLE ONLY gateway_governance_settings
    ADD CONSTRAINT gateway_governance_settings_pkey PRIMARY KEY (singleton);

ALTER TABLE ONLY gateway_key_cost_alerts
    ADD CONSTRAINT gateway_key_cost_alerts_pkey PRIMARY KEY (workspace_id, project_id, lineage_id, currency);

ALTER TABLE ONLY gateway_key_lifecycle_actions
    ADD CONSTRAINT gateway_key_lifecycle_actions_pkey PRIMARY KEY (key_id, action, days_before_expiry);

ALTER TABLE ONLY gateway_key_requests
    ADD CONSTRAINT gateway_key_requests_key_id_key UNIQUE (key_id);

ALTER TABLE ONLY gateway_key_requests
    ADD CONSTRAINT gateway_key_requests_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_key_reviews
    ADD CONSTRAINT gateway_key_reviews_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_keys
    ADD CONSTRAINT gateway_keys_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_keys
    ADD CONSTRAINT gateway_keys_scope_id_key UNIQUE (workspace_id, id);

ALTER TABLE ONLY gateway_keys
    ADD CONSTRAINT gateway_keys_token_hash_key UNIQUE (token_hash);

ALTER TABLE ONLY gateway_policy_versions
    ADD CONSTRAINT gateway_policy_versions_pkey PRIMARY KEY (workspace_id, project_id, version);

CREATE INDEX gateway_key_requests_due ON gateway_key_requests USING btree (request_expires_at) WHERE (status = ANY (ARRAY['pending'::text, 'approved'::text]));

CREATE INDEX gateway_key_requests_workspace ON gateway_key_requests USING btree (workspace_id, requested_at DESC, id);

CREATE INDEX gateway_key_reviews_lineage ON gateway_key_reviews USING btree (workspace_id, lineage_id);

CREATE INDEX gateway_key_reviews_pending_due ON gateway_key_reviews USING btree (due_at) WHERE (attested_at IS NULL);

CREATE UNIQUE INDEX gateway_key_reviews_pending_lineage ON gateway_key_reviews USING btree (workspace_id, lineage_id) WHERE (attested_at IS NULL);

CREATE INDEX gateway_keys_handover_due ON gateway_key_lineages USING btree (handover_due_at) WHERE ((revoked_at IS NULL) AND (handover_state = 'pending'::text));

CREATE INDEX gateway_keys_handover_owner ON gateway_key_lineages USING btree (owner_actor_id) WHERE (revoked_at IS NULL);

CREATE INDEX gateway_keys_handover_suspended ON gateway_key_lineages USING btree (handover_suspended_at) WHERE ((revoked_at IS NULL) AND (handover_state = 'suspended_pending'::text));

CREATE INDEX gateway_lineages_created ON gateway_key_lineages USING btree (workspace_id, created_at);

CREATE INDEX gateway_keys_review_lineage ON gateway_keys USING btree (workspace_id, lineage_id, created_at DESC, id DESC) WHERE (revoked_at IS NULL);

CREATE INDEX gateway_keys_rotation_due ON gateway_keys USING btree (revoke_after, id) WHERE ((revoke_after IS NOT NULL) AND (revoked_at IS NULL));

CREATE UNIQUE INDEX gateway_keys_rotation_predecessor ON gateway_keys USING btree (supersedes_key_id) WHERE (supersedes_key_id IS NOT NULL);

INSERT INTO gateway_governance_settings (settings) VALUES ('{
    "non_prod_max_days": 30,
    "rotation_overlap_default_days": 14,
    "rotation_overlap_max_days": 90,
    "request_ttl_days": 7,
    "handover_suspend_days": 14,
    "handover_revoke_days": 30,
    "review_prod_days": 90,
    "review_non_prod_days": 180,
    "review_grace_days": 14,
    "idle_prod_notify_days": 90,
    "idle_prod_suspend_days": 120,
    "idle_non_prod_notify_days": 30,
    "idle_non_prod_suspend_days": 45
}');


-- section: agent_resources

CREATE TABLE gateway_agent_resource_attempt_assets (
    asset_id text NOT NULL,
    attempt_id text NOT NULL,
    lease_version bigint NOT NULL,
    entry_index integer NOT NULL,
    attachment_index integer NOT NULL,
    resource_id text NOT NULL,
    revision bigint NOT NULL,
    sha256 text NOT NULL,
    CONSTRAINT gateway_agent_resource_attempt_assets_attachment_index_check CHECK (((attachment_index >= 0) AND (attachment_index <= 15))),
    CONSTRAINT gateway_agent_resource_attempt_assets_entry_index_check CHECK (((entry_index >= 0) AND (entry_index <= 127))),
    CONSTRAINT gateway_agent_resource_attempt_assets_lease_version_check CHECK ((lease_version > 0))
);

CREATE TABLE gateway_agent_resource_blobs (
    sha256 text NOT NULL,
    size_bytes integer NOT NULL,
    content bytea NOT NULL,
    CONSTRAINT gateway_agent_resource_blobs_check CHECK ((octet_length(content) = size_bytes)),
    CONSTRAINT gateway_agent_resource_blobs_check1 CHECK ((encode(sha256(content), 'hex'::text) = sha256)),
    CONSTRAINT gateway_agent_resource_blobs_sha256_check CHECK ((sha256 ~ '^[0-9a-f]{64}$'::text)),
    CONSTRAINT gateway_agent_resource_blobs_size_bytes_check CHECK (((size_bytes >= 1) AND (size_bytes <= 8388608)))
);

CREATE TABLE gateway_agent_resource_draft_attachments (
    resource_id text NOT NULL,
    sha256 text NOT NULL
);

CREATE TABLE gateway_agent_resource_drafts (
    resource_id text NOT NULL,
    base_revision bigint,
    settings jsonb NOT NULL,
    text_sha256 text NOT NULL,
    text_size_bytes integer NOT NULL,
    author jsonb NOT NULL,
    editor_ids text[] DEFAULT '{}'::text[] NOT NULL,
    updated_at timestamp with time zone NOT NULL,
    change_reason_code text NOT NULL,
    preflight jsonb,
    dependency_hash bytea,
    review jsonb,
    review_credential_id text DEFAULT ''::text NOT NULL,
    review_oidc_client_id text DEFAULT ''::text NOT NULL,
    review_oidc_groups text[],
    review_workbench_grant boolean DEFAULT false NOT NULL,
    CONSTRAINT gateway_agent_resource_drafts_check CHECK (((octet_length(convert_to((settings ->> 'text_body'::text), 'UTF8'::name)) = text_size_bytes) IS TRUE)),
    CONSTRAINT gateway_agent_resource_drafts_check1 CHECK (((encode(sha256(convert_to((settings ->> 'text_body'::text), 'UTF8'::name)), 'hex'::text) = text_sha256) IS TRUE)),
    CONSTRAINT gateway_agent_resource_drafts_check2 CHECK (((preflight IS NULL) = (dependency_hash IS NULL))),
    CONSTRAINT gateway_agent_resource_drafts_check3 CHECK (((review IS NULL) OR (preflight IS NOT NULL))),
    CONSTRAINT gateway_agent_resource_drafts_settings_check CHECK ((jsonb_typeof(settings) = 'object'::text)),
    CONSTRAINT gateway_agent_resource_drafts_settings_check1 CHECK ((((settings ->> 'content_format'::text) = 'text/plain'::text) IS TRUE)),
    CONSTRAINT gateway_agent_resource_drafts_text_sha256_check CHECK ((text_sha256 ~ '^[0-9a-f]{64}$'::text)),
    CONSTRAINT gateway_agent_resource_drafts_text_size_bytes_check CHECK (((text_size_bytes >= 1) AND (text_size_bytes <= 32768)))
);

CREATE TABLE gateway_agent_resource_operations (
    actor_kind text NOT NULL,
    actor_id text NOT NULL,
    method text NOT NULL,
    path text NOT NULL,
    idempotency_key text NOT NULL,
    resource_id text NOT NULL,
    request_hash bytea NOT NULL,
    response_status integer NOT NULL,
    response_body bytea NOT NULL,
    CONSTRAINT gateway_agent_resource_operations_request_hash_check CHECK ((octet_length(request_hash) = 32)),
    CONSTRAINT gateway_agent_resource_operations_response_status_check CHECK ((response_status = ANY (ARRAY[200, 201])))
);

CREATE TABLE gateway_agent_resource_policy_current (
    resource_id text NOT NULL,
    revision bigint,
    draft_version bigint DEFAULT 0 NOT NULL,
    CONSTRAINT gateway_agent_resource_policy_current_draft_version_check CHECK ((draft_version >= 0))
);

CREATE TABLE gateway_agent_resource_policy_drafts (
    resource_id text NOT NULL,
    base_revision bigint,
    candidate jsonb NOT NULL,
    author jsonb NOT NULL,
    author_authority jsonb NOT NULL,
    editor_ids text[] NOT NULL,
    updated_at timestamp with time zone NOT NULL,
    reason text NOT NULL,
    preflight jsonb,
    impacts jsonb,
    review jsonb,
    review_authority jsonb,
    CONSTRAINT gateway_agent_resource_policy_drafts_candidate_check CHECK ((jsonb_typeof(candidate) = 'object'::text)),
    CONSTRAINT gateway_agent_resource_policy_drafts_check CHECK (((preflight IS NULL) = (impacts IS NULL))),
    CONSTRAINT gateway_agent_resource_policy_drafts_check1 CHECK (((review IS NULL) = (review_authority IS NULL))),
    CONSTRAINT gateway_agent_resource_policy_drafts_check2 CHECK (((review IS NULL) OR (preflight IS NOT NULL)))
);

CREATE TABLE gateway_agent_resource_policy_emergencies (
    id text NOT NULL,
    resource_id text NOT NULL,
    policy_revision bigint,
    actor jsonb NOT NULL,
    reason text NOT NULL,
    created_at timestamp with time zone NOT NULL
);

CREATE TABLE gateway_agent_resource_policy_emergency_blocks (
    operation_id text NOT NULL,
    resource_id text NOT NULL,
    workspace_id text,
    project_id text,
    restored_by_revision bigint,
    CONSTRAINT gateway_agent_resource_policy_emergency_blocks_scope_pair CHECK (((workspace_id IS NULL) = (project_id IS NULL)))
);

CREATE TABLE gateway_agent_resource_policy_emergency_targets (
    disable_id text NOT NULL,
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    task_id text NOT NULL,
    attempt_id text DEFAULT ''::text NOT NULL,
    lease_version bigint,
    state text NOT NULL,
    updated_at timestamp with time zone NOT NULL,
    CONSTRAINT gateway_agent_resource_policy_emergency_tar_lease_version_check CHECK ((lease_version > 0)),
    CONSTRAINT gateway_agent_resource_policy_emergency_targets_check CHECK (((attempt_id = ''::text) = (lease_version IS NULL))),
    CONSTRAINT gateway_agent_resource_policy_emergency_targets_check1 CHECK (((state <> ALL (ARRAY['cancel_requested'::text, 'cancel_confirmed'::text])) OR (attempt_id <> ''::text))),
    CONSTRAINT gateway_agent_resource_policy_emergency_targets_state_check CHECK ((state = ANY (ARRAY['claim_blocked'::text, 'cancel_requested'::text, 'cancel_confirmed'::text, 'result_revoked'::text])))
);

CREATE TABLE gateway_agent_resource_policy_operations (
    actor_id text NOT NULL,
    method text NOT NULL,
    path text NOT NULL,
    idempotency_key text NOT NULL,
    resource_id text NOT NULL,
    request_hash bytea NOT NULL,
    response_status integer NOT NULL,
    response_body bytea NOT NULL,
    CONSTRAINT gateway_agent_resource_policy_operations_request_hash_check CHECK ((octet_length(request_hash) = 32)),
    CONSTRAINT gateway_agent_resource_policy_operations_response_status_check CHECK ((response_status = ANY (ARRAY[200, 202])))
);

CREATE TABLE gateway_agent_resource_policy_project_overrides (
    resource_id text NOT NULL,
    policy_revision bigint NOT NULL,
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    rule jsonb NOT NULL,
    state text GENERATED ALWAYS AS ((rule ->> 'state'::text)) STORED NOT NULL,
    resource_revision bigint GENERATED ALWAYS AS (((rule ->> 'resource_revision'::text))::bigint) STORED,
    CONSTRAINT gateway_agent_resource_policy_project_overrides_check CHECK (
CASE
    WHEN (state = 'blocked'::text) THEN (rule = '{"state": "blocked"}'::jsonb)
    ELSE (COALESCE(resource_revision, (0)::bigint) > 0)
END),
    CONSTRAINT gateway_agent_resource_policy_project_overrides_rule_check CHECK ((jsonb_typeof(rule) = 'object'::text)),
    CONSTRAINT gateway_agent_resource_policy_project_overrides_state_check CHECK ((state = ANY (ARRAY['blocked'::text, 'optional'::text, 'default_on'::text, 'required'::text])))
);

CREATE TABLE gateway_agent_resource_policy_selections (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    resource_id text NOT NULL,
    policy_revision bigint NOT NULL,
    selection_version bigint NOT NULL,
    selection text NOT NULL,
    actor jsonb NOT NULL,
    reason text NOT NULL,
    updated_at timestamp with time zone NOT NULL,
    CONSTRAINT gateway_agent_resource_policy_selection_selection_version_check CHECK ((selection_version > 0)),
    CONSTRAINT gateway_agent_resource_policy_selections_selection_check CHECK ((selection = ANY (ARRAY['inherit'::text, 'on'::text, 'off'::text])))
);

CREATE TABLE gateway_agent_resource_policy_step_profiles (
    profile_id text NOT NULL,
    profile_revision bigint NOT NULL,
    workspace_id text,
    project_id text,
    sha256 text NOT NULL,
    revoked_at timestamp with time zone,
    CONSTRAINT gateway_agent_resource_policy_step_profi_profile_revision_check CHECK ((profile_revision > 0)),
    CONSTRAINT gateway_agent_resource_policy_step_profiles_sha256_check CHECK ((sha256 ~ '^[0-9a-f]{64}$'::text)),
    CONSTRAINT gateway_agent_resource_policy_step_profiles_scope_pair CHECK (((workspace_id IS NULL) = (project_id IS NULL)))
);

CREATE TABLE gateway_agent_resource_policy_versions (
    resource_id text NOT NULL,
    revision bigint NOT NULL,
    previous_revision bigint,
    draft_version bigint NOT NULL,
    baseline jsonb NOT NULL,
    baseline_state text GENERATED ALWAYS AS ((baseline ->> 'state'::text)) STORED NOT NULL,
    baseline_resource_revision bigint GENERATED ALWAYS AS (((baseline ->> 'resource_revision'::text))::bigint) STORED,
    author jsonb NOT NULL,
    published_by jsonb NOT NULL,
    published_at timestamp with time zone NOT NULL,
    reason text NOT NULL,
    clear_emergency_disable_ids text[] NOT NULL,
    preflight jsonb NOT NULL,
    review jsonb NOT NULL,
    CONSTRAINT gateway_agent_resource_policy_versions_baseline_check CHECK ((jsonb_typeof(baseline) = 'object'::text)),
    CONSTRAINT gateway_agent_resource_policy_versions_baseline_state_check CHECK ((baseline_state = ANY (ARRAY['blocked'::text, 'optional'::text, 'default_on'::text, 'required'::text]))),
    CONSTRAINT gateway_agent_resource_policy_versions_check CHECK ((revision = (COALESCE(previous_revision, (0)::bigint) + 1))),
    CONSTRAINT gateway_agent_resource_policy_versions_check1 CHECK (
CASE
    WHEN (baseline_state = 'blocked'::text) THEN (baseline = '{"state": "blocked"}'::jsonb)
    ELSE (COALESCE(baseline_resource_revision, (0)::bigint) > 0)
END),
    CONSTRAINT gateway_agent_resource_policy_versions_draft_version_check CHECK ((draft_version > 0)),
    CONSTRAINT gateway_agent_resource_policy_versions_revision_check CHECK ((revision > 0))
);

CREATE TABLE gateway_agent_resource_redaction_profiles (
    profile_id text NOT NULL,
    profile_revision bigint NOT NULL,
    literals text[] NOT NULL,
    CONSTRAINT gateway_agent_resource_redaction_profiles_literals_check CHECK (((array_ndims(literals) = 1) AND ((cardinality(literals) >= 1) AND (cardinality(literals) <= 64)) AND (array_position(literals, NULL::text) IS NULL)))
);

CREATE TABLE gateway_agent_resource_revocations (
    resource_id text NOT NULL,
    revision bigint NOT NULL,
    revocation jsonb NOT NULL,
    CONSTRAINT gateway_agent_resource_revocations_revocation_check CHECK ((jsonb_typeof(revocation) = 'object'::text))
);

CREATE TABLE gateway_agent_resource_step_evidence (
    attempt_id text NOT NULL,
    step_ordinal integer NOT NULL,
    resource_id text NOT NULL,
    policy_revision bigint NOT NULL,
    step_id text NOT NULL,
    step_type text NOT NULL,
    contract_revision bigint NOT NULL,
    profile_id text NOT NULL,
    profile_revision bigint NOT NULL,
    profile_sha256 text NOT NULL,
    input_sha256 text NOT NULL,
    output_sha256 text NOT NULL,
    verified_at timestamp with time zone NOT NULL,
    CONSTRAINT gateway_agent_resource_step_evidence_contract_revision_check CHECK ((contract_revision = 1)),
    CONSTRAINT gateway_agent_resource_step_evidence_input_sha256_check CHECK ((input_sha256 ~ '^[0-9a-f]{64}$'::text)),
    CONSTRAINT gateway_agent_resource_step_evidence_output_sha256_check CHECK ((output_sha256 ~ '^[0-9a-f]{64}$'::text)),
    CONSTRAINT gateway_agent_resource_step_evidence_policy_revision_check CHECK ((policy_revision > 0)),
    CONSTRAINT gateway_agent_resource_step_evidence_profile_sha256_check CHECK ((profile_sha256 ~ '^[0-9a-f]{64}$'::text)),
    CONSTRAINT gateway_agent_resource_step_evidence_step_ordinal_check CHECK (((step_ordinal >= 1) AND (step_ordinal <= 64))),
    CONSTRAINT gateway_agent_resource_step_evidence_step_type_check CHECK ((step_type = 'redact_literals'::text))
);

CREATE TABLE gateway_agent_resource_upgrades (
    preview_id text NOT NULL,
    actor_kind text NOT NULL,
    actor_id text NOT NULL,
    resource_id text NOT NULL,
    from_revision bigint NOT NULL,
    to_revision bigint NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    superseded boolean DEFAULT false NOT NULL,
    idempotency_key text,
    results jsonb NOT NULL,
    CONSTRAINT gateway_agent_resource_upgrades_check CHECK ((from_revision <> to_revision)),
    CONSTRAINT gateway_agent_resource_upgrades_from_revision_check CHECK ((from_revision > 0)),
    CONSTRAINT gateway_agent_resource_upgrades_results_check CHECK (((jsonb_typeof(results) = 'array'::text) AND ((jsonb_array_length(results) >= 1) AND (jsonb_array_length(results) <= 50)))),
    CONSTRAINT gateway_agent_resource_upgrades_to_revision_check CHECK ((to_revision > 0))
);

CREATE TABLE gateway_agent_resource_verified_results (
    attempt_id text NOT NULL,
    task_id text NOT NULL,
    lease_version bigint NOT NULL,
    policy_snapshot_digest text NOT NULL,
    result_ref text,
    output bytea,
    output_sha256 text NOT NULL,
    delivered_at timestamp with time zone NOT NULL,
    CONSTRAINT gateway_agent_resource_verified_re_policy_snapshot_digest_check CHECK ((policy_snapshot_digest ~ '^[0-9a-f]{64}$'::text)),
    CONSTRAINT gateway_agent_resource_verified_results_check CHECK (((result_ref IS NULL) = (output IS NULL))),
    CONSTRAINT gateway_agent_resource_verified_results_output_check CHECK ((octet_length(output) <= 32768)),
    CONSTRAINT gateway_agent_resource_verified_results_output_sha256_check CHECK ((output_sha256 ~ '^[0-9a-f]{64}$'::text)),
    CONSTRAINT gateway_agent_resource_verified_results_result_ref_check CHECK ((result_ref ~ '^gateway-result:[A-Za-z0-9_-]{43}$'::text))
);

CREATE TABLE gateway_agent_resource_version_attachments (
    resource_id text NOT NULL,
    revision bigint NOT NULL,
    sha256 text NOT NULL
);

CREATE TABLE gateway_agent_resource_versions (
    resource_id text NOT NULL,
    revision bigint NOT NULL,
    previous_revision bigint,
    draft_version bigint NOT NULL,
    settings jsonb NOT NULL,
    text_sha256 text NOT NULL,
    text_size_bytes integer NOT NULL,
    author jsonb NOT NULL,
    published_by jsonb NOT NULL,
    published_at timestamp with time zone NOT NULL,
    change_reason_code text NOT NULL,
    review jsonb,
    body_purged_at timestamp with time zone,
    rudy_evidence jsonb,
    CONSTRAINT gateway_agent_resource_version_body_checked CHECK ((((body_purged_at IS NOT NULL) AND (NOT (settings ? 'text_body'::text))) OR ((body_purged_at IS NULL) AND ((octet_length(convert_to((settings ->> 'text_body'::text), 'UTF8'::name)) = text_size_bytes) IS TRUE) AND ((encode(sha256(convert_to((settings ->> 'text_body'::text), 'UTF8'::name)), 'hex'::text) = text_sha256) IS TRUE)))),
    CONSTRAINT gateway_agent_resource_versions_check CHECK ((revision = (COALESCE(previous_revision, (0)::bigint) + 1))),
    CONSTRAINT gateway_agent_resource_versions_draft_version_check CHECK ((draft_version > 0)),
    CONSTRAINT gateway_agent_resource_versions_revision_check CHECK ((revision > 0)),
    CONSTRAINT gateway_agent_resource_versions_settings_check CHECK ((jsonb_typeof(settings) = 'object'::text)),
    CONSTRAINT gateway_agent_resource_versions_settings_check1 CHECK ((((settings ->> 'content_format'::text) = 'text/plain'::text) IS TRUE)),
    CONSTRAINT gateway_agent_resource_versions_text_sha256_check CHECK ((text_sha256 ~ '^[0-9a-f]{64}$'::text)),
    CONSTRAINT gateway_agent_resource_versions_text_size_bytes_check CHECK (((text_size_bytes >= 1) AND (text_size_bytes <= 32768)))
);

CREATE TABLE gateway_agent_resources (
    id text NOT NULL,
    workspace_id text,
    project_id text,
    kind text NOT NULL,
    latest_revision bigint,
    draft_version bigint DEFAULT 1 NOT NULL,
    created_at timestamp with time zone NOT NULL,
    archive jsonb,
    rudy_evidence_required boolean DEFAULT false NOT NULL,
    CONSTRAINT gateway_agent_resources_archive_check CHECK ((jsonb_typeof(archive) = 'object'::text)),
    CONSTRAINT gateway_agent_resources_draft_version_check CHECK ((draft_version > 0)),
    CONSTRAINT gateway_agent_resources_kind_check CHECK ((kind = ANY (ARRAY['harness'::text, 'skill'::text]))),
    CONSTRAINT gateway_agent_resources_latest_revision_check CHECK ((latest_revision > 0)),
    CONSTRAINT gateway_agent_resources_scope_pair CHECK (((workspace_id IS NULL) = (project_id IS NULL)))
);

CREATE TABLE gateway_task_agent_resource_pins (
    task_id text NOT NULL,
    resource_id text NOT NULL,
    revision bigint NOT NULL,
    CONSTRAINT gateway_task_agent_resource_pins_revision_check CHECK ((revision > 0))
);

ALTER TABLE ONLY gateway_agent_resource_attempt_assets
    ADD CONSTRAINT gateway_agent_resource_attemp_attempt_id_lease_version_entr_key UNIQUE (attempt_id, lease_version, entry_index, attachment_index);

ALTER TABLE ONLY gateway_agent_resource_attempt_assets
    ADD CONSTRAINT gateway_agent_resource_attempt_assets_pkey PRIMARY KEY (asset_id);

ALTER TABLE ONLY gateway_agent_resource_blobs
    ADD CONSTRAINT gateway_agent_resource_blobs_pkey PRIMARY KEY (sha256);

ALTER TABLE ONLY gateway_agent_resource_draft_attachments
    ADD CONSTRAINT gateway_agent_resource_draft_attachments_pkey PRIMARY KEY (resource_id, sha256);

ALTER TABLE ONLY gateway_agent_resource_drafts
    ADD CONSTRAINT gateway_agent_resource_drafts_pkey PRIMARY KEY (resource_id);

ALTER TABLE ONLY gateway_agent_resource_operations
    ADD CONSTRAINT gateway_agent_resource_operations_pkey PRIMARY KEY (actor_kind, actor_id, method, path, idempotency_key);

ALTER TABLE ONLY gateway_agent_resource_policy_current
    ADD CONSTRAINT gateway_agent_resource_policy_current_pkey PRIMARY KEY (resource_id);

ALTER TABLE ONLY gateway_agent_resource_policy_drafts
    ADD CONSTRAINT gateway_agent_resource_policy_drafts_pkey PRIMARY KEY (resource_id);

ALTER TABLE ONLY gateway_agent_resource_policy_emergencies
    ADD CONSTRAINT gateway_agent_resource_policy_emergencies_id_resource_id_key UNIQUE (id, resource_id);

ALTER TABLE ONLY gateway_agent_resource_policy_emergencies
    ADD CONSTRAINT gateway_agent_resource_policy_emergencies_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_agent_resource_policy_emergency_targets
    ADD CONSTRAINT gateway_agent_resource_policy_emergency_targets_pkey PRIMARY KEY (disable_id, workspace_id, project_id, task_id, attempt_id);

ALTER TABLE ONLY gateway_agent_resource_policy_operations
    ADD CONSTRAINT gateway_agent_resource_policy_operations_pkey PRIMARY KEY (actor_id, method, path, idempotency_key);

ALTER TABLE ONLY gateway_agent_resource_policy_project_overrides
    ADD CONSTRAINT gateway_agent_resource_policy_project_overrides_pkey PRIMARY KEY (resource_id, policy_revision, workspace_id, project_id);

ALTER TABLE ONLY gateway_agent_resource_policy_selections
    ADD CONSTRAINT gateway_agent_resource_policy_selections_pkey PRIMARY KEY (workspace_id, project_id, resource_id);

ALTER TABLE ONLY gateway_agent_resource_policy_step_profiles
    ADD CONSTRAINT gateway_agent_resource_policy_step_profiles_pkey PRIMARY KEY (profile_id, profile_revision);

ALTER TABLE ONLY gateway_agent_resource_policy_versions
    ADD CONSTRAINT gateway_agent_resource_policy_ver_resource_id_draft_version_key UNIQUE (resource_id, draft_version);

ALTER TABLE ONLY gateway_agent_resource_policy_versions
    ADD CONSTRAINT gateway_agent_resource_policy_versions_pkey PRIMARY KEY (resource_id, revision);

ALTER TABLE ONLY gateway_agent_resource_redaction_profiles
    ADD CONSTRAINT gateway_agent_resource_redaction_profiles_pkey PRIMARY KEY (profile_id, profile_revision);

ALTER TABLE ONLY gateway_agent_resource_revocations
    ADD CONSTRAINT gateway_agent_resource_revocations_pkey PRIMARY KEY (resource_id, revision);

ALTER TABLE ONLY gateway_agent_resource_step_evidence
    ADD CONSTRAINT gateway_agent_resource_step_evidence_pkey PRIMARY KEY (attempt_id, step_ordinal);

ALTER TABLE ONLY gateway_agent_resource_upgrades
    ADD CONSTRAINT gateway_agent_resource_upgrad_actor_kind_actor_id_resource__key UNIQUE (actor_kind, actor_id, resource_id, idempotency_key);

ALTER TABLE ONLY gateway_agent_resource_upgrades
    ADD CONSTRAINT gateway_agent_resource_upgrades_pkey PRIMARY KEY (preview_id);

ALTER TABLE ONLY gateway_agent_resource_verified_results
    ADD CONSTRAINT gateway_agent_resource_verified_results_pkey PRIMARY KEY (attempt_id);

ALTER TABLE ONLY gateway_agent_resource_verified_results
    ADD CONSTRAINT gateway_agent_resource_verified_results_result_ref_key UNIQUE (result_ref);

ALTER TABLE ONLY gateway_agent_resource_version_attachments
    ADD CONSTRAINT gateway_agent_resource_version_attachments_pkey PRIMARY KEY (resource_id, revision, sha256);

ALTER TABLE ONLY gateway_agent_resource_versions
    ADD CONSTRAINT gateway_agent_resource_versions_pkey PRIMARY KEY (resource_id, revision);

ALTER TABLE ONLY gateway_agent_resource_versions
    ADD CONSTRAINT gateway_agent_resource_versions_resource_id_draft_version_key UNIQUE (resource_id, draft_version);

ALTER TABLE ONLY gateway_agent_resources
    ADD CONSTRAINT gateway_agent_resources_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_task_agent_resource_pins
    ADD CONSTRAINT gateway_task_agent_resource_pins_pkey PRIMARY KEY (task_id, resource_id, revision);

CREATE INDEX gateway_agent_resource_attempt_assets_by_attachment ON gateway_agent_resource_attempt_assets USING btree (resource_id, revision, sha256);

CREATE UNIQUE INDEX gateway_agent_resource_current_upgrade ON gateway_agent_resource_upgrades USING btree (actor_kind, actor_id, resource_id) WHERE (NOT superseded);

CREATE INDEX gateway_agent_resource_policy_emergency_blocks_resource ON gateway_agent_resource_policy_emergency_blocks USING btree (resource_id, workspace_id, project_id, restored_by_revision);

CREATE UNIQUE INDEX gateway_agent_resource_policy_emergency_blocks_target ON gateway_agent_resource_policy_emergency_blocks USING btree (operation_id, COALESCE(workspace_id, ''::text), COALESCE(project_id, ''::text));

CREATE UNIQUE INDEX gateway_agent_resource_policy_emergency_targets_by_attempt ON gateway_agent_resource_policy_emergency_targets USING btree (disable_id, attempt_id, lease_version) WHERE (attempt_id <> ''::text);

CREATE INDEX gateway_agent_resource_policy_emergency_targets_by_task ON gateway_agent_resource_policy_emergency_targets USING btree (task_id);

CREATE INDEX gateway_agent_resource_policy_emergency_unconfirmed ON gateway_agent_resource_policy_emergency_targets USING btree (attempt_id, lease_version) WHERE (state = 'cancel_requested'::text);

CREATE INDEX gateway_agent_resource_policy_overrides_project ON gateway_agent_resource_policy_project_overrides USING btree (workspace_id, project_id, resource_id, policy_revision);

CREATE INDEX gateway_agent_resource_policy_selections_resource ON gateway_agent_resource_policy_selections USING btree (resource_id, workspace_id, project_id);

CREATE INDEX gateway_agent_resource_verified_results_task ON gateway_agent_resource_verified_results USING btree (task_id);

CREATE INDEX gateway_agent_resources_scope_order ON gateway_agent_resources USING btree (COALESCE(workspace_id, ''::text), COALESCE(project_id, ''::text), created_at DESC, id);

CREATE INDEX gateway_task_agent_resource_pins_by_resource ON gateway_task_agent_resource_pins USING btree (resource_id, task_id);

CREATE FUNCTION gateway_agent_resource_has_reference(config jsonb, resource text, version bigint) RETURNS boolean
    LANGUAGE sql IMMUTABLE STRICT
    AS $_$
    SELECT jsonb_path_exists(config, '$.** ? (@.resource_id == $id && @.revision == $version)',
        jsonb_build_object('id',resource,'version',version));
$_$;

CREATE FUNCTION gateway_agent_resource_metadata(manifest jsonb) RETURNS jsonb
    LANGUAGE sql IMMUTABLE STRICT
    AS $$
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

CREATE FUNCTION gateway_index_task_agent_resources() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    INSERT INTO gateway_task_agent_resource_pins (task_id, resource_id, revision)
        SELECT NEW.id, pin.resource_id, pin.revision
        FROM gateway_task_agent_resource_refs(NEW.agent_snapshot) pin;
    RETURN NEW;
END
$$;

CREATE FUNCTION gateway_keep_agent_resource_policy_step_profile() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    IF TG_OP = 'UPDATE' AND OLD.revoked_at IS NULL AND NEW.revoked_at IS NOT NULL
        AND (to_jsonb(NEW)-'revoked_at')=(to_jsonb(OLD)-'revoked_at') THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'approved step profile versions are immutable';
END;
$$;

CREATE FUNCTION gateway_keep_agent_resource_version() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    IF TG_OP='UPDATE' AND OLD.body_purged_at IS NULL AND NEW.body_purged_at IS NOT NULL
        AND NEW.settings=OLD.settings-'text_body'
        AND (to_jsonb(NEW)-ARRAY['settings','body_purged_at'])=(to_jsonb(OLD)-ARRAY['settings','body_purged_at']) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'published agent resource versions are immutable';
END;
$$;

CREATE FUNCTION gateway_seal_agent_resource_policy_version() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO '$user', 'public'
    AS $$
BEGIN
    IF TG_OP <> 'INSERT' THEN
        RAISE EXCEPTION 'published agent resource policy versions are immutable';
    END IF;
    PERFORM 1 FROM gateway_agent_resources WHERE id = NEW.resource_id AND project_id IS NULL FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'agent resource policies require a platform resource';
    END IF;
    IF TG_TABLE_NAME = 'gateway_agent_resource_policy_project_overrides' THEN
        IF EXISTS (SELECT 1 FROM gateway_agent_resource_policy_versions
            WHERE resource_id = NEW.resource_id AND revision = NEW.policy_revision) THEN
            RAISE EXCEPTION 'published agent resource policy versions are immutable';
        END IF;
    END IF;
    RETURN NEW;
END;
$$;

CREATE FUNCTION gateway_task_agent_resource_refs(snapshot jsonb) RETURNS TABLE(resource_id text, revision bigint)
    LANGUAGE sql IMMUTABLE STRICT
    AS $$
    SELECT e #>> '{ref,resource_id}', (e #>> '{ref,revision}')::bigint
    FROM jsonb_array_elements(snapshot #> '{agent_resources,entries}') e
    WHERE e ? 'ref'
    UNION
    SELECT d->>'resource_id', (d->>'resource_revision')::bigint
    FROM jsonb_array_elements(snapshot #> '{agent_resource_policy,decisions}') d
    WHERE (d->>'included')::boolean OR (d->>'hard_controls')::boolean OR d->>'state'='required'
    UNION
    SELECT p->>'resource_id', (p->>'revision')::bigint
    FROM jsonb_array_elements(snapshot->'workbench_resource_pins') p
$$;


-- section: tasks

CREATE SEQUENCE gateway_queue_order
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

CREATE TABLE gateway_attempts (
    id text NOT NULL,
    task_id text NOT NULL,
    node_id text NOT NULL,
    lease_version bigint NOT NULL,
    claim_id text NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    model_version bigint NOT NULL,
    model_reserved bigint NOT NULL,
    model_used bigint DEFAULT 0 NOT NULL,
    reclaimed_at timestamp with time zone,
    finish_hash bytea,
    finish_response jsonb,
    pool_id text NOT NULL,
    model_route text NOT NULL,
    claimed_at timestamp with time zone,
    agent_resource_manifest_sha256 text,
    agent_resource_load_receipt jsonb,
    agent_resource_policy_snapshot_digest text,
    worker_pool text,
    worker_slot integer,
    worker_model text,
    key_id text,
    key_lineage_id text,
    CONSTRAINT gateway_attempts_check CHECK (((model_used >= 0) AND (model_used <= model_reserved))),
    CONSTRAINT gateway_attempts_check1 CHECK (((agent_resource_manifest_sha256 IS NULL) OR ((agent_resource_manifest_sha256 ~ '^[0-9a-f]{64}$'::text) AND (claimed_at IS NOT NULL)))),
    CONSTRAINT gateway_attempts_check2 CHECK (((agent_resource_load_receipt IS NULL) OR ((agent_resource_manifest_sha256 IS NOT NULL) AND (jsonb_typeof(agent_resource_load_receipt) = 'object'::text)))),
    CONSTRAINT gateway_attempts_check3 CHECK (((agent_resource_policy_snapshot_digest IS NULL) OR ((agent_resource_policy_snapshot_digest ~ '^[0-9a-f]{64}$'::text) AND (agent_resource_manifest_sha256 IS NOT NULL)))),
    CONSTRAINT gateway_attempts_lease_version_check CHECK ((lease_version > 0)),
    CONSTRAINT gateway_attempts_model_reserved_check CHECK ((model_reserved >= 0)),
    CONSTRAINT gateway_attempts_model_route_check CHECK ((model_route = ANY (ARRAY['gateway'::text, 'node_direct'::text, 'none'::text, 'external'::text])))
);

CREATE TABLE gateway_claim_requests (
    node_id text NOT NULL,
    request_id text NOT NULL,
    requested_task_id text NOT NULL,
    requested_worker_pool text,
    requested_worker_slot integer
);

CREATE TABLE gateway_resource_leases (
    id text NOT NULL,
    project_id text NOT NULL,
    workspace_id text NOT NULL,
    user_id text NOT NULL,
    key_id text,
    node_id text NOT NULL,
    lease_version bigint DEFAULT 1 NOT NULL,
    status text NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    idempotency_key text NOT NULL,
    request_hash bytea NOT NULL,
    pool_id text NOT NULL,
    key_lineage_id text NOT NULL,
    CONSTRAINT gateway_resource_leases_status_check CHECK ((status = ANY (ARRAY['active'::text, 'cancelling'::text, 'released'::text])))
);

CREATE TABLE gateway_resumes (
    task_id text NOT NULL,
    idempotency_key text NOT NULL,
    request_hash bytea NOT NULL
);

CREATE TABLE gateway_tasks (
    id text NOT NULL,
    project_id text NOT NULL,
    workspace_id text NOT NULL,
    user_id text NOT NULL,
    key_id text,
    capability text NOT NULL,
    tools text[] NOT NULL,
    model_id text NOT NULL,
    model_requests bigint NOT NULL,
    input bytea NOT NULL,
    resume_input bytea,
    background text NOT NULL,
    policy_version bigint NOT NULL,
    status text NOT NULL,
    reason_code text DEFAULT ''::text NOT NULL,
    result_ref text DEFAULT ''::text NOT NULL,
    prior_result_ref text DEFAULT ''::text NOT NULL,
    attempt_id text,
    queue_order bigint DEFAULT nextval('gateway_queue_order'::regclass) NOT NULL,
    idempotency_key text NOT NULL,
    request_hash bytea NOT NULL,
    created_at timestamp with time zone NOT NULL,
    updated_at timestamp with time zone NOT NULL,
    a2a_context_id text,
    agent_id text DEFAULT ''::text NOT NULL,
    agent_snapshot jsonb,
    payload_purged_at timestamp with time zone,
    queue_observed_at timestamp with time zone,
    queue_observed_reason text,
    key_lineage_id text NOT NULL,
    CONSTRAINT gateway_tasks_agent_snapshot_check CHECK ((((agent_id = ''::text) AND (agent_snapshot IS NULL)) OR ((agent_id <> ''::text) AND (agent_snapshot IS NOT NULL) AND (jsonb_typeof(agent_snapshot) = 'object'::text) AND (NOT ((agent_snapshot ->> 'agent_id'::text) IS DISTINCT FROM agent_id))))),
    CONSTRAINT gateway_tasks_model_requests_check CHECK ((model_requests >= 0)),
    CONSTRAINT gateway_tasks_status_check CHECK ((status = ANY (ARRAY['queued'::text, 'running'::text, 'waiting_input'::text, 'cancelling'::text, 'succeeded'::text, 'failed'::text, 'cancelled'::text])))
);

CREATE TABLE gateway_tool_grants (
    id text NOT NULL,
    attempt_id text NOT NULL,
    call_id text NOT NULL,
    tool_id text NOT NULL,
    args_hash bytea NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    used_at timestamp with time zone
);

CREATE TABLE gateway_dispatch_attempts (
    attempt_id text NOT NULL,
    task_id text NOT NULL,
    candidate_index integer NOT NULL,
    provider_id text NOT NULL,
    provider_model_id text NOT NULL,
    model_version bigint NOT NULL,
    agent_snapshot jsonb NOT NULL,
    outcome text DEFAULT 'running'::text NOT NULL,
    reason_code text DEFAULT ''::text NOT NULL,
    CONSTRAINT gateway_dispatch_attempts_candidate_index_check CHECK ((candidate_index >= 0)),
    CONSTRAINT gateway_dispatch_attempts_model_version_check CHECK ((model_version > 0)),
    CONSTRAINT gateway_dispatch_attempts_outcome_check CHECK ((outcome = ANY (ARRAY['running'::text, 'succeeded'::text, 'failed'::text, 'not_sent'::text, 'unknown'::text, 'waiting_input'::text, 'cancelled'::text]))),
    CONSTRAINT gateway_dispatch_attempts_provider_id_check CHECK ((provider_id <> ''::text)),
    CONSTRAINT gateway_dispatch_attempts_provider_model_id_check CHECK ((provider_model_id <> ''::text))
);

CREATE TABLE gateway_dispatches (
    task_id text NOT NULL,
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    target_type text NOT NULL,
    target_id text NOT NULL,
    publication_revision bigint NOT NULL,
    strategy text NOT NULL,
    candidate_ids text[] NOT NULL,
    candidate_index integer NOT NULL,
    provider_id text NOT NULL,
    provider_model_id text NOT NULL,
    model_version bigint NOT NULL,
    initial_snapshot jsonb NOT NULL,
    skipped jsonb DEFAULT '[]'::jsonb NOT NULL,
    CONSTRAINT gateway_dispatches_candidate_ids_check CHECK ((cardinality(candidate_ids) > 0)),
    CONSTRAINT gateway_dispatches_check CHECK (((candidate_index >= 0) AND (candidate_index < cardinality(candidate_ids)))),
    CONSTRAINT gateway_dispatches_check1 CHECK (((target_type = 'group'::text) OR ((strategy = 'ordered'::text) AND (cardinality(candidate_ids) = 1) AND (candidate_ids[1] = target_id)))),
    CONSTRAINT gateway_dispatches_model_version_check CHECK ((model_version > 0)),
    CONSTRAINT gateway_dispatches_provider_id_check CHECK ((provider_id <> ''::text)),
    CONSTRAINT gateway_dispatches_provider_model_id_check CHECK ((provider_model_id <> ''::text)),
    CONSTRAINT gateway_dispatches_publication_revision_check CHECK ((publication_revision > 0)),
    CONSTRAINT gateway_dispatches_skipped_check CHECK ((jsonb_typeof(skipped) = 'array'::text)),
    CONSTRAINT gateway_dispatches_strategy_check CHECK ((strategy = ANY (ARRAY['ordered'::text, 'round_robin'::text]))),
    CONSTRAINT gateway_dispatches_target_id_check CHECK ((target_id <> ''::text)),
    CONSTRAINT gateway_dispatches_target_type_check CHECK ((target_type = ANY (ARRAY['agent'::text, 'group'::text])))
);

CREATE TABLE gateway_dispatch_round_robin (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    group_id text NOT NULL,
    publication_revision bigint NOT NULL,
    next_index integer NOT NULL,
    CONSTRAINT gateway_dispatch_round_robin_next_index_check CHECK ((next_index >= 0)),
    CONSTRAINT gateway_dispatch_round_robin_publication_revision_check CHECK ((publication_revision > 0))
);

CREATE TABLE gateway_workflow_reports (
    run_id text NOT NULL,
    event_id text NOT NULL,
    report_hash bytea NOT NULL,
    outcome text NOT NULL,
    CONSTRAINT gateway_workflow_reports_outcome_check CHECK ((outcome = ANY (ARRAY['unknown'::text, 'applied'::text, 'not_applied'::text])))
);

CREATE TABLE gateway_workflow_runs (
    id text NOT NULL,
    project_id text NOT NULL,
    workspace_id text NOT NULL,
    user_id text NOT NULL,
    parent_task_id text NOT NULL,
    workflow_id text NOT NULL,
    workflow_version bigint NOT NULL,
    approver_id text NOT NULL,
    approval_deadline timestamp with time zone NOT NULL,
    approved_version bigint,
    approved_at timestamp with time zone,
    model_request_limit bigint NOT NULL,
    model_requests_allocated bigint DEFAULT 0 NOT NULL,
    reconciliation text DEFAULT 'not_dispatched'::text NOT NULL,
    start_key text NOT NULL,
    start_hash bytea NOT NULL,
    key_lineage_id text NOT NULL,
    created_at timestamp with time zone NOT NULL,
    updated_at timestamp with time zone NOT NULL,
    closed_at timestamp with time zone,
    CONSTRAINT gateway_workflow_runs_approved_version_check CHECK ((approved_version > 0)),
    CONSTRAINT gateway_workflow_runs_check CHECK ((approver_id <> user_id)),
    CONSTRAINT gateway_workflow_runs_check1 CHECK (((model_requests_allocated >= 0) AND (model_requests_allocated <= model_request_limit))),
    CONSTRAINT gateway_workflow_runs_check2 CHECK (((approved_version IS NULL) = (approved_at IS NULL))),
    CONSTRAINT gateway_workflow_runs_model_request_limit_check CHECK ((model_request_limit >= 0)),
    CONSTRAINT gateway_workflow_runs_reconciliation_check CHECK ((reconciliation = ANY (ARRAY['not_dispatched'::text, 'pending_host'::text, 'unknown'::text, 'applied'::text, 'not_applied'::text]))),
    CONSTRAINT gateway_workflow_runs_workflow_version_check CHECK ((workflow_version > 0))
);

CREATE TABLE gateway_workflow_steps (
    run_id text NOT NULL,
    step smallint NOT NULL,
    agent_id text NOT NULL,
    agent_revision bigint NOT NULL,
    assignment_revision bigint NOT NULL,
    model_requests bigint NOT NULL,
    task_id text,
    dispatch_key text,
    dispatch_hash bytea,
    CONSTRAINT gateway_workflow_steps_agent_revision_check CHECK ((agent_revision > 0)),
    CONSTRAINT gateway_workflow_steps_assignment_revision_check CHECK ((assignment_revision > 0)),
    CONSTRAINT gateway_workflow_steps_check CHECK ((((task_id IS NULL) = (dispatch_key IS NULL)) AND ((task_id IS NULL) = (dispatch_hash IS NULL)))),
    CONSTRAINT gateway_workflow_steps_model_requests_check CHECK ((model_requests >= 0)),
    CONSTRAINT gateway_workflow_steps_step_check CHECK ((step = ANY (ARRAY[1, 2])))
);

ALTER TABLE ONLY gateway_attempts
    ADD CONSTRAINT gateway_attempts_node_id_claim_id_key UNIQUE (node_id, claim_id);

ALTER TABLE ONLY gateway_attempts
    ADD CONSTRAINT gateway_attempts_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_attempts
    ADD CONSTRAINT gateway_attempts_task_id_lease_version_key UNIQUE (task_id, lease_version);

ALTER TABLE ONLY gateway_claim_requests
    ADD CONSTRAINT gateway_claim_requests_pkey PRIMARY KEY (node_id, request_id);

ALTER TABLE ONLY gateway_resource_leases
    ADD CONSTRAINT gateway_resource_leases_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_resumes
    ADD CONSTRAINT gateway_resumes_pkey PRIMARY KEY (task_id, idempotency_key);

ALTER TABLE ONLY gateway_tasks
    ADD CONSTRAINT gateway_tasks_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_tool_grants
    ADD CONSTRAINT gateway_tool_grants_attempt_id_call_id_key UNIQUE (attempt_id, call_id);

ALTER TABLE ONLY gateway_tool_grants
    ADD CONSTRAINT gateway_tool_grants_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_dispatch_attempts
    ADD CONSTRAINT gateway_dispatch_attempts_pkey PRIMARY KEY (attempt_id);

ALTER TABLE ONLY gateway_dispatches
    ADD CONSTRAINT gateway_dispatches_pkey PRIMARY KEY (task_id);

ALTER TABLE ONLY gateway_dispatch_round_robin
    ADD CONSTRAINT gateway_dispatch_round_robin_pkey PRIMARY KEY (workspace_id, project_id, group_id, publication_revision);

ALTER TABLE ONLY gateway_workflow_reports
    ADD CONSTRAINT gateway_workflow_reports_pkey PRIMARY KEY (run_id, event_id);

ALTER TABLE ONLY gateway_workflow_runs
    ADD CONSTRAINT gateway_workflow_runs_parent_task_id_key UNIQUE (parent_task_id);

ALTER TABLE ONLY gateway_workflow_runs
    ADD CONSTRAINT gateway_workflow_runs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_workflow_steps
    ADD CONSTRAINT gateway_workflow_steps_pkey PRIMARY KEY (run_id, step);

ALTER TABLE ONLY gateway_workflow_steps
    ADD CONSTRAINT gateway_workflow_steps_run_id_dispatch_key_key UNIQUE (run_id, dispatch_key);

ALTER TABLE ONLY gateway_workflow_steps
    ADD CONSTRAINT gateway_workflow_steps_task_id_key UNIQUE (task_id);

CREATE INDEX gateway_attempts_active_resource_policy ON gateway_attempts USING btree (node_id, task_id) WHERE ((reclaimed_at IS NULL) AND (agent_resource_policy_snapshot_digest IS NOT NULL));

CREATE INDEX gateway_attempts_live ON gateway_attempts USING btree (node_id, expires_at) WHERE (reclaimed_at IS NULL);

CREATE INDEX gateway_attempts_live_pool ON gateway_attempts USING btree (pool_id) WHERE (reclaimed_at IS NULL);

CREATE UNIQUE INDEX gateway_attempts_worker_slot_idx ON gateway_attempts USING btree (node_id, worker_pool, worker_slot) WHERE ((reclaimed_at IS NULL) AND (worker_pool IS NOT NULL));

CREATE UNIQUE INDEX gateway_resource_leases_consumer_idempotency ON gateway_resource_leases USING btree (workspace_id, project_id, user_id, key_lineage_id, idempotency_key);

CREATE INDEX gateway_resource_leases_live ON gateway_resource_leases USING btree (node_id, workspace_id, project_id) WHERE (status = ANY (ARRAY['active'::text, 'cancelling'::text]));

CREATE INDEX gateway_resource_leases_live_pool ON gateway_resource_leases USING btree (pool_id) WHERE (status = ANY (ARRAY['active'::text, 'cancelling'::text]));

CREATE INDEX gateway_tasks_a2a_order ON gateway_tasks USING btree (workspace_id, project_id, user_id, key_lineage_id, updated_at DESC, id DESC);

CREATE INDEX gateway_tasks_admin_order ON gateway_tasks USING btree (created_at DESC, id);

CREATE INDEX gateway_tasks_admin_project_order ON gateway_tasks USING btree (workspace_id, project_id, created_at DESC, id);

CREATE INDEX gateway_tasks_agent_resource_refs ON gateway_tasks USING gin (((agent_snapshot #> '{agent_resources,entries}'::text[])) jsonb_path_ops) WHERE (agent_snapshot ? 'agent_resources'::text);

CREATE INDEX gateway_tasks_key_lineage ON gateway_tasks USING btree (workspace_id, project_id, key_lineage_id);

CREATE UNIQUE INDEX gateway_tasks_consumer_idempotency ON gateway_tasks USING btree (workspace_id, project_id, user_id, key_lineage_id, idempotency_key);

CREATE INDEX gateway_tasks_payload_cutoff ON gateway_tasks USING btree (updated_at) WHERE ((payload_purged_at IS NULL) AND (status = ANY (ARRAY['succeeded'::text, 'failed'::text, 'cancelled'::text])));

CREATE INDEX gateway_tasks_queue ON gateway_tasks USING btree (queue_order) WHERE (status = 'queued'::text);

CREATE INDEX gateway_tasks_queue_observation ON gateway_tasks USING btree (queue_observed_at NULLS FIRST, queue_order) WHERE (status = 'queued'::text);

CREATE INDEX gateway_dispatch_attempts_task ON gateway_dispatch_attempts USING btree (task_id);

CREATE UNIQUE INDEX gateway_workflow_runs_consumer_idempotency ON gateway_workflow_runs USING btree (workspace_id, project_id, user_id, key_lineage_id, start_key);

CREATE INDEX gateway_workflow_runs_open ON gateway_workflow_runs USING btree (id) WHERE (closed_at IS NULL);

CREATE INDEX gateway_workflow_runs_scope ON gateway_workflow_runs USING btree (workspace_id, project_id, created_at DESC, id DESC);

CREATE FUNCTION gateway_dispatch_snapshot_metadata(snapshot jsonb) RETURNS jsonb
    LANGUAGE sql IMMUTABLE STRICT
    AS $$
    SELECT (snapshot - ARRAY['harness','domain_instructions','skills','tools','agent_resources'])
        || jsonb_strip_nulls(jsonb_build_object('agent_resources',gateway_agent_resource_metadata(snapshot->'agent_resources')))
$$;

CREATE FUNCTION gateway_purge_dispatch_payload() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    UPDATE gateway_dispatches
    SET initial_snapshot=jsonb_set(initial_snapshot,'{agent_snapshot}',
        gateway_dispatch_snapshot_metadata(initial_snapshot->'agent_snapshot'))
    WHERE task_id=NEW.id;
    UPDATE gateway_dispatch_attempts
    SET agent_snapshot=gateway_dispatch_snapshot_metadata(agent_snapshot)
    WHERE task_id=NEW.id;
    RETURN NEW;
END
$$;


-- section: models

CREATE TABLE gateway_task_model_bindings (
    task_id text PRIMARY KEY,
    provider_id text NOT NULL,
    model_id text NOT NULL
);

CREATE TABLE gateway_cost_alert_period_events (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    subject_id text NOT NULL,
    currency text NOT NULL,
    period text NOT NULL,
    period_start timestamp with time zone NOT NULL,
    event_type text NOT NULL
);

CREATE TABLE gateway_model_ledger (
    attempt_id text NOT NULL,
    request_id text NOT NULL,
    route_attempt integer NOT NULL,
    route_key text NOT NULL,
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    provider_id text NOT NULL,
    model_id text NOT NULL,
    model_version bigint NOT NULL,
    model_route text NOT NULL,
    reserved_at timestamp with time zone NOT NULL,
    period_start timestamp with time zone NOT NULL,
    period_end timestamp with time zone NOT NULL,
    currency text,
    price_snapshot jsonb,
    reserved_cost_micros bigint,
    state text NOT NULL,
    outcome text,
    reason_code text NOT NULL,
    started_at timestamp with time zone,
    dispatch_token_hash bytea,
    wire_hash bytea,
    input_tokens bigint,
    output_tokens bigint,
    estimated_cost_micros bigint,
    reconciled_at timestamp with time zone,
    route_deadline timestamp with time zone,
    route_binding_sha256 text DEFAULT ''::text NOT NULL,
    key_id text,
    key_lineage_id text,
    CONSTRAINT gateway_model_ledger_check CHECK (((period_start <= reserved_at) AND (reserved_at < period_end))),
    CONSTRAINT gateway_model_ledger_check1 CHECK (((estimated_cost_micros >= 0) AND (estimated_cost_micros <= reserved_cost_micros))),
    CONSTRAINT gateway_model_ledger_check2 CHECK ((((price_snapshot IS NULL) = (currency IS NULL)) AND ((currency IS NULL) = (reserved_cost_micros IS NULL)))),
    CONSTRAINT gateway_model_ledger_check3 CHECK ((route_deadline > reserved_at)),
    CONSTRAINT gateway_model_ledger_currency_check CHECK ((currency ~ '^[A-Z]{3}$'::text)),
    CONSTRAINT gateway_model_ledger_input_tokens_check CHECK ((input_tokens >= 0)),
    CONSTRAINT gateway_model_ledger_model_route_check CHECK ((model_route = ANY (ARRAY['gateway'::text, 'node_direct'::text]))),
    CONSTRAINT gateway_model_ledger_outcome_check CHECK ((outcome = ANY (ARRAY['succeeded'::text, 'failed'::text, 'unknown'::text, 'not_sent'::text]))),
    CONSTRAINT gateway_model_ledger_output_tokens_check CHECK ((output_tokens >= 0)),
    CONSTRAINT gateway_model_ledger_reserved_cost_micros_check CHECK ((reserved_cost_micros >= 0)),
    CONSTRAINT gateway_model_ledger_route_attempt_check CHECK ((route_attempt > 0)),
    CONSTRAINT gateway_model_ledger_route_binding_sha256_check CHECK (((route_binding_sha256 = ''::text) OR (route_binding_sha256 ~ '^[0-9a-f]{64}$'::text))),
    CONSTRAINT gateway_model_ledger_state_check CHECK ((state = ANY (ARRAY['reserved'::text, 'started'::text, 'pending'::text, 'settled'::text, 'released'::text])))
);

CREATE TABLE gateway_model_calls (
    attempt_id text NOT NULL,
    request_id text NOT NULL,
    request_hash bytea NOT NULL,
    status text NOT NULL,
    response bytea,
    key_id text,
    key_lineage_id text,
    CONSTRAINT gateway_model_calls_status_check CHECK ((status = ANY (ARRAY['pending'::text, 'reserved'::text, 'succeeded'::text, 'failed'::text, 'unknown'::text])))
);

CREATE TABLE gateway_model_circuits (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    provider_id text NOT NULL,
    model_id text NOT NULL,
    model_version bigint NOT NULL,
    model_route text NOT NULL,
    route_key text NOT NULL,
    node_id text NOT NULL,
    retry_after timestamp with time zone NOT NULL,
    probe_id text DEFAULT ''::text NOT NULL,
    CONSTRAINT gateway_model_circuits_check CHECK (((model_route = 'node_direct'::text) = (node_id <> ''::text))),
    CONSTRAINT gateway_model_circuits_model_route_check CHECK ((model_route = ANY (ARRAY['gateway'::text, 'node_direct'::text])))
);

CREATE TABLE gateway_model_prices (
    provider_id text NOT NULL,
    model_id text NOT NULL,
    model_version bigint NOT NULL,
    model_route text NOT NULL,
    route_key text NOT NULL,
    version bigint NOT NULL,
    effective_at timestamp with time zone NOT NULL,
    currency text NOT NULL,
    input_micros_per_token bigint NOT NULL,
    output_micros_per_token bigint NOT NULL,
    input_token_limit bigint NOT NULL,
    output_token_limit bigint NOT NULL,
    output_limit_field text NOT NULL,
    binding_sha256 text NOT NULL,
    CONSTRAINT gateway_model_prices_check CHECK ((((model_route = 'gateway'::text) AND (binding_sha256 = ''::text)) OR ((model_route = 'node_direct'::text) AND (binding_sha256 ~ '^[0-9a-f]{64}$'::text)))),
    CONSTRAINT gateway_model_prices_currency_check CHECK ((currency ~ '^[A-Z]{3}$'::text)),
    CONSTRAINT gateway_model_prices_input_micros_per_token_check CHECK (((input_micros_per_token >= 0) AND (input_micros_per_token <= '100000000000'::bigint))),
    CONSTRAINT gateway_model_prices_input_token_limit_check CHECK (((input_token_limit >= 1) AND (input_token_limit <= 10000000))),
    CONSTRAINT gateway_model_prices_model_route_check CHECK ((model_route = ANY (ARRAY['gateway'::text, 'node_direct'::text]))),
    CONSTRAINT gateway_model_prices_model_version_check CHECK ((model_version > 0)),
    CONSTRAINT gateway_model_prices_output_limit_field_check CHECK ((output_limit_field = ANY (ARRAY['max_tokens'::text, 'max_completion_tokens'::text]))),
    CONSTRAINT gateway_model_prices_output_micros_per_token_check CHECK (((output_micros_per_token >= 0) AND (output_micros_per_token <= '100000000000'::bigint))),
    CONSTRAINT gateway_model_prices_output_token_limit_check CHECK (((output_token_limit >= 1) AND (output_token_limit <= 10000000))),
    CONSTRAINT gateway_model_prices_version_check CHECK ((version > 0))
);

CREATE TABLE gateway_model_provider_calls (
    call_id text NOT NULL,
    provider_id text NOT NULL,
    attempt_id text NOT NULL,
    request_id text NOT NULL,
    state text NOT NULL,
    reason text DEFAULT ''::text NOT NULL,
    session_id text,
    epoch bigint,
    request_ciphertext bytea,
    result_ciphertext bytea,
    result_hash bytea,
    error_code text DEFAULT ''::text NOT NULL,
    offer_count integer DEFAULT 0 NOT NULL,
    deadline timestamp with time zone NOT NULL,
    created_at timestamp with time zone NOT NULL,
    queued_at timestamp with time zone NOT NULL,
    offered_at timestamp with time zone,
    accepted_at timestamp with time zone,
    finished_at timestamp with time zone,
    CONSTRAINT gateway_model_provider_calls_check CHECK (((state = ANY (ARRAY['queued'::text, 'offered'::text, 'accepted'::text])) OR (request_ciphertext IS NULL))),
    CONSTRAINT gateway_model_provider_calls_check1 CHECK (((state = 'succeeded'::text) OR (result_ciphertext IS NULL))),
    CONSTRAINT gateway_model_provider_calls_check2 CHECK (((finished_at IS NULL) = (state = ANY (ARRAY['queued'::text, 'offered'::text, 'accepted'::text])))),
    CONSTRAINT gateway_model_provider_calls_state_check CHECK ((state = ANY (ARRAY['queued'::text, 'offered'::text, 'accepted'::text, 'succeeded'::text, 'failed'::text, 'unknown'::text, 'not_sent'::text])))
);

CREATE TABLE gateway_model_provider_sessions (
    session_id text NOT NULL,
    provider_id text NOT NULL,
    epoch bigint NOT NULL,
    credential_id text NOT NULL,
    protocol_version integer NOT NULL,
    transport text,
    client_name text NOT NULL,
    client_version text NOT NULL,
    revision bigint NOT NULL,
    max_workers bigint NOT NULL,
    busy_workers bigint NOT NULL,
    free_slots bigint NOT NULL,
    opened_at timestamp with time zone NOT NULL,
    last_seen_at timestamp with time zone NOT NULL,
    closed_at timestamp with time zone,
    close_reason text,
    CONSTRAINT gateway_model_provider_sessions_busy_workers_check CHECK ((busy_workers >= 0)),
    CONSTRAINT gateway_model_provider_sessions_check CHECK (((closed_at IS NULL) = (close_reason IS NULL))),
    CONSTRAINT gateway_model_provider_sessions_close_reason_check CHECK ((close_reason = ANY (ARRAY['superseded'::text, 'expired'::text, 'closed'::text, 'revoked'::text]))),
    CONSTRAINT gateway_model_provider_sessions_epoch_check CHECK ((epoch > 0)),
    CONSTRAINT gateway_model_provider_sessions_free_slots_check CHECK ((free_slots >= 0)),
    CONSTRAINT gateway_model_provider_sessions_max_workers_check CHECK ((max_workers > 0)),
    CONSTRAINT gateway_model_provider_sessions_revision_check CHECK ((revision > 0)),
    CONSTRAINT gateway_model_provider_sessions_transport_check CHECK ((transport = ANY (ARRAY['websocket'::text, 'long_poll'::text])))
);

CREATE TABLE gateway_provider_credentials (
    credential_id text NOT NULL,
    provider_id text NOT NULL,
    credential_type text DEFAULT 'bearer'::text NOT NULL,
    token_hash bytea,
    mtls_fingerprint text,
    created_at timestamp with time zone NOT NULL,
    expires_at timestamp with time zone,
    revoked_at timestamp with time zone,
    CONSTRAINT gateway_provider_credentials_check CHECK (((credential_type <> 'bearer'::text) OR (token_hash IS NOT NULL))),
    CONSTRAINT gateway_provider_credentials_credential_type_check CHECK ((credential_type = ANY (ARRAY['bearer'::text, 'mtls'::text])))
);

CREATE TABLE gateway_task_charges (
    task_id text NOT NULL,
    amount_minor bigint NOT NULL,
    currency text NOT NULL,
    charged_at timestamp with time zone NOT NULL,
    key_id text,
    key_lineage_id text,
    CONSTRAINT gateway_task_charges_amount_minor_check CHECK ((amount_minor > 0)),
    CONSTRAINT gateway_task_charges_currency_check CHECK ((currency ~ '^[A-Z]{3}$'::text))
);

CREATE TABLE gateway_providers (
    id text NOT NULL,
    kind text NOT NULL,
    name text NOT NULL,
    endpoint text NOT NULL,
    enabled boolean NOT NULL,
    credential bytea,
    version bigint DEFAULT 1 NOT NULL,
    sync_sequence bigint DEFAULT 0 NOT NULL,
    sync_status text DEFAULT 'pending'::text NOT NULL,
    sync_error_code text DEFAULT ''::text NOT NULL,
    last_sync_attempt_at timestamp with time zone,
    last_sync_success_at timestamp with time zone,
    catalog_verified boolean DEFAULT false NOT NULL,
    manager_revision bigint,
    available_until timestamp with time zone,
    max_workers bigint,
    busy_workers bigint,
    connection_mode text DEFAULT 'inbound'::text NOT NULL,
    session_transport text,
    last_seen_at timestamp with time zone,
    session_epoch bigint,
    CONSTRAINT gateway_providers_connection_mode_check CHECK ((connection_mode = ANY (ARRAY['inbound'::text, 'outbound'::text]))),
    CONSTRAINT gateway_providers_kind_check CHECK ((kind = ANY (ARRAY['openai_compatible'::text, 'mcp_manager'::text]))),
    CONSTRAINT gateway_providers_manager_revision_check CHECK ((manager_revision > 0)),
    CONSTRAINT gateway_providers_session_epoch_check CHECK ((session_epoch > 0)),
    CONSTRAINT gateway_providers_session_transport_check CHECK ((session_transport = ANY (ARRAY['websocket'::text, 'long_poll'::text]))),
    CONSTRAINT gateway_providers_sync_status_check CHECK ((sync_status = ANY (ARRAY['pending'::text, 'succeeded'::text, 'failed'::text]))),
    CONSTRAINT gateway_providers_version_check CHECK ((version > 0))
);

CREATE TABLE gateway_provider_grants (
    workspace_id text NOT NULL,
    provider_id text NOT NULL,
    enabled boolean NOT NULL
);

CREATE TABLE gateway_provider_models (
    provider_id text NOT NULL,
    model_id text NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    present boolean DEFAULT true NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    routes text[] DEFAULT ARRAY['gateway'::text] NOT NULL,
    fallback jsonb,
    fallback_version bigint DEFAULT 0 NOT NULL,
    CONSTRAINT gateway_provider_models_fallback_version_check CHECK ((((fallback IS NULL) AND (fallback_version = 0)) OR ((fallback IS NOT NULL) AND (fallback_version > 0)))),
    CONSTRAINT gateway_provider_models_routes_check CHECK (((routes <> '{}'::text[]) AND (routes <@ ARRAY['gateway'::text, 'node_direct'::text]))),
    CONSTRAINT gateway_provider_models_version_check CHECK ((version > 0))
);

ALTER TABLE ONLY gateway_cost_alert_period_events
    ADD CONSTRAINT gateway_cost_alert_period_events_pkey PRIMARY KEY (workspace_id, project_id, subject_id, currency, period, period_start, event_type);

ALTER TABLE ONLY gateway_model_calls
    ADD CONSTRAINT gateway_model_calls_pkey PRIMARY KEY (attempt_id, request_id);

ALTER TABLE ONLY gateway_model_circuits
    ADD CONSTRAINT gateway_model_circuits_pkey PRIMARY KEY (workspace_id, project_id, provider_id, model_id, model_version, model_route, route_key, node_id);

ALTER TABLE ONLY gateway_model_ledger
    ADD CONSTRAINT gateway_model_ledger_pkey PRIMARY KEY (attempt_id, request_id, route_attempt);

ALTER TABLE ONLY gateway_model_prices
    ADD CONSTRAINT gateway_model_prices_pkey PRIMARY KEY (provider_id, model_id, model_route, route_key, version);

ALTER TABLE ONLY gateway_model_prices
    ADD CONSTRAINT gateway_model_prices_provider_model_version_effective_key UNIQUE (provider_id, model_id, model_version, model_route, route_key, effective_at);

ALTER TABLE ONLY gateway_model_provider_calls
    ADD CONSTRAINT gateway_model_provider_calls_attempt_id_request_id_key UNIQUE (attempt_id, request_id);

ALTER TABLE ONLY gateway_model_provider_calls
    ADD CONSTRAINT gateway_model_provider_calls_pkey PRIMARY KEY (call_id);

ALTER TABLE ONLY gateway_model_provider_sessions
    ADD CONSTRAINT gateway_model_provider_sessions_pkey PRIMARY KEY (session_id);

ALTER TABLE ONLY gateway_provider_credentials
    ADD CONSTRAINT gateway_provider_credentials_pkey PRIMARY KEY (credential_id);

ALTER TABLE ONLY gateway_task_charges
    ADD CONSTRAINT gateway_task_charges_pkey PRIMARY KEY (task_id);

ALTER TABLE ONLY gateway_provider_grants
    ADD CONSTRAINT gateway_provider_grants_pkey PRIMARY KEY (workspace_id, provider_id);

ALTER TABLE ONLY gateway_provider_models
    ADD CONSTRAINT gateway_provider_models_pkey PRIMARY KEY (provider_id, model_id);

ALTER TABLE ONLY gateway_providers
    ADD CONSTRAINT gateway_providers_pkey PRIMARY KEY (id);

CREATE INDEX gateway_model_ledger_alert_cost ON gateway_model_ledger USING btree (workspace_id, project_id, key_lineage_id, currency, reserved_at) WHERE ((key_lineage_id IS NOT NULL) AND (estimated_cost_micros IS NOT NULL));

CREATE INDEX gateway_model_ledger_price_violations ON gateway_model_ledger USING btree (provider_id, model_id, model_version, model_route, route_key) WHERE (reason_code = ANY (ARRAY['usage_out_of_bounds'::text, 'usage_invalid'::text]));

CREATE INDEX gateway_model_ledger_project_period ON gateway_model_ledger USING btree (workspace_id, project_id, currency, reserved_at) WHERE ((currency IS NOT NULL) AND (state <> 'released'::text));

CREATE INDEX gateway_model_provider_calls_finished ON gateway_model_provider_calls USING btree (finished_at) WHERE (finished_at IS NOT NULL);

CREATE INDEX gateway_model_provider_calls_open ON gateway_model_provider_calls USING btree (provider_id, state) WHERE (state = ANY (ARRAY['queued'::text, 'offered'::text, 'accepted'::text]));

CREATE INDEX gateway_model_provider_sessions_closed ON gateway_model_provider_sessions USING btree (closed_at) WHERE (closed_at IS NOT NULL);

CREATE UNIQUE INDEX gateway_model_provider_sessions_open ON gateway_model_provider_sessions USING btree (provider_id) WHERE (closed_at IS NULL);

CREATE INDEX gateway_provider_credentials_provider ON gateway_provider_credentials USING btree (provider_id);

CREATE UNIQUE INDEX gateway_provider_credentials_token ON gateway_provider_credentials USING btree (token_hash) WHERE (token_hash IS NOT NULL);

CREATE INDEX gateway_task_charge_alert_cost ON gateway_task_charges USING btree (key_lineage_id, currency, charged_at) WHERE (key_lineage_id IS NOT NULL);

CREATE INDEX gateway_task_charges_at ON gateway_task_charges USING btree (charged_at, task_id);

CREATE FUNCTION gateway_capture_model_cost_key() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    SELECT t.key_id, t.key_lineage_id INTO NEW.key_id, NEW.key_lineage_id
    FROM gateway_attempts a JOIN gateway_tasks t ON t.id = a.task_id
    WHERE a.id = NEW.attempt_id;
    RETURN NEW;
END;
$$;

CREATE FUNCTION gateway_capture_task_cost_key() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    SELECT t.key_id, t.key_lineage_id INTO NEW.key_id, NEW.key_lineage_id
    FROM gateway_tasks t WHERE t.id = NEW.task_id;
    RETURN NEW;
END;
$$;

CREATE FUNCTION gateway_check_model_cost_alert() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    -- Reconciliation can only keep or reduce the original Project exposure.
    IF TG_OP = 'INSERT' AND NEW.state <> 'released' THEN
        PERFORM gateway_observe_cost_budget(NEW.workspace_id, NEW.project_id, NEW.currency, NEW.reserved_at, NEW.reserved_at);
    END IF;
    IF NEW.key_id IS NOT NULL AND NEW.key_lineage_id IS NOT NULL AND NEW.estimated_cost_micros > 0 THEN
        PERFORM gateway_observe_key_cost(NEW.workspace_id, NEW.project_id, NEW.key_id, NEW.key_lineage_id, NEW.currency,
            NEW.reserved_at, COALESCE(NEW.reconciled_at, NEW.reserved_at));
    END IF;
    RETURN NEW;
END;
$$;

CREATE FUNCTION gateway_check_sandbox_budget_alert() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    PERFORM gateway_observe_cost_budget(NEW.workspace_id, NEW.project_id, NEW.currency, NEW.reserved_at,
        COALESCE(NEW.finished_at, NEW.reserved_at));
    RETURN NEW;
END;
$$;

CREATE FUNCTION gateway_check_task_charge_alert() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
DECLARE
    workspace text;
    project text;
BEGIN
    SELECT workspace_id, project_id INTO workspace, project FROM gateway_tasks WHERE id = NEW.task_id;
    PERFORM gateway_observe_key_cost(workspace, project, NEW.key_id, NEW.key_lineage_id, NEW.currency, NEW.charged_at, NEW.charged_at);
    RETURN NEW;
END;
$$;

CREATE FUNCTION gateway_cost_alert_window(p_period text, p_at timestamp with time zone) RETURNS tstzrange
    LANGUAGE sql IMMUTABLE
    AS $$
    SELECT tstzrange(boundary AT TIME ZONE 'UTC',
        (boundary + CASE p_period WHEN 'day' THEN interval '1 day' ELSE interval '1 month' END) AT TIME ZONE 'UTC')
    FROM (SELECT date_trunc(p_period, p_at AT TIME ZONE 'UTC') AS boundary) utc_window;
$$;

CREATE FUNCTION gateway_enqueue_cost_alert(p_workspace text, p_project text, p_subject text, p_lineage text, p_currency text, p_period text, p_start timestamp with time zone, p_type text, p_occurred_at timestamp with time zone, p_estimated numeric, p_threshold text) RETURNS void
    LANGUAGE plpgsql
    AS $$
DECLARE
    event_id text;
BEGIN
    INSERT INTO gateway_cost_alert_period_events (workspace_id, project_id, subject_id, currency, period, period_start, event_type)
    VALUES (p_workspace, p_project, COALESCE(p_lineage, p_subject), p_currency, p_period, p_start, p_type)
    ON CONFLICT DO NOTHING;
    IF NOT FOUND THEN RETURN; END IF;

    event_id := 'evt-' || gen_random_uuid()::text;
    INSERT INTO gateway_event_outbox (id, event_type, workspace_id, project_id, body)
    VALUES (event_id, p_type, p_workspace, p_project, convert_to(jsonb_build_object(
        'id', event_id, 'version', 1, 'type', p_type,
        'occurred_at', to_char(p_occurred_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
        'workspace_id', p_workspace, 'project_id', p_project,
        'subject', jsonb_strip_nulls(jsonb_build_object(
            'kind', CASE WHEN p_lineage IS NULL THEN 'project' ELSE 'key' END,
            'id', p_subject, 'lineage_id', p_lineage)),
        'data', jsonb_build_object('currency', p_currency, 'estimated_micros', p_estimated::text,
            'period_start', to_char(p_start AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
            CASE WHEN p_lineage IS NULL THEN 'limit_micros' ELSE 'warning_micros' END, p_threshold)
    )::text, 'UTF8'));
    INSERT INTO gateway_event_deliveries (subscription_id, event_id, next_attempt_at, queued_at)
    SELECT id, event_id, p_occurred_at, p_occurred_at FROM gateway_event_subscriptions
    WHERE enabled AND p_type = ANY(event_types)
        AND (workspace_id IS NULL OR workspace_id = p_workspace)
        AND (project_id IS NULL OR project_id = p_project);
END;
$$;

CREATE FUNCTION gateway_observe_cost_budget(p_workspace text, p_project text, p_currency text, p_at timestamp with time zone, p_occurred_at timestamp with time zone) RETURNS void
    LANGUAGE plpgsql
    AS $$
DECLARE
    budget gateway_cost_budgets%ROWTYPE;
    period_window tstzrange;
    exposure numeric;
    warned boolean;
    exhausted boolean;
BEGIN
    SELECT * INTO budget FROM gateway_cost_budgets
    WHERE workspace_id = p_workspace AND project_id = p_project AND currency = p_currency FOR NO KEY UPDATE;
    IF NOT FOUND THEN RETURN; END IF;

    period_window := gateway_cost_alert_window(budget.period, p_at);
    SELECT COALESCE(bool_or(event_type = 'budget.warning'), false), COALESCE(bool_or(event_type = 'budget.exhausted'), false)
    INTO warned, exhausted FROM gateway_cost_alert_period_events
    WHERE workspace_id = p_workspace AND project_id = p_project AND subject_id = p_project AND currency = p_currency
        AND period = budget.period AND period_start = lower(period_window)
        AND event_type IN ('budget.warning', 'budget.exhausted');
    IF warned AND (exhausted OR budget.mode <> 'hard') THEN RETURN; END IF;

    SELECT COALESCE(sum(estimated_micros + held_micros), 0) INTO exposure
    FROM gateway_cost_budget_exposure WHERE workspace_id = p_workspace AND project_id = p_project AND currency = p_currency
        AND reserved_at >= lower(period_window) AND reserved_at < upper(period_window);

    IF NOT warned AND exposure >= budget.warning_micros THEN
        PERFORM gateway_enqueue_cost_alert(p_workspace, p_project, p_project, NULL, p_currency,
            budget.period, lower(period_window), 'budget.warning', p_occurred_at, exposure, budget.limit_micros::text);
    END IF;
    IF NOT exhausted AND budget.mode = 'hard' AND exposure >= budget.limit_micros THEN
        PERFORM gateway_enqueue_cost_alert(p_workspace, p_project, p_project, NULL, p_currency,
            budget.period, lower(period_window), 'budget.exhausted', p_occurred_at, exposure, budget.limit_micros::text);
    END IF;
END;
$$;

CREATE FUNCTION gateway_observe_key_cost(p_workspace text, p_project text, p_key text, p_lineage text, p_currency text, p_at timestamp with time zone, p_occurred_at timestamp with time zone) RETURNS void
    LANGUAGE plpgsql
    AS $$
DECLARE
    alert gateway_key_cost_alerts%ROWTYPE;
    period_window tstzrange;
    estimated numeric;
BEGIN
    SELECT * INTO alert FROM gateway_key_cost_alerts
    WHERE workspace_id = p_workspace AND project_id = p_project AND lineage_id = p_lineage AND currency = p_currency FOR NO KEY UPDATE;
    IF NOT FOUND THEN RETURN; END IF;

    period_window := gateway_cost_alert_window(alert.period, p_at);
    IF EXISTS (SELECT 1 FROM gateway_cost_alert_period_events
        WHERE workspace_id = p_workspace AND project_id = p_project AND subject_id = p_lineage AND currency = p_currency
            AND period = alert.period AND period_start = lower(period_window) AND event_type = 'key.cost_warning')
    THEN RETURN; END IF;

    -- Key costs include incurred task fees and priced model usage. The model
    -- reservation time determines the window, even when settlement is late.
    SELECT COALESCE((SELECT sum(c.amount_minor) * 1000000
        FROM gateway_task_charges c JOIN gateway_tasks t ON t.id = c.task_id
        WHERE t.workspace_id = p_workspace AND t.project_id = p_project AND c.key_lineage_id = p_lineage AND c.currency = p_currency
            AND c.charged_at >= lower(period_window) AND c.charged_at < upper(period_window)), 0)
        + COALESCE((SELECT sum(estimated_cost_micros) FROM gateway_model_ledger
        WHERE workspace_id = p_workspace AND project_id = p_project AND key_lineage_id = p_lineage AND currency = p_currency
            AND estimated_cost_micros IS NOT NULL
            AND reserved_at >= lower(period_window) AND reserved_at < upper(period_window)), 0)
    INTO estimated;

    -- The wire format has no fixed integer width. Skip thresholds longer than
    -- the sum before converting the decimal string to PostgreSQL numeric.
    IF length(alert.warning_micros) > length(estimated::text) THEN RETURN; END IF;
    IF estimated > alert.warning_micros::numeric THEN
        PERFORM gateway_enqueue_cost_alert(p_workspace, p_project, p_key, p_lineage, p_currency,
            alert.period, lower(period_window), 'key.cost_warning', p_occurred_at, estimated, alert.warning_micros);
    END IF;
END;
$$;

CREATE FUNCTION gateway_reject_accounting_snapshot_update() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    RAISE EXCEPTION 'Accounting snapshots are immutable';
END;
$$;


SET default_tablespace = '';

SET default_table_access_method = heap;


-- section: agents

CREATE TABLE gateway_company_agents (
    id text NOT NULL,
    name text NOT NULL,
    enabled boolean NOT NULL,
    capability text NOT NULL,
    provider_id text NOT NULL,
    model_id text NOT NULL,
    model_route text NOT NULL,
    model_requests bigint NOT NULL,
    tools text[] NOT NULL,
    harness text NOT NULL,
    skills text[] NOT NULL,
    pricing_kind text NOT NULL,
    price_amount_minor bigint NOT NULL,
    price_currency text NOT NULL,
    deleted_at timestamp with time zone,
    agent_resources jsonb,
    CONSTRAINT gateway_company_agents_agent_resources_check CHECK ((jsonb_typeof(agent_resources) = 'object'::text)),
    CONSTRAINT gateway_company_agents_model_ref_check CHECK (provider_id <> '' AND model_id <> ''),
    CONSTRAINT gateway_company_agents_route_check CHECK (
        (model_route IN ('gateway', 'node_direct') AND model_requests > 0)
        OR (model_route = 'external' AND model_requests = 0)),
    CONSTRAINT gateway_company_agents_check1 CHECK ((((pricing_kind = 'free'::text) AND (price_amount_minor = 0) AND (price_currency = ''::text)) OR ((pricing_kind = 'fixed'::text) AND (price_amount_minor > 0) AND (price_currency ~ '^[A-Z]{3}$'::text))))
);

CREATE TABLE gateway_project_agents (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    agent_id text NOT NULL,
    provider_id text NOT NULL,
    model_id text NOT NULL,
    allow_project_customization boolean NOT NULL,
    domain_instructions text DEFAULT ''::text NOT NULL,
    skills text[],
    agent_resources jsonb,
    agent_resource_delegation jsonb,
    CONSTRAINT gateway_project_agents_agent_resource_delegation_check CHECK ((jsonb_typeof(agent_resource_delegation) = 'object'::text)),
    CONSTRAINT gateway_project_agents_agent_resources_check CHECK ((jsonb_typeof(agent_resources) = 'object'::text)),
    CONSTRAINT gateway_project_agents_check CHECK ((allow_project_customization OR ((domain_instructions = ''::text) AND (skills IS NULL)))),
    CONSTRAINT gateway_project_agents_check1 CHECK ((allow_project_customization OR ((agent_resources IS NULL) AND ((agent_resource_delegation IS NULL) OR (agent_resource_delegation = '{"harness_supplement": false, "use_project_skills": false, "write_manual_skills": false, "select_approved_skills": false}'::jsonb)))))
);

CREATE TABLE gateway_evaluation_model_calls (
    run_id text NOT NULL,
    case_id text NOT NULL,
    side text NOT NULL,
    round bigint NOT NULL,
    currency text NOT NULL,
    max_cost_micros bigint NOT NULL,
    started_at timestamp with time zone NOT NULL,
    settled_at timestamp with time zone,
    status text NOT NULL,
    input_tokens bigint,
    output_tokens bigint,
    cost_micros bigint,
    reason_code text NOT NULL,
    CONSTRAINT gateway_evaluation_model_calls_cost_micros_check CHECK ((cost_micros >= 0)),
    CONSTRAINT gateway_evaluation_model_calls_input_tokens_check CHECK ((input_tokens >= 0)),
    CONSTRAINT gateway_evaluation_model_calls_max_cost_micros_check CHECK ((max_cost_micros >= 0)),
    CONSTRAINT gateway_evaluation_model_calls_output_tokens_check CHECK ((output_tokens >= 0)),
    CONSTRAINT gateway_evaluation_model_calls_round_check CHECK ((round >= 0)),
    CONSTRAINT gateway_evaluation_model_calls_status_check CHECK ((status = ANY (ARRAY['started'::text, 'estimated'::text, 'not_sent'::text, 'unknown'::text])))
);

CREATE TABLE gateway_evaluation_results (
    run_id text NOT NULL,
    case_id text NOT NULL,
    case_order integer NOT NULL,
    side text NOT NULL,
    outcome text,
    reason_code text,
    summary_ciphertext bytea,
    CONSTRAINT gateway_evaluation_results_outcome_check CHECK ((outcome = ANY (ARRAY['passed'::text, 'failed'::text, 'skipped'::text, 'error'::text]))),
    CONSTRAINT gateway_evaluation_results_side_check CHECK ((side = ANY (ARRAY['baseline'::text, 'candidate'::text])))
);

CREATE TABLE gateway_evaluation_runs (
    id text NOT NULL,
    execution_kind text DEFAULT 'evaluation'::text NOT NULL,
    project_id text NOT NULL,
    workspace_id text NOT NULL,
    agent_id text NOT NULL,
    suite_revision bigint NOT NULL,
    requested_by text NOT NULL,
    quote_hash bytea NOT NULL,
    definition jsonb NOT NULL,
    execution_ciphertext bytea,
    status text NOT NULL,
    created_at timestamp with time zone NOT NULL,
    deadline timestamp with time zone NOT NULL,
    finished_at timestamp with time zone,
    expires_at timestamp with time zone NOT NULL,
    CONSTRAINT gateway_evaluation_runs_execution_kind_check CHECK ((execution_kind = 'evaluation'::text)),
    CONSTRAINT gateway_evaluation_runs_status_check CHECK ((status = ANY (ARRAY['queued'::text, 'running'::text, 'completed'::text, 'interrupted'::text])))
);

CREATE TABLE gateway_evaluation_suites (
    project_id text NOT NULL,
    workspace_id text NOT NULL,
    agent_id text NOT NULL,
    suite_id text NOT NULL,
    revision bigint NOT NULL,
    saved_by text NOT NULL,
    saved_at timestamp with time zone NOT NULL,
    expires_at timestamp with time zone,
    cases_ciphertext bytea,
    CONSTRAINT gateway_evaluation_suites_revision_check CHECK ((revision > 0))
);

CREATE TABLE gateway_release_catalog_scopes (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    agent_id text NOT NULL,
    revision bigint NOT NULL
);

CREATE TABLE gateway_release_drafts (
    id text NOT NULL,
    workspace_id text,
    project_id text,
    agent_id text NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    base_revision bigint NOT NULL,
    settings jsonb,
    platform_only boolean NOT NULL,
    change_reason_code text NOT NULL,
    author_id text NOT NULL,
    editor_ids text[] DEFAULT '{}'::text[] NOT NULL,
    updated_at timestamp with time zone NOT NULL,
    restored_from_revision bigint DEFAULT 0 NOT NULL,
    published_revision bigint DEFAULT 0 NOT NULL,
    preflight jsonb,
    dependency_hash bytea,
    CONSTRAINT gateway_release_drafts_base_revision_check CHECK ((base_revision >= 0)),
    CONSTRAINT gateway_release_drafts_scope_check CHECK (((workspace_id IS NULL) = (project_id IS NULL))),
    CONSTRAINT gateway_release_drafts_settings_check CHECK ((jsonb_typeof(settings) = 'object'::text)),
    CONSTRAINT gateway_release_drafts_model_check CHECK (
        settings IS NULL OR agent_id = '@workbench-publication'
        OR ((settings->>'provider_id') <> '' AND (settings->>'model_id') <> '') IS TRUE)
);

CREATE TABLE gateway_release_governance (
    id bigint GENERATED ALWAYS AS IDENTITY NOT NULL,
    workspace_id text,
    project_id text,
    enabled boolean NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    CONSTRAINT gateway_release_governance_scope_check CHECK (((workspace_id IS NULL) = (project_id IS NULL)))
);

CREATE TABLE gateway_release_reviews (
    draft_id text NOT NULL,
    draft_version bigint NOT NULL,
    preflight_id text NOT NULL,
    rejected boolean NOT NULL,
    review jsonb NOT NULL,
    credential_id text NOT NULL,
    oidc_client_id text NOT NULL,
    oidc_groups text[]
);

CREATE TABLE gateway_release_revisions (
    id bigint GENERATED ALWAYS AS IDENTITY NOT NULL,
    workspace_id text,
    project_id text,
    agent_id text NOT NULL,
    revision bigint NOT NULL,
    published_at timestamp with time zone NOT NULL,
    published_by text DEFAULT ''::text NOT NULL,
    change_reason_code text NOT NULL,
    settings jsonb,
    draft_id text DEFAULT ''::text NOT NULL,
    draft_version bigint DEFAULT 0 NOT NULL,
    restored_from_revision bigint DEFAULT 0 NOT NULL,
    preflight jsonb,
    review jsonb,
    CONSTRAINT gateway_release_revisions_revision_check CHECK ((revision > 0)),
    CONSTRAINT gateway_release_revisions_scope_check CHECK (((workspace_id IS NULL) = (project_id IS NULL))),
    CONSTRAINT gateway_release_revisions_settings_check CHECK ((jsonb_typeof(settings) = 'object'::text)),
    CONSTRAINT gateway_release_revisions_model_check CHECK (
        settings IS NULL OR agent_id = '@workbench-publication'
        OR ((settings->>'provider_id') <> '' AND (settings->>'model_id') <> '') IS TRUE)
);

CREATE TABLE gateway_rehearsal_round_robin (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    group_id text NOT NULL,
    publication_revision bigint NOT NULL,
    next_index integer NOT NULL,
    CONSTRAINT gateway_rehearsal_round_ro_publication_revision_check CHECK ((publication_revision > 0)),
    CONSTRAINT gateway_rehearsal_round_robin_next_index_check CHECK ((next_index >= 0))
);

CREATE TABLE gateway_rehearsal_runs (
    id text NOT NULL,
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    target_type text NOT NULL,
    target_id text NOT NULL,
    publication_revision bigint NOT NULL,
    strategy text NOT NULL,
    fault text NOT NULL,
    status text NOT NULL,
    reason_code text NOT NULL,
    requested_by text NOT NULL,
    idempotency_key text NOT NULL,
    created_at timestamp with time zone NOT NULL,
    candidates jsonb NOT NULL,
    CONSTRAINT gateway_rehearsal_runs_candidates_check CHECK ((jsonb_typeof(candidates) = 'array'::text)),
    CONSTRAINT gateway_rehearsal_runs_fault_check CHECK ((fault = ANY (ARRAY['normal'::text, 'first_connect_timeout'::text, 'all_connect_timeout'::text, 'response_timeout'::text]))),
    CONSTRAINT gateway_rehearsal_runs_publication_revision_check CHECK ((publication_revision > 0)),
    CONSTRAINT gateway_rehearsal_runs_status_check CHECK ((status = ANY (ARRAY['succeeded'::text, 'failed'::text, 'blocked'::text, 'unknown'::text]))),
    CONSTRAINT gateway_rehearsal_runs_strategy_check CHECK ((strategy = ANY (ARRAY['ordered'::text, 'round_robin'::text]))),
    CONSTRAINT gateway_rehearsal_runs_target_type_check CHECK ((target_type = ANY (ARRAY['agent'::text, 'group'::text])))
);

ALTER TABLE ONLY gateway_company_agents
    ADD CONSTRAINT gateway_company_agents_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_company_agents
    ADD CONSTRAINT gateway_company_agents_id_provider_model_key UNIQUE (id, provider_id, model_id);

ALTER TABLE ONLY gateway_evaluation_model_calls
    ADD CONSTRAINT gateway_evaluation_model_calls_pkey PRIMARY KEY (run_id, case_id, side, round);

ALTER TABLE ONLY gateway_evaluation_results
    ADD CONSTRAINT gateway_evaluation_results_pkey PRIMARY KEY (run_id, case_id, side);

ALTER TABLE ONLY gateway_evaluation_runs
    ADD CONSTRAINT gateway_evaluation_runs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_evaluation_runs
    ADD CONSTRAINT gateway_evaluation_runs_quote_hash_key UNIQUE (quote_hash);

ALTER TABLE ONLY gateway_evaluation_suites
    ADD CONSTRAINT gateway_evaluation_suites_pkey PRIMARY KEY (project_id, workspace_id, agent_id, revision);

ALTER TABLE ONLY gateway_evaluation_suites
    ADD CONSTRAINT gateway_evaluation_suites_suite_id_revision_key UNIQUE (suite_id, revision);

ALTER TABLE ONLY gateway_release_catalog_scopes
    ADD CONSTRAINT gateway_release_catalog_scopes_pkey PRIMARY KEY (workspace_id, project_id, agent_id, revision);

ALTER TABLE ONLY gateway_release_drafts
    ADD CONSTRAINT gateway_release_drafts_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_release_governance
    ADD CONSTRAINT gateway_release_governance_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_release_governance
    ADD CONSTRAINT gateway_release_governance_scope_key UNIQUE NULLS NOT DISTINCT (workspace_id, project_id);

ALTER TABLE ONLY gateway_release_reviews
    ADD CONSTRAINT gateway_release_reviews_pkey PRIMARY KEY (draft_id, draft_version, preflight_id, rejected);

ALTER TABLE ONLY gateway_release_revisions
    ADD CONSTRAINT gateway_release_revisions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_release_revisions
    ADD CONSTRAINT gateway_release_revisions_scope_agent_revision_key UNIQUE NULLS NOT DISTINCT (workspace_id, project_id, agent_id, revision);

ALTER TABLE ONLY gateway_rehearsal_runs
    ADD CONSTRAINT gateway_rehearsal_r_workspace_id_project_id_reque_key UNIQUE (workspace_id, project_id, requested_by, idempotency_key);

ALTER TABLE ONLY gateway_rehearsal_round_robin
    ADD CONSTRAINT gateway_rehearsal_round_robin_pkey PRIMARY KEY (workspace_id, project_id, group_id, publication_revision);

ALTER TABLE ONLY gateway_rehearsal_runs
    ADD CONSTRAINT gateway_rehearsal_runs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_project_agents
    ADD CONSTRAINT gateway_project_agents_pkey PRIMARY KEY (workspace_id, project_id, agent_id);

CREATE INDEX gateway_company_agents_resources ON gateway_company_agents USING gin (agent_resources jsonb_path_ops) WHERE ((agent_resources IS NOT NULL) AND (deleted_at IS NULL));

CREATE UNIQUE INDEX gateway_evaluation_runs_active ON gateway_evaluation_runs USING btree (project_id, workspace_id) WHERE (status = ANY (ARRAY['queued'::text, 'running'::text]));

CREATE INDEX gateway_evaluation_runs_deadline ON gateway_evaluation_runs USING btree (deadline) WHERE (status = ANY (ARRAY['queued'::text, 'running'::text]));

CREATE INDEX gateway_evaluation_runs_expiring ON gateway_evaluation_runs USING btree (expires_at) WHERE (execution_ciphertext IS NOT NULL);

CREATE INDEX gateway_evaluation_runs_history ON gateway_evaluation_runs USING btree (project_id, workspace_id, agent_id, created_at DESC, id DESC);

CREATE INDEX gateway_evaluation_runs_queue ON gateway_evaluation_runs USING btree (created_at, id) WHERE (status = 'queued'::text);

CREATE INDEX gateway_evaluation_suites_expiring ON gateway_evaluation_suites USING btree (expires_at) WHERE ((cases_ciphertext IS NOT NULL) AND (expires_at IS NOT NULL));

CREATE INDEX gateway_release_draft_order ON gateway_release_drafts USING btree (workspace_id, project_id, agent_id, updated_at DESC, id DESC);

CREATE INDEX gateway_rehearsal_history ON gateway_rehearsal_runs USING btree (workspace_id, project_id, created_at DESC, id DESC);

CREATE INDEX gateway_project_agents_agent ON gateway_project_agents USING btree (agent_id);

CREATE INDEX gateway_project_agents_resources ON gateway_project_agents USING gin (agent_resources jsonb_path_ops) WHERE (agent_resources IS NOT NULL);

CREATE FUNCTION gateway_keep_redaction_profile() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    RAISE EXCEPTION 'redaction profile revisions are immutable' USING ERRCODE = 'check_violation';
END;
$$;

CREATE FUNCTION gateway_link_catalog_revision() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO '$user', 'public'
    AS $$
BEGIN
    IF NEW.workspace_id IS NULL THEN
        INSERT INTO gateway_release_catalog_scopes (workspace_id, project_id, agent_id, revision)
            SELECT s.workspace_id, s.project_id, NEW.agent_id, NEW.revision
            FROM gateway_project_agents s WHERE s.agent_id = NEW.agent_id ON CONFLICT DO NOTHING;
    ELSIF NEW.settings IS NOT NULL THEN
        INSERT INTO gateway_release_catalog_scopes (workspace_id, project_id, agent_id, revision)
            SELECT NEW.workspace_id, NEW.project_id, NEW.agent_id, r.revision
            FROM gateway_release_revisions r WHERE r.workspace_id IS NULL AND r.project_id IS NULL AND r.agent_id = NEW.agent_id
            ORDER BY r.revision DESC LIMIT 1 ON CONFLICT DO NOTHING;
    END IF;
    RETURN NULL;
END;
$$;

CREATE FUNCTION gateway_lock_redaction_profile_approval() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    PERFORM pg_advisory_xact_lock(741409, 1);
    RETURN NULL;
END;
$$;

CREATE FUNCTION gateway_preserve_direct_write_agent_lifecycle() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO '$user', 'public'
    AS $$
DECLARE
    lifecycle jsonb;
BEGIN
    SELECT r.settings->'lifecycle' INTO lifecycle
    FROM gateway_release_revisions r
    WHERE r.workspace_id IS NULL AND r.project_id IS NULL AND r.agent_id = NEW.agent_id
        AND r.revision = NEW.revision - 1;

    IF lifecycle IS NOT NULL THEN
        IF NEW.settings IS NULL THEN
            RAISE EXCEPTION 'Removing Agent lifecycle requires a draft' USING ERRCODE = 'check_violation';
        END IF;
        NEW.settings := NEW.settings || jsonb_build_object('lifecycle', lifecycle);
    END IF;
    RETURN NEW;
END;
$$;

CREATE FUNCTION gateway_release_agent_settings(a gateway_company_agents) RETURNS jsonb
    LANGUAGE sql STABLE
    AS $$
    SELECT CASE WHEN a.deleted_at IS NULL THEN jsonb_build_object(
        'name', a.name, 'enabled', a.enabled, 'capability', a.capability,
        'provider_id', a.provider_id, 'model_id', a.model_id,
        'model_route', a.model_route, 'model_requests', a.model_requests, 'tools', a.tools,
        'harness', a.harness, 'skills', a.skills, 'pricing', jsonb_build_object(
            'kind', a.pricing_kind, 'amount_minor', a.price_amount_minor, 'currency', a.price_currency))
        || CASE WHEN a.agent_resources IS NULL THEN '{}'::jsonb
            ELSE jsonb_build_object('agent_resources', a.agent_resources) END
    END
$$;

CREATE FUNCTION gateway_release_assignment_settings(s gateway_project_agents) RETURNS jsonb
    LANGUAGE sql STABLE
    AS $$
    SELECT jsonb_build_object('provider_id', s.provider_id, 'model_id', s.model_id,
        'allow_project_customization', s.allow_project_customization,
        'customization', jsonb_build_object('domain_instructions', s.domain_instructions, 'skills', s.skills)
        || CASE WHEN s.agent_resources IS NULL THEN '{}'::jsonb
            ELSE jsonb_build_object('agent_resources', s.agent_resources) END)
        || CASE WHEN s.agent_resource_delegation IS NULL THEN '{}'::jsonb
            ELSE jsonb_build_object('agent_resource_delegation', s.agent_resource_delegation) END
$$;

CREATE FUNCTION gateway_release_enforced(target_workspace text, target_project text, target_agent text) RETURNS boolean
    LANGUAGE sql STABLE
    SET search_path TO '$user', 'public'
    AS $$
    SELECT EXISTS (SELECT 1 FROM gateway_release_governance g WHERE g.enabled AND (
        (g.workspace_id IS NULL AND g.project_id IS NULL)
        OR (g.workspace_id = target_workspace AND g.project_id = target_project)
        OR (target_workspace IS NULL AND target_project IS NULL AND EXISTS (
            SELECT 1 FROM gateway_project_agents s WHERE s.agent_id = target_agent AND s.workspace_id = g.workspace_id AND s.project_id = g.project_id
        ))
    ))
$$;

CREATE FUNCTION gateway_track_release() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO '$user', 'public'
    AS $$
DECLARE
    target_workspace text;
    target_project text;
    target_agent text;
    before_settings jsonb;
    after_settings jsonb;
    release_target jsonb := NULLIF(current_setting('gateway.release_target', true), '')::jsonb;
    publisher text := COALESCE(current_setting('gateway.release_actor', true), '');
    catalog_side_effect boolean;
BEGIN
    IF TG_TABLE_NAME = 'gateway_company_agents' THEN
        target_agent := CASE WHEN TG_OP = 'DELETE' THEN OLD.id ELSE NEW.id END;
        IF TG_OP <> 'INSERT' THEN before_settings := gateway_release_agent_settings(OLD); END IF;
        IF TG_OP <> 'DELETE' THEN after_settings := gateway_release_agent_settings(NEW); END IF;
    ELSE
        IF TG_OP = 'DELETE' THEN
            target_workspace := OLD.workspace_id;
            target_project := OLD.project_id;
            target_agent := OLD.agent_id;
        ELSE
            target_workspace := NEW.workspace_id;
            target_project := NEW.project_id;
            target_agent := NEW.agent_id;
        END IF;
        IF TG_OP <> 'INSERT' THEN before_settings := gateway_release_assignment_settings(OLD); END IF;
        IF TG_OP <> 'DELETE' THEN after_settings := gateway_release_assignment_settings(NEW); END IF;
    END IF;

    IF release_target->>'agent_id' = target_agent
        AND (release_target->>'workspace_id') IS NOT DISTINCT FROM target_workspace
        AND (release_target->>'project_id') IS NOT DISTINCT FROM target_project THEN
        RETURN NULL;
    END IF;
    catalog_side_effect := target_workspace IS NOT NULL
        AND COALESCE(release_target->>'agent_id' = target_agent, false)
        AND release_target->>'workspace_id' IS NULL AND release_target->>'project_id' IS NULL;
    IF NOT catalog_side_effect AND gateway_release_enforced(target_workspace, target_project, target_agent) THEN
        RAISE EXCEPTION 'Release governance requires a draft' USING ERRCODE = 'check_violation';
    END IF;
    IF before_settings IS DISTINCT FROM after_settings THEN
        INSERT INTO gateway_release_revisions
            (workspace_id, project_id, agent_id, revision, published_at, published_by, change_reason_code, settings)
        SELECT target_workspace, target_project, target_agent, COALESCE(max(r.revision), 0) + 1, clock_timestamp(), publisher,
            CASE WHEN catalog_side_effect THEN 'catalog_release' ELSE 'direct_write' END, after_settings
        FROM gateway_release_revisions r WHERE r.workspace_id IS NOT DISTINCT FROM target_workspace
            AND r.project_id IS NOT DISTINCT FROM target_project AND r.agent_id = target_agent;
    END IF;
    RETURN NULL;
END;
$$;

-- section: nodes

CREATE SEQUENCE gateway_node_credential_ids
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

CREATE TABLE gateway_node_credentials (
    id text NOT NULL,
    node_id text NOT NULL,
    purpose text DEFAULT 'node'::text NOT NULL,
    token_hash bytea NOT NULL,
    issued_at timestamp with time zone,
    expires_at timestamp with time zone,
    revoked_at timestamp with time zone,
    last_used_at timestamp with time zone,
    CONSTRAINT gateway_node_credentials_purpose_check CHECK ((purpose = 'node'::text))
);

CREATE TABLE gateway_node_sessions (
    node_id text NOT NULL,
    session_id text NOT NULL,
    epoch bigint NOT NULL,
    protocol_version integer NOT NULL,
    transport text,
    client_name text NOT NULL,
    client_version text NOT NULL,
    opened_at timestamp with time zone NOT NULL,
    last_seen_at timestamp with time zone NOT NULL,
    closed_at timestamp with time zone,
    credential_id text,
    model_accounting boolean DEFAULT false NOT NULL,
    CONSTRAINT gateway_node_sessions_epoch_check CHECK ((epoch > 0)),
    CONSTRAINT gateway_node_sessions_transport_check CHECK (((transport IS NULL) OR (transport = ANY (ARRAY['websocket'::text, 'long_poll'::text]))))
);

CREATE TABLE gateway_nodes (
    id text NOT NULL,
    name text NOT NULL,
    kind text NOT NULL,
    mode text NOT NULL,
    pool_id text NOT NULL,
    capacity integer NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    token_hash bytea NOT NULL,
    capabilities text[] DEFAULT '{}'::text[] NOT NULL,
    ready_model_ids text[] DEFAULT '{}'::text[] NOT NULL,
    draining boolean DEFAULT false NOT NULL,
    heartbeat_at timestamp with time zone,
    model_route text NOT NULL,
    ready_models jsonb DEFAULT '[]'::jsonb NOT NULL,
    model_accounting boolean DEFAULT false NOT NULL,
    agent_resource_capabilities jsonb,
    worker_pools jsonb,
    CONSTRAINT gateway_nodes_agent_resource_capabilities_check CHECK ((jsonb_typeof(agent_resource_capabilities) = 'object'::text)),
    CONSTRAINT gateway_nodes_capacity_check CHECK ((capacity > 0)),
    CONSTRAINT gateway_nodes_kind_check CHECK ((kind = ANY (ARRAY['manager'::text, 'worker'::text]))),
    CONSTRAINT gateway_nodes_mode_check CHECK ((mode = ANY (ARRAY['managed'::text, 'self_managed'::text]))),
    CONSTRAINT gateway_nodes_model_route_check CHECK ((((mode = 'managed'::text) AND (model_route = ANY (ARRAY['gateway'::text, 'node_direct'::text]))) OR ((mode = 'self_managed'::text) AND (model_route = 'none'::text)) OR ((mode = 'self_managed'::text) AND (model_route = 'external'::text) AND (((kind = 'worker'::text) AND (capacity = 1)) OR ((kind = 'manager'::text) AND ((capacity >= 1) AND (capacity <= 64))))))),
    CONSTRAINT gateway_nodes_ready_models_check CHECK ((jsonb_typeof(ready_models) = 'array'::text)),
    CONSTRAINT gateway_nodes_worker_pools_check CHECK (((worker_pools IS NULL) OR (jsonb_typeof(worker_pools) = 'array'::text)))
);

CREATE TABLE gateway_node_projects (
    node_id text NOT NULL,
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    CONSTRAINT gateway_node_projects_pkey PRIMARY KEY (node_id, workspace_id, project_id)
);

CREATE TABLE gateway_resource_pools (
    pool_id text NOT NULL,
    capacity integer NOT NULL,
    CONSTRAINT gateway_resource_pools_capacity_check CHECK ((capacity >= 0))
);

ALTER TABLE ONLY gateway_node_credentials
    ADD CONSTRAINT gateway_node_credentials_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_node_credentials
    ADD CONSTRAINT gateway_node_credentials_token_hash_key UNIQUE (token_hash);

ALTER TABLE ONLY gateway_node_sessions
    ADD CONSTRAINT gateway_node_sessions_pkey PRIMARY KEY (node_id);

ALTER TABLE ONLY gateway_nodes
    ADD CONSTRAINT gateway_nodes_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_nodes
    ADD CONSTRAINT gateway_nodes_token_hash_key UNIQUE (token_hash);

ALTER TABLE ONLY gateway_resource_pools
    ADD CONSTRAINT gateway_resource_pools_pkey PRIMARY KEY (pool_id);

ALTER TABLE ONLY gateway_node_projects
    ADD CONSTRAINT gateway_node_projects_node_id_fkey FOREIGN KEY (node_id) REFERENCES gateway_nodes(id) ON DELETE CASCADE;

ALTER TABLE ONLY gateway_node_projects
    ADD CONSTRAINT gateway_node_projects_project_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id) ON DELETE CASCADE;

CREATE INDEX gateway_node_projects_project ON gateway_node_projects USING btree (workspace_id, project_id);

CREATE INDEX gateway_node_credentials_node ON gateway_node_credentials USING btree (node_id, issued_at, id);

CREATE UNIQUE INDEX gateway_node_sessions_session_id_idx ON gateway_node_sessions USING btree (session_id);

CREATE FUNCTION gateway_import_node_credential() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO '$user', 'public'
    AS $$
BEGIN
    INSERT INTO gateway_node_credentials (id, node_id, token_hash)
        VALUES ('node-' || nextval('gateway_node_credential_ids'), NEW.id, NEW.token_hash);
    RETURN NEW;
END;
$$;


-- section: rudy

CREATE TABLE gateway_rudy_sandbox_runs (
    id text NOT NULL,
    project_id text NOT NULL,
    workspace_id text NOT NULL,
    resource_id text NOT NULL,
    worker_id text NOT NULL,
    provider_id text NOT NULL,
    model_id text NOT NULL,
    model_version bigint DEFAULT 0 NOT NULL,
    requested_by text NOT NULL,
    status text NOT NULL,
    reason_code text DEFAULT ''::text NOT NULL,
    definition jsonb NOT NULL,
    execution_ciphertext bytea,
    results jsonb NOT NULL,
    created_at timestamp with time zone NOT NULL,
    deadline timestamp with time zone NOT NULL,
    reserved_at timestamp with time zone,
    claimed_at timestamp with time zone,
    finished_at timestamp with time zone,
    claim_id text,
    claim_credential_id text,
    worker_released_at timestamp with time zone,
    loaded boolean DEFAULT false NOT NULL,
    currency text,
    exposure_micros bigint DEFAULT 0 NOT NULL,
    known_micros bigint DEFAULT 0 NOT NULL,
    test_site_binding text DEFAULT ''::text NOT NULL,
    preflight_key text,
    preflight_digest bytea,
    CONSTRAINT gateway_rudy_sandbox_runs_check CHECK (((known_micros >= 0) AND (known_micros <= exposure_micros))),
    CONSTRAINT gateway_rudy_sandbox_runs_model_pair_check CHECK ((provider_id = '') = (model_id = '')),
    CONSTRAINT gateway_rudy_sandbox_runs_exposure_micros_check CHECK ((exposure_micros >= 0)),
    CONSTRAINT gateway_rudy_sandbox_runs_status_check CHECK ((status = ANY (ARRAY['prepared'::text, 'not_verified'::text, 'queued'::text, 'running'::text, 'completed'::text, 'expired'::text])))
);

CREATE TABLE gateway_rudy_chat_content (
    work_id text NOT NULL,
    conversation_id text DEFAULT ''::text NOT NULL,
    ciphertext bytea NOT NULL
);

CREATE TABLE gateway_rudy_chat_model_checks (
    id text NOT NULL,
    actor_id text NOT NULL,
    idempotency_key text,
    provider_id text NOT NULL,
    model_id text NOT NULL,
    provider_version bigint NOT NULL,
    connection_digest bytea NOT NULL,
    status text NOT NULL,
    reason_code text DEFAULT ''::text NOT NULL,
    usage_status text NOT NULL,
    input_tokens bigint,
    output_tokens bigint,
    accounted_tokens bigint NOT NULL,
    started_at timestamp with time zone NOT NULL,
    deadline timestamp with time zone NOT NULL,
    finished_at timestamp with time zone,
    CONSTRAINT gateway_rudy_chat_model_checks_accounted_tokens_check CHECK ((accounted_tokens >= 0)),
    CONSTRAINT gateway_rudy_chat_model_checks_input_tokens_check CHECK ((input_tokens >= 0)),
    CONSTRAINT gateway_rudy_chat_model_checks_output_tokens_check CHECK ((output_tokens >= 0)),
    CONSTRAINT gateway_rudy_chat_model_checks_status_check CHECK ((status = ANY (ARRAY['running'::text, 'succeeded'::text, 'failed'::text]))),
    CONSTRAINT gateway_rudy_chat_model_checks_usage_status_check CHECK ((usage_status = ANY (ARRAY['reserved'::text, 'measured'::text, 'unknown'::text, 'not_sent'::text])))
);

CREATE TABLE gateway_rudy_chat_settings (
    version bigint NOT NULL,
    routes jsonb DEFAULT '[]'::jsonb NOT NULL,
    confirmed_by text DEFAULT ''::text NOT NULL,
    confirmed_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT gateway_rudy_chat_settings_routes_check CHECK ((jsonb_typeof(routes) = 'array'::text)),
    CONSTRAINT gateway_rudy_chat_settings_version_check CHECK ((version >= 0))
);

CREATE TABLE gateway_rudy_chat_turns (
    id text NOT NULL,
    actor_id text NOT NULL,
    workspace_id text,
    project_id text,
    idempotency_key text NOT NULL,
    settings_version bigint NOT NULL,
    status text NOT NULL,
    reason_code text DEFAULT ''::text NOT NULL,
    attempts jsonb DEFAULT '[]'::jsonb NOT NULL,
    hard_limit_tokens bigint NOT NULL,
    accounted_tokens bigint NOT NULL,
    started_at timestamp with time zone NOT NULL,
    deadline timestamp with time zone NOT NULL,
    finished_at timestamp with time zone,
    CONSTRAINT gateway_rudy_chat_turns_scope_check CHECK (project_id IS NULL OR workspace_id IS NOT NULL),
    CONSTRAINT gateway_rudy_chat_turns_attempts_check CHECK ((jsonb_typeof(attempts) = 'array'::text)),
    CONSTRAINT gateway_rudy_chat_turns_check CHECK (((accounted_tokens >= 0) AND (accounted_tokens <= hard_limit_tokens))),
    CONSTRAINT gateway_rudy_chat_turns_hard_limit_tokens_check CHECK ((hard_limit_tokens >= 0)),
    CONSTRAINT gateway_rudy_chat_turns_status_check CHECK ((status = ANY (ARRAY['running'::text, 'answered'::text, 'guidance'::text])))
);

CREATE TABLE gateway_rudy_conversations (
    ordinal bigint NOT NULL,
    id text NOT NULL,
    workspace_id text NOT NULL,
    project_id text,
    owner_id text NOT NULL,
    evidence jsonb,
    created_at timestamp with time zone NOT NULL,
    updated_at timestamp with time zone NOT NULL
);

ALTER TABLE gateway_rudy_conversations ALTER COLUMN ordinal ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME gateway_rudy_conversations_ordinal_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

CREATE TABLE gateway_rudy_exchanges (
    ordinal bigint NOT NULL,
    conversation_id text NOT NULL,
    work_id text NOT NULL,
    ciphertext bytea NOT NULL,
    created_at timestamp with time zone NOT NULL
);

ALTER TABLE gateway_rudy_exchanges ALTER COLUMN ordinal ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME gateway_rudy_exchanges_ordinal_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

CREATE TABLE gateway_rudy_gateway_draft (
    singleton boolean DEFAULT true NOT NULL,
    provider_id text NOT NULL,
    name text NOT NULL,
    endpoint text NOT NULL,
    credential bytea,
    version bigint DEFAULT 1 NOT NULL,
    connection_version bigint DEFAULT 1 NOT NULL,
    discovery_sequence bigint DEFAULT 0 NOT NULL,
    discovery_status text DEFAULT 'pending'::text NOT NULL,
    discovery_error_code text DEFAULT ''::text NOT NULL,
    discovered_at timestamp with time zone,
    models text[] DEFAULT ARRAY[]::text[] NOT NULL,
    activation_work_id text,
    activated_by text,
    activated_at timestamp with time zone,
    CONSTRAINT gateway_rudy_gateway_draft_check CHECK ((((activation_work_id IS NULL) AND (activated_by IS NULL) AND (activated_at IS NULL)) OR ((activation_work_id IS NOT NULL) AND (activated_by IS NOT NULL) AND (activated_at IS NOT NULL) AND (credential IS NULL)))),
    CONSTRAINT gateway_rudy_gateway_draft_connection_version_check CHECK ((connection_version > 0)),
    CONSTRAINT gateway_rudy_gateway_draft_discovery_status_check CHECK ((discovery_status = ANY (ARRAY['pending'::text, 'succeeded'::text, 'failed'::text]))),
    CONSTRAINT gateway_rudy_gateway_draft_singleton_check CHECK (singleton),
    CONSTRAINT gateway_rudy_gateway_draft_version_check CHECK ((version > 0))
);

CREATE TABLE gateway_rudy_gateway_verifications (
    ordinal bigint NOT NULL,
    id text NOT NULL,
    idempotency_key text NOT NULL,
    provider_id text NOT NULL,
    model_id text NOT NULL,
    draft_version bigint NOT NULL,
    connection_version bigint NOT NULL,
    previous_work_id text NOT NULL,
    accept_unknown_usage boolean NOT NULL,
    status text NOT NULL,
    error_code text DEFAULT ''::text NOT NULL,
    usage_status text NOT NULL,
    input_tokens bigint,
    output_tokens bigint,
    hard_limit_tokens bigint NOT NULL,
    accounted_tokens bigint NOT NULL,
    started_at timestamp with time zone NOT NULL,
    deadline timestamp with time zone NOT NULL,
    finished_at timestamp with time zone,
    CONSTRAINT gateway_rudy_gateway_verifications_accounted_tokens_check CHECK ((accounted_tokens >= 0)),
    CONSTRAINT gateway_rudy_gateway_verifications_connection_version_check CHECK ((connection_version > 0)),
    CONSTRAINT gateway_rudy_gateway_verifications_draft_version_check CHECK ((draft_version > 0)),
    CONSTRAINT gateway_rudy_gateway_verifications_hard_limit_tokens_check CHECK ((hard_limit_tokens > 0)),
    CONSTRAINT gateway_rudy_gateway_verifications_input_tokens_check CHECK ((input_tokens >= 0)),
    CONSTRAINT gateway_rudy_gateway_verifications_output_tokens_check CHECK ((output_tokens >= 0)),
    CONSTRAINT gateway_rudy_gateway_verifications_status_check CHECK ((status = ANY (ARRAY['running'::text, 'succeeded'::text, 'failed'::text]))),
    CONSTRAINT gateway_rudy_gateway_verifications_usage_status_check CHECK ((usage_status = ANY (ARRAY['reserved'::text, 'measured'::text, 'unknown'::text, 'not_sent'::text])))
);

ALTER TABLE gateway_rudy_gateway_verifications ALTER COLUMN ordinal ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME gateway_rudy_gateway_verifications_ordinal_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

CREATE TABLE gateway_rudy_handoffs (
    id text NOT NULL,
    workspace_id text NOT NULL,
    project_id text,
    evidence jsonb NOT NULL,
    created_at timestamp with time zone NOT NULL
);

CREATE TABLE gateway_rudy_resource_plans (
    resource_id text NOT NULL,
    version bigint NOT NULL,
    cases_ciphertext bytea NOT NULL,
    CONSTRAINT gateway_rudy_resource_plans_version_check CHECK ((version > 0))
);

CREATE TABLE gateway_rudy_sandbox_calls (
    run_id text NOT NULL,
    case_id text NOT NULL,
    round integer NOT NULL,
    status text NOT NULL,
    reason_code text DEFAULT ''::text NOT NULL,
    request_sha256 text NOT NULL,
    response_ciphertext bytea,
    input_tokens bigint,
    output_tokens bigint,
    cost_micros bigint,
    CONSTRAINT gateway_rudy_sandbox_calls_cost_micros_check CHECK ((cost_micros >= 0)),
    CONSTRAINT gateway_rudy_sandbox_calls_input_tokens_check CHECK ((input_tokens >= 0)),
    CONSTRAINT gateway_rudy_sandbox_calls_output_tokens_check CHECK ((output_tokens >= 0)),
    CONSTRAINT gateway_rudy_sandbox_calls_round_check CHECK ((round >= 0)),
    CONSTRAINT gateway_rudy_sandbox_calls_status_check CHECK ((status = ANY (ARRAY['started'::text, 'succeeded'::text, 'failed'::text, 'not_sent'::text, 'unknown'::text])))
);

CREATE TABLE gateway_rudy_sandbox_tickets (
    run_id text NOT NULL,
    case_id text NOT NULL,
    state text NOT NULL,
    ticket_id text DEFAULT ''::text NOT NULL,
    cleanup_state text NOT NULL,
    action text NOT NULL,
    action_token text NOT NULL,
    action_deadline timestamp with time zone NOT NULL,
    reconciled_at timestamp with time zone,
    CONSTRAINT gateway_rudy_sandbox_tickets_action_check CHECK ((action = ANY (ARRAY[''::text, 'create'::text, 'reconcile'::text, 'cleanup'::text]))),
    CONSTRAINT gateway_rudy_sandbox_tickets_check CHECK (((state = 'created'::text) = (ticket_id <> ''::text))),
    CONSTRAINT gateway_rudy_sandbox_tickets_cleanup_state_check CHECK ((cleanup_state = ANY (ARRAY['not_applicable'::text, 'unconfirmed'::text, 'pending'::text, 'retained'::text, 'failed'::text, 'deleted'::text]))),
    CONSTRAINT gateway_rudy_sandbox_tickets_state_check CHECK ((state = ANY (ARRAY['pending_confirmation'::text, 'created'::text, 'rejected'::text])))
);

CREATE TABLE gateway_rudy_workspace_preflights (
    id text NOT NULL,
    workspace_id text NOT NULL,
    requested_by text NOT NULL,
    checked_at timestamp with time zone NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    checks jsonb NOT NULL,
    applied_at timestamp with time zone
);

ALTER TABLE ONLY gateway_rudy_chat_content
    ADD CONSTRAINT gateway_rudy_chat_content_pkey PRIMARY KEY (work_id);

ALTER TABLE ONLY gateway_rudy_chat_model_checks
    ADD CONSTRAINT gateway_rudy_chat_model_checks_actor_id_idempotency_key_key UNIQUE (actor_id, idempotency_key);

ALTER TABLE ONLY gateway_rudy_chat_model_checks
    ADD CONSTRAINT gateway_rudy_chat_model_checks_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_rudy_chat_settings
    ADD CONSTRAINT gateway_rudy_chat_settings_pkey PRIMARY KEY (version);

ALTER TABLE ONLY gateway_rudy_chat_turns
    ADD CONSTRAINT gateway_rudy_chat_turns_scope_idempotency_key UNIQUE NULLS NOT DISTINCT (actor_id, workspace_id, project_id, idempotency_key);

ALTER TABLE ONLY gateway_rudy_chat_turns
    ADD CONSTRAINT gateway_rudy_chat_turns_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_rudy_conversations
    ADD CONSTRAINT gateway_rudy_conversations_ordinal_key UNIQUE (ordinal);

ALTER TABLE ONLY gateway_rudy_conversations
    ADD CONSTRAINT gateway_rudy_conversations_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_rudy_exchanges
    ADD CONSTRAINT gateway_rudy_exchanges_ordinal_key UNIQUE (ordinal);

ALTER TABLE ONLY gateway_rudy_exchanges
    ADD CONSTRAINT gateway_rudy_exchanges_pkey PRIMARY KEY (conversation_id, work_id);

ALTER TABLE ONLY gateway_rudy_gateway_draft
    ADD CONSTRAINT gateway_rudy_gateway_draft_pkey PRIMARY KEY (singleton);

ALTER TABLE ONLY gateway_rudy_gateway_verifications
    ADD CONSTRAINT gateway_rudy_gateway_verifications_idempotency_key_key UNIQUE (idempotency_key);

ALTER TABLE ONLY gateway_rudy_gateway_verifications
    ADD CONSTRAINT gateway_rudy_gateway_verifications_ordinal_key UNIQUE (ordinal);

ALTER TABLE ONLY gateway_rudy_gateway_verifications
    ADD CONSTRAINT gateway_rudy_gateway_verifications_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_rudy_handoffs
    ADD CONSTRAINT gateway_rudy_handoffs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_rudy_resource_plans
    ADD CONSTRAINT gateway_rudy_resource_plans_pkey PRIMARY KEY (resource_id);

ALTER TABLE ONLY gateway_rudy_sandbox_calls
    ADD CONSTRAINT gateway_rudy_sandbox_calls_pkey PRIMARY KEY (run_id, case_id, round);

ALTER TABLE ONLY gateway_rudy_sandbox_runs
    ADD CONSTRAINT gateway_rudy_sandbox_runs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_rudy_sandbox_tickets
    ADD CONSTRAINT gateway_rudy_sandbox_tickets_pkey PRIMARY KEY (run_id, case_id);

ALTER TABLE ONLY gateway_rudy_workspace_preflights
    ADD CONSTRAINT gateway_rudy_workspace_preflights_pkey PRIMARY KEY (id);

CREATE INDEX gateway_rudy_chat_checks_deadline ON gateway_rudy_chat_model_checks USING btree (deadline) WHERE (status = 'running'::text);

CREATE INDEX gateway_rudy_chat_checks_model ON gateway_rudy_chat_model_checks USING btree (provider_id, model_id, started_at DESC);

CREATE INDEX gateway_rudy_chat_checks_started ON gateway_rudy_chat_model_checks USING btree (started_at);

CREATE INDEX gateway_rudy_chat_content_conversation ON gateway_rudy_chat_content USING btree (conversation_id) WHERE (conversation_id <> ''::text);

CREATE INDEX gateway_rudy_chat_turns_deadline ON gateway_rudy_chat_turns USING btree (deadline) WHERE (status = 'running'::text);

CREATE INDEX gateway_rudy_chat_turns_owner ON gateway_rudy_chat_turns USING btree (actor_id, workspace_id, project_id, started_at DESC);

CREATE INDEX gateway_rudy_chat_turns_quota ON gateway_rudy_chat_turns USING btree (started_at);

CREATE INDEX gateway_rudy_conversation_owner ON gateway_rudy_conversations USING btree (workspace_id, project_id, owner_id, ordinal DESC);

CREATE INDEX gateway_rudy_exchange_history ON gateway_rudy_exchanges USING btree (conversation_id, ordinal);

CREATE UNIQUE INDEX gateway_rudy_sandbox_active_worker ON gateway_rudy_sandbox_runs USING btree (worker_id) WHERE (status = ANY (ARRAY['queued'::text, 'running'::text]));

CREATE INDEX gateway_rudy_sandbox_budget ON gateway_rudy_sandbox_runs USING btree (workspace_id, project_id, currency, reserved_at) WHERE (reserved_at IS NOT NULL);

CREATE UNIQUE INDEX gateway_rudy_sandbox_claim ON gateway_rudy_sandbox_runs USING btree (worker_id, claim_id) WHERE (claim_id IS NOT NULL);

CREATE INDEX gateway_rudy_sandbox_deadline ON gateway_rudy_sandbox_runs USING btree (deadline) WHERE (status = ANY (ARRAY['prepared'::text, 'queued'::text, 'running'::text]));

CREATE INDEX gateway_rudy_sandbox_evidence ON gateway_rudy_sandbox_runs USING btree (workspace_id, project_id, resource_id, created_at DESC, id DESC) WHERE (definition ? 'case_digests'::text);

CREATE INDEX gateway_rudy_sandbox_history ON gateway_rudy_sandbox_runs USING btree (workspace_id, project_id, resource_id, created_at DESC, id DESC);

CREATE UNIQUE INDEX gateway_rudy_sandbox_preflight_key ON gateway_rudy_sandbox_runs USING btree (workspace_id, project_id, resource_id, requested_by, preflight_key) WHERE (preflight_key IS NOT NULL);

CREATE INDEX gateway_rudy_verifications_deadline ON gateway_rudy_gateway_verifications USING btree (deadline) WHERE (status = 'running'::text);

CREATE INDEX gateway_rudy_verifications_started ON gateway_rudy_gateway_verifications USING btree (started_at);

CREATE INDEX gateway_rudy_verifications_target ON gateway_rudy_gateway_verifications USING btree (connection_version, model_id, ordinal DESC);

INSERT INTO gateway_rudy_chat_settings (version) VALUES (0);


-- section: audit_events

CREATE TABLE gateway_audit (
    id bigint NOT NULL,
    at timestamp with time zone NOT NULL,
    action text NOT NULL,
    outcome text NOT NULL,
    project_id text NOT NULL,
    workspace_id text NOT NULL,
    user_id text NOT NULL,
    task_id text NOT NULL,
    attempt_id text NOT NULL,
    node_id text NOT NULL,
    tool_id text NOT NULL,
    policy_version bigint NOT NULL,
    request_id text DEFAULT ''::text NOT NULL,
    model_route text DEFAULT ''::text NOT NULL,
    agent_id text DEFAULT ''::text NOT NULL,
    actor_kind text DEFAULT ''::text NOT NULL,
    actor_id text DEFAULT ''::text NOT NULL,
    actor_role text DEFAULT ''::text NOT NULL,
    credential_id text DEFAULT ''::text NOT NULL,
    target_actor_id text DEFAULT ''::text NOT NULL,
    reason_code text DEFAULT ''::text NOT NULL,
    reason text DEFAULT ''::text NOT NULL,
    draft_id text DEFAULT ''::text NOT NULL,
    draft_version bigint DEFAULT 0 NOT NULL,
    change_reason_code text DEFAULT ''::text NOT NULL,
    revision bigint DEFAULT 0 NOT NULL,
    previous_revision bigint DEFAULT 0 NOT NULL,
    restored_from_revision bigint DEFAULT 0 NOT NULL,
    event_id uuid DEFAULT gen_random_uuid() NOT NULL,
    model_id text DEFAULT ''::text NOT NULL,
    model_version bigint DEFAULT 0 NOT NULL,
    lease_version bigint DEFAULT 0 NOT NULL,
    decision_policy_version bigint DEFAULT 0 NOT NULL,
    agent_revision bigint DEFAULT 0 NOT NULL,
    assignment_revision bigint DEFAULT 0 NOT NULL,
    duration_ms bigint,
    retention_class text DEFAULT ''::text NOT NULL,
    batch_id text DEFAULT ''::text NOT NULL,
    cutoff_at timestamp with time zone,
    window_start_at timestamp with time zone,
    purged_count bigint,
    audit_retained boolean DEFAULT true NOT NULL,
    export_retained boolean DEFAULT true NOT NULL,
    lifecycle_change jsonb,
    resource_id text DEFAULT ''::text NOT NULL
);

ALTER TABLE gateway_audit ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME gateway_audit_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

CREATE TABLE gateway_audit_checkpoints (
    id text NOT NULL,
    project_id text NOT NULL,
    workspace_id text NOT NULL,
    filters jsonb NOT NULL,
    acknowledged_id bigint DEFAULT 0 NOT NULL,
    cursor text NOT NULL,
    delivered_id bigint,
    delivery_cursor text,
    expired_at timestamp with time zone,
    through_id bigint,
    CONSTRAINT gateway_audit_checkpoints_scope CHECK (project_id = '' OR workspace_id <> ''),
    CONSTRAINT gateway_audit_checkpoints_check1 CHECK (((delivered_id IS NULL) = (delivery_cursor IS NULL))),
    CONSTRAINT gateway_audit_checkpoints_check2 CHECK (((delivered_id IS NULL) OR (delivered_id > acknowledged_id)))
);

CREATE TABLE gateway_event_deliveries (
    id text DEFAULT ('delivery-'::text || (gen_random_uuid())::text) NOT NULL,
    subscription_id text NOT NULL,
    event_id text NOT NULL,
    status text DEFAULT 'pending'::text NOT NULL,
    attempts integer DEFAULT 0 NOT NULL,
    retry_attempts integer DEFAULT 0 NOT NULL,
    first_attempt_at timestamp with time zone,
    last_status integer,
    next_attempt_at timestamp with time zone,
    queued_at timestamp with time zone NOT NULL,
    CONSTRAINT gateway_event_deliveries_attempts_check CHECK ((attempts >= 0)),
    CONSTRAINT gateway_event_deliveries_check CHECK (((status = 'pending'::text) = (next_attempt_at IS NOT NULL))),
    CONSTRAINT gateway_event_deliveries_retry_attempts_check CHECK ((retry_attempts >= 0)),
    CONSTRAINT gateway_event_deliveries_status_check CHECK ((status = ANY (ARRAY['pending'::text, 'delivered'::text, 'dead'::text])))
);

CREATE TABLE gateway_event_outbox (
    id text NOT NULL,
    event_type text NOT NULL,
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    body bytea NOT NULL,
    CONSTRAINT gateway_event_outbox_workspace CHECK (workspace_id <> '')
);

CREATE TABLE gateway_event_subscription_secrets (
    subscription_id text NOT NULL,
    sealed_secret bytea NOT NULL,
    expires_at timestamp with time zone
);

CREATE TABLE gateway_event_subscriptions (
    id text NOT NULL,
    url text NOT NULL,
    event_types text[] NOT NULL,
    workspace_id text,
    project_id text,
    enabled boolean NOT NULL,
    CONSTRAINT gateway_event_subscriptions_scope CHECK (project_id IS NULL OR workspace_id IS NOT NULL)
);

ALTER TABLE ONLY gateway_audit_checkpoints
    ADD CONSTRAINT gateway_audit_checkpoints_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_audit
    ADD CONSTRAINT gateway_audit_event_id_key UNIQUE (event_id);

ALTER TABLE ONLY gateway_audit
    ADD CONSTRAINT gateway_audit_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_event_deliveries
    ADD CONSTRAINT gateway_event_deliveries_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_event_deliveries
    ADD CONSTRAINT gateway_event_deliveries_subscription_id_event_id_key UNIQUE (subscription_id, event_id);

ALTER TABLE ONLY gateway_event_outbox
    ADD CONSTRAINT gateway_event_outbox_pkey PRIMARY KEY (id);

ALTER TABLE ONLY gateway_event_subscription_secrets
    ADD CONSTRAINT gateway_event_subscription_secrets_pkey PRIMARY KEY (subscription_id, sealed_secret);

ALTER TABLE ONLY gateway_event_subscriptions
    ADD CONSTRAINT gateway_event_subscriptions_pkey PRIMARY KEY (id);

CREATE INDEX gateway_audit_event_order ON gateway_audit USING btree (at DESC, event_id DESC) WHERE audit_retained;

CREATE INDEX gateway_audit_export_cutoff ON gateway_audit USING btree (at) WHERE export_retained;

CREATE INDEX gateway_audit_export_order ON gateway_audit USING btree (project_id, workspace_id, id) WHERE export_retained;

CREATE INDEX gateway_audit_project ON gateway_audit USING btree (project_id, id);

CREATE INDEX gateway_audit_project_event_order ON gateway_audit USING btree (project_id, at DESC, event_id DESC) WHERE audit_retained;

CREATE INDEX gateway_audit_purge_order ON gateway_audit USING btree (id) WHERE ((NOT audit_retained) AND (NOT export_retained));

CREATE INDEX gateway_audit_scope_event_order ON gateway_audit USING btree (project_id, workspace_id, at DESC, event_id DESC) WHERE audit_retained;

CREATE INDEX gateway_audit_task_event_order ON gateway_audit USING btree (task_id, at DESC, event_id DESC) WHERE (audit_retained AND (task_id <> ''::text));

CREATE INDEX gateway_event_deliveries_due ON gateway_event_deliveries USING btree (next_attempt_at, id) WHERE (status = 'pending'::text);

CREATE INDEX gateway_event_deliveries_subscription ON gateway_event_deliveries USING btree (subscription_id, queued_at DESC, id DESC);

CREATE UNIQUE INDEX gateway_event_subscription_current_secret ON gateway_event_subscription_secrets USING btree (subscription_id) WHERE (expires_at IS NULL);


-- section: scope/links

ALTER TABLE ONLY gateway_projects
    ADD CONSTRAINT gateway_projects_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES gateway_workspaces(id);


-- section: authz/links

ALTER TABLE ONLY gateway_admin_grant_revocations
    ADD CONSTRAINT gateway_admin_grant_revocations_actor_id_fkey FOREIGN KEY (actor_id) REFERENCES gateway_admin_actors(id);

ALTER TABLE ONLY gateway_role_assignment_revocations
    ADD CONSTRAINT gateway_role_assignment_revocations_actor_id_fkey FOREIGN KEY (actor_id) REFERENCES gateway_admin_actors(id);

ALTER TABLE ONLY gateway_role_assignment_revocations
    ADD CONSTRAINT gateway_role_assignment_revocations_assignment_id_fkey FOREIGN KEY (assignment_id) REFERENCES gateway_role_assignments(id);

ALTER TABLE ONLY gateway_role_assignments
    ADD CONSTRAINT gateway_role_assignments_actor_id_fkey FOREIGN KEY (actor_id) REFERENCES gateway_admin_actors(id);


-- section: keys/links

ALTER TABLE ONLY gateway_cost_budgets
    ADD CONSTRAINT gateway_cost_budgets_project_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_key_cost_alerts
    ADD CONSTRAINT gateway_key_cost_alerts_project_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_key_lifecycle_actions
    ADD CONSTRAINT gateway_key_lifecycle_actions_key_id_fkey FOREIGN KEY (key_id) REFERENCES gateway_keys(id) ON DELETE CASCADE;

ALTER TABLE gateway_keys
    ADD FOREIGN KEY (workspace_id, lineage_id) REFERENCES gateway_key_lineages,
    ADD FOREIGN KEY (workspace_id, lineage_id, supersedes_key_id) REFERENCES gateway_keys(workspace_id, lineage_id, id);

ALTER TABLE gateway_key_requests
    ADD FOREIGN KEY (workspace_id, access_client_id) REFERENCES gateway_access_clients,
    ADD FOREIGN KEY (workspace_id, replaces_lineage_id, access_client_id) REFERENCES gateway_key_lineages(workspace_id, lineage_id, access_client_id),
    ADD UNIQUE (workspace_id, id),
    ADD FOREIGN KEY (workspace_id) REFERENCES gateway_workspaces,
    ADD FOREIGN KEY (workspace_id, key_id) REFERENCES gateway_keys(workspace_id, id),
    ADD FOREIGN KEY (workspace_id, replaces_lineage_id) REFERENCES gateway_key_lineages;

CREATE TABLE gateway_key_request_grants (
    workspace_id text NOT NULL,
    request_id text NOT NULL,
    project_id text NOT NULL,
    enabled boolean NOT NULL,
    actions text[] NOT NULL,
    targets text[] NOT NULL,
    create_subproject boolean NOT NULL DEFAULT false CHECK (enabled OR NOT create_subproject),
    PRIMARY KEY (workspace_id, request_id, project_id),
    FOREIGN KEY (workspace_id, request_id) REFERENCES gateway_key_requests(workspace_id, id),
    FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects
);

ALTER TABLE gateway_key_reviews
    ADD FOREIGN KEY (workspace_id, lineage_id) REFERENCES gateway_key_lineages;

ALTER TABLE ONLY gateway_policy_versions
    ADD CONSTRAINT gateway_policy_versions_project_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

CREATE VIEW gateway_cost_budget_exposure AS
 SELECT gateway_model_ledger.workspace_id,
    gateway_model_ledger.project_id,
    gateway_model_ledger.currency,
    gateway_model_ledger.reserved_at,
    COALESCE(gateway_model_ledger.estimated_cost_micros, (0)::bigint) AS estimated_micros,
        CASE
            WHEN (gateway_model_ledger.estimated_cost_micros IS NULL) THEN COALESCE(gateway_model_ledger.reserved_cost_micros, (0)::bigint)
            ELSE (0)::bigint
        END AS held_micros
   FROM gateway_model_ledger
  WHERE ((gateway_model_ledger.currency IS NOT NULL) AND (gateway_model_ledger.state <> 'released'::text))
UNION ALL
 SELECT gateway_rudy_sandbox_runs.workspace_id,
    gateway_rudy_sandbox_runs.project_id,
    gateway_rudy_sandbox_runs.currency,
    gateway_rudy_sandbox_runs.reserved_at,
    gateway_rudy_sandbox_runs.known_micros AS estimated_micros,
    (gateway_rudy_sandbox_runs.exposure_micros - gateway_rudy_sandbox_runs.known_micros) AS held_micros
   FROM gateway_rudy_sandbox_runs
  WHERE (gateway_rudy_sandbox_runs.reserved_at IS NOT NULL);


-- section: agent_resources/links

ALTER TABLE ONLY gateway_agent_resource_attempt_assets
    ADD CONSTRAINT gateway_agent_resource_attempt_assets_attempt_id_fkey FOREIGN KEY (attempt_id) REFERENCES gateway_attempts(id) ON DELETE CASCADE;

ALTER TABLE ONLY gateway_agent_resource_attempt_assets
    ADD CONSTRAINT gateway_agent_resource_attempt_resource_id_revision_sha256_fkey FOREIGN KEY (resource_id, revision, sha256) REFERENCES gateway_agent_resource_version_attachments(resource_id, revision, sha256) ON DELETE CASCADE;

ALTER TABLE ONLY gateway_agent_resource_draft_attachments
    ADD CONSTRAINT gateway_agent_resource_draft_attachments_resource_id_fkey FOREIGN KEY (resource_id) REFERENCES gateway_agent_resource_drafts(resource_id) ON DELETE CASCADE;

ALTER TABLE ONLY gateway_agent_resource_draft_attachments
    ADD CONSTRAINT gateway_agent_resource_draft_attachments_sha256_fkey FOREIGN KEY (sha256) REFERENCES gateway_agent_resource_blobs(sha256);

ALTER TABLE ONLY gateway_agent_resource_drafts
    ADD CONSTRAINT gateway_agent_resource_drafts_resource_id_base_revision_fkey FOREIGN KEY (resource_id, base_revision) REFERENCES gateway_agent_resource_versions(resource_id, revision);

ALTER TABLE ONLY gateway_agent_resource_drafts
    ADD CONSTRAINT gateway_agent_resource_drafts_resource_id_fkey FOREIGN KEY (resource_id) REFERENCES gateway_agent_resources(id);

ALTER TABLE ONLY gateway_agent_resource_operations
    ADD CONSTRAINT gateway_agent_resource_operations_resource_id_fkey FOREIGN KEY (resource_id) REFERENCES gateway_agent_resources(id);

ALTER TABLE ONLY gateway_agent_resource_policy_project_overrides
    ADD CONSTRAINT gateway_agent_resource_policy__resource_id_policy_revision_fkey FOREIGN KEY (resource_id, policy_revision) REFERENCES gateway_agent_resource_policy_versions(resource_id, revision) DEFERRABLE INITIALLY DEFERRED;

ALTER TABLE ONLY gateway_agent_resource_policy_current
    ADD CONSTRAINT gateway_agent_resource_policy_current_resource_id_fkey FOREIGN KEY (resource_id) REFERENCES gateway_agent_resources(id);

ALTER TABLE ONLY gateway_agent_resource_policy_current
    ADD CONSTRAINT gateway_agent_resource_policy_current_resource_id_revision_fkey FOREIGN KEY (resource_id, revision) REFERENCES gateway_agent_resource_policy_versions(resource_id, revision);

ALTER TABLE ONLY gateway_agent_resource_policy_drafts
    ADD CONSTRAINT gateway_agent_resource_policy_dr_resource_id_base_revision_fkey FOREIGN KEY (resource_id, base_revision) REFERENCES gateway_agent_resource_policy_versions(resource_id, revision);

ALTER TABLE ONLY gateway_agent_resource_policy_drafts
    ADD CONSTRAINT gateway_agent_resource_policy_drafts_resource_id_fkey FOREIGN KEY (resource_id) REFERENCES gateway_agent_resource_policy_current(resource_id);

ALTER TABLE ONLY gateway_agent_resource_policy_emergency_blocks
    ADD CONSTRAINT gateway_agent_resource_policy_eme_operation_id_resource_id_fkey FOREIGN KEY (operation_id, resource_id) REFERENCES gateway_agent_resource_policy_emergencies(id, resource_id);

ALTER TABLE ONLY gateway_agent_resource_policy_emergency_targets
    ADD CONSTRAINT gateway_agent_resource_policy_emerge_task_id_lease_version_fkey FOREIGN KEY (task_id, lease_version) REFERENCES gateway_attempts(task_id, lease_version);

ALTER TABLE ONLY gateway_agent_resource_policy_emergencies
    ADD CONSTRAINT gateway_agent_resource_policy_emergencies_resource_id_fkey FOREIGN KEY (resource_id) REFERENCES gateway_agent_resources(id);

ALTER TABLE ONLY gateway_agent_resource_policy_emergency_blocks
    ADD CONSTRAINT gateway_agent_resource_policy_emergency_blocks_project_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_agent_resource_policy_emergency_targets
    ADD CONSTRAINT gateway_agent_resource_policy_emergency_targets_disable_id_fkey FOREIGN KEY (disable_id) REFERENCES gateway_agent_resource_policy_emergencies(id);

ALTER TABLE ONLY gateway_agent_resource_policy_emergency_targets
    ADD CONSTRAINT gateway_agent_resource_policy_emergency_targets_project_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_agent_resource_policy_emergency_targets
    ADD CONSTRAINT gateway_agent_resource_policy_emergency_targets_task_id_fkey FOREIGN KEY (task_id) REFERENCES gateway_tasks(id);

ALTER TABLE ONLY gateway_agent_resource_policy_operations
    ADD CONSTRAINT gateway_agent_resource_policy_operations_resource_id_fkey FOREIGN KEY (resource_id) REFERENCES gateway_agent_resources(id);

ALTER TABLE ONLY gateway_agent_resource_policy_project_overrides
    ADD CONSTRAINT gateway_agent_resource_policy_project_overrides_project_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_agent_resource_policy_versions
    ADD CONSTRAINT gateway_agent_resource_policy_resource_id_baseline_resourc_fkey FOREIGN KEY (resource_id, baseline_resource_revision) REFERENCES gateway_agent_resource_versions(resource_id, revision);

ALTER TABLE ONLY gateway_agent_resource_policy_selections
    ADD CONSTRAINT gateway_agent_resource_policy_resource_id_policy_revision_fkey1 FOREIGN KEY (resource_id, policy_revision) REFERENCES gateway_agent_resource_policy_versions(resource_id, revision);

ALTER TABLE ONLY gateway_agent_resource_policy_emergencies
    ADD CONSTRAINT gateway_agent_resource_policy_resource_id_policy_revision_fkey2 FOREIGN KEY (resource_id, policy_revision) REFERENCES gateway_agent_resource_policy_versions(resource_id, revision);

ALTER TABLE ONLY gateway_agent_resource_policy_versions
    ADD CONSTRAINT gateway_agent_resource_policy_resource_id_previous_revisio_fkey FOREIGN KEY (resource_id, previous_revision) REFERENCES gateway_agent_resource_policy_versions(resource_id, revision);

ALTER TABLE ONLY gateway_agent_resource_policy_project_overrides
    ADD CONSTRAINT gateway_agent_resource_policy_resource_id_resource_revisio_fkey FOREIGN KEY (resource_id, resource_revision) REFERENCES gateway_agent_resource_versions(resource_id, revision);

ALTER TABLE ONLY gateway_agent_resource_policy_emergency_blocks
    ADD CONSTRAINT gateway_agent_resource_policy_resource_id_restored_by_revi_fkey FOREIGN KEY (resource_id, restored_by_revision) REFERENCES gateway_agent_resource_policy_versions(resource_id, revision);

ALTER TABLE ONLY gateway_agent_resource_policy_selections
    ADD CONSTRAINT gateway_agent_resource_policy_selections_project_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_agent_resource_policy_step_profiles
    ADD CONSTRAINT gateway_agent_resource_policy_step_profiles_project_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_agent_resource_policy_versions
    ADD CONSTRAINT gateway_agent_resource_policy_versions_resource_id_fkey FOREIGN KEY (resource_id) REFERENCES gateway_agent_resources(id);

ALTER TABLE ONLY gateway_agent_resource_redaction_profiles
    ADD CONSTRAINT gateway_agent_resource_redacti_profile_id_profile_revision_fkey FOREIGN KEY (profile_id, profile_revision) REFERENCES gateway_agent_resource_policy_step_profiles(profile_id, profile_revision);

ALTER TABLE ONLY gateway_agent_resource_revocations
    ADD CONSTRAINT gateway_agent_resource_revocations_resource_id_revision_fkey FOREIGN KEY (resource_id, revision) REFERENCES gateway_agent_resource_versions(resource_id, revision);

ALTER TABLE ONLY gateway_agent_resource_step_evidence
    ADD CONSTRAINT gateway_agent_resource_step_ev_profile_id_profile_revision_fkey FOREIGN KEY (profile_id, profile_revision) REFERENCES gateway_agent_resource_redaction_profiles(profile_id, profile_revision);

ALTER TABLE ONLY gateway_agent_resource_step_evidence
    ADD CONSTRAINT gateway_agent_resource_step_evidence_attempt_id_fkey FOREIGN KEY (attempt_id) REFERENCES gateway_agent_resource_verified_results(attempt_id);

ALTER TABLE ONLY gateway_agent_resource_upgrades
    ADD CONSTRAINT gateway_agent_resource_upgrades_resource_id_fkey FOREIGN KEY (resource_id) REFERENCES gateway_agent_resources(id);

ALTER TABLE ONLY gateway_agent_resource_verified_results
    ADD CONSTRAINT gateway_agent_resource_verified_resu_task_id_lease_version_fkey FOREIGN KEY (task_id, lease_version) REFERENCES gateway_attempts(task_id, lease_version);

ALTER TABLE ONLY gateway_agent_resource_verified_results
    ADD CONSTRAINT gateway_agent_resource_verified_results_attempt_id_fkey FOREIGN KEY (attempt_id) REFERENCES gateway_attempts(id);

ALTER TABLE ONLY gateway_agent_resource_versions
    ADD CONSTRAINT gateway_agent_resource_versio_resource_id_previous_revisio_fkey FOREIGN KEY (resource_id, previous_revision) REFERENCES gateway_agent_resource_versions(resource_id, revision);

ALTER TABLE ONLY gateway_agent_resource_version_attachments
    ADD CONSTRAINT gateway_agent_resource_version_attach_resource_id_revision_fkey FOREIGN KEY (resource_id, revision) REFERENCES gateway_agent_resource_versions(resource_id, revision);

ALTER TABLE ONLY gateway_agent_resource_version_attachments
    ADD CONSTRAINT gateway_agent_resource_version_attachments_sha256_fkey FOREIGN KEY (sha256) REFERENCES gateway_agent_resource_blobs(sha256);

ALTER TABLE ONLY gateway_agent_resource_versions
    ADD CONSTRAINT gateway_agent_resource_versions_resource_id_fkey FOREIGN KEY (resource_id) REFERENCES gateway_agent_resources(id);

ALTER TABLE ONLY gateway_agent_resources
    ADD CONSTRAINT gateway_agent_resources_id_latest_revision_fkey FOREIGN KEY (id, latest_revision) REFERENCES gateway_agent_resource_versions(resource_id, revision);

ALTER TABLE ONLY gateway_agent_resources
    ADD CONSTRAINT gateway_agent_resources_project_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_task_agent_resource_pins
    ADD CONSTRAINT gateway_task_agent_resource_pins_task_id_fkey FOREIGN KEY (task_id) REFERENCES gateway_tasks(id) ON DELETE CASCADE;

CREATE TRIGGER gateway_agent_resource_policy_overrides_immutable BEFORE INSERT OR DELETE OR UPDATE ON gateway_agent_resource_policy_project_overrides FOR EACH ROW EXECUTE FUNCTION gateway_seal_agent_resource_policy_version();

CREATE TRIGGER gateway_agent_resource_policy_step_profiles_immutable BEFORE DELETE OR UPDATE ON gateway_agent_resource_policy_step_profiles FOR EACH ROW EXECUTE FUNCTION gateway_keep_agent_resource_policy_step_profile();

CREATE TRIGGER gateway_agent_resource_policy_versions_immutable BEFORE INSERT OR DELETE OR UPDATE ON gateway_agent_resource_policy_versions FOR EACH ROW EXECUTE FUNCTION gateway_seal_agent_resource_policy_version();

CREATE TRIGGER gateway_agent_resource_versions_immutable BEFORE DELETE OR UPDATE ON gateway_agent_resource_versions FOR EACH ROW EXECUTE FUNCTION gateway_keep_agent_resource_version();

CREATE TRIGGER gateway_keep_redaction_profile BEFORE DELETE OR UPDATE ON gateway_agent_resource_redaction_profiles FOR EACH ROW EXECUTE FUNCTION gateway_keep_redaction_profile();

CREATE TRIGGER gateway_lock_redaction_profile_approval BEFORE INSERT OR DELETE OR UPDATE OR TRUNCATE ON gateway_agent_resource_policy_step_profiles FOR EACH STATEMENT EXECUTE FUNCTION gateway_lock_redaction_profile_approval();

CREATE TRIGGER gateway_lock_redaction_profile_install BEFORE INSERT OR TRUNCATE ON gateway_agent_resource_redaction_profiles FOR EACH STATEMENT EXECUTE FUNCTION gateway_lock_redaction_profile_approval();


-- section: tasks/links

ALTER TABLE ONLY gateway_attempts
    ADD CONSTRAINT gateway_attempts_node_id_claim_id_fkey FOREIGN KEY (node_id, claim_id) REFERENCES gateway_claim_requests(node_id, request_id);

ALTER TABLE ONLY gateway_attempts
    ADD CONSTRAINT gateway_attempts_node_id_fkey FOREIGN KEY (node_id) REFERENCES gateway_nodes(id);

ALTER TABLE ONLY gateway_attempts
    ADD CONSTRAINT gateway_attempts_task_id_fkey FOREIGN KEY (task_id) REFERENCES gateway_tasks(id);

ALTER TABLE ONLY gateway_claim_requests
    ADD CONSTRAINT gateway_claim_requests_node_id_fkey FOREIGN KEY (node_id) REFERENCES gateway_nodes(id);

ALTER TABLE ONLY gateway_resource_leases
    ADD CONSTRAINT gateway_resource_leases_key_id_fkey FOREIGN KEY (key_id) REFERENCES gateway_keys(id);

ALTER TABLE ONLY gateway_resource_leases
    ADD CONSTRAINT gateway_resource_leases_node_id_fkey FOREIGN KEY (node_id) REFERENCES gateway_nodes(id);

ALTER TABLE ONLY gateway_resource_leases
    ADD CONSTRAINT gateway_resource_leases_project_id_workspace_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_resumes
    ADD CONSTRAINT gateway_resumes_task_id_fkey FOREIGN KEY (task_id) REFERENCES gateway_tasks(id);

ALTER TABLE ONLY gateway_tasks
    ADD CONSTRAINT gateway_tasks_attempt_id_fkey FOREIGN KEY (attempt_id) REFERENCES gateway_attempts(id);

ALTER TABLE ONLY gateway_tasks
    ADD CONSTRAINT gateway_tasks_key_id_fkey FOREIGN KEY (key_id) REFERENCES gateway_keys(id);

ALTER TABLE ONLY gateway_tasks
    ADD CONSTRAINT gateway_tasks_project_id_policy_version_fkey FOREIGN KEY (workspace_id, project_id, policy_version) REFERENCES gateway_policy_versions(workspace_id, project_id, version);

ALTER TABLE ONLY gateway_tasks
    ADD CONSTRAINT gateway_tasks_project_id_workspace_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_tool_grants
    ADD CONSTRAINT gateway_tool_grants_attempt_id_fkey FOREIGN KEY (attempt_id) REFERENCES gateway_attempts(id);

ALTER TABLE ONLY gateway_dispatch_attempts
    ADD CONSTRAINT gateway_dispatch_attempts_attempt_id_fkey FOREIGN KEY (attempt_id) REFERENCES gateway_attempts(id);

ALTER TABLE ONLY gateway_dispatch_attempts
    ADD CONSTRAINT gateway_dispatch_attempts_task_id_fkey FOREIGN KEY (task_id) REFERENCES gateway_dispatches(task_id);

ALTER TABLE ONLY gateway_dispatches
    ADD CONSTRAINT gateway_dispatches_task_id_fkey FOREIGN KEY (task_id) REFERENCES gateway_tasks(id);

ALTER TABLE ONLY gateway_dispatches
    ADD CONSTRAINT gateway_dispatches_workspace_id_project_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_dispatch_round_robin
    ADD CONSTRAINT gateway_dispatch_round_robin_workspace_id_project_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_workflow_reports
    ADD CONSTRAINT gateway_workflow_reports_run_id_fkey FOREIGN KEY (run_id) REFERENCES gateway_workflow_runs(id);

ALTER TABLE ONLY gateway_workflow_runs
    ADD CONSTRAINT gateway_workflow_runs_parent_task_id_fkey FOREIGN KEY (parent_task_id) REFERENCES gateway_tasks(id);

ALTER TABLE ONLY gateway_workflow_runs
    ADD CONSTRAINT gateway_workflow_runs_project_id_workspace_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_workflow_steps
    ADD CONSTRAINT gateway_workflow_steps_run_id_fkey FOREIGN KEY (run_id) REFERENCES gateway_workflow_runs(id);

ALTER TABLE ONLY gateway_workflow_steps
    ADD CONSTRAINT gateway_workflow_steps_task_id_fkey FOREIGN KEY (task_id) REFERENCES gateway_tasks(id);

CREATE TRIGGER gateway_external_attempt_cost_key BEFORE INSERT ON gateway_attempts FOR EACH ROW WHEN ((new.model_route = 'external'::text)) EXECUTE FUNCTION gateway_capture_task_cost_key();

CREATE TRIGGER gateway_task_agent_resource_index AFTER INSERT ON gateway_tasks FOR EACH ROW WHEN ((new.agent_snapshot IS NOT NULL)) EXECUTE FUNCTION gateway_index_task_agent_resources();

CREATE TRIGGER gateway_dispatch_payload_retention AFTER UPDATE OF payload_purged_at ON gateway_tasks FOR EACH ROW WHEN (((old.payload_purged_at IS NULL) AND (new.payload_purged_at IS NOT NULL))) EXECUTE FUNCTION gateway_purge_dispatch_payload();


-- section: models/links

ALTER TABLE ONLY gateway_task_model_bindings
    ADD CONSTRAINT gateway_task_model_bindings_task_id_fkey FOREIGN KEY (task_id) REFERENCES gateway_tasks(id) ON DELETE CASCADE;

ALTER TABLE ONLY gateway_task_model_bindings
    ADD CONSTRAINT gateway_task_model_bindings_provider_model_fkey FOREIGN KEY (provider_id, model_id) REFERENCES gateway_provider_models(provider_id, model_id);

ALTER TABLE ONLY gateway_model_calls
    ADD CONSTRAINT gateway_model_calls_attempt_id_fkey FOREIGN KEY (attempt_id) REFERENCES gateway_attempts(id);

ALTER TABLE ONLY gateway_model_circuits
    ADD CONSTRAINT gateway_model_circuits_project_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_model_circuits
    ADD CONSTRAINT gateway_model_circuits_provider_model_fkey FOREIGN KEY (provider_id, model_id) REFERENCES gateway_provider_models(provider_id, model_id);

ALTER TABLE ONLY gateway_model_ledger
    ADD CONSTRAINT gateway_model_ledger_attempt_id_request_id_fkey FOREIGN KEY (attempt_id, request_id) REFERENCES gateway_model_calls(attempt_id, request_id);

ALTER TABLE ONLY gateway_model_ledger
    ADD CONSTRAINT gateway_model_ledger_project_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_model_ledger
    ADD CONSTRAINT gateway_model_ledger_provider_model_fkey FOREIGN KEY (provider_id, model_id) REFERENCES gateway_provider_models(provider_id, model_id);

ALTER TABLE ONLY gateway_model_prices
    ADD CONSTRAINT gateway_model_prices_provider_model_fkey FOREIGN KEY (provider_id, model_id) REFERENCES gateway_provider_models(provider_id, model_id);

ALTER TABLE ONLY gateway_model_provider_calls
    ADD CONSTRAINT gateway_model_provider_calls_provider_id_fkey FOREIGN KEY (provider_id) REFERENCES gateway_providers(id);

ALTER TABLE ONLY gateway_model_provider_sessions
    ADD CONSTRAINT gateway_model_provider_sessions_credential_id_fkey FOREIGN KEY (credential_id) REFERENCES gateway_provider_credentials(credential_id);

ALTER TABLE ONLY gateway_model_provider_sessions
    ADD CONSTRAINT gateway_model_provider_sessions_provider_id_fkey FOREIGN KEY (provider_id) REFERENCES gateway_providers(id);

ALTER TABLE ONLY gateway_provider_credentials
    ADD CONSTRAINT gateway_provider_credentials_provider_id_fkey FOREIGN KEY (provider_id) REFERENCES gateway_providers(id);

ALTER TABLE ONLY gateway_task_charges
    ADD CONSTRAINT gateway_task_charges_task_id_fkey FOREIGN KEY (task_id) REFERENCES gateway_tasks(id);

ALTER TABLE ONLY gateway_provider_grants
    ADD CONSTRAINT gateway_provider_grants_provider_id_fkey FOREIGN KEY (provider_id) REFERENCES gateway_providers(id);

ALTER TABLE ONLY gateway_provider_grants
    ADD CONSTRAINT gateway_provider_grants_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES gateway_workspaces(id);

ALTER TABLE ONLY gateway_provider_models
    ADD CONSTRAINT gateway_provider_models_provider_id_fkey FOREIGN KEY (provider_id) REFERENCES gateway_providers(id);

CREATE TRIGGER gateway_check_model_reservation_alert AFTER INSERT ON gateway_model_ledger FOR EACH ROW WHEN ((new.currency IS NOT NULL)) EXECUTE FUNCTION gateway_check_model_cost_alert();

CREATE TRIGGER gateway_check_model_settlement_alert AFTER UPDATE OF estimated_cost_micros ON gateway_model_ledger FOR EACH ROW WHEN (((new.estimated_cost_micros IS NOT NULL) AND (old.estimated_cost_micros IS DISTINCT FROM new.estimated_cost_micros))) EXECUTE FUNCTION gateway_check_model_cost_alert();

CREATE TRIGGER gateway_check_task_charge_alert AFTER INSERT ON gateway_task_charges FOR EACH ROW WHEN (((new.key_id IS NOT NULL) AND (new.key_lineage_id IS NOT NULL) AND (new.amount_minor > 0))) EXECUTE FUNCTION gateway_check_task_charge_alert();

CREATE TRIGGER gateway_model_ledger_key BEFORE INSERT ON gateway_model_ledger FOR EACH ROW EXECUTE FUNCTION gateway_capture_model_cost_key();

CREATE TRIGGER gateway_model_ledger_snapshot_immutable BEFORE UPDATE OF attempt_id, request_id, route_attempt, route_key, workspace_id, project_id, provider_id, model_id, model_version, model_route, reserved_at, period_start, period_end, currency, price_snapshot, reserved_cost_micros ON gateway_model_ledger FOR EACH ROW EXECUTE FUNCTION gateway_reject_accounting_snapshot_update();

CREATE TRIGGER gateway_model_prices_immutable BEFORE UPDATE ON gateway_model_prices FOR EACH ROW EXECUTE FUNCTION gateway_reject_accounting_snapshot_update();

CREATE TRIGGER gateway_model_receipt_key BEFORE INSERT ON gateway_model_calls FOR EACH ROW EXECUTE FUNCTION gateway_capture_model_cost_key();

CREATE TRIGGER gateway_model_route_binding_immutable BEFORE UPDATE OF route_deadline, route_binding_sha256 ON gateway_model_ledger FOR EACH ROW EXECUTE FUNCTION gateway_reject_accounting_snapshot_update();

CREATE TRIGGER gateway_task_charge_key BEFORE INSERT ON gateway_task_charges FOR EACH ROW EXECUTE FUNCTION gateway_capture_task_cost_key();

CREATE VIEW gateway_provider_availability AS
 SELECT id AS provider_id,
    available_until
   FROM gateway_providers
  WHERE (enabled AND ((credential IS NOT NULL) OR (connection_mode = 'outbound'::text)) AND catalog_verified AND ((kind = 'openai_compatible'::text) OR ((sync_status = 'succeeded'::text) AND (available_until IS NOT NULL))));

CREATE VIEW gateway_provider_eligible_models AS
 SELECT g.workspace_id,
    m.provider_id,
    m.model_id,
    a.available_until
   FROM ((gateway_provider_grants g
     JOIN gateway_provider_availability a USING (provider_id))
     JOIN gateway_provider_models m USING (provider_id))
  WHERE (g.enabled AND m.enabled AND m.present AND 'gateway'=ANY(m.routes));


-- section: agents/links

ALTER TABLE ONLY gateway_company_agents
    ADD CONSTRAINT gateway_company_agents_provider_model_fkey
        FOREIGN KEY (provider_id, model_id) REFERENCES gateway_provider_models(provider_id, model_id);

ALTER TABLE ONLY gateway_evaluation_model_calls
    ADD CONSTRAINT gateway_evaluation_model_calls_run_id_case_id_side_fkey FOREIGN KEY (run_id, case_id, side) REFERENCES gateway_evaluation_results(run_id, case_id, side);

ALTER TABLE ONLY gateway_evaluation_results
    ADD CONSTRAINT gateway_evaluation_results_run_id_fkey FOREIGN KEY (run_id) REFERENCES gateway_evaluation_runs(id);

ALTER TABLE ONLY gateway_evaluation_runs
    ADD CONSTRAINT gateway_evaluation_runs_project_id_workspace_id_agent_id_s_fkey FOREIGN KEY (project_id, workspace_id, agent_id, suite_revision) REFERENCES gateway_evaluation_suites(project_id, workspace_id, agent_id, revision);

ALTER TABLE ONLY gateway_evaluation_suites
    ADD CONSTRAINT gateway_evaluation_suites_agent_id_fkey FOREIGN KEY (agent_id) REFERENCES gateway_company_agents(id);

ALTER TABLE ONLY gateway_evaluation_suites
    ADD CONSTRAINT gateway_evaluation_suites_project_id_workspace_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_release_catalog_scopes
    ADD CONSTRAINT gateway_release_catalog_scopes_agent_id_fkey FOREIGN KEY (agent_id) REFERENCES gateway_company_agents(id);

ALTER TABLE ONLY gateway_release_catalog_scopes
    ADD CONSTRAINT gateway_release_catalog_scopes_workspace_id_project_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_release_drafts
    ADD CONSTRAINT gateway_release_drafts_workspace_id_project_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_release_governance
    ADD CONSTRAINT gateway_release_governance_workspace_id_project_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_release_reviews
    ADD CONSTRAINT gateway_release_reviews_draft_id_fkey FOREIGN KEY (draft_id) REFERENCES gateway_release_drafts(id) ON DELETE CASCADE;

ALTER TABLE ONLY gateway_release_revisions
    ADD CONSTRAINT gateway_release_revisions_workspace_id_project_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_rehearsal_round_robin
    ADD CONSTRAINT gateway_rehearsal_round__workspace_id_project_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_rehearsal_runs
    ADD CONSTRAINT gateway_rehearsal_runs_workspace_id_project_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_project_agents
    ADD CONSTRAINT gateway_project_agents_catalog_binding_fkey
        FOREIGN KEY (agent_id, provider_id, model_id) REFERENCES gateway_company_agents(id, provider_id, model_id)
        DEFERRABLE INITIALLY DEFERRED;

ALTER TABLE ONLY gateway_project_agents
    ADD CONSTRAINT gateway_project_agents_project_id_workspace_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

CREATE TRIGGER gateway_company_agent_release AFTER INSERT OR DELETE OR UPDATE ON gateway_company_agents FOR EACH ROW EXECUTE FUNCTION gateway_track_release();

CREATE TRIGGER gateway_release_link_catalog AFTER INSERT ON gateway_release_revisions FOR EACH ROW EXECUTE FUNCTION gateway_link_catalog_revision();

CREATE TRIGGER gateway_release_preserve_direct_write_agent_lifecycle BEFORE INSERT ON gateway_release_revisions FOR EACH ROW WHEN (((new.workspace_id IS NULL) AND (new.project_id IS NULL) AND (new.draft_id = ''::text))) EXECUTE FUNCTION gateway_preserve_direct_write_agent_lifecycle();

CREATE TRIGGER gateway_project_agent_release AFTER INSERT OR DELETE OR UPDATE ON gateway_project_agents FOR EACH ROW EXECUTE FUNCTION gateway_track_release();

CREATE VIEW gateway_publication_live_resource_settings AS
 WITH current_publications AS (
         SELECT DISTINCT ON (gateway_release_revisions.workspace_id, gateway_release_revisions.project_id) gateway_release_revisions.project_id,
            gateway_release_revisions.workspace_id,
            gateway_release_revisions.settings
           FROM gateway_release_revisions
          WHERE (gateway_release_revisions.agent_id = '@workbench-publication'::text)
          ORDER BY gateway_release_revisions.workspace_id, gateway_release_revisions.project_id, gateway_release_revisions.revision DESC
        ), candidates AS (
         SELECT current_publications.project_id,
            current_publications.workspace_id,
            current_publications.settings
           FROM current_publications
        UNION ALL
         SELECT gateway_release_drafts.project_id,
            gateway_release_drafts.workspace_id,
            gateway_release_drafts.settings
           FROM gateway_release_drafts
          WHERE ((gateway_release_drafts.agent_id = '@workbench-publication'::text) AND (gateway_release_drafts.published_revision = 0))
        ), agents AS (
         SELECT c.project_id,
            c.workspace_id,
            pin.key AS agent_id,
            pin.value
           FROM (candidates c
             CROSS JOIN LATERAL jsonb_each((c.settings -> 'agents'::text)) pin(key, value))
        )
 SELECT current_publications.settings
   FROM current_publications
UNION ALL
 SELECT r.settings
   FROM (agents a
     JOIN gateway_release_revisions r ON (((r.agent_id = a.agent_id) AND (((r.workspace_id IS NULL) AND (r.project_id IS NULL) AND (r.revision = ((a.value ->> 'company_revision'::text))::bigint)) OR ((r.workspace_id = a.workspace_id) AND (r.project_id = a.project_id) AND (r.revision = ((a.value ->> 'assignment_revision'::text))::bigint))))));

-- section: nodes/links

ALTER TABLE ONLY gateway_node_credentials
    ADD CONSTRAINT gateway_node_credentials_node_id_fkey FOREIGN KEY (node_id) REFERENCES gateway_nodes(id);

ALTER TABLE ONLY gateway_node_sessions
    ADD CONSTRAINT gateway_node_sessions_node_id_fkey FOREIGN KEY (node_id) REFERENCES gateway_nodes(id) ON DELETE CASCADE;

CREATE TRIGGER gateway_nodes_import_credential AFTER INSERT ON gateway_nodes FOR EACH ROW EXECUTE FUNCTION gateway_import_node_credential();

CREATE VIEW gateway_pool_occupancy AS
 SELECT pool_id,
    count(*) AS occupied_slots
   FROM ( SELECT gateway_attempts.pool_id
           FROM gateway_attempts
          WHERE (gateway_attempts.reclaimed_at IS NULL)
        UNION ALL
         SELECT gateway_resource_leases.pool_id
           FROM gateway_resource_leases
          WHERE (gateway_resource_leases.status = ANY (ARRAY['active'::text, 'cancelling'::text]))) reservations
  GROUP BY pool_id;


-- section: rudy/links

ALTER TABLE ONLY gateway_rudy_chat_content
    ADD CONSTRAINT gateway_rudy_chat_content_work_id_fkey FOREIGN KEY (work_id) REFERENCES gateway_rudy_chat_turns(id);

ALTER TABLE ONLY gateway_rudy_chat_turns
    ADD CONSTRAINT gateway_rudy_chat_turns_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES gateway_workspaces(id);

ALTER TABLE ONLY gateway_rudy_chat_turns
    ADD CONSTRAINT gateway_rudy_chat_turns_project_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_rudy_conversations
    ADD CONSTRAINT gateway_rudy_conversations_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES gateway_workspaces(id);

ALTER TABLE ONLY gateway_rudy_conversations
    ADD CONSTRAINT gateway_rudy_conversations_project_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_rudy_exchanges
    ADD CONSTRAINT gateway_rudy_exchanges_conversation_id_fkey FOREIGN KEY (conversation_id) REFERENCES gateway_rudy_conversations(id) ON DELETE CASCADE;

ALTER TABLE ONLY gateway_rudy_gateway_draft
    ADD CONSTRAINT gateway_rudy_gateway_draft_activation_work_id_fkey FOREIGN KEY (activation_work_id) REFERENCES gateway_rudy_gateway_verifications(id);

ALTER TABLE ONLY gateway_rudy_handoffs
    ADD CONSTRAINT gateway_rudy_handoffs_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES gateway_workspaces(id);

ALTER TABLE ONLY gateway_rudy_handoffs
    ADD CONSTRAINT gateway_rudy_handoffs_project_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_rudy_resource_plans
    ADD CONSTRAINT gateway_rudy_resource_plans_resource_id_fkey FOREIGN KEY (resource_id) REFERENCES gateway_agent_resources(id);

ALTER TABLE ONLY gateway_rudy_sandbox_calls
    ADD CONSTRAINT gateway_rudy_sandbox_calls_run_id_fkey FOREIGN KEY (run_id) REFERENCES gateway_rudy_sandbox_runs(id);

ALTER TABLE ONLY gateway_rudy_sandbox_runs
    ADD CONSTRAINT gateway_rudy_sandbox_runs_project_id_workspace_id_fkey FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects(workspace_id, id);

ALTER TABLE ONLY gateway_rudy_sandbox_runs
    ADD CONSTRAINT gateway_rudy_sandbox_runs_resource_id_fkey FOREIGN KEY (resource_id) REFERENCES gateway_agent_resources(id);

ALTER TABLE ONLY gateway_rudy_sandbox_tickets
    ADD CONSTRAINT gateway_rudy_sandbox_tickets_run_id_fkey FOREIGN KEY (run_id) REFERENCES gateway_rudy_sandbox_runs(id);

CREATE TRIGGER gateway_check_sandbox_budget_alert AFTER UPDATE OF reserved_at, exposure_micros ON gateway_rudy_sandbox_runs FOR EACH ROW WHEN (((new.reserved_at IS NOT NULL) AND (new.currency IS NOT NULL) AND ((old.reserved_at IS NULL) OR (new.exposure_micros > old.exposure_micros)))) EXECUTE FUNCTION gateway_check_sandbox_budget_alert();


-- section: audit_events/links

ALTER TABLE ONLY gateway_event_deliveries
    ADD CONSTRAINT gateway_event_deliveries_event_id_fkey FOREIGN KEY (event_id) REFERENCES gateway_event_outbox(id);

ALTER TABLE ONLY gateway_event_deliveries
    ADD CONSTRAINT gateway_event_deliveries_subscription_id_fkey FOREIGN KEY (subscription_id) REFERENCES gateway_event_subscriptions(id);

ALTER TABLE ONLY gateway_event_subscription_secrets
    ADD CONSTRAINT gateway_event_subscription_secrets_subscription_id_fkey FOREIGN KEY (subscription_id) REFERENCES gateway_event_subscriptions(id);

CREATE VIEW gateway_diagnostic_events AS
 SELECT a.id,
    a.event_id,
    a.at,
    projected.canonical_action AS action,
        CASE
            WHEN (projected.canonical_reason = ANY (ARRAY['policy_denied'::text, 'policy_revoked'::text, 'forbidden'::text, 'unauthenticated'::text, 'not_found'::text])) THEN 'denied'::text
            WHEN (projected.canonical_reason = ANY (ARRAY['model_not_ready'::text, 'no_eligible_node'::text, 'capacity_exhausted'::text, 'project_concurrency_exhausted'::text, 'model_budget_exhausted'::text, 'model_request_pending'::text, 'lease_expired'::text, 'stale_lease'::text, 'version_conflict'::text, 'idempotency_conflict'::text, 'invalid_state'::text, 'already_exists'::text, 'resource_archived'::text, 'resource_revoked'::text, 'agent_resources_not_ready'::text, 'resource_digest_mismatch'::text])) THEN 'blocked'::text
            WHEN (projected.canonical_reason = ANY (ARRAY['failed'::text, 'execution_failed'::text, 'model_provider_failed'::text, 'invalid_request'::text, 'resource_content_too_large'::text, 'internal_error'::text])) THEN 'failed'::text
            WHEN (projected.canonical_reason = 'unknown'::text) THEN 'unknown'::text
            ELSE 'ok'::text
        END AS outcome,
    projected.canonical_reason AS reason_code,
    a.project_id,
    a.workspace_id,
    a.actor_kind,
    a.actor_id,
    a.actor_role,
    a.agent_id,
    a.task_id,
    a.attempt_id,
    a.node_id,
    a.tool_id,
    a.request_id,
    a.credential_id,
    a.model_id,
    a.model_route,
    a.policy_version,
    a.decision_policy_version,
    a.agent_revision,
    a.assignment_revision,
    a.model_version,
    a.lease_version,
    a.draft_id,
    a.draft_version,
    a.change_reason_code,
    a.revision,
    a.previous_revision,
    a.restored_from_revision,
    a.duration_ms,
    a.retention_class,
    a.batch_id,
    a.cutoff_at,
    a.window_start_at,
    a.purged_count,
    a.audit_retained,
    a.export_retained,
    a.resource_id
   FROM (gateway_audit a
     CROSS JOIN LATERAL ( SELECT
                CASE a.action
                    WHEN 'session.login'::text THEN 'auth.login'::text
                    WHEN 'key.rotate'::text THEN 'credential.rotate'::text
                    WHEN 'key.revoke'::text THEN 'credential.revoke'::text
                    WHEN 'task.cancel'::text THEN 'task.stop'::text
                    ELSE a.action
                END AS canonical_action,
                CASE
                    WHEN (a.reason_code <> ''::text) THEN a.reason_code
                    WHEN (a.outcome = 'ok'::text) THEN
                    CASE a.action
                        WHEN 'task.create'::text THEN 'accepted'::text
                        WHEN 'task.resume'::text THEN 'accepted'::text
                        WHEN 'task.cancel'::text THEN 'cancelled'::text
                        WHEN 'attempt.claim'::text THEN 'claimed'::text
                        WHEN 'session.login'::text THEN 'authenticated'::text
                        WHEN 'auth.login'::text THEN 'authenticated'::text
                        WHEN 'key.rotate'::text THEN 'rotated'::text
                        WHEN 'key.revoke'::text THEN 'revoked'::text
                        WHEN 'tool.grant'::text THEN 'policy_allowed'::text
                        WHEN 'tool.consume'::text THEN 'policy_allowed'::text
                        ELSE 'ok'::text
                    END
                    WHEN (a.outcome = 'waiting_input'::text) THEN 'input_required'::text
                    WHEN ((a.outcome = 'failed'::text) AND (a.action = 'attempt.finish'::text)) THEN 'execution_failed'::text
                    WHEN (a.outcome = ANY (ARRAY['accepted'::text, 'claimed'::text, 'succeeded'::text, 'execution_failed'::text, 'cancelled'::text, 'policy_allowed'::text, 'reserved'::text, 'pending'::text, 'failed'::text, 'unknown'::text, 'policy_revoked'::text, 'lease_expired'::text, 'expired'::text, 'policy_denied'::text, 'model_not_ready'::text, 'no_eligible_node'::text, 'capacity_exhausted'::text, 'project_concurrency_exhausted'::text, 'model_budget_exhausted'::text, 'model_provider_failed'::text, 'model_request_pending'::text, 'stale_lease'::text, 'forbidden'::text, 'unauthenticated'::text, 'not_found'::text, 'invalid_request'::text, 'idempotency_conflict'::text, 'invalid_state'::text, 'version_conflict'::text, 'already_exists'::text, 'internal_error'::text, 'resource_archived'::text, 'resource_revoked'::text, 'resource_content_too_large'::text, 'resource_digest_mismatch'::text])) THEN a.outcome
                    ELSE 'unknown'::text
                END AS canonical_reason) projected);
