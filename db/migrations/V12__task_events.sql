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
    FOREIGN KEY (workspace_id, project_id, access_client_id, binding_id, binding_revision, task_id)
        REFERENCES gateway_task_binding_pins(workspace_id, project_id, access_client_id, binding_id, binding_revision, task_id)
);
CREATE TRIGGER gateway_freeze_task_revocations BEFORE UPDATE ON gateway_task_binding_revocations
    FOR EACH ROW EXECUTE FUNCTION gateway_reject_change();
