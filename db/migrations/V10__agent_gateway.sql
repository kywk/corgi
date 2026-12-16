-- B1. A disabled identity or publication keeps its original binding.
CREATE FUNCTION gateway_reject_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'Immutable binding or snapshot in %', TG_TABLE_NAME USING ERRCODE = '23514';
END;
$$;

CREATE TRIGGER gateway_project_binding BEFORE UPDATE OF workspace_id, id ON gateway_projects
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();
CREATE TRIGGER gateway_project_archived BEFORE UPDATE OF status ON gateway_projects
    FOR EACH ROW WHEN (OLD.status = 'archived' AND NEW.status <> OLD.status)
    EXECUTE FUNCTION gateway_reject_change();
CREATE TRIGGER gateway_revision_monotonic BEFORE UPDATE OF availability_revision ON gateway_workspaces
    FOR EACH ROW WHEN (NEW.availability_revision < OLD.availability_revision)
    EXECUTE FUNCTION gateway_reject_change();

CREATE TABLE gateway_target_availability (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    target_kind text NOT NULL CHECK (target_kind IN ('agent','group')),
    target_id text NOT NULL CHECK (btrim(target_id) <> ''),
    enabled boolean NOT NULL DEFAULT true,
    PRIMARY KEY (workspace_id, project_id, target_kind, target_id),
    FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects
);

CREATE TRIGGER gateway_client_binding BEFORE UPDATE OF workspace_id, id OR DELETE
    ON gateway_access_clients FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();
CREATE TRIGGER gateway_client_project_binding BEFORE UPDATE OF workspace_id, access_client_id, project_id OR DELETE
    ON gateway_access_client_projects FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();
CREATE INDEX gateway_client_lineages ON gateway_key_lineages(workspace_id, access_client_id);

CREATE TABLE gateway_registration_namespaces (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    name text NOT NULL CHECK (name COLLATE "C" ~ '^[a-z0-9]+(-[a-z0-9]+)*([.][a-z0-9]+(-[a-z0-9]+)*)*$'
        AND split_part(name, '.', 1) NOT IN ('corgi','system','platform')),
    created_at timestamptz NOT NULL DEFAULT now(),
    owner_id text CHECK (btrim(owner_id) <> ''),
    PRIMARY KEY (workspace_id, project_id, name),
    FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects
);

CREATE TABLE gateway_namespace_grants (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    namespace text NOT NULL,
    access_client_id text NOT NULL,
    can_manage boolean NOT NULL DEFAULT false,
    can_submit boolean NOT NULL DEFAULT false,
    can_reference boolean NOT NULL DEFAULT false,
    PRIMARY KEY (workspace_id, project_id, namespace, access_client_id),
    FOREIGN KEY (workspace_id, project_id, namespace) REFERENCES gateway_registration_namespaces,
    FOREIGN KEY (workspace_id, access_client_id, project_id) REFERENCES gateway_access_client_projects
);

CREATE TABLE gateway_consumers (
    access_client_id text NOT NULL,
    UNIQUE (workspace_id, project_id, access_client_id, id),
    FOREIGN KEY (workspace_id, access_client_id, project_id) REFERENCES gateway_access_client_projects,
    id text PRIMARY KEY CHECK (btrim(id) <> ''),
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    enabled boolean NOT NULL DEFAULT false,
    actions text[] NOT NULL DEFAULT '{}',
    targets text[] NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL DEFAULT now(),
    lineage_id text,
    key_backed boolean GENERATED ALWAYS AS (lineage_id IS NOT NULL) STORED,
    UNIQUE (id, key_backed),
    create_subproject boolean NOT NULL DEFAULT false,
    CHECK (NOT create_subproject OR (enabled AND lineage_id IS NOT NULL)),
    FOREIGN KEY (workspace_id, lineage_id, access_client_id) REFERENCES gateway_key_lineages(workspace_id, lineage_id, access_client_id),
    UNIQUE (workspace_id, lineage_id, project_id),
    UNIQUE (workspace_id, project_id, id, lineage_id),
    UNIQUE (workspace_id, project_id, id),
    FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects
);
CREATE INDEX gateway_consumer_project_lineages ON gateway_consumers(workspace_id, project_id, lineage_id);
CREATE TRIGGER gateway_consumer_binding BEFORE UPDATE OF workspace_id, project_id, id, lineage_id, access_client_id OR DELETE
    ON gateway_consumers FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE TABLE gateway_oauth_clients (
    issuer text NOT NULL CHECK (btrim(issuer) <> ''),
    client_id text NOT NULL CHECK (btrim(client_id) <> ''),
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    consumer_id text NOT NULL,
    enabled boolean NOT NULL DEFAULT false,
    key_backed boolean GENERATED ALWAYS AS (false) STORED,
    FOREIGN KEY (consumer_id, key_backed) REFERENCES gateway_consumers(id, key_backed),
    PRIMARY KEY (issuer, client_id),
    FOREIGN KEY (workspace_id, project_id, consumer_id) REFERENCES gateway_consumers(workspace_id, project_id, id)
);

CREATE TRIGGER gateway_oauth_binding BEFORE UPDATE OF issuer, client_id, workspace_id, project_id, consumer_id
    ON gateway_oauth_clients FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE TRIGGER gateway_lineage_binding BEFORE UPDATE OF workspace_id, lineage_id, access_client_id, environment OR DELETE
    ON gateway_key_lineages FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();
CREATE TRIGGER gateway_key_binding BEFORE UPDATE OF workspace_id, id, lineage_id, supersedes_key_id, token_hash, token_mask OR DELETE
    ON gateway_keys FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE TRIGGER gateway_lineage_revoked BEFORE UPDATE OF revoked_at ON gateway_key_lineages
    FOR EACH ROW WHEN (OLD.revoked_at IS NOT NULL AND NEW.revoked_at IS DISTINCT FROM OLD.revoked_at)
    EXECUTE FUNCTION gateway_reject_change();
CREATE TRIGGER gateway_key_revoked BEFORE UPDATE OF revoked_at ON gateway_keys
    FOR EACH ROW WHEN (OLD.revoked_at IS NOT NULL AND NEW.revoked_at IS DISTINCT FROM OLD.revoked_at)
    EXECUTE FUNCTION gateway_reject_change();

-- Grants and the first credential are issued atomically, in either order.
-- Later disabling every grant is allowed and must not revoke the lineage.
CREATE FUNCTION gateway_check_initial_grant() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (
        SELECT FROM gateway_consumers c JOIN gateway_projects p
            ON (p.workspace_id,p.id) = (c.workspace_id,c.project_id)
        WHERE c.workspace_id = NEW.workspace_id AND c.lineage_id = NEW.lineage_id
            AND EXISTS (
                SELECT FROM gateway_access_client_projects cp JOIN gateway_access_clients a
                    ON (a.workspace_id,a.id) = (cp.workspace_id,cp.access_client_id)
                WHERE (cp.workspace_id,cp.access_client_id,cp.project_id) = (c.workspace_id,c.access_client_id,c.project_id)
                  AND a.enabled AND cp.enabled
            )
            AND c.enabled AND p.status = 'active'
    ) THEN
        RAISE EXCEPTION 'An active project grant is required at issuance' USING ERRCODE = '23514';
    END IF;
    RETURN NULL;
END;
$$;
CREATE CONSTRAINT TRIGGER gateway_initial_grant AFTER INSERT ON gateway_keys
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.supersedes_key_id IS NULL)
    EXECUTE FUNCTION gateway_check_initial_grant();

ALTER TABLE gateway_key_cost_alerts
    ADD FOREIGN KEY (workspace_id, lineage_id, project_id) REFERENCES gateway_consumers(workspace_id, lineage_id, project_id);
ALTER TABLE gateway_resource_leases
    ADD FOREIGN KEY (workspace_id, key_lineage_id, key_id) REFERENCES gateway_keys(workspace_id, lineage_id, id),
    ADD FOREIGN KEY (workspace_id, key_lineage_id, project_id) REFERENCES gateway_consumers(workspace_id, lineage_id, project_id);

CREATE TABLE gateway_principals (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    consumer_id text NOT NULL,
    id text NOT NULL CHECK (btrim(id) <> ''),
    kind text NOT NULL CHECK (kind IN ('service', 'delegated')),
    issuer text NOT NULL CHECK (btrim(issuer) <> ''),
    subject text NOT NULL CHECK (btrim(subject) <> ''),
    CHECK (kind <> 'service' OR (issuer = 'service' AND subject = consumer_id)),
    PRIMARY KEY (workspace_id, project_id, consumer_id, id),
    UNIQUE (workspace_id, project_id, consumer_id, kind, issuer, subject),
    FOREIGN KEY (workspace_id, project_id, consumer_id) REFERENCES gateway_consumers(workspace_id, project_id, id)
);
CREATE TRIGGER gateway_principal_binding BEFORE UPDATE ON gateway_principals
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

-- Preserve the model and route checks for managed agents. Remote agents have
-- no local execution settings. MATCH SIMPLE alone would allow partial NULLs.
ALTER TABLE gateway_company_agents
    ADD COLUMN kind text NOT NULL DEFAULT 'managed' CHECK (kind IN ('managed', 'remote')),
    ADD UNIQUE (id, kind),
    ALTER COLUMN provider_id DROP NOT NULL,
    ALTER COLUMN model_id DROP NOT NULL,
    ALTER COLUMN model_route DROP NOT NULL,
    ALTER COLUMN model_requests DROP NOT NULL,
    ALTER COLUMN tools DROP NOT NULL,
    ALTER COLUMN harness DROP NOT NULL,
    ALTER COLUMN skills DROP NOT NULL,
    ADD CONSTRAINT gateway_company_execution CHECK (
        CASE kind WHEN 'managed' THEN
            ROW(provider_id, model_id, model_route, model_requests, tools, harness, skills) IS NOT NULL
        ELSE
            ROW(provider_id, model_id, model_route, model_requests, tools, harness, skills, agent_resources) IS NULL
        END);

CREATE TABLE gateway_remote_agents (
    agent_id text PRIMARY KEY,
    kind text GENERATED ALWAYS AS ('remote') STORED,
    card_url text NOT NULL CHECK (btrim(card_url) <> ''),
    credential_ref text,
    connection_mode text NOT NULL CHECK (connection_mode IN ('direct', 'connector')),
    timeout_seconds integer NOT NULL CHECK (timeout_seconds > 0),
    cost_policy_id text NOT NULL CHECK (btrim(cost_policy_id) <> ''),
    health text NOT NULL DEFAULT 'unknown',
    sync_status text NOT NULL DEFAULT 'idle',
    last_success_at timestamptz,
    incompatible boolean NOT NULL DEFAULT false,
    discovered_revision bigint,
    approved_revision bigint,
    FOREIGN KEY (agent_id, kind) REFERENCES gateway_company_agents(id, kind)
);

CREATE TABLE gateway_remote_revisions (
    agent_id text NOT NULL REFERENCES gateway_remote_agents,
    revision bigint NOT NULL CHECK (revision > 0),
    card_url text NOT NULL CHECK (btrim(card_url) <> ''),
    credential_ref text,
    connection_mode text NOT NULL CHECK (connection_mode IN ('direct', 'connector')),
    timeout_seconds integer NOT NULL CHECK (timeout_seconds > 0),
    cost_policy_id text NOT NULL CHECK (btrim(cost_policy_id) <> ''),
    endpoint text NOT NULL CHECK (btrim(endpoint) <> ''),
    protocol_version text NOT NULL CHECK (btrim(protocol_version) <> ''),
    capabilities jsonb NOT NULL CHECK (jsonb_typeof(capabilities) = 'object'),
    digest text NOT NULL CHECK (btrim(digest) <> ''),
    diff jsonb NOT NULL DEFAULT '{}',
    discovered_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (agent_id, revision)
);

-- Approval is append-only, so discovery cannot mutate an approved endpoint.
CREATE TABLE gateway_remote_approvals (
    agent_id text NOT NULL,
    revision bigint NOT NULL,
    approved_by text NOT NULL CHECK (btrim(approved_by) <> ''),
    approved_at timestamptz NOT NULL DEFAULT now(),
    review jsonb NOT NULL CHECK (jsonb_typeof(review) = 'object'),
    PRIMARY KEY (agent_id, revision),
    FOREIGN KEY (agent_id, revision) REFERENCES gateway_remote_revisions
);
-- One shared probe claim and latest runtime observation per approved route.
-- Discovery updates gateway_remote_agents independently.
CREATE TABLE gateway_remote_health (
    agent_id text NOT NULL,
    revision bigint NOT NULL,
    claimed_at timestamptz NOT NULL,
    sampled_at timestamptz,
    valid_until timestamptz,
    state text CHECK (state IN ('ready','busy','offline')),
    last_online_at timestamptz,
    PRIMARY KEY (agent_id, revision),
    FOREIGN KEY (agent_id, revision) REFERENCES gateway_remote_approvals,
    CHECK (ROW(sampled_at, valid_until, state) IS NULL OR
           (ROW(sampled_at, valid_until, state) IS NOT NULL AND
            sampled_at <= claimed_at AND valid_until > sampled_at AND
            valid_until <= sampled_at + interval '30 seconds')),
    CHECK (last_online_at IS NULL OR (sampled_at IS NOT NULL AND last_online_at <= sampled_at))
);

ALTER TABLE gateway_remote_agents
    ADD FOREIGN KEY (agent_id, discovered_revision) REFERENCES gateway_remote_revisions,
    ADD FOREIGN KEY (agent_id, approved_revision) REFERENCES gateway_remote_approvals;

CREATE TABLE gateway_agent_grants (
    workspace_id text NOT NULL REFERENCES gateway_workspaces,
    agent_id text NOT NULL REFERENCES gateway_company_agents,
    enabled boolean NOT NULL DEFAULT false,
    revision bigint NOT NULL CHECK (revision > 0),
    reason text NOT NULL CHECK (btrim(reason) <> ''),
    PRIMARY KEY (workspace_id, agent_id)
);

-- Expose only company-level revisions for managed configuration pins.
ALTER TABLE gateway_release_revisions
    ADD COLUMN catalog_agent_id text GENERATED ALWAYS AS
        (CASE WHEN workspace_id IS NULL AND settings IS NOT NULL THEN agent_id END) STORED,
    ADD UNIQUE (catalog_agent_id, revision);

ALTER TABLE gateway_project_agents
    ADD COLUMN kind text NOT NULL DEFAULT 'managed',
    ADD COLUMN company_revision bigint,
    ADD COLUMN remote_revision bigint,
    ALTER COLUMN provider_id DROP NOT NULL,
    ALTER COLUMN model_id DROP NOT NULL,
    ADD UNIQUE (workspace_id, project_id, agent_id, kind),
    ADD FOREIGN KEY (workspace_id, agent_id) REFERENCES gateway_agent_grants,
    ADD FOREIGN KEY (agent_id, kind) REFERENCES gateway_company_agents(id, kind),
    ADD FOREIGN KEY (agent_id, company_revision) REFERENCES gateway_release_revisions(catalog_agent_id, revision),
    ADD FOREIGN KEY (agent_id, remote_revision) REFERENCES gateway_remote_approvals,
    ADD CONSTRAINT gateway_assignment_execution CHECK (
        CASE kind WHEN 'managed' THEN
            ROW(provider_id, model_id, company_revision) IS NOT NULL AND remote_revision IS NULL
        ELSE
            ROW(provider_id, model_id, company_revision, agent_resources, agent_resource_delegation, skills) IS NULL
            AND remote_revision IS NOT NULL AND NOT allow_project_customization AND domain_instructions = ''
        END);

-- Keep the existing release tracking triggers and managed settings builders.
ALTER FUNCTION gateway_release_agent_settings(gateway_company_agents) RENAME TO gateway_managed_agent_settings;
ALTER FUNCTION gateway_release_assignment_settings(gateway_project_agents) RENAME TO gateway_managed_assignment_settings;

CREATE FUNCTION gateway_release_agent_settings(a gateway_company_agents) RETURNS jsonb LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN a.kind = 'managed' THEN gateway_managed_agent_settings(a)
        WHEN a.deleted_at IS NULL THEN jsonb_build_object('kind', a.kind, 'name', a.name,
            'enabled', a.enabled, 'capability', a.capability, 'pricing', jsonb_build_object(
                'kind', a.pricing_kind, 'amount_minor', a.price_amount_minor, 'currency', a.price_currency))
        END
$$;

CREATE FUNCTION gateway_release_assignment_settings(s gateway_project_agents) RETURNS jsonb LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN s.kind = 'managed' THEN gateway_managed_assignment_settings(s)
        || jsonb_build_object('company_revision', s.company_revision)
        ELSE jsonb_build_object('kind', s.kind, 'remote_revision', s.remote_revision) END
$$;

CREATE FUNCTION gateway_valid_release_settings(settings jsonb) RETURNS boolean LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE COALESCE(settings->>'kind', 'managed')
        WHEN 'remote' THEN NOT settings ?| ARRAY['provider_id','model_id','model_route','model_requests',
            'tools','harness','skills','agent_resources','customization','agent_resource_delegation']
        WHEN 'managed' THEN ((settings->>'provider_id') <> '' AND (settings->>'model_id') <> '') IS TRUE
        ELSE false END
$$;
ALTER TABLE gateway_release_drafts DROP CONSTRAINT gateway_release_drafts_model_check,
    ADD CONSTRAINT gateway_release_drafts_model_check CHECK (
        settings IS NULL OR agent_id = '@workbench-publication' OR gateway_valid_release_settings(settings));
ALTER TABLE gateway_release_revisions DROP CONSTRAINT gateway_release_revisions_model_check,
    ADD CONSTRAINT gateway_release_revisions_model_check CHECK (
        settings IS NULL OR agent_id = '@workbench-publication' OR gateway_valid_release_settings(settings));

CREATE TABLE gateway_contracts (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    id text NOT NULL CHECK (btrim(id) <> ''),
    PRIMARY KEY (workspace_id, project_id, id),
    FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects
);

CREATE TABLE gateway_contract_versions (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    contract_id text NOT NULL,
    version bigint NOT NULL CHECK (version > 0),
    input_schema jsonb NOT NULL CHECK (jsonb_typeof(input_schema) = 'object'),
    output_schema jsonb NOT NULL CHECK (jsonb_typeof(output_schema) = 'object'),
    semantics jsonb NOT NULL CHECK (jsonb_typeof(semantics) = 'object'),
    capabilities jsonb NOT NULL CHECK (jsonb_typeof(capabilities) = 'object'),
    side_effects text NOT NULL CHECK (btrim(side_effects) <> ''),
    idempotency text NOT NULL CHECK (btrim(idempotency) <> ''),
    timeout_seconds integer NOT NULL CHECK (timeout_seconds > 0),
    retention jsonb NOT NULL CHECK (jsonb_typeof(retention) = 'object'),
    PRIMARY KEY (workspace_id, project_id, contract_id, version),
    FOREIGN KEY (workspace_id, project_id, contract_id) REFERENCES gateway_contracts
);

CREATE TABLE gateway_publications (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    id text NOT NULL CHECK (btrim(id) <> ''),
    alias text NOT NULL CHECK (alias COLLATE "C" ~ '^[a-z0-9][a-z0-9_-]*$'),
    tool_name text NOT NULL CHECK (btrim(tool_name) <> ''),
    enabled boolean NOT NULL DEFAULT false,
    current_revision bigint,
    CHECK (NOT enabled OR current_revision IS NOT NULL),
    PRIMARY KEY (workspace_id, project_id, id),
    UNIQUE (workspace_id, project_id, alias),
    UNIQUE (workspace_id, project_id, tool_name),
    FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects
);
CREATE TRIGGER gateway_publication_binding BEFORE UPDATE OF workspace_id, project_id, id, alias OR DELETE
    ON gateway_publications FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();
CREATE INDEX gateway_publication_directory ON gateway_publications (workspace_id, project_id, enabled, alias);

-- Groups are part of the reviewed workbench release, not a live routing list.
CREATE TABLE gateway_publication_revisions (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    publication_id text NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    contract_id text NOT NULL,
    contract_version bigint NOT NULL,
    agent_id text,
    group_id text CHECK (btrim(group_id) <> ''),
    strategy text NOT NULL CHECK (strategy IN ('ordered', 'round_robin')),
    member_count integer NOT NULL CHECK (member_count > 0),
    policy jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(policy) = 'object'),
    published_at timestamptz NOT NULL DEFAULT now(),
    CHECK (num_nonnulls(agent_id, group_id) = 1),
    CHECK (agent_id IS NULL OR (strategy = 'ordered' AND member_count = 1)),
    PRIMARY KEY (workspace_id, project_id, publication_id, revision),
    FOREIGN KEY (workspace_id, project_id, publication_id) REFERENCES gateway_publications,
    FOREIGN KEY (workspace_id, project_id, contract_id, contract_version) REFERENCES gateway_contract_versions,
    FOREIGN KEY (workspace_id, project_id, agent_id) REFERENCES gateway_project_agents
);
ALTER TABLE gateway_publications ADD FOREIGN KEY (workspace_id, project_id, id, current_revision)
    REFERENCES gateway_publication_revisions;

CREATE TABLE gateway_publication_members (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    publication_id text NOT NULL,
    revision bigint NOT NULL,
    agent_id text NOT NULL,
    position integer NOT NULL CHECK (position > 0),
    kind text NOT NULL,
    assignment_revision bigint NOT NULL,
    company_revision bigint,
    remote_revision bigint,
    CHECK (CASE kind WHEN 'managed' THEN company_revision IS NOT NULL AND remote_revision IS NULL
        ELSE company_revision IS NULL AND remote_revision IS NOT NULL END),
    PRIMARY KEY (workspace_id, project_id, publication_id, revision, agent_id),
    UNIQUE (workspace_id, project_id, publication_id, revision, position),
    FOREIGN KEY (workspace_id, project_id, publication_id, revision) REFERENCES gateway_publication_revisions,
    FOREIGN KEY (workspace_id, project_id, agent_id, kind) REFERENCES gateway_project_agents(workspace_id, project_id, agent_id, kind),
    FOREIGN KEY (workspace_id, project_id, agent_id, assignment_revision)
        REFERENCES gateway_release_revisions(workspace_id, project_id, agent_id, revision),
    FOREIGN KEY (agent_id, company_revision) REFERENCES gateway_release_revisions(catalog_agent_id, revision),
    FOREIGN KEY (agent_id, remote_revision) REFERENCES gateway_remote_approvals
);
CREATE INDEX gateway_member_publications ON gateway_publication_members (agent_id, workspace_id, project_id, publication_id);

-- Unique slots 1..member_count must all be filled in the publishing transaction.
-- Once committed, no extra member can be appended to a historical snapshot.
CREATE FUNCTION gateway_check_member_slot() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM gateway_publication_revisions r
        JOIN gateway_project_agents a USING (workspace_id, project_id)
        JOIN gateway_release_revisions v ON (v.workspace_id, v.project_id, v.agent_id, v.revision) =
            (a.workspace_id, a.project_id, a.agent_id, NEW.assignment_revision)
        WHERE (r.workspace_id, r.project_id, r.publication_id, r.revision) =
            (NEW.workspace_id, NEW.project_id, NEW.publication_id, NEW.revision)
          AND NEW.position <= r.member_count AND (r.agent_id IS NULL OR r.agent_id = NEW.agent_id)
          AND a.agent_id = NEW.agent_id AND a.company_revision IS NOT DISTINCT FROM NEW.company_revision
          AND a.remote_revision IS NOT DISTINCT FROM NEW.remote_revision
          AND v.settings @> CASE a.kind
              WHEN 'managed' THEN jsonb_build_object('company_revision', a.company_revision)
              ELSE jsonb_build_object('remote_revision', a.remote_revision) END
    ) THEN
        RAISE EXCEPTION 'Invalid publication member or configuration' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER gateway_member_slot BEFORE INSERT ON gateway_publication_members
    FOR EACH ROW EXECUTE FUNCTION gateway_check_member_slot();

CREATE FUNCTION gateway_check_member_count() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.member_count <> (SELECT count(*) FROM gateway_publication_members
        WHERE (workspace_id, project_id, publication_id, revision) =
            (NEW.workspace_id, NEW.project_id, NEW.publication_id, NEW.revision)) THEN
        RAISE EXCEPTION 'Incomplete publication snapshot' USING ERRCODE = '23514';
    END IF;
    RETURN NULL;
END;
$$;
CREATE CONSTRAINT TRIGGER gateway_member_count AFTER INSERT ON gateway_publication_revisions
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION gateway_check_member_count();

CREATE TRIGGER gateway_freeze_remote BEFORE UPDATE OR DELETE ON gateway_remote_revisions
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();
CREATE TRIGGER gateway_freeze_approval BEFORE UPDATE OR DELETE ON gateway_remote_approvals
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();
CREATE TRIGGER gateway_freeze_contract BEFORE UPDATE OR DELETE ON gateway_contract_versions
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();
CREATE TRIGGER gateway_freeze_publication BEFORE UPDATE OR DELETE ON gateway_publication_revisions
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();
CREATE TRIGGER gateway_freeze_members BEFORE UPDATE OR DELETE ON gateway_publication_members
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

-- Consumer registration. Hashes describe behavior, never authorization.
CREATE DOMAIN gateway_registration_hash AS text
    CHECK (VALUE COLLATE "C" ~ '^sha256:[0-9a-f]{64}$');
CREATE DOMAIN gateway_registration_name AS text
    CHECK (VALUE COLLATE "C" ~ '^[a-z0-9]+(-[a-z0-9]+)*$');
CREATE DOMAIN gateway_registration_state AS text
    CHECK (VALUE IN ('submitted','pending_review','reviewing','testing','changes_requested',
        'rejected','approved','enabled','disabled','retired','revoked'));
CREATE DOMAIN gateway_registration_object AS jsonb CHECK (jsonb_typeof(VALUE) = 'object');

CREATE TABLE gateway_client_manifests (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    access_client_id text NOT NULL,
    manifest_hash gateway_registration_hash NOT NULL,
    manifest_version text NOT NULL DEFAULT '1.0',
    normalization text NOT NULL DEFAULT 'cr-json-1',
    manifest_index gateway_registration_object NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (workspace_id, project_id, access_client_id, manifest_hash),
    FOREIGN KEY (workspace_id, project_id, access_client_id)
        REFERENCES gateway_access_client_projects(workspace_id, project_id, access_client_id)
);
CREATE TRIGGER gateway_freeze_client_manifests BEFORE UPDATE OR DELETE
    ON gateway_client_manifests FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE TABLE gateway_registrations (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    access_client_id text NOT NULL,
    id text NOT NULL CHECK (id COLLATE "C" ~ '^reg_[A-Za-z0-9_-]{1,124}$'),
    manifest_hash gateway_registration_hash,
    operation_id text CHECK (btrim(operation_id) <> ''),
    previous_id text,
    consumer_id text NOT NULL,
    lineage_id text,
    key_id text,
    key_backed boolean GENERATED ALWAYS AS (key_id IS NOT NULL) STORED,
    CHECK ((lineage_id IS NULL) = (key_id IS NULL)),
    FOREIGN KEY (consumer_id, key_backed) REFERENCES gateway_consumers(id, key_backed),
    FOREIGN KEY (workspace_id, project_id, consumer_id, lineage_id)
        REFERENCES gateway_consumers(workspace_id, project_id, id, lineage_id),
    FOREIGN KEY (workspace_id, lineage_id, key_id) REFERENCES gateway_keys(workspace_id, lineage_id, id),
    status gateway_registration_state NOT NULL DEFAULT 'pending_review',
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK (num_nonnulls(manifest_hash, operation_id) = 1),
    CHECK (previous_id <> id),
    UNIQUE (workspace_id, project_id, access_client_id, manifest_hash),
    UNIQUE (workspace_id, project_id, access_client_id, operation_id),
    UNIQUE (workspace_id, project_id, id),
    PRIMARY KEY (workspace_id, project_id, access_client_id, id),
    FOREIGN KEY (workspace_id, project_id, access_client_id)
        REFERENCES gateway_access_client_projects(workspace_id, project_id, access_client_id),
    FOREIGN KEY (workspace_id, project_id, access_client_id, manifest_hash)
        REFERENCES gateway_client_manifests,
    FOREIGN KEY (workspace_id, project_id, access_client_id, previous_id)
        REFERENCES gateway_registrations,
    FOREIGN KEY (workspace_id, project_id, access_client_id, consumer_id)
        REFERENCES gateway_consumers(workspace_id, project_id, access_client_id, id)
);
CREATE TRIGGER gateway_freeze_registrations BEFORE UPDATE OF workspace_id, project_id, access_client_id, id, manifest_hash, operation_id, previous_id, consumer_id, lineage_id, key_id, created_at OR DELETE
    ON gateway_registrations FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE INDEX gateway_registration_queue ON gateway_registrations
    (workspace_id, project_id, status, created_at DESC, id);
CREATE INDEX gateway_registration_window ON gateway_registrations
    (workspace_id, project_id, access_client_id, created_at);

CREATE TABLE gateway_registration_candidates (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    access_client_id text NOT NULL,
    id text NOT NULL CHECK (btrim(id) <> ''),
    kind text NOT NULL CHECK (kind IN ('agent','skill','harness','namespace','retirement')),
    full_name text NOT NULL CHECK (btrim(full_name) <> ''),
    behavior_hash gateway_registration_hash NOT NULL,
    declaration gateway_registration_object NOT NULL,
    text_sha256 text REFERENCES gateway_agent_resource_blobs(sha256),
    status gateway_registration_state NOT NULL DEFAULT 'pending_review',
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (workspace_id, project_id, access_client_id, kind, full_name, behavior_hash),
    UNIQUE (workspace_id, project_id, access_client_id, id, behavior_hash),
    PRIMARY KEY (workspace_id, project_id, access_client_id, id),
    FOREIGN KEY (workspace_id, project_id, access_client_id)
        REFERENCES gateway_access_client_projects(workspace_id, project_id, access_client_id)
);
CREATE TRIGGER gateway_freeze_registration_candidates BEFORE UPDATE OF workspace_id, project_id, access_client_id, id, kind, full_name, behavior_hash, declaration OR DELETE
    ON gateway_registration_candidates FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE TRIGGER gateway_candidate_body BEFORE UPDATE OF text_sha256 ON gateway_registration_candidates
    FOR EACH ROW WHEN (NEW.text_sha256 IS NOT NULL AND NEW.text_sha256 IS DISTINCT FROM OLD.text_sha256)
    EXECUTE FUNCTION gateway_reject_change();
CREATE INDEX gateway_candidate_blob ON gateway_registration_candidates (text_sha256) WHERE text_sha256 IS NOT NULL;
CREATE INDEX gateway_candidate_quota ON gateway_registration_candidates
    (workspace_id, project_id, access_client_id, status);
CREATE INDEX gateway_candidate_resource ON gateway_registration_candidates
    (workspace_id, project_id, kind, full_name, status, behavior_hash);

CREATE TABLE gateway_registration_items (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    access_client_id text NOT NULL,
    registration_id text NOT NULL,
    id text NOT NULL CHECK (id COLLATE "C" ~ '^item_[A-Za-z0-9_-]{1,123}$'),
    candidate_id text NOT NULL,
    status gateway_registration_state NOT NULL DEFAULT 'pending_review',
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (workspace_id, project_id, access_client_id, registration_id, candidate_id),
    PRIMARY KEY (workspace_id, project_id, access_client_id, registration_id, id),
    FOREIGN KEY (workspace_id, project_id, access_client_id, registration_id)
        REFERENCES gateway_registrations,
    FOREIGN KEY (workspace_id, project_id, access_client_id, candidate_id)
        REFERENCES gateway_registration_candidates
);
CREATE TRIGGER gateway_freeze_registration_items BEFORE UPDATE OF workspace_id, project_id, access_client_id, registration_id, id, candidate_id OR DELETE
    ON gateway_registration_items FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE INDEX gateway_candidate_items ON gateway_registration_items
    (workspace_id, project_id, access_client_id, candidate_id);

CREATE TABLE gateway_registration_resources (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    id text NOT NULL CHECK (btrim(id) <> ''),
    namespace text NOT NULL,
    kind text NOT NULL CHECK (kind IN ('skill','harness')),
    name gateway_registration_name NOT NULL,
    UNIQUE (workspace_id, project_id, namespace, kind, name),
    PRIMARY KEY (workspace_id, project_id, id),
    FOREIGN KEY (workspace_id, project_id, namespace)
        REFERENCES gateway_registration_namespaces
);

ALTER TABLE gateway_agent_resources ADD UNIQUE (workspace_id, project_id, id);

CREATE TABLE gateway_registration_resource_revisions (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    resource_id text NOT NULL,
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    content_hash gateway_registration_hash NOT NULL,
    normalization text NOT NULL DEFAULT 'cr-json-1',
    source_client_id text NOT NULL,
    candidate_id text NOT NULL,
    managed_resource_id text,
    managed_revision bigint,
    CHECK ((managed_resource_id IS NULL) = (managed_revision IS NULL)),
    status gateway_registration_state NOT NULL DEFAULT 'pending_review',
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (workspace_id, project_id, resource_id, revision),
    FOREIGN KEY (workspace_id, project_id, resource_id)
        REFERENCES gateway_registration_resources,
    FOREIGN KEY (workspace_id, project_id, source_client_id, candidate_id, content_hash)
        REFERENCES gateway_registration_candidates(workspace_id, project_id, access_client_id, id, behavior_hash),
    FOREIGN KEY (workspace_id, project_id, managed_resource_id)
        REFERENCES gateway_agent_resources(workspace_id, project_id, id),
    FOREIGN KEY (managed_resource_id, managed_revision)
        REFERENCES gateway_agent_resource_versions
);
CREATE TRIGGER gateway_freeze_registration_resource_revisions BEFORE UPDATE OF workspace_id, project_id, resource_id, revision, content_hash, normalization, source_client_id, candidate_id OR DELETE
    ON gateway_registration_resource_revisions FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE TRIGGER gateway_freeze_managed_resource BEFORE UPDATE OF managed_resource_id, managed_revision
    ON gateway_registration_resource_revisions FOR EACH ROW WHEN (OLD.managed_resource_id IS NOT NULL)
    EXECUTE FUNCTION gateway_reject_change();

CREATE INDEX gateway_resource_hash ON gateway_registration_resource_revisions
    (workspace_id, project_id, resource_id, content_hash);
CREATE INDEX gateway_resource_pending ON gateway_registration_resource_revisions
    (workspace_id, project_id, resource_id, status);

CREATE TABLE gateway_registration_resource_labels (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    resource_id text NOT NULL,
    resource_revision bigint NOT NULL,
    label text NOT NULL CHECK (btrim(label) <> ''),
    PRIMARY KEY (workspace_id, project_id, resource_id, label, resource_revision),
    FOREIGN KEY (workspace_id, project_id, resource_id, resource_revision)
        REFERENCES gateway_registration_resource_revisions
);

CREATE TABLE gateway_agent_requirements (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    access_client_id text NOT NULL,
    id text NOT NULL CHECK (btrim(id) <> ''),
    name gateway_registration_name NOT NULL,
    UNIQUE (workspace_id, project_id, access_client_id, name),
    PRIMARY KEY (workspace_id, project_id, access_client_id, id),
    FOREIGN KEY (workspace_id, project_id, access_client_id)
        REFERENCES gateway_access_client_projects(workspace_id, project_id, access_client_id)
);

CREATE TABLE gateway_requirement_revisions (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    access_client_id text NOT NULL,
    requirement_id text NOT NULL,
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    candidate_id text NOT NULL,
    requirement_hash gateway_registration_hash NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (workspace_id, project_id, access_client_id, requirement_id, requirement_hash),
    PRIMARY KEY (workspace_id, project_id, access_client_id, requirement_id, revision),
    FOREIGN KEY (workspace_id, project_id, access_client_id, requirement_id)
        REFERENCES gateway_agent_requirements,
    FOREIGN KEY (workspace_id, project_id, access_client_id, candidate_id, requirement_hash)
        REFERENCES gateway_registration_candidates(workspace_id, project_id, access_client_id, id, behavior_hash)
);
CREATE TRIGGER gateway_freeze_requirement_revisions BEFORE UPDATE OR DELETE
    ON gateway_requirement_revisions FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE TABLE gateway_agent_bindings (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    access_client_id text NOT NULL,
    id text NOT NULL CHECK (id COLLATE "C" ~ '^bind_[A-Za-z0-9_-]{1,123}$'),
    requirement_id text NOT NULL,
    UNIQUE (workspace_id, project_id, access_client_id, id, requirement_id),
    UNIQUE (workspace_id, project_id, id),
    PRIMARY KEY (workspace_id, project_id, access_client_id, id),
    FOREIGN KEY (workspace_id, project_id, access_client_id, requirement_id)
        REFERENCES gateway_agent_requirements
);

CREATE TABLE gateway_binding_revisions (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    access_client_id text NOT NULL,
    binding_id text NOT NULL,
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    requirement_id text NOT NULL,
    requirement_revision bigint NOT NULL,
    publication_id text NOT NULL,
    publication_revision bigint NOT NULL,
    candidate_hash gateway_registration_hash NOT NULL,
    contract_snapshot gateway_registration_object NOT NULL,
    policy_snapshot gateway_registration_object NOT NULL,
    dispatch_policy text NOT NULL DEFAULT 'require-online' CHECK (dispatch_policy IN ('require-online','allow-queue')),
    status gateway_registration_state NOT NULL DEFAULT 'pending_review',
    is_default boolean NOT NULL DEFAULT false,
    CHECK (NOT is_default OR status = 'enabled'),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (workspace_id, project_id, access_client_id, binding_id, revision, publication_id, publication_revision),
    UNIQUE (workspace_id, project_id, access_client_id, binding_id, revision, candidate_hash),
    PRIMARY KEY (workspace_id, project_id, access_client_id, binding_id, revision),
    FOREIGN KEY (workspace_id, project_id, access_client_id, binding_id, requirement_id)
        REFERENCES gateway_agent_bindings(workspace_id, project_id, access_client_id, id, requirement_id),
    FOREIGN KEY (workspace_id, project_id, access_client_id, requirement_id, requirement_revision)
        REFERENCES gateway_requirement_revisions,
    FOREIGN KEY (workspace_id, project_id, publication_id, publication_revision)
        REFERENCES gateway_publication_revisions
);
CREATE TRIGGER gateway_freeze_binding_revisions BEFORE UPDATE OF workspace_id, project_id, access_client_id, binding_id, revision, requirement_id, requirement_revision, publication_id, publication_revision, candidate_hash, contract_snapshot, policy_snapshot, dispatch_policy, created_at OR DELETE
    ON gateway_binding_revisions FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE FUNCTION gateway_check_retirement() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF (OLD.status IN ('approved','enabled','disabled') AND NEW.status IN ('submitted','pending_review','reviewing','testing'))
        OR (OLD.status = 'revoked' AND NEW.status <> 'revoked')
        OR (OLD.status = 'retired' AND NEW.status NOT IN ('retired','revoked')) THEN
        RAISE EXCEPTION 'Cannot reopen a finalized version' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER gateway_binding_retirement BEFORE UPDATE OF status ON gateway_binding_revisions
    FOR EACH ROW EXECUTE FUNCTION gateway_check_retirement();
CREATE TRIGGER gateway_resource_retirement BEFORE UPDATE OF status ON gateway_registration_resource_revisions
    FOR EACH ROW EXECUTE FUNCTION gateway_check_retirement();

-- Publication IDs and aliases are immutable and one-to-one within a Project.
CREATE UNIQUE INDEX gateway_binding_default ON gateway_binding_revisions
    (workspace_id, project_id, access_client_id, publication_id) WHERE is_default;

-- Platform assets have no Project. Only a reviewed, scoped mount may bridge that boundary.
CREATE TABLE gateway_platform_resource_grants (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    access_client_id text NOT NULL,
    resource_id text NOT NULL,
    resource_revision bigint NOT NULL,
    approved_by text NOT NULL CHECK (btrim(approved_by) <> ''),
    approved_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    revoked_at timestamptz,
    PRIMARY KEY (workspace_id, project_id, access_client_id, resource_id, resource_revision),
    FOREIGN KEY (workspace_id, access_client_id, project_id) REFERENCES gateway_access_client_projects,
    FOREIGN KEY (resource_id, resource_revision) REFERENCES gateway_agent_resource_versions
);
CREATE FUNCTION gateway_check_platform_resource() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (SELECT FROM gateway_agent_resources WHERE id = NEW.resource_id
            AND workspace_id IS NULL AND project_id IS NULL FOR SHARE) THEN
        RAISE EXCEPTION 'Platform resource required' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER gateway_platform_resource_scope BEFORE INSERT ON gateway_platform_resource_grants
    FOR EACH ROW EXECUTE FUNCTION gateway_check_platform_resource();
CREATE TRIGGER gateway_freeze_platform_grant BEFORE UPDATE OF workspace_id, project_id, access_client_id,
    resource_id, resource_revision, approved_by, approved_at OR DELETE ON gateway_platform_resource_grants
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE TABLE gateway_binding_resources (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    access_client_id text NOT NULL,
    binding_id text NOT NULL,
    binding_revision bigint NOT NULL,
    resource_id text NOT NULL,
    resource_revision bigint NOT NULL,
    source text NOT NULL CHECK (btrim(source) <> ''),
    position integer NOT NULL CHECK (position > 0),
    project_resource_id text GENERATED ALWAYS AS (CASE WHEN source <> 'platform' THEN resource_id END) STORED,
    platform_resource_id text GENERATED ALWAYS AS (CASE WHEN source = 'platform' THEN resource_id END) STORED,
    UNIQUE (workspace_id, project_id, access_client_id, binding_id, binding_revision, resource_id),
    PRIMARY KEY (workspace_id, project_id, access_client_id, binding_id, binding_revision, position),
    FOREIGN KEY (workspace_id, project_id, access_client_id, binding_id, binding_revision)
        REFERENCES gateway_binding_revisions,
    FOREIGN KEY (workspace_id, project_id, project_resource_id, resource_revision)
        REFERENCES gateway_registration_resource_revisions,
    FOREIGN KEY (workspace_id, project_id, access_client_id, platform_resource_id, resource_revision)
        REFERENCES gateway_platform_resource_grants
);
CREATE TRIGGER gateway_freeze_binding_resources BEFORE UPDATE OR DELETE
    ON gateway_binding_resources FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE INDEX gateway_resource_bindings ON gateway_binding_resources
    (workspace_id, project_id, resource_id, resource_revision);

CREATE TABLE gateway_binding_members (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    access_client_id text NOT NULL,
    binding_id text NOT NULL,
    binding_revision bigint NOT NULL,
    publication_id text NOT NULL,
    publication_revision bigint NOT NULL,
    agent_id text NOT NULL,
    position integer NOT NULL CHECK (position > 0),
    permission_ceiling gateway_registration_object NOT NULL,
    UNIQUE (workspace_id, project_id, access_client_id, binding_id, binding_revision, position),
    PRIMARY KEY (workspace_id, project_id, access_client_id, binding_id, binding_revision, agent_id),
    FOREIGN KEY (workspace_id, project_id, access_client_id, binding_id, binding_revision, publication_id, publication_revision)
        REFERENCES gateway_binding_revisions(workspace_id, project_id, access_client_id, binding_id, revision, publication_id, publication_revision),
    FOREIGN KEY (workspace_id, project_id, publication_id, publication_revision, agent_id)
        REFERENCES gateway_publication_members
);
CREATE TRIGGER gateway_freeze_binding_members BEFORE UPDATE OR DELETE
    ON gateway_binding_members FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE INDEX gateway_member_bindings ON gateway_binding_members (workspace_id, project_id, agent_id);

CREATE TABLE gateway_binding_evidence (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    access_client_id text NOT NULL,
    binding_id text NOT NULL,
    binding_revision bigint NOT NULL,
    id text NOT NULL CHECK (id COLLATE "C" ~ '^ev_[A-Za-z0-9_-]{1,125}$'),
    candidate_hash gateway_registration_hash NOT NULL,
    case_versions gateway_registration_object NOT NULL,
    policy_snapshot gateway_registration_object NOT NULL,
    actor_id text NOT NULL CHECK (btrim(actor_id) <> ''),
    passed boolean NOT NULL,
    result gateway_registration_object NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    expires_at timestamptz CHECK (expires_at > created_at),
    PRIMARY KEY (workspace_id, project_id, access_client_id, binding_id, binding_revision, id),
    FOREIGN KEY (workspace_id, project_id, access_client_id, binding_id, binding_revision, candidate_hash)
        REFERENCES gateway_binding_revisions(workspace_id, project_id, access_client_id, binding_id, revision, candidate_hash)
);
CREATE TRIGGER gateway_freeze_binding_evidence BEFORE UPDATE OR DELETE
    ON gateway_binding_evidence FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE TABLE gateway_binding_decisions (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    access_client_id text NOT NULL,
    binding_id text NOT NULL,
    binding_revision bigint NOT NULL,
    evidence_id text,
    actor_id text NOT NULL CHECK (btrim(actor_id) <> ''),
    operation_id text NOT NULL CHECK (btrim(operation_id) <> ''),
    expected_revision bigint NOT NULL CHECK (expected_revision > 0),
    action text NOT NULL CHECK (btrim(action) <> ''),
    reason text NOT NULL CHECK (btrim(reason) <> ''),
    outcome gateway_registration_object NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK (action NOT IN ('approve','approve_and_enable','enable') OR evidence_id IS NOT NULL),
    PRIMARY KEY (workspace_id, project_id, access_client_id, actor_id, action, operation_id, binding_id, binding_revision),
    FOREIGN KEY (workspace_id, project_id, access_client_id, binding_id, binding_revision)
        REFERENCES gateway_binding_revisions,
    FOREIGN KEY (workspace_id, project_id, access_client_id, binding_id, binding_revision, evidence_id)
        REFERENCES gateway_binding_evidence
);
CREATE TRIGGER gateway_freeze_binding_decisions BEFORE UPDATE OR DELETE
    ON gateway_binding_decisions FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE TABLE gateway_registration_decisions (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    access_client_id text NOT NULL,
    registration_id text NOT NULL,
    item_id text NOT NULL,
    actor_id text NOT NULL CHECK (btrim(actor_id) <> ''),
    operation_id text NOT NULL CHECK (btrim(operation_id) <> ''),
    expected_revision bigint NOT NULL CHECK (expected_revision > 0),
    action text NOT NULL CHECK (btrim(action) <> ''),
    reason text NOT NULL CHECK (btrim(reason) <> ''),
    outcome gateway_registration_object NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (workspace_id, project_id, access_client_id, actor_id, action, operation_id, registration_id, item_id),
    FOREIGN KEY (workspace_id, project_id, access_client_id, registration_id, item_id)
        REFERENCES gateway_registration_items
);
CREATE TRIGGER gateway_freeze_registration_decisions BEFORE UPDATE OR DELETE
    ON gateway_registration_decisions FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE TABLE gateway_registration_resource_decisions (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    resource_id text NOT NULL,
    resource_revision bigint NOT NULL,
    actor_id text NOT NULL CHECK (btrim(actor_id) <> ''),
    operation_id text NOT NULL CHECK (btrim(operation_id) <> ''),
    expected_revision bigint NOT NULL CHECK (expected_revision > 0),
    action text NOT NULL CHECK (btrim(action) <> ''),
    reason text NOT NULL CHECK (btrim(reason) <> ''),
    outcome gateway_registration_object NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (workspace_id, project_id, resource_id, resource_revision, actor_id, action, operation_id),
    FOREIGN KEY (workspace_id, project_id, resource_id, resource_revision)
        REFERENCES gateway_registration_resource_revisions
);
CREATE TRIGGER gateway_freeze_registration_resource_decisions BEFORE UPDATE OR DELETE
    ON gateway_registration_resource_decisions FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE DOMAIN gateway_instance_label AS text CHECK (VALUE COLLATE "C" ~ '^[A-Za-z0-9._-]{1,64}$');

CREATE TABLE gateway_client_instances (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    access_client_id text NOT NULL,
    instance_id uuid NOT NULL,
    app_name gateway_instance_label,
    app_version gateway_instance_label,
    sdk_language text CHECK (sdk_language IN ('go','java','node')),
    sdk_version gateway_instance_label,
    manifest_hash gateway_registration_hash,
    last_seen timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL DEFAULT now() + interval '24 hours',
    CHECK (expires_at >= last_seen + interval '90 seconds'),
    PRIMARY KEY (workspace_id, project_id, access_client_id, instance_id),
    FOREIGN KEY (workspace_id, project_id, access_client_id)
        REFERENCES gateway_access_client_projects(workspace_id, project_id, access_client_id)
);

CREATE INDEX gateway_instances_expiry ON gateway_client_instances (expires_at);
CREATE INDEX gateway_instances_seen ON gateway_client_instances
    (workspace_id, project_id, access_client_id, last_seen DESC, instance_id);

-- The same digest may be submitted under different names and resource kinds.
CREATE FUNCTION gateway_check_registration_candidate() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_TABLE_NAME = 'gateway_requirement_revisions' THEN
        IF EXISTS (
            SELECT FROM gateway_agent_requirements r
            JOIN gateway_registration_candidates c USING (workspace_id, project_id, access_client_id)
            WHERE (r.workspace_id, r.project_id, r.access_client_id, r.id) =
                (NEW.workspace_id, NEW.project_id, NEW.access_client_id, NEW.requirement_id)
              AND c.id = NEW.candidate_id AND c.kind = 'agent' AND c.full_name = r.name
        ) THEN
            RETURN NEW;
        END IF;
    ELSIF EXISTS (
        SELECT FROM gateway_registration_resources r
        JOIN gateway_registration_candidates c USING (workspace_id, project_id)
        WHERE (r.workspace_id, r.project_id, r.id) = (NEW.workspace_id, NEW.project_id, NEW.resource_id)
          AND c.access_client_id = NEW.source_client_id AND c.id = NEW.candidate_id
          AND c.kind = r.kind AND c.full_name = r.namespace || '.' || r.name
    ) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'Candidate does not identify this declaration' USING ERRCODE = '23503';
END;
$$;
CREATE TRIGGER gateway_requirement_candidate BEFORE INSERT ON gateway_requirement_revisions
    FOR EACH ROW EXECUTE FUNCTION gateway_check_registration_candidate();
CREATE TRIGGER gateway_resource_candidate BEFORE INSERT ON gateway_registration_resource_revisions
    FOR EACH ROW EXECUTE FUNCTION gateway_check_registration_candidate();
CREATE TRIGGER gateway_freeze_resource_name BEFORE UPDATE ON gateway_registration_resources
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();
CREATE TRIGGER gateway_freeze_requirement_name BEFORE UPDATE ON gateway_agent_requirements
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

-- Once submitted for testing or approved, a different composition needs a new revision.
CREATE FUNCTION gateway_check_binding_composition() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF (
        SELECT status FROM gateway_binding_revisions
        WHERE (workspace_id, project_id, access_client_id, binding_id, revision) =
            (NEW.workspace_id, NEW.project_id, NEW.access_client_id, NEW.binding_id, NEW.binding_revision)
        FOR UPDATE
    ) NOT IN ('submitted','pending_review','reviewing') THEN
        RAISE EXCEPTION 'Binding composition is sealed' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER gateway_binding_resource_set BEFORE INSERT ON gateway_binding_resources
    FOR EACH ROW EXECUTE FUNCTION gateway_check_binding_composition();
CREATE TRIGGER gateway_binding_member_set BEFORE INSERT ON gateway_binding_members
    FOR EACH ROW EXECUTE FUNCTION gateway_check_binding_composition();

-- Approval precedes a binding. A single isolated trial may cover several
-- items, each pinned to its own composition and optimistic review version.
CREATE TABLE gateway_registration_trials (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    access_client_id text NOT NULL,
    registration_id text NOT NULL,
    id text NOT NULL,
    evidence_id text,
    actor_id text NOT NULL,
    snapshots gateway_registration_object NOT NULL,
    case_versions gateway_registration_object NOT NULL,
    result gateway_registration_object NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (workspace_id,project_id,access_client_id,registration_id,id),
    UNIQUE (workspace_id,project_id,evidence_id),
    FOREIGN KEY (workspace_id,project_id,access_client_id,registration_id) REFERENCES gateway_registrations
);
CREATE TRIGGER gateway_freeze_registration_trials BEFORE UPDATE OR DELETE
    ON gateway_registration_trials FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE TABLE gateway_registration_operations (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    actor_id text NOT NULL,
    action text NOT NULL,
    operation_id text NOT NULL,
    request_hash gateway_registration_hash NOT NULL,
    response gateway_registration_object NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (workspace_id,project_id,actor_id,action,operation_id),
    FOREIGN KEY (workspace_id,project_id) REFERENCES gateway_projects
);
CREATE TRIGGER gateway_freeze_registration_operations BEFORE UPDATE OR DELETE
    ON gateway_registration_operations FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE UNIQUE INDEX gateway_registration_derivative ON gateway_registration_decisions
    (workspace_id,project_id,(outcome->>'managedResourceId')) WHERE action='derive';
CREATE INDEX gateway_registration_managed_pin ON gateway_registration_resource_revisions
    (managed_resource_id,managed_revision) WHERE managed_resource_id IS NOT NULL;
