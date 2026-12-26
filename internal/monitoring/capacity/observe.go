package capacity

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Observe samples all upstreams once. Schedule every five seconds. Only one
// gateway samples at a time, and the database clock orders successive owners.
func (s Store) Observe(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var acquired bool
		var at time.Time
		if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended('monitoring_capacity_intervals',0)),clock_timestamp()`).Scan(&acquired, &at); err != nil || !acquired {
			return err
		}
		records, err := s.read(ctx, tx, nil)
		if err != nil {
			return err
		}
		return record(ctx, tx, at, records)
	})
}

// Extend the previous state to the next observation within two ticks. A
// changed state starts at that boundary. After a long pause or a failed
// reading, leave the unobserved span uncovered. Ignore stale/replayed ticks.
const advance = `
WITH last AS (
 SELECT * FROM monitoring_capacity_intervals
 WHERE workspace_id=$1 AND source_project_id=$2 AND agent_id=$3
 ORDER BY started_at DESC LIMIT 1
), extended AS (
 UPDATE monitoring_capacity_intervals i SET ended_at=$4
 FROM last l
 WHERE (i.workspace_id,i.source_project_id,i.agent_id,i.started_at)
     = (l.workspace_id,l.source_project_id,l.agent_id,l.started_at)
 AND l.ended_at < $4 AND l.ended_at >= $4::timestamptz - interval '10 seconds'
 AND (NOT l.complete OR $8)
 RETURNING i.online,i.slots,i.occupied,i.complete
)
INSERT INTO monitoring_capacity_intervals
 (workspace_id,source_project_id,agent_id,started_at,ended_at,online,slots,occupied,complete)
SELECT $1,$2,$3,$4,$4,$5,$6,$7,$8
WHERE NOT EXISTS (SELECT FROM last WHERE ended_at >= $4)
 AND NOT EXISTS (SELECT FROM extended WHERE (online,slots,occupied,complete)=($5,$6,$7,$8))`

func record(ctx context.Context, tx pgx.Tx, at time.Time, records []sample) error {
	var batch pgx.Batch
	for _, r := range records {
		k := r.Agent
		online := r.enabled && r.Connected
		if !r.Complete {
			r.Slots, r.Occupied = 0, 0
		}
		batch.Queue(advance, k.WorkspaceID, k.SourceProjectID, k.AgentID, at, online, r.Slots, r.Occupied, r.Complete)
	}
	return tx.SendBatch(ctx, &batch).Close()
}
