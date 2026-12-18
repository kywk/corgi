-- B2. Contexts belong to a principal and can span publication revisions.
CREATE TABLE gateway_contexts (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    consumer_id text NOT NULL,
    principal_id text NOT NULL,
    context_id text NOT NULL CHECK (btrim(context_id) <> ''),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, consumer_id, principal_id, context_id),
    FOREIGN KEY (workspace_id, project_id, consumer_id, principal_id) REFERENCES gateway_principals
);

ALTER TABLE gateway_tasks
    ADD COLUMN consumer_id text,
    ADD COLUMN principal_id text,
    ADD COLUMN publication_id text,
    ADD COLUMN publication_revision bigint,
    ADD COLUMN version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    ADD COLUMN cancel_requested_at timestamptz,
    ADD COLUMN reconciliation_pending boolean NOT NULL DEFAULT false,
    ALTER COLUMN key_lineage_id DROP NOT NULL,
    ALTER COLUMN model_id DROP NOT NULL,
    ALTER COLUMN idempotency_key DROP NOT NULL,
    ALTER COLUMN request_hash DROP NOT NULL,
    ADD CHECK (consumer_id IS NOT NULL OR (idempotency_key IS NOT NULL AND request_hash IS NOT NULL)),
    DROP CONSTRAINT gateway_tasks_status_check,
    ADD CONSTRAINT gateway_tasks_status_check CHECK (status IN
        ('queued','running','waiting_input','waiting_auth','cancelling','succeeded','failed','cancelled','rejected')),
    ADD CHECK (num_nonnulls(consumer_id, principal_id, publication_id, publication_revision, a2a_context_id) IN (0,5)),
    ADD CHECK (consumer_id IS NULL OR (key_id IS NULL) = (key_lineage_id IS NULL)),
    ADD FOREIGN KEY (workspace_id, project_id, consumer_id, principal_id, a2a_context_id) REFERENCES gateway_contexts,
    ADD FOREIGN KEY (workspace_id, project_id, publication_id, publication_revision) REFERENCES gateway_publication_revisions,
    ADD CHECK (key_id IS NULL OR key_lineage_id IS NOT NULL),
    ADD COLUMN key_backed boolean GENERATED ALWAYS AS (key_id IS NOT NULL) STORED,
    ADD FOREIGN KEY (consumer_id, key_backed) REFERENCES gateway_consumers(id, key_backed),
    ADD FOREIGN KEY (workspace_id, key_lineage_id, key_id) REFERENCES gateway_keys(workspace_id, lineage_id, id),
    ADD FOREIGN KEY (workspace_id, project_id, consumer_id, key_lineage_id)
        REFERENCES gateway_consumers(workspace_id, project_id, id, lineage_id),
    -- Internal jobs can have a non-credential idempotency namespace.
    ADD COLUMN grant_lineage_id text GENERATED ALWAYS AS (CASE WHEN key_id IS NOT NULL THEN key_lineage_id END) STORED,
    ADD FOREIGN KEY (workspace_id, grant_lineage_id, project_id) REFERENCES gateway_consumers(workspace_id, lineage_id, project_id),
    ADD UNIQUE (workspace_id, project_id, consumer_id, principal_id, publication_id, id);

CREATE TRIGGER gateway_task_binding BEFORE UPDATE OF workspace_id, project_id, consumer_id, principal_id,
    key_id, key_lineage_id, publication_id, publication_revision, a2a_context_id ON gateway_tasks
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE FUNCTION gateway_task_transition() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.status IN ('succeeded','failed','cancelled','rejected') AND NEW.status <> OLD.status THEN
        RAISE EXCEPTION 'Terminal task cannot change state' USING ERRCODE = '23514';
    END IF;
    NEW.version := OLD.version + 1;
    RETURN NEW;
END;
$$;
CREATE TRIGGER gateway_task_transition BEFORE UPDATE OF status, attempt_id, cancel_requested_at,
    reconciliation_pending, version ON gateway_tasks FOR EACH ROW EXECUTE FUNCTION gateway_task_transition();

DROP INDEX gateway_tasks_consumer_idempotency;
DROP INDEX gateway_tasks_a2a_order;
DROP INDEX gateway_tasks_payload_cutoff;
DROP INDEX gateway_tasks_queue;
DROP INDEX gateway_tasks_queue_observation;
CREATE UNIQUE INDEX gateway_tasks_internal_idempotency
    ON gateway_tasks (workspace_id, project_id, user_id, key_lineage_id, idempotency_key) NULLS NOT DISTINCT
    WHERE consumer_id IS NULL;
CREATE INDEX gateway_tasks_consumer_order ON gateway_tasks
    (workspace_id, project_id, consumer_id, principal_id, updated_at DESC, id DESC) WHERE consumer_id IS NOT NULL;
CREATE INDEX gateway_tasks_a2a_order ON gateway_tasks
    (workspace_id, project_id, consumer_id, principal_id, a2a_context_id, updated_at DESC, id DESC)
    WHERE consumer_id IS NOT NULL;
CREATE INDEX gateway_tasks_payload_cutoff ON gateway_tasks (updated_at)
    WHERE payload_purged_at IS NULL AND status IN ('succeeded','failed','cancelled','rejected');
CREATE INDEX gateway_tasks_queue ON gateway_tasks (queue_order)
    WHERE status = 'queued' AND cancel_requested_at IS NULL AND NOT reconciliation_pending;
CREATE INDEX gateway_tasks_queue_observation ON gateway_tasks (queue_observed_at NULLS FIRST, queue_order)
    WHERE status = 'queued' AND cancel_requested_at IS NULL AND NOT reconciliation_pending;

ALTER TABLE gateway_workflow_runs ALTER COLUMN key_lineage_id DROP NOT NULL;
DROP INDEX gateway_workflow_runs_consumer_idempotency;
CREATE UNIQUE INDEX gateway_workflow_runs_consumer_idempotency ON gateway_workflow_runs
    (workspace_id, project_id, user_id, key_lineage_id, start_key) NULLS NOT DISTINCT;

-- Initial sends and both continuation types share one retry namespace.
CREATE TABLE gateway_messages (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    consumer_id text NOT NULL,
    principal_id text NOT NULL,
    publication_id text NOT NULL,
    message_id text NOT NULL CHECK (btrim(message_id) <> ''),
    task_id text NOT NULL,
    seq bigint NOT NULL CHECK (seq > 0),
    action text NOT NULL CHECK (action IN ('send','input','auth')),
    request_hash bytea NOT NULL CHECK (octet_length(request_hash) > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, project_id, consumer_id, principal_id, message_id),
    UNIQUE (task_id, seq),
    CHECK ((seq = 1) = (action = 'send')),
    FOREIGN KEY (workspace_id, project_id, consumer_id, principal_id, publication_id, task_id)
        REFERENCES gateway_tasks(workspace_id, project_id, consumer_id, principal_id, publication_id, id)
);

-- Task-local resume keys are reserved for internal tasks.
CREATE FUNCTION gateway_internal_resume() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT FROM gateway_tasks WHERE id = NEW.task_id AND consumer_id IS NOT NULL) THEN
        RAISE EXCEPTION 'Consumer continuations require a scoped message' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER gateway_internal_resume BEFORE INSERT OR UPDATE OF task_id ON gateway_resumes
    FOR EACH ROW EXECUTE FUNCTION gateway_internal_resume();

-- Managed claims retain their lease identity. A remote attempt has no lease,
-- worker, resource claim or model reservation.
ALTER TABLE gateway_attempts
    ADD COLUMN kind text NOT NULL DEFAULT 'managed' CHECK (kind IN ('managed','remote')),
    ADD COLUMN attempt_no bigint NOT NULL CHECK (attempt_no > 0),
    ADD COLUMN started_at timestamptz,
    ADD COLUMN side_effect_at timestamptz,
    ADD COLUMN continuation_at timestamptz,
    ADD COLUMN partial_delivery_at timestamptz,
    ALTER COLUMN node_id DROP NOT NULL,
    ALTER COLUMN lease_version DROP NOT NULL,
    ALTER COLUMN claim_id DROP NOT NULL,
    ALTER COLUMN expires_at DROP NOT NULL,
    ALTER COLUMN pool_id DROP NOT NULL,
    ALTER COLUMN model_version DROP NOT NULL,
    ALTER COLUMN model_route DROP NOT NULL,
    ALTER COLUMN model_reserved DROP NOT NULL,
    ALTER COLUMN model_used DROP NOT NULL,
    ALTER COLUMN model_used DROP DEFAULT,
    ADD CHECK (CASE kind WHEN 'managed' THEN
        num_nulls(node_id, lease_version, claim_id, expires_at, pool_id, model_version,
            model_route, model_reserved, model_used) = 0
        ELSE num_nonnulls(node_id, lease_version, claim_id, expires_at, pool_id, model_version,
            model_route, model_reserved, model_used, claimed_at, worker_pool, worker_slot, worker_provider_id,
            worker_model, agent_resource_manifest_sha256, agent_resource_load_receipt, agent_resource_policy_snapshot_digest) = 0 END),
    ADD UNIQUE (task_id, attempt_no),
    ADD UNIQUE (task_id, id),
    ADD COLUMN remote_id text GENERATED ALWAYS AS (CASE WHEN kind = 'remote' THEN id END) STORED UNIQUE;

CREATE FUNCTION gateway_managed_attempt_defaults() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.attempt_no := coalesce(NEW.attempt_no, NEW.lease_version);
    NEW.model_used := coalesce(NEW.model_used, 0);
    RETURN NEW;
END;
$$;
CREATE TRIGGER gateway_managed_attempt_defaults BEFORE INSERT ON gateway_attempts
    FOR EACH ROW WHEN (NEW.kind = 'managed') EXECUTE FUNCTION gateway_managed_attempt_defaults();
CREATE UNIQUE INDEX gateway_attempts_active ON gateway_attempts (task_id) WHERE reclaimed_at IS NULL;
CREATE OR REPLACE VIEW gateway_pool_occupancy AS
    SELECT pool_id, count(*) AS occupied_slots FROM (
        SELECT pool_id FROM gateway_attempts WHERE kind = 'managed' AND reclaimed_at IS NULL
        UNION ALL
        SELECT pool_id FROM gateway_resource_leases WHERE status IN ('active','cancelling')
    ) reservations GROUP BY pool_id;

ALTER TABLE gateway_tasks DROP CONSTRAINT gateway_tasks_attempt_id_fkey,
    ADD FOREIGN KEY (id, attempt_id) REFERENCES gateway_attempts(task_id, id);

CREATE TABLE gateway_remote_attempts (
    attempt_id text PRIMARY KEY REFERENCES gateway_attempts(remote_id),
    agent_id text NOT NULL,
    remote_revision bigint NOT NULL,
    dispatch_id text NOT NULL UNIQUE CHECK (btrim(dispatch_id) <> ''),
    delivery_state text NOT NULL DEFAULT 'pending'
        CHECK (delivery_state IN ('pending','not_delivered','rejected_before_start','delivered','unknown')),
    delivery_evidence jsonb CHECK (jsonb_typeof(delivery_evidence) = 'object'),
    remote_task_id text,
    remote_context_id text,
    reconciliation_state text NOT NULL DEFAULT 'none' CHECK (reconciliation_state IN ('none','pending','resolved')),
    usage_source text NOT NULL DEFAULT 'unknown' CHECK (btrim(usage_source) <> ''),
    usage_count bigint CHECK (usage_count >= 0),
    CHECK (usage_source <> 'unknown' OR usage_count IS NULL),
    CHECK (delivery_state <> 'unknown' OR reconciliation_state = 'pending'),
    CHECK (delivery_state NOT IN ('not_delivered','rejected_before_start') OR delivery_evidence IS NOT NULL),
    FOREIGN KEY (agent_id, remote_revision) REFERENCES gateway_remote_approvals
);
-- The reverse FK requires the dispatch snapshot before the assigning transaction commits.
ALTER TABLE gateway_attempts ADD FOREIGN KEY (remote_id) REFERENCES gateway_remote_attempts(attempt_id)
    DEFERRABLE INITIALLY DEFERRED;
CREATE TRIGGER gateway_remote_attempt_binding BEFORE UPDATE OF attempt_id, agent_id, remote_revision, dispatch_id
    ON gateway_remote_attempts FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE TRIGGER gateway_attempt_binding BEFORE UPDATE OF task_id, kind, attempt_no ON gateway_attempts
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

CREATE FUNCTION gateway_check_remote_member() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (
        SELECT FROM gateway_attempts a JOIN gateway_tasks t ON t.id = a.task_id
        WHERE a.id = NEW.attempt_id AND t.publication_id IS NOT NULL AND NOT EXISTS (
            SELECT FROM gateway_publication_members m
            WHERE (m.workspace_id, m.project_id, m.publication_id, m.revision, m.agent_id, m.remote_revision)
                = (t.workspace_id, t.project_id, t.publication_id, t.publication_revision, NEW.agent_id, NEW.remote_revision)
        )
    ) THEN
        RAISE EXCEPTION 'Remote revision outside task publication' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER gateway_remote_member BEFORE INSERT ON gateway_remote_attempts
    FOR EACH ROW EXECUTE FUNCTION gateway_check_remote_member();

-- A task owns its principal and context; a binding never replaces that identity.
ALTER TABLE gateway_tasks ADD UNIQUE
    (workspace_id, project_id, consumer_id, principal_id, publication_id, publication_revision, id);

CREATE TABLE gateway_task_binding_pins (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    access_client_id text NOT NULL,
    consumer_id text NOT NULL,
    principal_id text NOT NULL,
    publication_id text NOT NULL,
    publication_revision bigint NOT NULL,
    task_id text PRIMARY KEY,
    binding_id text NOT NULL,
    binding_revision bigint NOT NULL,
    resolution_source text NOT NULL CHECK (resolution_source IN ('manifest','discover','a2a','oauth','mcp')),
    manifest_hash gateway_registration_hash,
    authorization_snapshot gateway_registration_object NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK ((resolution_source = 'manifest') = (manifest_hash IS NOT NULL)),
    UNIQUE (workspace_id, project_id, access_client_id, binding_id, binding_revision, task_id),
    FOREIGN KEY (workspace_id, project_id, consumer_id, principal_id, publication_id, publication_revision, task_id)
        REFERENCES gateway_tasks(workspace_id, project_id, consumer_id, principal_id, publication_id, publication_revision, id),
    FOREIGN KEY (workspace_id, project_id, access_client_id, consumer_id)
        REFERENCES gateway_consumers(workspace_id, project_id, access_client_id, id),
    FOREIGN KEY (workspace_id, project_id, access_client_id, binding_id, binding_revision, publication_id, publication_revision)
        REFERENCES gateway_binding_revisions(workspace_id, project_id, access_client_id, binding_id, revision, publication_id, publication_revision),
    FOREIGN KEY (workspace_id, project_id, access_client_id, manifest_hash) REFERENCES gateway_client_manifests
);
CREATE TRIGGER gateway_freeze_task_binding BEFORE UPDATE ON gateway_task_binding_pins
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

-- Retries can select different approved members. Keep each attempt's decision.
CREATE TABLE gateway_task_binding_members (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    access_client_id text NOT NULL,
    binding_id text NOT NULL,
    binding_revision bigint NOT NULL,
    task_id text NOT NULL,
    attempt_id text NOT NULL,
    agent_id text NOT NULL,
    authorization_snapshot gateway_registration_object NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (task_id, attempt_id),
    FOREIGN KEY (task_id, attempt_id) REFERENCES gateway_attempts(task_id, id),
    FOREIGN KEY (workspace_id, project_id, access_client_id, binding_id, binding_revision, task_id)
        REFERENCES gateway_task_binding_pins(workspace_id, project_id, access_client_id, binding_id, binding_revision, task_id),
    FOREIGN KEY (workspace_id, project_id, access_client_id, binding_id, binding_revision, agent_id)
        REFERENCES gateway_binding_members
);
CREATE TRIGGER gateway_freeze_task_binding_member BEFORE UPDATE ON gateway_task_binding_members
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();

-- Only accepted node attempts can originate a consumer tool turn.
ALTER TABLE gateway_attempts ADD COLUMN consumer_tool_call jsonb;
CREATE UNIQUE INDEX gateway_attempts_consumer_call
    ON gateway_attempts (task_id, (consumer_tool_call->>'toolCallId'))
    WHERE consumer_tool_call IS NOT NULL;
