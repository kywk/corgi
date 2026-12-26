SET LOCAL lock_timeout = '3s';

-- Append only. Concurrent projections never contend on a shared bucket row.
CREATE TABLE monitoring_rollup_dirty (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id text NOT NULL,
    bucket timestamptz NOT NULL
);

-- Each non-null duration is one exact histogram bin, weighted by samples.
-- Capacity belongs to the source only and has no consumer project.
CREATE TABLE monitoring_rollups (
    grain text NOT NULL CHECK (grain IN ('minute','hour','day')),
    bucket timestamptz NOT NULL,
    workspace_id text NOT NULL,
    project_id text,
    source_project_id text NOT NULL,
    basis text NOT NULL CHECK (basis IN ('accepted','completed','dispatched','ended','capacity')),
    dimensions jsonb NOT NULL,
    duration_us bigint CHECK (duration_us >= 0),
    samples bigint NOT NULL,
    observed_us bigint NOT NULL DEFAULT 0,
    online_us bigint NOT NULL DEFAULT 0,
    occupied_slot_us bigint NOT NULL DEFAULT 0,
    capacity_slot_us bigint NOT NULL DEFAULT 0,
    saturated_us bigint NOT NULL DEFAULT 0,
    peak integer,
    updated_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    CHECK ((basis = 'capacity') = (project_id IS NULL))
);
CREATE INDEX monitoring_rollups_window ON monitoring_rollups (workspace_id, grain, bucket);
CREATE INDEX monitoring_rollups_history ON monitoring_rollups (grain, basis, bucket);

CREATE INDEX monitoring_rollup_accepted ON monitoring_task_facts (workspace_id, accepted_at);
CREATE INDEX monitoring_rollup_completed ON monitoring_task_facts (workspace_id, completed_at);
CREATE INDEX monitoring_rollup_dispatched ON monitoring_attempt_facts (workspace_id, dispatched_at);
CREATE INDEX monitoring_rollup_ended ON monitoring_attempt_facts (workspace_id, ended_at);
CREATE INDEX monitoring_rollup_capacity ON monitoring_capacity_intervals
    USING gist (tstzrange(started_at, ended_at, '[)'));

CREATE FUNCTION monitoring_mark_rollup() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    item record;
    lo timestamptz;
    hi timestamptz;
BEGIN
    IF TG_TABLE_NAME = 'monitoring_capacity_intervals' THEN
        -- Extending a continuous observation changes only its tail.
        IF TG_OP = 'UPDATE' AND (to_jsonb(OLD) - 'ended_at') = (to_jsonb(NEW) - 'ended_at') THEN
            lo := least(OLD.ended_at, NEW.ended_at);
            hi := greatest(OLD.ended_at, NEW.ended_at);
            INSERT INTO monitoring_rollup_dirty(workspace_id, bucket)
            SELECT NEW.workspace_id, b FROM generate_series(date_trunc('minute', lo),
                hi - interval '1 microsecond', interval '1 minute') b WHERE hi > lo;
            RETURN NULL;
        END IF;
        FOR item IN SELECT OLD.* WHERE TG_OP <> 'INSERT'
                    UNION SELECT NEW.* WHERE TG_OP <> 'DELETE' LOOP
            INSERT INTO monitoring_rollup_dirty(workspace_id, bucket)
            SELECT item.workspace_id, b FROM generate_series(date_trunc('minute', item.started_at),
                item.ended_at - interval '1 microsecond', interval '1 minute') b
            WHERE item.ended_at > item.started_at;
        END LOOP;
    ELSIF TG_TABLE_NAME = 'monitoring_task_facts' THEN
        FOR item IN SELECT OLD.* WHERE TG_OP <> 'INSERT'
                    UNION SELECT NEW.* WHERE TG_OP <> 'DELETE' LOOP
            INSERT INTO monitoring_rollup_dirty(workspace_id, bucket)
            SELECT DISTINCT item.workspace_id, date_trunc('minute', t)
            FROM unnest(ARRAY[item.accepted_at, item.completed_at]) t WHERE t IS NOT NULL;
            -- Attempt dimensions also depend on the task's routing evidence.
            IF TG_OP <> 'UPDATE' OR
                (OLD.workspace_id, OLD.project_id, OLD.task_id, OLD.target, OLD.revision, OLD.group_id, OLD.parent_task_id) IS DISTINCT FROM
                (NEW.workspace_id, NEW.project_id, NEW.task_id, NEW.target, NEW.revision, NEW.group_id, NEW.parent_task_id) THEN
                INSERT INTO monitoring_rollup_dirty(workspace_id, bucket)
                SELECT DISTINCT item.workspace_id, date_trunc('minute', t)
                FROM monitoring_attempt_facts a,
                     unnest(ARRAY[a.dispatched_at, a.ended_at]) t
                WHERE (a.workspace_id,a.project_id,a.task_id) =
                      (item.workspace_id,item.project_id,item.task_id) AND t IS NOT NULL;
            END IF;
        END LOOP;
    ELSE
        FOR item IN SELECT OLD.* WHERE TG_OP <> 'INSERT'
                    UNION SELECT NEW.* WHERE TG_OP <> 'DELETE' LOOP
            INSERT INTO monitoring_rollup_dirty(workspace_id, bucket)
            SELECT DISTINCT item.workspace_id, date_trunc('minute', t)
            FROM unnest(ARRAY[item.dispatched_at, item.ended_at]) t WHERE t IS NOT NULL;
        END LOOP;
    END IF;
    RETURN NULL;
END;
$$;

CREATE TRIGGER monitoring_task_rollup AFTER INSERT OR UPDATE OR DELETE ON monitoring_task_facts
    FOR EACH ROW EXECUTE FUNCTION monitoring_mark_rollup();
CREATE TRIGGER monitoring_attempt_rollup AFTER INSERT OR UPDATE OR DELETE ON monitoring_attempt_facts
    FOR EACH ROW EXECUTE FUNCTION monitoring_mark_rollup();
CREATE TRIGGER monitoring_capacity_rollup AFTER INSERT OR UPDATE OR DELETE ON monitoring_capacity_intervals
    FOR EACH ROW EXECUTE FUNCTION monitoring_mark_rollup();
