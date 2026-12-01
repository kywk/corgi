ALTER TABLE gateway_attempts ADD COLUMN agent_resource_policy_snapshot_digest text
    CHECK (agent_resource_policy_snapshot_digest IS NULL OR (
        agent_resource_policy_snapshot_digest ~ '^[0-9a-f]{64}$'
        AND agent_resource_manifest_sha256 IS NOT NULL));

CREATE TABLE gateway_task_agent_resource_pins (
    task_id text NOT NULL REFERENCES gateway_tasks(id) ON DELETE CASCADE,
    resource_id text NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    PRIMARY KEY (task_id, resource_id, revision)
);
CREATE INDEX gateway_task_agent_resource_pins_by_resource
    ON gateway_task_agent_resource_pins(resource_id, task_id);

-- Retention may strip the task snapshot; it must not erase its policy pins.
CREATE FUNCTION gateway_task_agent_resource_refs(snapshot jsonb)
RETURNS TABLE(resource_id text, revision bigint) LANGUAGE sql IMMUTABLE STRICT AS $$
    SELECT e #>> '{ref,resource_id}', (e #>> '{ref,revision}')::bigint
    FROM jsonb_array_elements(snapshot #> '{agent_resources,entries}') e
    WHERE e ? 'ref'
    UNION
    SELECT d->>'resource_id', (d->>'resource_revision')::bigint
    FROM jsonb_array_elements(snapshot #> '{agent_resource_policy,decisions}') d
    WHERE (d->>'included')::boolean OR (d->>'hard_controls')::boolean OR d->>'state'='required'
$$;

INSERT INTO gateway_task_agent_resource_pins (task_id, resource_id, revision)
    SELECT t.id, pin.resource_id, pin.revision FROM gateway_tasks t
    CROSS JOIN LATERAL gateway_task_agent_resource_refs(t.agent_snapshot) pin;

CREATE FUNCTION gateway_index_task_agent_resources() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO gateway_task_agent_resource_pins (task_id, resource_id, revision)
        SELECT NEW.id, pin.resource_id, pin.revision
        FROM gateway_task_agent_resource_refs(NEW.agent_snapshot) pin;
    RETURN NEW;
END
$$;

CREATE TRIGGER gateway_task_agent_resource_index AFTER INSERT ON gateway_tasks
    FOR EACH ROW WHEN (NEW.agent_snapshot IS NOT NULL) EXECUTE FUNCTION gateway_index_task_agent_resources();

ALTER TABLE gateway_agent_resource_policy_emergency_targets
    ADD FOREIGN KEY (task_id, lease_version) REFERENCES gateway_attempts(task_id, lease_version);
CREATE INDEX gateway_agent_resource_policy_emergency_targets_by_task
    ON gateway_agent_resource_policy_emergency_targets(task_id);
CREATE UNIQUE INDEX gateway_agent_resource_policy_emergency_targets_by_attempt
    ON gateway_agent_resource_policy_emergency_targets(disable_id, attempt_id, lease_version)
    WHERE attempt_id <> '';
CREATE INDEX gateway_agent_resource_policy_emergency_unconfirmed
    ON gateway_agent_resource_policy_emergency_targets(attempt_id, lease_version)
    WHERE state = 'cancel_requested';

CREATE INDEX gateway_attempts_active_resource_policy ON gateway_attempts(node_id, task_id)
    WHERE reclaimed_at IS NULL AND agent_resource_policy_snapshot_digest IS NOT NULL;
