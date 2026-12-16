-- The gateway_tasks row is the serialization point for both publication
-- and subscription changes. Never copy payloads, result URLs or errors.
CREATE TABLE gateway_task_events (
    task_id text NOT NULL REFERENCES gateway_tasks(id) ON DELETE CASCADE,
    seq bigint NOT NULL CHECK (seq > 0),
    event_id uuid NOT NULL DEFAULT gen_random_uuid() UNIQUE,
    kind text NOT NULL CHECK (kind IN ('status','artifact')),
    status text NOT NULL,
    reason_code text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (task_id, seq),
    UNIQUE (task_id, seq, event_id)
);

CREATE TABLE gateway_task_subscriptions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    task_id text NOT NULL REFERENCES gateway_tasks(id) ON DELETE CASCADE,
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    user_id text NOT NULL,
    consumer_id text NOT NULL,
    principal_id text NOT NULL,
    destination_id text NOT NULL,
    cancelled_at timestamptz,
    UNIQUE (task_id, id)
);
CREATE UNIQUE INDEX gateway_task_active_destination ON gateway_task_subscriptions
    (task_id, consumer_id, principal_id, destination_id) WHERE cancelled_at IS NULL;

CREATE TABLE gateway_task_deliveries (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    subscription_id uuid NOT NULL,
    task_id text NOT NULL,
    seq bigint NOT NULL,
    event_id uuid NOT NULL,
    state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending','sent','dead','cancelled')),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    lease uuid,
    reason text NOT NULL DEFAULT '' CHECK (reason IN ('','retry','denied','exhausted','cancelled')),
    UNIQUE (subscription_id, event_id),
    FOREIGN KEY (task_id, subscription_id) REFERENCES gateway_task_subscriptions(task_id,id) ON DELETE CASCADE,
    FOREIGN KEY (task_id,seq,event_id) REFERENCES gateway_task_events(task_id,seq,event_id) ON DELETE CASCADE
);
CREATE INDEX gateway_task_due ON gateway_task_deliveries(next_attempt_at,id) WHERE state='pending';
CREATE INDEX gateway_task_pending_order ON gateway_task_deliveries(subscription_id,seq) WHERE state='pending';

CREATE FUNCTION gateway_publish_task_event() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    last_seq bigint;
BEGIN
    IF TG_OP = 'UPDATE' AND (OLD.status, OLD.reason_code) IS NOT DISTINCT FROM
                              (NEW.status, NEW.reason_code) THEN
        RETURN NEW;
    END IF;

    SELECT coalesce(max(seq),0) INTO last_seq FROM gateway_task_events WHERE task_id=NEW.id;
    -- A successful transition announces the artifact by task identity before
    -- the terminal status. Resolution and expiry checks belong to the reader.
    WITH emitted AS (
        INSERT INTO gateway_task_events(task_id,seq,kind,status,reason_code)
        SELECT NEW.id, last_seq + row_number() OVER (ORDER BY n), k, NEW.status,
               CASE WHEN NEW.reason_code ~ '^[a-zA-Z0-9_.-]{1,64}$' THEN NEW.reason_code ELSE '' END
        FROM (VALUES (1,'artifact'), (2,'status')) AS kinds(n,k)
        WHERE k='status' OR (NEW.status IN ('succeeded','completed') AND
                             (TG_OP='INSERT' OR OLD.status IS DISTINCT FROM NEW.status))
        RETURNING task_id,seq,event_id
    )
    INSERT INTO gateway_task_deliveries(subscription_id,task_id,seq,event_id)
    SELECT s.id,e.task_id,e.seq,e.event_id FROM emitted e
    JOIN gateway_task_subscriptions s USING (task_id)
    WHERE s.cancelled_at IS NULL;
    RETURN NEW;
END;
$$;

CREATE TRIGGER gateway_publish_task_event
AFTER INSERT OR UPDATE OF status,reason_code ON gateway_tasks
FOR EACH ROW EXECUTE FUNCTION gateway_publish_task_event();

-- Workflow migrations extend this projection with their per-target task pins.
CREATE VIEW gateway_execution_binding_pins AS
    SELECT workspace_id, project_id, access_client_id, binding_id, binding_revision, task_id
    FROM gateway_task_binding_pins;

-- V18 constrains this flag against the immutable task ownership snapshot.
-- Only accepted child tasks may drain after archival.
ALTER TABLE gateway_projects ADD COLUMN is_subproject boolean NOT NULL DEFAULT false;

-- The queue and running attempts share the same closed set of allowed states.
-- Disabled work may finish but cannot be issued again until re-enabled.
CREATE VIEW gateway_execution_bindings AS
    SELECT p.*, m.agent_id, m.permission_ceiling,
           b.status <> 'disabled' AND NOT deps.paused AS dispatchable
    FROM gateway_execution_binding_pins p
    JOIN gateway_binding_members m USING (workspace_id, project_id, access_client_id, binding_id, binding_revision)
    JOIN gateway_binding_revisions b ON
        (b.workspace_id,b.project_id,b.access_client_id,b.binding_id,b.revision) =
        (p.workspace_id,p.project_id,p.access_client_id,p.binding_id,p.binding_revision)
    JOIN gateway_tasks t ON (t.workspace_id,t.project_id,t.id)=(p.workspace_id,p.project_id,p.task_id)
    JOIN gateway_workspaces w ON w.id=p.workspace_id AND w.status='active'
    JOIN gateway_projects j ON j.workspace_id=w.id AND j.id=p.project_id AND (j.status='active' OR (j.status='archived' AND j.is_subproject))
        -- A live lease retains its approved version. Current policy is also
        -- enforced at each model, tool and resource boundary.
        AND b.policy_snapshot->'policyRevision'=to_jsonb(t.policy_version)
        AND (t.status='running' OR t.policy_version=j.policy_version OR EXISTS (
            SELECT FROM gateway_policy_versions v
            WHERE (v.workspace_id,v.project_id,v.version)=(t.workspace_id,t.project_id,t.policy_version)
              AND v.policy-'model_request_budget'-'max_concurrency'=j.policy-'model_request_budget'-'max_concurrency'))
        AND coalesce(b.policy_snapshot->>'capability',t.capability)=t.capability
    JOIN gateway_publications pub ON (pub.workspace_id,pub.project_id,pub.id) =
        (p.workspace_id,p.project_id,b.publication_id) AND pub.enabled
    JOIN gateway_access_clients ac ON ac.workspace_id=w.id AND ac.id=p.access_client_id AND ac.enabled
    JOIN gateway_access_client_projects cp ON (cp.workspace_id,cp.project_id,cp.access_client_id) =
        (p.workspace_id,p.project_id,p.access_client_id) AND cp.enabled
        AND (CASE WHEN t.resume_input IS NULL THEN 'invoke' ELSE 'resume' END)=ANY(cp.actions)
        AND ('*'=ANY(cp.targets) OR pub.alias=ANY(cp.targets))
    JOIN gateway_agent_grants g ON g.workspace_id=p.workspace_id AND g.agent_id=m.agent_id
        AND g.enabled AND b.policy_snapshot->'grants'->m.agent_id = to_jsonb(g.revision)
    JOIN LATERAL (
        SELECT coalesce(bool_or(r.status='disabled'),false) AS paused,
               coalesce(bool_and(CASE WHEN br.source='platform'
                   THEN pg.resource_id IS NOT NULL AND pg.revoked_at IS NULL
                   ELSE ng.can_reference IS TRUE AND r.status IS NOT NULL AND r.status IN ('enabled','disabled','retired') END),true) AS allowed
        FROM gateway_binding_resources br
        LEFT JOIN gateway_registration_resource_revisions r ON
            (r.workspace_id,r.project_id,r.resource_id,r.revision) =
            (br.workspace_id,br.project_id,br.project_resource_id,br.resource_revision)
        LEFT JOIN gateway_registration_resources rr ON
            (rr.workspace_id,rr.project_id,rr.id)=(br.workspace_id,br.project_id,br.project_resource_id)
        LEFT JOIN gateway_namespace_grants ng ON
            (ng.workspace_id,ng.project_id,ng.namespace,ng.access_client_id)=
            (rr.workspace_id,rr.project_id,rr.namespace,br.access_client_id)
        LEFT JOIN gateway_platform_resource_grants pg ON
            (pg.workspace_id,pg.project_id,pg.access_client_id,pg.resource_id,pg.resource_revision) =
            (br.workspace_id,br.project_id,br.access_client_id,br.platform_resource_id,br.resource_revision)
        WHERE (br.workspace_id,br.project_id,br.access_client_id,br.binding_id,br.binding_revision) =
              (p.workspace_id,p.project_id,p.access_client_id,p.binding_id,p.binding_revision)
    ) deps ON deps.allowed
    WHERE b.status IN ('enabled','disabled','retired');

-- Keep the authorization joins out of the scheduler's join search. The
-- task predicate stays inside the function so both pin sources use their
-- task indexes. No permission result is cached across statements.
CREATE FUNCTION gateway_task_bindings(requested_task text)
RETURNS SETOF gateway_execution_bindings
LANGUAGE sql STABLE STRICT ROWS 4
SET join_collapse_limit = 3
AS $$
    SELECT * FROM gateway_execution_bindings WHERE task_id=requested_task
$$;

-- Keep cancellation evidence separate from the public status/artifact stream.
CREATE TABLE gateway_task_binding_revocations (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    access_client_id text NOT NULL,
    binding_id text NOT NULL,
    binding_revision bigint NOT NULL,
    task_id text NOT NULL,
    event_seq bigint NOT NULL,
    actor_id text NOT NULL CHECK (btrim(actor_id) <> ''),
    outcome text NOT NULL CHECK (outcome IN ('requested','confirmed','unconfirmed','failed')),
    reason text NOT NULL CHECK (btrim(reason) <> ''),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (task_id, event_seq, outcome),
    FOREIGN KEY (task_id, event_seq) REFERENCES gateway_task_events,
    FOREIGN KEY (workspace_id, project_id, access_client_id, binding_id, binding_revision)
        REFERENCES gateway_binding_revisions
);
-- An event must reference the actual task pin, including workflow tasks.
CREATE FUNCTION gateway_check_revocation_pin() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (SELECT FROM gateway_execution_binding_pins p WHERE
        (p.workspace_id,p.project_id,p.access_client_id,p.binding_id,p.binding_revision,p.task_id) =
        (NEW.workspace_id,NEW.project_id,NEW.access_client_id,NEW.binding_id,NEW.binding_revision,NEW.task_id)) THEN
        RAISE EXCEPTION 'Revocation without matching task pin' USING ERRCODE = '23503';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER gateway_check_revocation_pin BEFORE INSERT ON gateway_task_binding_revocations
    FOR EACH ROW EXECUTE FUNCTION gateway_check_revocation_pin();
CREATE TRIGGER gateway_freeze_task_revocations BEFORE UPDATE ON gateway_task_binding_revocations
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();
