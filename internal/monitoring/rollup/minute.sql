DELETE FROM monitoring_rollups r USING dirty_minutes d
WHERE r.workspace_id=d.workspace_id AND r.grain='minute' AND r.bucket=d.bucket;

WITH events AS (
    SELECT d.workspace_id, d.bucket, f.project_id, f.source_project_id, f.basis,
        jsonb_build_object('external', coalesce(f.parent_task_id,'')='',
            'target', f.target, 'revision', f.revision, 'group_id', f.group_id)
        || CASE WHEN f.basis='completed' THEN jsonb_build_object(
            'outcome',f.outcome,'reason',f.reason,'attribution',f.attribution,
            'queue_ms',f.queue_ms,'waiting_ms',f.waiting_ms) ELSE '{}'::jsonb END AS dims,
        CASE WHEN f.basis='completed' AND f.completed_at >= f.accepted_at
            THEN (extract(epoch FROM f.completed_at-f.accepted_at)*1000000)::bigint END AS duration
    FROM dirty_minutes d CROSS JOIN LATERAL (
        SELECT 'accepted' AS basis, t.* FROM monitoring_task_facts t
        WHERE t.workspace_id=d.workspace_id AND t.accepted_at>=d.bucket AND t.accepted_at<d.until
        UNION ALL
        SELECT 'completed', t.* FROM monitoring_task_facts t
        WHERE t.workspace_id=d.workspace_id AND t.completed_at>=d.bucket AND t.completed_at<d.until
    ) f
    UNION ALL
    SELECT d.workspace_id, d.bucket, a.project_id, a.source_project_id, a.basis,
        jsonb_build_object('external', CASE WHEN t.task_id IS NOT NULL THEN coalesce(t.parent_task_id,'')='' END,
            'target',t.target,'revision',t.revision,'group_id',t.group_id,
            'agent_id',a.agent_id,'agent_version',a.agent_version,'skill_version',a.skill_version,
            'harness_version',a.harness_version,'is_first',a.is_first,'retry',a.retry,'reassigned',a.reassigned)
        || CASE WHEN a.basis='ended' THEN jsonb_build_object(
            'outcome',a.outcome,'reason',a.reason,'attribution',a.attribution) ELSE '{}'::jsonb END,
        CASE WHEN a.basis='ended' AND a.ended_at >= a.dispatched_at
            THEN (extract(epoch FROM a.ended_at-a.dispatched_at)*1000000)::bigint END
    FROM dirty_minutes d CROSS JOIN LATERAL (
        SELECT 'dispatched' AS basis, f.* FROM monitoring_attempt_facts f
        WHERE f.workspace_id=d.workspace_id AND f.dispatched_at>=d.bucket AND f.dispatched_at<d.until
        UNION ALL
        SELECT 'ended', f.* FROM monitoring_attempt_facts f
        WHERE f.workspace_id=d.workspace_id AND f.ended_at>=d.bucket AND f.ended_at<d.until
    ) a LEFT JOIN monitoring_task_facts t ON
        (t.workspace_id,t.project_id,t.task_id)=(a.workspace_id,a.project_id,a.task_id)
)
INSERT INTO monitoring_rollups(grain,bucket,workspace_id,project_id,source_project_id,basis,dimensions,duration_us,samples)
SELECT 'minute',bucket,workspace_id,project_id,source_project_id,basis,dims,duration,count(*)
FROM events GROUP BY workspace_id,bucket,project_id,source_project_id,basis,dims,duration;

WITH slices AS (
    SELECT d.workspace_id,d.bucket,c.source_project_id,c.agent_id,c.online,c.slots,c.occupied,
        (extract(epoch FROM least(c.ended_at,d.until)-greatest(c.started_at,d.bucket))*1000000)::bigint AS us
    FROM dirty_minutes d JOIN monitoring_capacity_intervals c ON c.workspace_id=d.workspace_id
        AND tstzrange(c.started_at,c.ended_at,'[)') && tstzrange(d.bucket,d.until,'[)')
    WHERE c.complete AND c.occupied BETWEEN 0 AND c.slots
        AND ((c.online AND c.slots>0) OR (NOT c.online AND c.occupied=0))
)
INSERT INTO monitoring_rollups(grain,bucket,workspace_id,source_project_id,basis,dimensions,samples,
    observed_us,online_us,occupied_slot_us,capacity_slot_us,saturated_us,peak)
SELECT 'minute',bucket,workspace_id,source_project_id,'capacity',jsonb_build_object('agent_id',agent_id),0,
    sum(us),sum(CASE WHEN online THEN us ELSE 0 END),sum(us*occupied),
    sum(CASE WHEN online THEN us*slots ELSE 0 END),
    sum(CASE WHEN online AND occupied=slots THEN us ELSE 0 END),max(occupied)
FROM slices GROUP BY workspace_id,bucket,source_project_id,agent_id;
