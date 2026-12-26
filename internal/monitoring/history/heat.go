package history

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Only complete upstream grants can contribute slot time. An explicitly
// selected child may need task history to decide which parent agents matched.
const capacitySQL = authorized + `
, agents AS (
 SELECT a.workspace_id,a.project_id,a.agent_id
 FROM allowed p JOIN catalog_upstream_agents a USING(workspace_id,project_id)
 WHERE EXISTS (SELECT FROM selected s WHERE s.workspace_id=p.workspace_id
   AND p.project_id IN (s.project_id,s.parent_project_id))
 AND ($4='' OR p.project_id=$4)
 AND ($5='' OR EXISTS (SELECT FROM catalog_agent_group_members g
  WHERE (g.workspace_id,g.project_id,g.agent_id,g.group_id)=(a.workspace_id,a.project_id,a.agent_id,$5)))
 AND NOT EXISTS (SELECT FROM catalog_projects c
  WHERE c.workspace_id=p.workspace_id AND c.parent_project_id=p.project_id
  AND NOT EXISTS (SELECT FROM allowed x WHERE (x.workspace_id,x.project_id)=(c.workspace_id,c.project_id)))
), totals AS (
 SELECT r.bucket,count(DISTINCT (a.workspace_id,a.project_id,a.agent_id)) AS n,sum(r.occupied_slot_us) AS used,sum(r.capacity_slot_us) AS slots
 FROM agents a JOIN monitoring_rollups r
 ON (r.workspace_id,r.source_project_id,r.dimensions->>'agent_id')=(a.workspace_id,a.project_id,a.agent_id)
 WHERE r.grain='hour' AND r.basis='capacity' AND r.bucket >= $6 AND r.bucket < $7
 AND r.observed_us=3600000000
 GROUP BY r.bucket
 HAVING count(*)=count(DISTINCT (a.workspace_id,a.project_id,a.agent_id))
)
SELECT bucket,used::float8,slots::float8,
 ($3<>'' AND $5='' AND EXISTS (SELECT FROM agents WHERE project_id<>$3))
FROM (SELECT count(*) AS required FROM agents) a LEFT JOIN totals ON n=required AND slots>0`

func heatCapacity(ctx context.Context, tx pgx.Tx, args []any, c *period) (bool, error) {
	rows, err := tx.Query(ctx, capacitySQL, append(args[:5:5], c.window.Start, c.window.End)...)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var bucket *time.Time
		var used, slots *float64
		var needsHistory bool
		if err := rows.Scan(&bucket, &used, &slots, &needsHistory); err != nil {
			return false, err
		}
		if needsHistory {
			return false, nil
		}
		if bucket == nil {
			continue
		}
		cap := &c.hours[int(bucket.Sub(c.window.Start)/time.Hour)].Capacity
		cap.MissingReason = ""
		cap.OccupiedSlotSeconds = *used / 1e6
		cap.SlotSeconds = *slots / 1e6
	}
	return true, rows.Err()
}
