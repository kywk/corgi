CREATE TABLE gateway_release_governance (
    project_id text PRIMARY KEY,
    enabled boolean NOT NULL,
    version bigint NOT NULL DEFAULT 1
);

CREATE TABLE gateway_release_revisions (
    project_id text NOT NULL,
    workspace_id text NOT NULL,
    agent_id text NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    published_at timestamptz NOT NULL,
    published_by text NOT NULL DEFAULT '',
    change_reason_code text NOT NULL,
    settings jsonb CHECK (jsonb_typeof(settings) = 'object'),
    draft_id text NOT NULL DEFAULT '',
    draft_version bigint NOT NULL DEFAULT 0,
    restored_from_revision bigint NOT NULL DEFAULT 0,
    preflight jsonb,
    review jsonb,
    PRIMARY KEY (project_id, workspace_id, agent_id, revision),
    CHECK ((project_id = '') = (workspace_id = ''))
);

CREATE TABLE gateway_release_catalog_scopes (
    project_id text NOT NULL,
    workspace_id text NOT NULL,
    agent_id text NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (project_id, workspace_id, agent_id, revision)
);

CREATE TABLE gateway_release_drafts (
    id text PRIMARY KEY,
    project_id text NOT NULL,
    workspace_id text NOT NULL,
    agent_id text NOT NULL,
    version bigint NOT NULL DEFAULT 1,
    base_revision bigint NOT NULL CHECK (base_revision >= 0),
    settings jsonb CHECK (jsonb_typeof(settings) = 'object'),
    platform_only boolean NOT NULL,
    change_reason_code text NOT NULL,
    author_id text NOT NULL,
    editor_ids text[] NOT NULL DEFAULT '{}',
    updated_at timestamptz NOT NULL,
    restored_from_revision bigint NOT NULL DEFAULT 0,
    published_revision bigint NOT NULL DEFAULT 0,
    preflight jsonb,
    dependency_hash bytea,
    CHECK ((project_id = '') = (workspace_id = ''))
);
CREATE INDEX gateway_release_draft_order
    ON gateway_release_drafts(project_id, workspace_id, agent_id, updated_at DESC, id DESC);

CREATE TABLE gateway_release_reviews (
    draft_id text NOT NULL REFERENCES gateway_release_drafts(id) ON DELETE CASCADE,
    draft_version bigint NOT NULL,
    preflight_id text NOT NULL,
    rejected boolean NOT NULL,
    review jsonb NOT NULL,
    credential_id text NOT NULL,
    PRIMARY KEY (draft_id, draft_version, preflight_id, rejected)
);

ALTER TABLE gateway_audit
    ADD COLUMN draft_id text NOT NULL DEFAULT '',
    ADD COLUMN draft_version bigint NOT NULL DEFAULT 0,
    ADD COLUMN change_reason_code text NOT NULL DEFAULT '',
    ADD COLUMN revision bigint NOT NULL DEFAULT 0,
    ADD COLUMN previous_revision bigint NOT NULL DEFAULT 0,
    ADD COLUMN restored_from_revision bigint NOT NULL DEFAULT 0;

ALTER TABLE gateway_workspaces ADD COLUMN release_version bigint NOT NULL DEFAULT 1;
CREATE FUNCTION gateway_version_workspace() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.release_version := OLD.release_version + 1;
    RETURN NEW;
END;
$$;
CREATE TRIGGER gateway_workspace_release_version
    BEFORE UPDATE OF enabled ON gateway_workspaces
    FOR EACH ROW WHEN (OLD.enabled IS DISTINCT FROM NEW.enabled) EXECUTE FUNCTION gateway_version_workspace();

CREATE FUNCTION gateway_release_agent_settings(a gateway_company_agents) RETURNS jsonb
    LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN a.deleted_at IS NULL THEN jsonb_build_object(
        'name', a.name, 'enabled', a.enabled, 'capability', a.capability, 'model_id', a.model_id,
        'model_route', a.model_route, 'model_requests', a.model_requests, 'tools', a.tools,
        'harness', a.harness, 'skills', a.skills, 'pricing', jsonb_build_object(
            'kind', a.pricing_kind, 'amount_minor', a.price_amount_minor, 'currency', a.price_currency))
    END
$$;

CREATE FUNCTION gateway_release_assignment_settings(s gateway_workspace_agents) RETURNS jsonb
    LANGUAGE sql STABLE AS $$
    SELECT jsonb_build_object('allow_project_customization', s.allow_project_customization,
        'customization', jsonb_build_object('domain_instructions', s.domain_instructions, 'skills', s.skills))
$$;

INSERT INTO gateway_release_revisions (project_id, workspace_id, agent_id, revision, published_at, change_reason_code, settings)
    SELECT '', '', a.id, 1, now(), 'migration', gateway_release_agent_settings(a) FROM gateway_company_agents a;
INSERT INTO gateway_release_revisions (project_id, workspace_id, agent_id, revision, published_at, change_reason_code, settings)
    SELECT s.project_id, s.workspace_id, s.agent_id, 1, now(), 'migration', gateway_release_assignment_settings(s)
    FROM gateway_workspace_agents s;
INSERT INTO gateway_release_catalog_scopes (project_id, workspace_id, agent_id, revision)
    SELECT project_id, workspace_id, agent_id, 1 FROM gateway_workspace_agents;

CREATE FUNCTION gateway_release_enforced(target_project text, target_agent text) RETURNS boolean
    LANGUAGE sql STABLE SET search_path FROM CURRENT AS $$
    SELECT EXISTS (SELECT 1 FROM gateway_release_governance g WHERE g.enabled AND (
        g.project_id = '' OR g.project_id = target_project OR (target_project = '' AND EXISTS (
            SELECT 1 FROM gateway_workspace_agents s WHERE s.agent_id = target_agent AND s.project_id = g.project_id
        ))
    ))
$$;

-- Link a catalog revision to current assignments and assignments created while it is live.
CREATE FUNCTION gateway_link_catalog_revision() RETURNS trigger
    LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    IF NEW.project_id = '' THEN
        INSERT INTO gateway_release_catalog_scopes (project_id, workspace_id, agent_id, revision)
            SELECT s.project_id, s.workspace_id, NEW.agent_id, NEW.revision
            FROM gateway_workspace_agents s WHERE s.agent_id = NEW.agent_id ON CONFLICT DO NOTHING;
    ELSIF NEW.settings IS NOT NULL THEN
        INSERT INTO gateway_release_catalog_scopes (project_id, workspace_id, agent_id, revision)
            SELECT NEW.project_id, NEW.workspace_id, NEW.agent_id, r.revision
            FROM gateway_release_revisions r WHERE r.project_id = '' AND r.workspace_id = '' AND r.agent_id = NEW.agent_id
            ORDER BY r.revision DESC LIMIT 1 ON CONFLICT DO NOTHING;
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER gateway_release_link_catalog
    AFTER INSERT ON gateway_release_revisions FOR EACH ROW EXECUTE FUNCTION gateway_link_catalog_revision();

-- Capture direct writes from older Gateway binaries too. E2 publishes its primary
-- revision first and only lets the matching projection and catalog side effects through.
CREATE FUNCTION gateway_track_release() RETURNS trigger
    LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    target_project text := '';
    target_workspace text := '';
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
            target_project := OLD.project_id;
            target_workspace := OLD.workspace_id;
            target_agent := OLD.agent_id;
        ELSE
            target_project := NEW.project_id;
            target_workspace := NEW.workspace_id;
            target_agent := NEW.agent_id;
        END IF;
        IF TG_OP <> 'INSERT' THEN before_settings := gateway_release_assignment_settings(OLD); END IF;
        IF TG_OP <> 'DELETE' THEN after_settings := gateway_release_assignment_settings(NEW); END IF;
    END IF;

    IF release_target = jsonb_build_array(target_project, target_workspace, target_agent) THEN
        RETURN NULL;
    END IF;
    catalog_side_effect := target_project <> '' AND COALESCE(release_target = jsonb_build_array('', '', target_agent), false);
    IF NOT catalog_side_effect AND gateway_release_enforced(target_project, target_agent) THEN
        RAISE EXCEPTION 'Release governance requires a draft' USING ERRCODE = 'check_violation';
    END IF;
    IF before_settings IS DISTINCT FROM after_settings THEN
        INSERT INTO gateway_release_revisions
            (project_id, workspace_id, agent_id, revision, published_at, published_by, change_reason_code, settings)
        SELECT target_project, target_workspace, target_agent, COALESCE(max(r.revision), 0) + 1, clock_timestamp(), publisher,
            CASE WHEN catalog_side_effect THEN 'catalog_release' ELSE 'legacy_write' END, after_settings
        FROM gateway_release_revisions r WHERE r.project_id = target_project
            AND r.workspace_id = target_workspace AND r.agent_id = target_agent;
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER gateway_company_agent_release
    AFTER INSERT OR UPDATE OR DELETE ON gateway_company_agents FOR EACH ROW EXECUTE FUNCTION gateway_track_release();
CREATE TRIGGER gateway_workspace_agent_release
    AFTER INSERT OR UPDATE OR DELETE ON gateway_workspace_agents FOR EACH ROW EXECUTE FUNCTION gateway_track_release();

-- A pre-E2 instance can still accept work during a rolling upgrade.
CREATE FUNCTION gateway_version_legacy_submission() RETURNS trigger
    LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    catalog_revision bigint;
    assignment_revision bigint;
BEGIN
    SELECT max(r.revision) FILTER (WHERE r.project_id = ''), max(r.revision) FILTER (WHERE r.project_id <> '')
    INTO catalog_revision, assignment_revision
    FROM gateway_release_revisions r
    WHERE r.agent_id = NEW.agent_id AND ((r.project_id = '' AND r.workspace_id = '')
        OR (r.project_id = NEW.project_id AND r.workspace_id = NEW.workspace_id));
    IF catalog_revision IS NOT NULL AND assignment_revision IS NOT NULL THEN
        NEW.agent_snapshot := NEW.agent_snapshot || jsonb_build_object(
            'agent_revision', catalog_revision, 'assignment_revision', assignment_revision, 'policy_version', NEW.policy_version);
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER gateway_legacy_submission_revision
    BEFORE INSERT ON gateway_tasks FOR EACH ROW
    WHEN (NEW.agent_snapshot IS NOT NULL AND NOT (NEW.agent_snapshot ? 'agent_revision'))
    EXECUTE FUNCTION gateway_version_legacy_submission();
