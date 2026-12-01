CREATE TABLE gateway_agent_resource_policy_versions (
    resource_id text NOT NULL REFERENCES gateway_agent_resources(id),
    revision bigint NOT NULL CHECK (revision > 0),
    previous_revision bigint,
    draft_version bigint NOT NULL CHECK (draft_version > 0),
    baseline jsonb NOT NULL CHECK (jsonb_typeof(baseline) = 'object'),
    baseline_state text GENERATED ALWAYS AS (baseline->>'state') STORED NOT NULL
        CHECK (baseline_state IN ('blocked', 'optional', 'default_on', 'required')),
    baseline_resource_revision bigint GENERATED ALWAYS AS ((baseline->>'resource_revision')::bigint) STORED,
    author jsonb NOT NULL,
    published_by jsonb NOT NULL,
    published_at timestamptz NOT NULL,
    reason text NOT NULL,
    clear_emergency_disable_ids text[] NOT NULL,
    preflight jsonb NOT NULL,
    review jsonb NOT NULL,
    PRIMARY KEY (resource_id, revision),
    UNIQUE (resource_id, draft_version),
    FOREIGN KEY (resource_id, previous_revision) REFERENCES gateway_agent_resource_policy_versions(resource_id, revision),
    FOREIGN KEY (resource_id, baseline_resource_revision) REFERENCES gateway_agent_resource_versions(resource_id, revision),
    CHECK (revision = COALESCE(previous_revision, 0) + 1),
    CHECK (CASE WHEN baseline_state = 'blocked' THEN baseline = '{"state":"blocked"}'::jsonb
        ELSE COALESCE(baseline_resource_revision, 0) > 0 END)
);

CREATE TABLE gateway_agent_resource_policy_project_overrides (
    resource_id text NOT NULL,
    policy_revision bigint NOT NULL,
    project_id text NOT NULL REFERENCES gateway_projects(id),
    rule jsonb NOT NULL CHECK (jsonb_typeof(rule) = 'object'),
    state text GENERATED ALWAYS AS (rule->>'state') STORED NOT NULL
        CHECK (state IN ('blocked', 'optional', 'default_on', 'required')),
    resource_revision bigint GENERATED ALWAYS AS ((rule->>'resource_revision')::bigint) STORED,
    PRIMARY KEY (resource_id, policy_revision, project_id),
    FOREIGN KEY (resource_id, policy_revision) REFERENCES gateway_agent_resource_policy_versions(resource_id, revision)
        DEFERRABLE INITIALLY DEFERRED,
    FOREIGN KEY (resource_id, resource_revision) REFERENCES gateway_agent_resource_versions(resource_id, revision),
    CHECK (CASE WHEN state = 'blocked' THEN rule = '{"state":"blocked"}'::jsonb ELSE COALESCE(resource_revision, 0) > 0 END)
);
CREATE INDEX gateway_agent_resource_policy_overrides_project
    ON gateway_agent_resource_policy_project_overrides(project_id, resource_id, policy_revision);

-- An override can only be added before the corresponding version is inserted.
-- The resource row lock also serializes these writes for direct SQL clients.
CREATE FUNCTION gateway_seal_agent_resource_policy_version() RETURNS trigger
LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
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
CREATE TRIGGER gateway_agent_resource_policy_versions_immutable
    BEFORE INSERT OR UPDATE OR DELETE ON gateway_agent_resource_policy_versions
    FOR EACH ROW EXECUTE FUNCTION gateway_seal_agent_resource_policy_version();
CREATE TRIGGER gateway_agent_resource_policy_overrides_immutable
    BEFORE INSERT OR UPDATE OR DELETE ON gateway_agent_resource_policy_project_overrides
    FOR EACH ROW EXECUTE FUNCTION gateway_seal_agent_resource_policy_version();

CREATE TABLE gateway_agent_resource_policy_current (
    resource_id text PRIMARY KEY REFERENCES gateway_agent_resources(id),
    revision bigint,
    draft_version bigint NOT NULL DEFAULT 0 CHECK (draft_version >= 0),
    legacy_resource boolean NOT NULL DEFAULT false,
    FOREIGN KEY (resource_id, revision) REFERENCES gateway_agent_resource_policy_versions(resource_id, revision)
);
INSERT INTO gateway_agent_resource_policy_current (resource_id, legacy_resource)
    SELECT id, true FROM gateway_agent_resources WHERE project_id IS NULL;

CREATE TABLE gateway_agent_resource_policy_drafts (
    resource_id text PRIMARY KEY REFERENCES gateway_agent_resource_policy_current(resource_id),
    base_revision bigint,
    candidate jsonb NOT NULL CHECK (jsonb_typeof(candidate) = 'object'),
    author jsonb NOT NULL,
    author_authority jsonb NOT NULL,
    editor_ids text[] NOT NULL,
    updated_at timestamptz NOT NULL,
    reason text NOT NULL,
    preflight jsonb,
    impacts jsonb,
    review jsonb,
    review_authority jsonb,
    FOREIGN KEY (resource_id, base_revision) REFERENCES gateway_agent_resource_policy_versions(resource_id, revision),
    CHECK ((preflight IS NULL) = (impacts IS NULL)),
    CHECK ((review IS NULL) = (review_authority IS NULL)),
    CHECK (review IS NULL OR preflight IS NOT NULL)
);

CREATE TABLE gateway_agent_resource_policy_selections (
    project_id text NOT NULL REFERENCES gateway_projects(id),
    resource_id text NOT NULL,
    policy_revision bigint NOT NULL,
    selection_version bigint NOT NULL CHECK (selection_version > 0),
    selection text NOT NULL CHECK (selection IN ('inherit', 'on', 'off')),
    actor jsonb NOT NULL,
    reason text NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (project_id, resource_id),
    FOREIGN KEY (resource_id, policy_revision) REFERENCES gateway_agent_resource_policy_versions(resource_id, revision)
);
CREATE INDEX gateway_agent_resource_policy_selections_resource ON gateway_agent_resource_policy_selections(resource_id, project_id);

CREATE TABLE gateway_agent_resource_policy_project_modes (
    project_id text PRIMARY KEY REFERENCES gateway_projects(id),
    mode text NOT NULL CHECK (mode IN ('legacy', 'shadow', 'enforced')),
    version bigint NOT NULL CHECK (version > 0),
    actor jsonb NOT NULL,
    reason text NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE TABLE gateway_agent_resource_policy_emergencies (
    id text PRIMARY KEY,
    resource_id text NOT NULL REFERENCES gateway_agent_resources(id),
    policy_revision bigint,
    actor jsonb NOT NULL,
    reason text NOT NULL,
    created_at timestamptz NOT NULL,
    UNIQUE (id, resource_id),
    FOREIGN KEY (resource_id, policy_revision) REFERENCES gateway_agent_resource_policy_versions(resource_id, revision)
);

CREATE TABLE gateway_agent_resource_policy_emergency_blocks (
    operation_id text NOT NULL,
    resource_id text NOT NULL,
    project_id text REFERENCES gateway_projects(id),
    restored_by_revision bigint,
    FOREIGN KEY (operation_id, resource_id) REFERENCES gateway_agent_resource_policy_emergencies(id, resource_id),
    FOREIGN KEY (resource_id, restored_by_revision) REFERENCES gateway_agent_resource_policy_versions(resource_id, revision)
);
CREATE UNIQUE INDEX gateway_agent_resource_policy_emergency_blocks_target
    ON gateway_agent_resource_policy_emergency_blocks(operation_id, COALESCE(project_id, ''));
CREATE INDEX gateway_agent_resource_policy_emergency_blocks_resource
    ON gateway_agent_resource_policy_emergency_blocks(resource_id, project_id, restored_by_revision);

CREATE TABLE gateway_agent_resource_policy_emergency_targets (
    disable_id text NOT NULL REFERENCES gateway_agent_resource_policy_emergencies(id),
    project_id text NOT NULL REFERENCES gateway_projects(id),
    task_id text NOT NULL REFERENCES gateway_tasks(id),
    attempt_id text NOT NULL DEFAULT '',
    lease_version bigint CHECK (lease_version > 0),
    state text NOT NULL CHECK (state IN ('claim_blocked', 'cancel_requested', 'cancel_confirmed', 'result_revoked')),
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (disable_id, project_id, task_id, attempt_id),
    CHECK ((attempt_id = '') = (lease_version IS NULL)),
    CHECK (state NOT IN ('cancel_requested', 'cancel_confirmed') OR attempt_id <> '')
);

-- Deployment-owned metadata only. P3 verifies the actual profile bytes against
-- this approval before executing a step.
CREATE TABLE gateway_agent_resource_policy_step_profiles (
    profile_id text NOT NULL,
    profile_revision bigint NOT NULL CHECK (profile_revision > 0),
    project_id text REFERENCES gateway_projects(id),
    sha256 text NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    revoked_at timestamptz,
    PRIMARY KEY (profile_id, profile_revision)
);
CREATE FUNCTION gateway_keep_agent_resource_policy_step_profile() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'UPDATE' AND OLD.revoked_at IS NULL AND NEW.revoked_at IS NOT NULL
        AND (to_jsonb(NEW)-'revoked_at')=(to_jsonb(OLD)-'revoked_at') THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'approved step profile versions are immutable';
END;
$$;
CREATE TRIGGER gateway_agent_resource_policy_step_profiles_immutable
    BEFORE UPDATE OR DELETE ON gateway_agent_resource_policy_step_profiles
    FOR EACH ROW EXECUTE FUNCTION gateway_keep_agent_resource_policy_step_profile();

-- Policy receipts have their own revision namespace, independent of the
-- resource body retention pass that can redact resource publication receipts.
CREATE TABLE gateway_agent_resource_policy_operations (
    actor_id text NOT NULL,
    method text NOT NULL,
    path text NOT NULL,
    idempotency_key text NOT NULL,
    resource_id text NOT NULL REFERENCES gateway_agent_resources(id),
    request_hash bytea NOT NULL CHECK (octet_length(request_hash) = 32),
    response_status integer NOT NULL CHECK (response_status IN (200, 202)),
    response_body bytea NOT NULL,
    PRIMARY KEY (actor_id, method, path, idempotency_key)
);
