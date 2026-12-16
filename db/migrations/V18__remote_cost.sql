-- A fixed task fee owns one hold, including across continuations. Only a proven
-- pre-execution rejection can release it and select another member.
ALTER TABLE gateway_remote_attempts ADD UNIQUE (attempt_id, agent_id, remote_revision);

CREATE TABLE gateway_remote_costs (
    task_id text NOT NULL REFERENCES gateway_tasks(id),
    agent_id text NOT NULL,
    remote_revision bigint NOT NULL,
    attempt_id text UNIQUE,
    reserved_at timestamptz NOT NULL,
    period_start timestamptz NOT NULL,
    period_end timestamptz NOT NULL,
    currency text,
    amount_minor bigint NOT NULL,
    amount_micros bigint GENERATED ALWAYS AS (amount_minor * 1000000) STORED,
    state text NOT NULL DEFAULT 'reserved' CHECK (state IN ('reserved','settled','released')),
    PRIMARY KEY (task_id, agent_id),
    FOREIGN KEY (task_id, attempt_id) REFERENCES gateway_attempts(task_id, id),
    FOREIGN KEY (attempt_id, agent_id, remote_revision)
        REFERENCES gateway_remote_attempts(attempt_id, agent_id, remote_revision),
    FOREIGN KEY (agent_id, remote_revision) REFERENCES gateway_remote_approvals,
    CHECK (period_start <= reserved_at AND reserved_at < period_end),
    CHECK ((currency IS NULL AND amount_minor = 0) OR
           (currency IS NOT NULL AND currency ~ '^[A-Z]{3}$' AND amount_minor > 0)),
    CHECK (state <> 'settled' OR amount_minor = 0 OR attempt_id IS NOT NULL)
);
CREATE UNIQUE INDEX gateway_remote_fee_active ON gateway_remote_costs(task_id) WHERE state <> 'released';
CREATE INDEX gateway_remote_fee_period ON gateway_remote_costs(currency, reserved_at) WHERE state <> 'released';
CREATE TRIGGER gateway_remote_price_binding BEFORE UPDATE OF task_id, agent_id, remote_revision,
    reserved_at, period_start, period_end, currency, amount_minor ON gateway_remote_costs
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

-- Queued cancellation can bypass the dispatcher. Close the reservation in the
-- same transaction as the terminal state, independently of usage reconciliation.
CREATE FUNCTION gateway_close_remote_fee() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE gateway_remote_costs
       SET state = CASE WHEN NEW.status = 'succeeded' THEN 'settled' ELSE 'released' END
     WHERE task_id = NEW.id AND state = 'reserved';
    RETURN NEW;
END;
$$;
CREATE TRIGGER gateway_close_remote_fee AFTER UPDATE OF status ON gateway_tasks
    FOR EACH ROW WHEN (NEW.consumer_id IS NOT NULL AND NEW.model_id IS NULL
        AND NEW.status IN ('succeeded','failed','cancelled','rejected'))
    EXECUTE FUNCTION gateway_close_remote_fee();

ALTER VIEW gateway_cost_budget_exposure RENAME TO gateway_nonremote_budget_exposure;
CREATE VIEW gateway_cost_budget_exposure AS
    SELECT * FROM gateway_nonremote_budget_exposure
    UNION ALL
    SELECT t.workspace_id, t.project_id, c.currency, c.reserved_at,
           CASE WHEN c.state = 'settled' THEN c.amount_micros ELSE 0 END,
           CASE WHEN c.state = 'reserved' THEN c.amount_micros ELSE 0 END
      FROM gateway_remote_costs c JOIN gateway_tasks t ON t.id = c.task_id
     WHERE c.state <> 'released' AND c.currency IS NOT NULL;

-- SP11. A project projection keeps its role even after leaving a workspace.
-- Composite FKs serialize role changes against concurrent parent/child inserts.
ALTER TABLE gateway_projects
    ADD COLUMN subproject_limit bigint NOT NULL DEFAULT 100 CHECK (subproject_limit > 0),
    ADD COLUMN subproject_policy_revision bigint NOT NULL DEFAULT 1 CHECK (subproject_policy_revision > 0),
    ADD COLUMN is_subproject boolean NOT NULL DEFAULT false,
    ADD UNIQUE (workspace_id, id, is_subproject);
ALTER TABLE gateway_access_clients
    ADD COLUMN subproject_rate_limit bigint NOT NULL DEFAULT 10 CHECK (subproject_rate_limit > 0),
    ADD COLUMN subproject_policy_revision bigint NOT NULL DEFAULT 1 CHECK (subproject_policy_revision > 0),
    ADD COLUMN subproject_local boolean NOT NULL DEFAULT false;
CREATE TRIGGER gateway_client_purpose BEFORE UPDATE OF subproject_local ON gateway_access_clients
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();
ALTER TABLE gateway_access_client_projects
    ADD COLUMN create_subproject boolean NOT NULL DEFAULT false;

CREATE TABLE gateway_subprojects (
    workspace_id text NOT NULL,
    project_id text PRIMARY KEY,
    parent_workspace_id text NOT NULL,
    parent_project_id text NOT NULL CHECK (parent_project_id <> project_id),
    external_id text COLLATE "C" NOT NULL CHECK (external_id ~ '^[A-Za-z0-9_.-]{1,128}$'),
    creator_access_client_id text NOT NULL,
    epoch bigint NOT NULL DEFAULT 1 CHECK (epoch > 0),
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz,
    archived_at timestamptz,
    parent_is_child boolean GENERATED ALWAYS AS (false) STORED,
    UNIQUE (parent_workspace_id, parent_project_id, external_id),
    UNIQUE (parent_workspace_id, parent_project_id, project_id),
    FOREIGN KEY (workspace_id, project_id) REFERENCES gateway_projects,
    FOREIGN KEY (parent_workspace_id, parent_project_id, parent_is_child)
        REFERENCES gateway_projects(workspace_id, id, is_subproject),
    FOREIGN KEY (parent_workspace_id, creator_access_client_id, parent_project_id)
        REFERENCES gateway_access_client_projects
);
CREATE INDEX gateway_subproject_rate ON gateway_subprojects
    (parent_workspace_id, creator_access_client_id, created_at);
CREATE INDEX gateway_subproject_quota ON gateway_subprojects
    (parent_workspace_id, parent_project_id) WHERE archived_at IS NULL;
CREATE TRIGGER gateway_subproject_identity BEFORE UPDATE OF project_id, parent_workspace_id,
    parent_project_id, external_id, creator_access_client_id, created_at OR DELETE ON gateway_subprojects
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE TABLE gateway_subproject_epochs (
    project_id text NOT NULL REFERENCES gateway_subprojects,
    epoch bigint NOT NULL CHECK (epoch > 0),
    workspace_id text NOT NULL,
    started_at timestamptz NOT NULL,
    ended_at timestamptz CHECK (ended_at >= started_at),
    actor_id text NOT NULL CHECK (btrim(actor_id) <> ''),
    is_child boolean GENERATED ALWAYS AS (true) STORED,
    PRIMARY KEY (project_id, epoch),
    UNIQUE (project_id, epoch, workspace_id),
    FOREIGN KEY (workspace_id, project_id, is_child)
        REFERENCES gateway_projects(workspace_id, id, is_subproject)
);
CREATE UNIQUE INDEX gateway_subproject_current ON gateway_subproject_epochs(project_id)
    WHERE ended_at IS NULL;
ALTER TABLE gateway_subprojects ADD FOREIGN KEY (project_id, epoch, workspace_id)
    REFERENCES gateway_subproject_epochs(project_id, epoch, workspace_id) DEFERRABLE INITIALLY DEFERRED;
CREATE TRIGGER gateway_epoch_identity BEFORE UPDATE OF project_id, epoch, workspace_id,
    started_at, actor_id OR DELETE ON gateway_subproject_epochs
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE TABLE gateway_subproject_access (
    grant_id text NOT NULL UNIQUE DEFAULT gen_random_uuid()::text,
    source_workspace_id text NOT NULL,
    access_client_id text NOT NULL,
    project_id text NOT NULL REFERENCES gateway_subprojects,
    derived boolean NOT NULL DEFAULT false,
    independent boolean NOT NULL DEFAULT false,
    denied boolean NOT NULL DEFAULT false,
    can_rename boolean NOT NULL DEFAULT false,
    can_archive boolean NOT NULL DEFAULT false,
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    PRIMARY KEY (source_workspace_id, access_client_id, project_id),
    FOREIGN KEY (source_workspace_id, access_client_id) REFERENCES gateway_access_clients
);
CREATE TRIGGER gateway_subproject_access_identity BEFORE UPDATE OF grant_id, source_workspace_id,
    access_client_id, project_id, derived OR DELETE ON gateway_subproject_access
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE TABLE gateway_subproject_idempotency (
    parent_workspace_id text NOT NULL,
    parent_project_id text NOT NULL,
    access_client_id text NOT NULL,
    idempotency_key text NOT NULL CHECK (btrim(idempotency_key) <> ''),
    request_hash text NOT NULL CHECK (btrim(request_hash) <> ''),
    project_id text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (parent_workspace_id, parent_project_id, access_client_id, idempotency_key),
    FOREIGN KEY (parent_workspace_id, parent_project_id, project_id)
        REFERENCES gateway_subprojects(parent_workspace_id, parent_project_id, project_id),
    FOREIGN KEY (parent_workspace_id, access_client_id, project_id) REFERENCES gateway_subproject_access
);
CREATE TRIGGER gateway_subproject_replay BEFORE UPDATE OR DELETE ON gateway_subproject_idempotency
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

-- A new epoch must match the locked current relation. Close the previous
-- interval at exactly the same instant, including on return to an old owner.
CREATE FUNCTION gateway_check_subproject_epoch() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    current_child gateway_subprojects%ROWTYPE;
BEGIN
    SELECT * INTO STRICT current_child FROM gateway_subprojects WHERE project_id=NEW.project_id FOR UPDATE;
    IF TG_OP='UPDATE' THEN
        IF OLD.ended_at IS NOT NULL OR NEW.ended_at IS NULL OR current_child.epoch <> OLD.epoch+1 THEN
            RAISE EXCEPTION 'Invalid epoch closure' USING ERRCODE='23514';
        END IF;
    ELSIF NEW.ended_at IS NOT NULL OR (NEW.workspace_id, NEW.epoch) <>
            (current_child.workspace_id, current_child.epoch) OR
            (NEW.epoch > 1 AND NOT EXISTS (SELECT FROM gateway_subproject_epochs
             WHERE project_id=NEW.project_id AND epoch=NEW.epoch-1 AND ended_at=NEW.started_at)) THEN
        RAISE EXCEPTION 'Invalid ownership interval' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER gateway_check_epoch BEFORE INSERT OR UPDATE OF ended_at ON gateway_subproject_epochs
    FOR EACH ROW EXECUTE FUNCTION gateway_check_subproject_epoch();

CREATE FUNCTION gateway_bind_subproject() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='INSERT' THEN
        IF NEW.workspace_id <> NEW.parent_workspace_id OR NEW.epoch <> 1 OR NEW.revision <> 1
            OR NEW.archived_at IS NOT NULL THEN
            RAISE EXCEPTION 'Invalid initial subproject' USING ERRCODE='23514';
        END IF;
    ELSIF OLD.archived_at IS NOT NULL OR NEW.epoch <> OLD.epoch+1 OR NEW.workspace_id=OLD.workspace_id THEN
        RAISE EXCEPTION 'Invalid ownership change' USING ERRCODE='23514';
    END IF;
    UPDATE gateway_projects SET is_subproject=true
        WHERE workspace_id=NEW.workspace_id AND id=NEW.project_id AND status='suspended';
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Suspended projection required' USING ERRCODE='23514';
    END IF;
    IF TG_OP='INSERT' THEN
        INSERT INTO gateway_subproject_epochs(project_id,epoch,workspace_id,started_at,actor_id)
            VALUES (NEW.project_id,1,NEW.workspace_id,NEW.created_at,NEW.creator_access_client_id);
        INSERT INTO gateway_subproject_access(source_workspace_id,access_client_id,project_id,derived)
            VALUES (NEW.parent_workspace_id,NEW.creator_access_client_id,NEW.project_id,true);
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER gateway_child_projection AFTER INSERT OR UPDATE OF workspace_id, epoch ON gateway_subprojects
    FOR EACH ROW EXECUTE FUNCTION gateway_bind_subproject();

CREATE FUNCTION gateway_check_subproject_access() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF (NEW.derived OR NEW.can_rename) AND NOT EXISTS (
        SELECT FROM gateway_subprojects WHERE project_id=NEW.project_id
        AND parent_workspace_id=NEW.source_workspace_id AND creator_access_client_id=NEW.access_client_id
    ) THEN
        RAISE EXCEPTION 'Creator required' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER gateway_check_child_access BEFORE INSERT OR UPDATE ON gateway_subproject_access
    FOR EACH ROW EXECUTE FUNCTION gateway_check_subproject_access();

CREATE TABLE gateway_subproject_mappings (
    source_workspace_id text NOT NULL,
    access_client_id text NOT NULL,
    project_id text NOT NULL,
    epoch bigint NOT NULL,
    workspace_id text NOT NULL,
    local_access_client_id text NOT NULL,
    consumer_id text NOT NULL UNIQUE,
    PRIMARY KEY (source_workspace_id, access_client_id, project_id, epoch),
    UNIQUE (workspace_id, local_access_client_id),
    FOREIGN KEY (source_workspace_id, access_client_id, project_id) REFERENCES gateway_subproject_access,
    FOREIGN KEY (project_id, epoch, workspace_id)
        REFERENCES gateway_subproject_epochs(project_id, epoch, workspace_id),
    FOREIGN KEY (workspace_id, project_id, local_access_client_id, consumer_id)
        REFERENCES gateway_consumers(workspace_id, project_id, access_client_id, id)
);
CREATE TRIGGER gateway_mapping_identity BEFORE UPDATE OR DELETE ON gateway_subproject_mappings
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE FUNCTION gateway_check_subproject_mapping() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM FROM gateway_subprojects WHERE project_id=NEW.project_id AND epoch=NEW.epoch
        AND workspace_id=NEW.workspace_id AND archived_at IS NULL FOR SHARE;
    IF NOT FOUND OR NOT EXISTS (SELECT FROM gateway_access_clients WHERE workspace_id=NEW.workspace_id
            AND id=NEW.local_access_client_id AND subproject_local)
        OR NOT EXISTS (SELECT FROM gateway_subproject_access WHERE source_workspace_id=NEW.source_workspace_id
            AND access_client_id=NEW.access_client_id AND project_id=NEW.project_id
            AND NOT denied AND (derived OR independent) FOR SHARE) THEN
        RAISE EXCEPTION 'Inactive or invalid subproject mapping' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER gateway_check_mapping BEFORE INSERT ON gateway_subproject_mappings
    FOR EACH ROW EXECUTE FUNCTION gateway_check_subproject_mapping();

-- Client purpose and consumer identity are immutable. A local execution
-- identity cannot issue credentials or stand in for a source client.
CREATE FUNCTION gateway_require_source_client() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    source_id text;
    source_ws text;
BEGIN
    IF TG_TABLE_NAME='gateway_oauth_clients' THEN
        SELECT workspace_id,access_client_id INTO source_ws,source_id
            FROM gateway_consumers WHERE id=NEW.consumer_id;
    ELSIF TG_TABLE_NAME='gateway_subproject_access' THEN
        source_ws := NEW.source_workspace_id;
        source_id := NEW.access_client_id;
    ELSE
        source_ws := NEW.workspace_id;
        source_id := NEW.access_client_id;
    END IF;
    IF EXISTS (SELECT FROM gateway_access_clients WHERE workspace_id=source_ws
               AND id=source_id AND subproject_local) THEN
        RAISE EXCEPTION 'Execution-only client' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER gateway_lineage_source BEFORE INSERT ON gateway_key_lineages
    FOR EACH ROW EXECUTE FUNCTION gateway_require_source_client();
CREATE TRIGGER gateway_oauth_source BEFORE INSERT ON gateway_oauth_clients
    FOR EACH ROW EXECUTE FUNCTION gateway_require_source_client();
CREATE TRIGGER gateway_access_source BEFORE INSERT ON gateway_subproject_access
    FOR EACH ROW EXECUTE FUNCTION gateway_require_source_client();

-- SP2 replaces only the gateway_tasks blocker. Workflow and linear runs stay closed.
-- A local consumer is shared by the client's keys. Distinct source grants
-- must never share contexts, retry namespaces, events or artifact ownership.
ALTER TABLE gateway_principals DROP CONSTRAINT gateway_principals_check,
    ADD CHECK (kind <> 'service' OR (issuer='service' AND subject=consumer_id)
        OR (issuer='subproject' AND subject<>consumer_id));

ALTER TABLE gateway_tasks
    ADD COLUMN source_key_id text,
    ADD COLUMN source_lineage_id text,
    ADD COLUMN source_consumer_id text,
    ADD COLUMN parent_project_id text,
    ADD COLUMN subproject_epoch bigint,
    ADD COLUMN subproject_access_revision bigint,
    ADD COLUMN subproject_prices jsonb,
    ADD COLUMN subproject_execution boolean GENERATED ALWAYS AS (subproject_epoch IS NOT NULL) STORED,
    ADD CHECK (num_nonnulls(source_key_id,source_lineage_id,source_consumer_id,parent_project_id,
        subproject_epoch,subproject_access_revision,subproject_prices) IN (0,7)),
    ADD CHECK (NOT subproject_execution OR (consumer_id IS NOT NULL AND key_id IS NULL
        AND principal_id=user_id AND subproject_access_revision>0 AND jsonb_typeof(subproject_prices)='object')),
    ADD FOREIGN KEY (workspace_id,project_id,subproject_execution)
        REFERENCES gateway_projects(workspace_id,id,is_subproject),
    ADD FOREIGN KEY (workspace_id,parent_project_id,project_id)
        REFERENCES gateway_subprojects(parent_workspace_id,parent_project_id,project_id),
    ADD FOREIGN KEY (project_id,subproject_epoch,workspace_id)
        REFERENCES gateway_subproject_epochs(project_id,epoch,workspace_id),
    ADD FOREIGN KEY (workspace_id,source_lineage_id,source_key_id)
        REFERENCES gateway_keys(workspace_id,lineage_id,id),
    ADD FOREIGN KEY (workspace_id,parent_project_id,source_consumer_id,source_lineage_id)
        REFERENCES gateway_consumers(workspace_id,project_id,id,lineage_id);
CREATE TRIGGER gateway_freeze_task_source BEFORE UPDATE OF source_key_id,source_lineage_id,
    source_consumer_id,parent_project_id,subproject_epoch,subproject_access_revision,subproject_prices
    ON gateway_tasks FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

-- The binding pin follows the task in the same transaction. Never commit
-- an OAuth-shaped or internal child job without the complete source chain.
CREATE FUNCTION gateway_check_task_source() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM FROM gateway_subprojects s
    JOIN gateway_subproject_mappings m USING(workspace_id,project_id,epoch)
    JOIN gateway_subproject_access a USING(source_workspace_id,access_client_id,project_id)
    JOIN gateway_consumers c ON (c.workspace_id,c.project_id,c.access_client_id,c.id)=
        (m.source_workspace_id,s.parent_project_id,m.access_client_id,NEW.source_consumer_id)
    JOIN gateway_principals p ON (p.workspace_id,p.project_id,p.consumer_id,p.id)=
        (s.workspace_id,s.project_id,m.consumer_id,NEW.principal_id)
    JOIN gateway_task_binding_pins b ON b.task_id=NEW.id AND b.access_client_id=m.local_access_client_id
    JOIN gateway_subproject_bindings x ON
        (x.workspace_id,x.project_id,x.epoch,x.access_client_id,x.local_access_client_id,x.binding_id,x.binding_revision)=
        (m.workspace_id,m.project_id,m.epoch,m.access_client_id,b.access_client_id,b.binding_id,b.binding_revision)
    WHERE (s.workspace_id,s.project_id,s.epoch,m.consumer_id)=
        (NEW.workspace_id,NEW.project_id,NEW.subproject_epoch,NEW.consumer_id)
        AND s.archived_at IS NULL AND m.source_workspace_id=s.parent_workspace_id
        AND (a.derived OR a.independent) AND NOT a.denied AND a.revision=NEW.subproject_access_revision
        AND p.kind='service' AND p.issuer='subproject' AND p.subject=c.id
    FOR SHARE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Invalid task source' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
CREATE CONSTRAINT TRIGGER gateway_task_source AFTER INSERT ON gateway_tasks
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.subproject_execution)
    EXECUTE FUNCTION gateway_check_task_source();

CREATE OR REPLACE FUNCTION gateway_capture_model_cost_key() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    SELECT coalesce(t.source_key_id,t.key_id),coalesce(t.source_lineage_id,t.key_lineage_id)
    INTO NEW.key_id,NEW.key_lineage_id
    FROM gateway_attempts a JOIN gateway_tasks t ON t.id=a.task_id WHERE a.id=NEW.attempt_id;
    RETURN NEW;
END;
$$;
CREATE OR REPLACE FUNCTION gateway_capture_task_cost_key() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    SELECT coalesce(source_key_id,key_id),coalesce(source_lineage_id,key_lineage_id)
    INTO NEW.key_id,NEW.key_lineage_id FROM gateway_tasks WHERE id=NEW.task_id;
    RETURN NEW;
END;
$$;

ALTER TABLE gateway_workflow_runs
    ADD COLUMN subproject_execution boolean GENERATED ALWAYS AS (false) STORED,
    ADD FOREIGN KEY (workspace_id,project_id,subproject_execution)
        REFERENCES gateway_projects(workspace_id,id,is_subproject);
ALTER TABLE gateway_linear_runs
    ADD COLUMN subproject_execution boolean GENERATED ALWAYS AS (false) STORED,
    ADD FOREIGN KEY (workspace_id,project_id,subproject_execution)
        REFERENCES gateway_projects(workspace_id,id,is_subproject);

CREATE TRIGGER gateway_subproject_archived BEFORE UPDATE OF archived_at ON gateway_subprojects
    FOR EACH ROW WHEN (OLD.archived_at IS NOT NULL AND NEW.archived_at IS DISTINCT FROM OLD.archived_at)
    EXECUTE FUNCTION gateway_reject_change();

-- A dedicated consumer cannot be committed without its exact mapping.
CREATE FUNCTION gateway_require_subproject_mapping() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT FROM gateway_access_clients WHERE workspace_id=NEW.workspace_id
            AND id=NEW.access_client_id AND subproject_local)
        AND NOT EXISTS (SELECT FROM gateway_subproject_mappings
            WHERE consumer_id=NEW.id AND workspace_id=NEW.workspace_id
            AND project_id=NEW.project_id AND local_access_client_id=NEW.access_client_id) THEN
        RAISE EXCEPTION 'Missing local consumer mapping' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
CREATE CONSTRAINT TRIGGER gateway_local_consumer_mapping AFTER INSERT ON gateway_consumers
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION gateway_require_subproject_mapping();

-- Initial suspension is different from an administrator pausing an active child.
ALTER TABLE gateway_subprojects ADD COLUMN activated boolean NOT NULL DEFAULT false;

-- One high-water mark per source requirement. A pending revision cannot hide
-- an approved one, and retirement must never fall back to an older approval.
CREATE TABLE gateway_inherited_requirements (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    access_client_id text NOT NULL,
    requirement_id text NOT NULL,
    revision bigint NOT NULL,
    inherited_id text NOT NULL DEFAULT ('req_' || gen_random_uuid()::text),
    removed boolean NOT NULL,
    PRIMARY KEY (workspace_id, project_id, access_client_id, requirement_id),
    FOREIGN KEY (workspace_id, project_id, access_client_id, requirement_id, revision)
        REFERENCES gateway_requirement_revisions
);

CREATE FUNCTION gateway_track_requirement() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    candidate text;
BEGIN
    IF TG_TABLE_NAME='gateway_requirement_revisions' THEN
        candidate := NEW.candidate_id;
    ELSE
        candidate := NEW.id;
    END IF;
    INSERT INTO gateway_inherited_requirements AS h
        (workspace_id,project_id,access_client_id,requirement_id,revision,removed)
    SELECT v.workspace_id,v.project_id,v.access_client_id,v.requirement_id,v.revision,
           c.status IN ('retired','revoked')
    FROM gateway_requirement_revisions v
    JOIN gateway_registration_candidates c ON (c.workspace_id,c.project_id,c.access_client_id,c.id)=
        (v.workspace_id,v.project_id,v.access_client_id,v.candidate_id)
    JOIN gateway_projects p ON (p.workspace_id,p.id)=(v.workspace_id,v.project_id)
    WHERE (v.workspace_id,v.project_id,v.access_client_id,v.candidate_id)=
        (NEW.workspace_id,NEW.project_id,NEW.access_client_id,candidate)
        AND NOT p.is_subproject AND c.kind='agent'
        AND c.status IN ('approved','enabled','disabled','retired','revoked')
    ON CONFLICT (workspace_id,project_id,access_client_id,requirement_id) DO UPDATE
        SET revision=excluded.revision, removed=excluded.removed,
            inherited_id=CASE WHEN h.removed THEN excluded.inherited_id ELSE h.inherited_id END
        WHERE excluded.revision>h.revision OR (excluded.revision=h.revision AND excluded.removed);
    RETURN NEW;
END;
$$;
CREATE TRIGGER gateway_inherit_revision AFTER INSERT ON gateway_requirement_revisions
    FOR EACH ROW EXECUTE FUNCTION gateway_track_requirement();
CREATE TRIGGER gateway_inherit_decision AFTER UPDATE OF status ON gateway_registration_candidates
    FOR EACH ROW WHEN (NEW.kind='agent') EXECUTE FUNCTION gateway_track_requirement();

-- The existing execution chain owns immutable local revisions and resource
-- pins. This lineage records which parent approval the administrator saw.
ALTER TABLE gateway_subproject_mappings ADD UNIQUE
    (source_workspace_id,access_client_id,project_id,epoch,workspace_id,local_access_client_id);
CREATE TABLE gateway_subproject_bindings (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    epoch bigint NOT NULL,
    local_access_client_id text NOT NULL,
    parent_workspace_id text NOT NULL,
    parent_project_id text NOT NULL,
    access_client_id text NOT NULL,
    requirement_id text NOT NULL,
    requirement_revision bigint NOT NULL,
    inherited_id text NOT NULL,
    binding_id text NOT NULL,
    binding_revision bigint NOT NULL,
    child_revision bigint NOT NULL CHECK (child_revision>1),
    PRIMARY KEY (project_id,epoch,access_client_id,inherited_id,child_revision),
    FOREIGN KEY (parent_workspace_id,parent_project_id,project_id)
        REFERENCES gateway_subprojects(parent_workspace_id,parent_project_id,project_id),
    FOREIGN KEY (parent_workspace_id,access_client_id,project_id,epoch,workspace_id,local_access_client_id)
        REFERENCES gateway_subproject_mappings(source_workspace_id,access_client_id,project_id,epoch,workspace_id,local_access_client_id),
    FOREIGN KEY (parent_workspace_id,parent_project_id,access_client_id,requirement_id,requirement_revision)
        REFERENCES gateway_requirement_revisions,
    FOREIGN KEY (workspace_id,project_id,local_access_client_id,binding_id,binding_revision)
        REFERENCES gateway_binding_revisions
);
CREATE TRIGGER gateway_freeze_subproject_binding BEFORE UPDATE OR DELETE ON gateway_subproject_bindings
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();
