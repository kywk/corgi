CREATE TABLE gateway_workbench_dispatches (
    task_id text PRIMARY KEY REFERENCES gateway_tasks(id),
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    target_type text NOT NULL CHECK (target_type IN ('agent','group')),
    target_id text NOT NULL CHECK (target_id <> ''),
    publication_revision bigint NOT NULL CHECK (publication_revision > 0),
    strategy text NOT NULL CHECK (strategy IN ('ordered','round_robin')),
    candidate_ids text[] NOT NULL CHECK (cardinality(candidate_ids) > 0),
    candidate_index integer NOT NULL CHECK (candidate_index >= 0 AND candidate_index < cardinality(candidate_ids)),
    provider_id text NOT NULL CHECK (provider_id <> ''),
    provider_model_id text NOT NULL CHECK (provider_model_id <> ''),
    model_version bigint NOT NULL CHECK (model_version > 0),
    initial_snapshot jsonb NOT NULL,
    skipped jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(skipped) = 'array'),
    FOREIGN KEY (workspace_id,project_id) REFERENCES gateway_workbench_projects(workspace_id,id),
    CHECK (target_type='group' OR
        (strategy='ordered' AND cardinality(candidate_ids)=1 AND candidate_ids[1]=target_id))
);

CREATE TABLE gateway_workbench_round_robin (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    group_id text NOT NULL,
    publication_revision bigint NOT NULL CHECK (publication_revision > 0),
    next_index integer NOT NULL CHECK (next_index >= 0),
    PRIMARY KEY (workspace_id,project_id,group_id,publication_revision),
    FOREIGN KEY (workspace_id,project_id) REFERENCES gateway_workbench_projects(workspace_id,id)
);

CREATE TABLE gateway_workbench_dispatch_attempts (
    attempt_id text PRIMARY KEY REFERENCES gateway_attempts(id),
    task_id text NOT NULL REFERENCES gateway_workbench_dispatches(task_id),
    candidate_index integer NOT NULL CHECK (candidate_index >= 0),
    provider_id text NOT NULL CHECK (provider_id <> ''),
    provider_model_id text NOT NULL CHECK (provider_model_id <> ''),
    model_version bigint NOT NULL CHECK (model_version > 0),
    agent_snapshot jsonb NOT NULL,
    outcome text NOT NULL DEFAULT 'running' CHECK
        (outcome IN ('running','succeeded','failed','not_sent','unknown','waiting_input','cancelled')),
    reason_code text NOT NULL DEFAULT ''
);

CREATE INDEX gateway_workbench_dispatch_attempts_task ON gateway_workbench_dispatch_attempts(task_id);

-- Keep dispatch identities and version metadata when the existing task
-- retention policy purges execution material.
CREATE FUNCTION gateway_workbench_dispatch_snapshot_metadata(snapshot jsonb) RETURNS jsonb
LANGUAGE sql IMMUTABLE STRICT AS $$
    SELECT (snapshot - ARRAY['harness','domain_instructions','skills','tools','agent_resources'])
        || jsonb_strip_nulls(jsonb_build_object('agent_resources',gateway_agent_resource_metadata(snapshot->'agent_resources')))
$$;

CREATE FUNCTION gateway_workbench_purge_dispatch_payload() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE gateway_workbench_dispatches
    SET initial_snapshot=jsonb_set(initial_snapshot,'{agent_snapshot}',
        gateway_workbench_dispatch_snapshot_metadata(initial_snapshot->'agent_snapshot'))
    WHERE task_id=NEW.id;
    UPDATE gateway_workbench_dispatch_attempts
    SET agent_snapshot=gateway_workbench_dispatch_snapshot_metadata(agent_snapshot)
    WHERE task_id=NEW.id;
    RETURN NEW;
END
$$;

CREATE TRIGGER gateway_workbench_dispatch_payload_retention AFTER UPDATE OF payload_purged_at ON gateway_tasks
    FOR EACH ROW WHEN (OLD.payload_purged_at IS NULL AND NEW.payload_purged_at IS NOT NULL)
    EXECUTE FUNCTION gateway_workbench_purge_dispatch_payload();
