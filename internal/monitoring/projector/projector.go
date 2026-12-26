// Package projector materializes monitoring events and legacy scheduler evidence.
package projector

import (
	"context"
	_ "embed"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed project.sql
var projectSQL string

type Cursor struct{ WorkspaceID, ProjectID, TaskID string }

// Run drains both sources and polls again when caught up. Restart on error.
func Run(ctx context.Context, db *pgxpool.Pool, limit int, interval time.Duration) error {
	if interval <= 0 {
		return errors.New("poll interval must be positive")
	}
	var after Cursor
	backfilling := true
	for {
		n, err := ProcessBatch(ctx, db, limit)
		if err != nil {
			return err
		}
		if backfilling {
			next, m, err := backfill(ctx, db, after, limit)
			if err != nil {
				return err
			}
			after, backfilling = next, m == limit
		}
		if n == limit || backfilling {
			continue
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
	}
}

// ProcessBatch acknowledges only selected IDs, including late commits below any watermark.
func ProcessBatch(ctx context.Context, db *pgxpool.Pool, limit int) (int, error) {
	_, n, err := batch(ctx, db, limit, `WITH pending AS (
 SELECT event_id FROM monitoring_events WHERE processed_at IS NULL
 ORDER BY event_id LIMIT $1 FOR UPDATE SKIP LOCKED
 )
 UPDATE monitoring_events e SET processed_at=now() FROM pending p
 WHERE e.event_id=p.event_id RETURNING workspace_id, project_id, task_id`)
	return n, err
}

// BackfillBatch uses the fact key as a durable checkpoint. The projection also
// reads legacy attempts for tasks already picked up by the event consumer.
func BackfillBatch(ctx context.Context, db *pgxpool.Pool, limit int) (int, error) {
	_, n, err := backfill(ctx, db, Cursor{}, limit)
	return n, err
}

func backfill(ctx context.Context, db *pgxpool.Pool, after Cursor, limit int) (Cursor, int, error) {
	return batch(ctx, db, limit, `SELECT workspace_id,project_id,task_id FROM scheduler_tasks t
 WHERE (workspace_id,project_id,task_id)>($2,$3,$4) AND NOT EXISTS (SELECT 1 FROM monitoring_task_facts f
 WHERE (f.workspace_id,f.project_id,f.task_id)=(t.workspace_id,t.project_id,t.task_id))
 ORDER BY workspace_id,project_id,task_id LIMIT $1`, after.WorkspaceID, after.ProjectID, after.TaskID)
}

// RebuildBatch replays tasks accepted in [start,end). Resume with the returned
// cursor until the count reaches zero. A failed transaction never advances it.
func RebuildBatch(ctx context.Context, db *pgxpool.Pool, start, end time.Time, after Cursor, limit int) (Cursor, int, error) {
	if !start.Before(end) {
		return after, 0, errors.New("empty rebuild window")
	}
	next, n, err := batch(ctx, db, limit, `
 (SELECT workspace_id,project_id,task_id FROM scheduler_tasks t
  WHERE (workspace_id,project_id,task_id)>($4,$5,$6) AND created_at >= $2 AND created_at < $3
  AND NOT EXISTS (SELECT FROM monitoring_events e
   WHERE (e.workspace_id,e.project_id,e.task_id)=(t.workspace_id,t.project_id,t.task_id))
  ORDER BY workspace_id,project_id,task_id LIMIT $1)
 UNION ALL
 (SELECT DISTINCT workspace_id,project_id,task_id FROM monitoring_events
  WHERE (workspace_id,project_id,task_id)>($4,$5,$6) AND accepted_at >= $2 AND accepted_at < $3
  ORDER BY workspace_id,project_id,task_id LIMIT $1)
 ORDER BY workspace_id,project_id,task_id LIMIT $1`, start, end, after.WorkspaceID, after.ProjectID, after.TaskID)
	if n == 0 {
		return after, 0, err
	}
	return next, n, nil
}

func batch(ctx context.Context, db *pgxpool.Pool, limit int, query string, args ...any) (Cursor, int, error) {
	if limit <= 0 {
		return Cursor{}, 0, errors.New("batch limit must be positive")
	}
	var keys []Cursor
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		// Serialize projection writers only. Different event IDs can describe the
		// same task, and a rebuild must not overwrite a concurrent newer projection.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(1347571530, 1)`); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, query, append([]any{limit}, args...)...)
		if err != nil {
			return err
		}
		keys, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Cursor])
		if err != nil || len(keys) == 0 {
			return err
		}
		seen := make(map[Cursor]bool)
		var b pgx.Batch
		for _, k := range keys {
			if !seen[k] {
				b.Queue(projectSQL, k.WorkspaceID, k.ProjectID, k.TaskID)
				seen[k] = true
			}
		}
		return tx.SendBatch(ctx, &b).Close()
	})
	if err != nil || len(keys) == 0 {
		return Cursor{}, 0, err
	}
	return keys[len(keys)-1], len(keys), nil
}
