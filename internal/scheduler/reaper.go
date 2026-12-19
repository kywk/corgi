package scheduler

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/events"
)

// ExpiryReaper runs in a background worker only. TaskTimeout covers the
// entire task lifetime, including queueing, retries and waiting for input.
type ExpiryReaper struct {
	Engine    *Engine
	Interval  time.Duration
	BatchSize int
}

func batchSize(n int) int {
	if n <= 0 || n > 100 {
		return 100
	}
	return n
}

// Lock tasks first, in the same order as Finish and Cancel. task_id is
// globally unique in V1. A deadline takes precedence over an expired lease.
const reapSQL = `WITH due AS (
 SELECT t.task_id,t.version,t.created_at<=now()-$1::bigint * interval '1 microsecond' AS timed_out
 FROM scheduler_tasks t
 WHERE t.status IN ('submitted','working','input-required')
 AND (t.created_at<=now()-$1::bigint * interval '1 microsecond'
 OR (t.status='working' AND EXISTS (
 SELECT 1 FROM scheduler_task_attempts a WHERE a.workspace_id=t.workspace_id
 AND a.project_id=t.project_id AND a.task_id=t.task_id AND a.finished_at IS NULL AND a.lease_expires_at<=now())))
 ORDER BY t.created_at,t.task_id LIMIT $2 FOR UPDATE OF t SKIP LOCKED
), changed AS (
 UPDATE scheduler_tasks t SET status=CASE WHEN d.timed_out THEN 'failed' ELSE 'submitted' END,
 version=t.version+1,updated_at=now() FROM due d WHERE t.task_id=d.task_id AND t.version=d.version
 RETURNING t.workspace_id,t.project_id,t.task_id,t.status
), closed AS (
 UPDATE scheduler_task_attempts a SET finished_at=now() FROM changed c
 WHERE a.workspace_id=c.workspace_id AND a.project_id=c.project_id AND a.task_id=c.task_id AND a.finished_at IS NULL
)
SELECT workspace_id,project_id,task_id,status FROM changed`

func (r ExpiryReaper) RunBatch(ctx context.Context) (int, error) {
	e := r.Engine
	if e == nil || e.TaskTimeout < time.Microsecond {
		return 0, ErrInvalid
	}
	tx, err := e.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, reapSQL, e.TaskTimeout.Microseconds(), batchSize(r.BatchSize))
	if err != nil {
		return 0, err
	}
	type change struct {
		TaskKey
		status string
	}
	changes, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (change, error) {
		var c change
		err := row.Scan(&c.WorkspaceID, &c.ProjectID, &c.TaskID, &c.status)
		return c, err
	})
	if err != nil {
		return 0, err
	}
	for _, c := range changes {
		if err = events.TaskChanged(ctx, tx, c.WorkspaceID, c.ProjectID, c.TaskID, c.status); err != nil {
			return 0, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return 0, err
	}
	for _, c := range changes {
		if c.status == string(Submitted) {
			e.notify(ctx, c.TaskKey)
		}
	}
	return len(changes), nil
}

func (r ExpiryReaper) Run(ctx context.Context) error {
	if r.Interval <= 0 {
		return ErrInvalid
	}
	tick := time.NewTicker(r.Interval)
	defer tick.Stop()
	for {
		if _, err := r.RunBatch(ctx); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}
