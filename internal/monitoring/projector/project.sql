-- Re-read the entire task, including previously acknowledged events. The
-- scheduler tables supply missing history but never classify a prior attempt
-- from the current task status.
WITH events AS (
    SELECT *, CASE attribution
        WHEN 'success' THEN 'success'
        WHEN 'agent_failure' THEN 'failure'
        WHEN 'execution_timeout' THEN 'execution_timeout'
        WHEN 'offline' THEN 'attributed_offline'
        WHEN 'canceled' THEN 'cancelled'
        WHEN 'gateway' THEN 'gateway_error'
        WHEN 'waiting' THEN 'awaiting_input'
        WHEN 'queue_timeout' THEN 'queue_timeout'
        ELSE 'unknown' END AS outcome
    FROM monitoring_events WHERE workspace_id=$1 AND project_id=$2 AND task_id=$3
), spans AS (
    SELECT status, lead(occurred_at) OVER w - occurred_at AS elapsed,
           source_seq = row_number() OVER w AS contiguous
    FROM events WINDOW w AS (ORDER BY source_seq)
), durations AS (
    SELECT bool_and(contiguous AND coalesce(elapsed >= interval '0', true)) AS complete,
           floor(extract(epoch FROM sum(elapsed) FILTER (WHERE status='submitted')) * 1000) AS queue_ms,
           floor(extract(epoch FROM sum(elapsed) FILTER (WHERE status IN ('input-required','auth-required'))) * 1000) AS waiting_ms
    FROM spans
), legacy AS (
    SELECT * FROM scheduler_tasks WHERE workspace_id=$1 AND project_id=$2 AND task_id=$3
), latest AS (
    -- A legacy writer can advance the task without emitting the next event.
    -- Keep the event history for attempts, but do not time an incomplete tail.
    SELECT * FROM events WHERE NOT EXISTS (SELECT FROM legacy WHERE version > events.source_seq)
    ORDER BY source_seq DESC LIMIT 1
), receipts AS (
    SELECT attempt_id, agent_id, issued_at FROM scheduler_execution_receipts
    WHERE workspace_id=$1 AND project_id=$2 AND task_id=$3
), task AS (
    SELECT publication_project_id, parent_task_id, alias, revision, status, accepted_at,
           CASE WHEN event_kind='terminal' THEN occurred_at END AS completed_at,
           CASE WHEN status='submitted' THEN occurred_at END AS queued_at,
           CASE WHEN event_kind IN ('terminal','waiting') THEN outcome ELSE 'unknown' END AS outcome,
           reason, attribution, evidence
    FROM latest
    UNION ALL
    SELECT publication_project_id, parent_task_id, alias, revision, status, created_at,
           CASE WHEN status='completed' THEN r.issued_at END,
           CASE WHEN status='submitted' AND version=1 THEN created_at END,
           CASE status WHEN 'completed' THEN 'success' WHEN 'canceled' THEN 'cancelled'
                WHEN 'input-required' THEN 'awaiting_input' WHEN 'auth-required' THEN 'awaiting_input'
                ELSE 'unknown' END,
           status, CASE status WHEN 'completed' THEN 'success' WHEN 'canceled' THEN 'canceled'
                WHEN 'input-required' THEN 'waiting' WHEN 'auth-required' THEN 'waiting' ELSE 'unknown' END,
           CASE WHEN status='completed' AND r.issued_at IS NOT NULL THEN 'receipt' ELSE 'scheduler_status' END
    FROM legacy CROSS JOIN (SELECT max(issued_at) AS issued_at FROM receipts) r
    WHERE NOT EXISTS (SELECT FROM latest)
), save_task AS (
    INSERT INTO monitoring_task_facts AS f
        (workspace_id,project_id,task_id,source_project_id,parent_task_id,target,revision,group_id,status,
         accepted_at,completed_at,queued_at,queue_ms,waiting_ms,outcome,reason,attribution,evidence)
    SELECT $1,$2,$3,publication_project_id,parent_task_id,alias,revision::text,
           -- The alias owner is fixed. Require the exact publication snapshot,
           -- never infer a historical group from current agent membership.
           (SELECT p.group_id FROM catalog_publication_versions v
            JOIN catalog_published_targets p USING (workspace_id,project_id,alias)
            WHERE (v.workspace_id,v.project_id,v.alias,v.revision)
                = ($1,task.publication_project_id,task.alias,task.revision)),
           status,
           accepted_at,completed_at,queued_at,
           CASE WHEN complete AND EXISTS (SELECT FROM latest) THEN coalesce(queue_ms,0) END,
           CASE WHEN complete AND EXISTS (SELECT FROM latest) THEN coalesce(waiting_ms,0) END,
           outcome,reason,attribution,evidence
    FROM task CROSS JOIN durations
    ON CONFLICT (workspace_id,project_id,task_id) DO UPDATE SET
        source_project_id=excluded.source_project_id, parent_task_id=excluded.parent_task_id,
        target=excluded.target, revision=excluded.revision, group_id=excluded.group_id, status=excluded.status,
        accepted_at=excluded.accepted_at, completed_at=excluded.completed_at,
        queued_at=excluded.queued_at, queue_ms=excluded.queue_ms, waiting_ms=excluded.waiting_ms,
        outcome=excluded.outcome, reason=excluded.reason, attribution=excluded.attribution,
        evidence=excluded.evidence, updated_at=now()
), observed AS (
    SELECT attempt_id, min(dispatched_at) AS dispatched_at, min(started_at) AS started_at,
           max(agent_version) AS agent_version, min(source_seq) AS seq,
           min(agent_id) AS agent_id
    FROM events WHERE attempt_id IS NOT NULL GROUP BY attempt_id
), endings AS (
    SELECT DISTINCT ON (attempt_id) attempt_id, finished_at, outcome, reason, attribution, evidence
    FROM events WHERE attempt_id IS NOT NULL AND finished_at IS NOT NULL
    ORDER BY attempt_id, source_seq DESC
), history AS (
    SELECT attempt_id, agent_id, created_at, finished_at FROM scheduler_task_attempts
    WHERE workspace_id=$1 AND project_id=$2 AND task_id=$3
), attempts AS (
    SELECT attempt_id, coalesce(o.agent_id,h.agent_id) AS agent_id, o.agent_version, o.seq,
           coalesce(o.dispatched_at,h.created_at) AS dispatched_at, o.started_at,
           coalesce(e.finished_at,h.finished_at) AS ended_at,
           e.outcome, e.reason, e.attribution, e.evidence
    FROM observed o FULL JOIN history h USING (attempt_id)
    LEFT JOIN endings e USING (attempt_id)
), ordered AS (
    SELECT *, lag(agent_id) OVER (ORDER BY dispatched_at,seq,attempt_id) AS previous_agent
    FROM attempts WHERE dispatched_at IS NOT NULL AND agent_id IS NOT NULL
), resources AS (
    SELECT attempt_id, a.agent_id,
           string_agg(a.resource_id || '@' || resource_version, ',' ORDER BY position)
               FILTER (WHERE kind='skill') AS skill,
           string_agg(a.resource_id || '@' || resource_version, ',' ORDER BY position)
               FILTER (WHERE kind='harness') AS harness
    FROM scheduler_task_resources a JOIN catalog_resources c
      ON (c.workspace_id,c.project_id,c.resource_id)=(a.workspace_id,a.resource_project_id,a.resource_id)
    WHERE a.workspace_id=$1 AND a.project_id=$2 AND a.task_id=$3 AND confirmed_at IS NOT NULL
    GROUP BY attempt_id,a.agent_id
)
INSERT INTO monitoring_attempt_facts AS f
    (workspace_id,project_id,task_id,attempt_id,source_project_id,agent_id,
     agent_version,skill_version,harness_version,dispatched_at,started_at,ended_at,
     outcome,reason,attribution,evidence,is_first,retry,reassigned)
SELECT $1,$2,$3,a.attempt_id,t.publication_project_id,a.agent_id,
       coalesce(a.agent_version,m.agent_version)::text,v.skill,v.harness,a.dispatched_at,a.started_at,a.ended_at,
       coalesce(a.outcome,CASE WHEN r.issued_at IS NOT NULL THEN 'success' ELSE 'unknown' END),
       coalesce(a.reason,CASE WHEN r.issued_at IS NOT NULL THEN 'completed' ELSE 'unknown' END),
       coalesce(a.attribution,CASE WHEN r.issued_at IS NOT NULL THEN 'success' ELSE 'unknown' END),
       coalesce(a.evidence,CASE WHEN r.issued_at IS NOT NULL THEN 'receipt' ELSE 'scheduler_attempt' END),
       previous_agent IS NULL, previous_agent IS NOT NULL, coalesce(previous_agent<>a.agent_id,false)
FROM ordered a CROSS JOIN task t
LEFT JOIN receipts r ON r.attempt_id=a.attempt_id AND r.agent_id=a.agent_id AND a.ended_at IS NOT NULL
LEFT JOIN resources v ON v.attempt_id=a.attempt_id AND v.agent_id=a.agent_id
LEFT JOIN catalog_publication_members m
  ON (m.workspace_id,m.project_id,m.alias,m.revision,m.agent_id)
   = ($1,t.publication_project_id,t.alias,t.revision,a.agent_id)
ON CONFLICT (workspace_id,project_id,task_id,attempt_id) DO UPDATE SET
    source_project_id=excluded.source_project_id, agent_id=excluded.agent_id,
    agent_version=excluded.agent_version, skill_version=excluded.skill_version,
    harness_version=excluded.harness_version, dispatched_at=excluded.dispatched_at,
    started_at=excluded.started_at, ended_at=excluded.ended_at, outcome=excluded.outcome,
    reason=excluded.reason, attribution=excluded.attribution, evidence=excluded.evidence,
    is_first=excluded.is_first, retry=excluded.retry, reassigned=excluded.reassigned, updated_at=now()
