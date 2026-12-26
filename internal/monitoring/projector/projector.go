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
	var sweep legacySweep
	for {
		n, err := ProcessBatch(ctx, db, limit)
		if err != nil {
			return err
		}
		if err := sweep.poll(ctx, db, limit, time.Now()); err != nil {
			return err
		}
		if n == limit || sweep.due.IsZero() {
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
 WHERE e.event_id=p.event_id RETURNING workspace_id, project_id, task_id, true`)
	return n, err
}

// BackfillBatch drains missing or stale facts on demand. Run instead pages
// the source keys so a mostly caught-up database costs at most one page per poll.
func BackfillBatch(ctx context.Context, db *pgxpool.Pool, limit int) (int, error) {
	_, n, err := batch(ctx, db, limit, `SELECT workspace_id,project_id,task_id,true
 FROM scheduler_tasks t WHERE `+needsProjection+`
 ORDER BY workspace_id,project_id,task_id LIMIT $1`)
	return n, err
}

// A point lookup per source key keeps the periodic check page-sized.
const needsProjection = `t.status IS DISTINCT FROM (SELECT f.status FROM monitoring_task_facts f
 WHERE (f.workspace_id,f.project_id,f.task_id)=(t.workspace_id,t.project_id,t.task_id))`

type legacySweep struct {
	after Cursor
	due   time.Time // zero while draining the initial backlog
}

func (s *legacySweep) poll(ctx context.Context, db *pgxpool.Pool, limit int, now time.Time) error {
	if now.Before(s.due) {
		return nil
	}
	next, n, err := batch(ctx, db, limit, `SELECT workspace_id,project_id,task_id, `+needsProjection+`
 FROM (SELECT workspace_id,project_id,task_id,status FROM scheduler_tasks
 WHERE (workspace_id,project_id,task_id)>($2,$3,$4)
 ORDER BY workspace_id,project_id,task_id LIMIT $1) t
 ORDER BY workspace_id,project_id,task_id`, s.after.WorkspaceID, s.after.ProjectID, s.after.TaskID)
	if err != nil {
		return err
	}
	s.after = next
	if n < limit {
		// Revisit earlier keys, including late inserts and legacy transitions.
		s.after = Cursor{}
		s.due = now.Add(time.Minute)
	} else if !s.due.IsZero() {
		s.due = now.Add(5 * time.Second)
	}
	return nil
}

// RebuildBatch replays tasks accepted in [start,end). Resume with the returned
// cursor until the count reaches zero. A failed transaction never advances it.
func RebuildBatch(ctx context.Context, db *pgxpool.Pool, start, end time.Time, after Cursor, limit int) (Cursor, int, error) {
	if !start.Before(end) {
		return after, 0, errors.New("empty rebuild window")
	}
	next, n, err := batch(ctx, db, limit, `
 (SELECT workspace_id,project_id,task_id,true FROM scheduler_tasks t
  WHERE (workspace_id,project_id,task_id)>($4,$5,$6) AND created_at >= $2 AND created_at < $3
  AND NOT EXISTS (SELECT FROM monitoring_events e
   WHERE (e.workspace_id,e.project_id,e.task_id)=(t.workspace_id,t.project_id,t.task_id))
  ORDER BY workspace_id,project_id,task_id LIMIT $1)
 UNION ALL
 (SELECT DISTINCT workspace_id,project_id,task_id,true FROM monitoring_events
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
	// Count scanned keys for cursor progress, including unchanged facts.
	type candidate struct {
		Cursor
		Project bool
	}
	var keys []candidate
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
		keys, err = pgx.CollectRows(rows, pgx.RowToStructByPos[candidate])
		if err != nil || len(keys) == 0 {
			return err
		}
		seen := make(map[Cursor]bool)
		var b pgx.Batch
		for _, k := range keys {
			if k.Project && !seen[k.Cursor] {
				b.Queue(projectSQL, k.WorkspaceID, k.ProjectID, k.TaskID)
				seen[k.Cursor] = true
			}
		}
		if b.Len() == 0 {
			return nil
		}
		return tx.SendBatch(ctx, &b).Close()
	})
	if err != nil || len(keys) == 0 {
		return Cursor{}, 0, err
	}
	return keys[len(keys)-1].Cursor, len(keys), nil
}
