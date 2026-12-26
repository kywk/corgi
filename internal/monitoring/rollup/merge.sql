WITH windows AS (
    SELECT DISTINCT workspace_id,date_trunc($1::text,bucket) AS start_at FROM dirty_minutes
)
INSERT INTO monitoring_rollups(grain,bucket,workspace_id,project_id,source_project_id,basis,dimensions,
    duration_us,samples,observed_us,online_us,occupied_slot_us,capacity_slot_us,saturated_us,peak)
SELECT $1,w.start_at,r.workspace_id,project_id,source_project_id,basis,dimensions,duration_us,
    sum(samples),sum(observed_us),sum(online_us),sum(occupied_slot_us),sum(capacity_slot_us),
    sum(saturated_us),max(peak)
FROM windows w JOIN monitoring_rollups r ON r.workspace_id=w.workspace_id AND r.grain=$2
    AND r.bucket>=w.start_at AND r.bucket<w.start_at+('1 '||$1)::interval
GROUP BY w.start_at,r.workspace_id,project_id,source_project_id,basis,dimensions,duration_us
