package scheduler

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/events"
)

type ReapedTask struct {
	TaskKey
	PublicationProjectID string
	AttemptID            string
	AgentID              string
	Status               Status
	previous             Status
}

// ExpiryReaper runs in a background worker only. TaskTimeout covers the
// entire task lifetime, including queueing, retries and waiting for input.
type ExpiryReaper struct {
	Engine    *Engine
	Interval  time.Duration
	BatchSize int
	OnReap    func(context.Context, ReapedTask)
}

func batchSize(n int) int {
	if n <= 0 || n > 100 {
		return 100
	}
	return n
}

// Lock tasks first, in the same order as Finish and Cancel. task_id is
// globally unique in V1. A deadline takes precedence over an expired lease.
// A renewal can commit between the snapshot and the task lock without
// changing task version. Lock and recheck the latest attempt before requeue.
const reapSQL = `WITH due AS MATERIALIZED (
 SELECT t.task_id,t.version,t.status AS previous,t.created_at<=now()-$1::bigint * interval '1 microsecond' AS timed_out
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
 AND (d.timed_out OR EXISTS (
 SELECT 1 FROM scheduler_task_attempts a WHERE a.task_id=d.task_id
 AND a.workspace_id=t.workspace_id AND a.project_id=t.project_id
 AND a.finished_at IS NULL AND a.lease_expires_at<=now() FOR UPDATE OF a))
 RETURNING t.workspace_id,t.project_id,t.task_id,t.publication_project_id,t.status,d.previous
), closed AS (
 UPDATE scheduler_task_attempts a SET finished_at=now() FROM changed c
 WHERE a.workspace_id=c.workspace_id AND a.project_id=c.project_id AND a.task_id=c.task_id AND a.finished_at IS NULL
 RETURNING a.workspace_id,a.project_id,a.task_id,a.attempt_id,a.agent_id
)
SELECT c.workspace_id,c.project_id,c.task_id,c.publication_project_id,coalesce(cl.attempt_id,''),coalesce(cl.agent_id,''),c.status,c.previous
FROM changed c LEFT JOIN closed cl USING(workspace_id,project_id,task_id)`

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
	changes, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (ReapedTask, error) {
		var c ReapedTask
		err := row.Scan(&c.WorkspaceID, &c.ProjectID, &c.TaskID, &c.PublicationProjectID, &c.AttemptID, &c.AgentID, &c.Status, &c.previous)
		return c, err
	})
	if err != nil {
		return 0, err
	}
	for _, c := range changes {
		if err = c.observation().write(ctx, tx, c.TaskKey, c.AttemptID); err != nil {
			return 0, err
		}
		if err = events.TaskChanged(ctx, tx, c.WorkspaceID, c.ProjectID, c.TaskID, string(c.Status)); err != nil {
			return 0, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return 0, err
	}
	r.announce(ctx, changes)
	return len(changes), nil
}

func (r ExpiryReaper) announce(ctx context.Context, changes []ReapedTask) {
	for _, c := range changes {
		if r.OnReap != nil {
			r.OnReap(ctx, c)
		}
		if c.Status == Submitted {
			r.Engine.notify(ctx, c.TaskKey)
		}
	}
}

func (c ReapedTask) observation() observation {
	switch {
	case c.Status == Submitted:
		return observation{"retry", "lease_expired", "unknown", "reaper"}
	case c.previous == Submitted:
		return observation{"terminal", "queue_timeout", "queue_timeout", "deadline"}
	case c.previous == InputRequired:
		return observation{"terminal", "input_timeout", "waiting", "deadline"}
	case c.AttemptID == "":
		return observation{"terminal", "deadline", "unknown", "deadline"}
	}
	return observation{"terminal", "execution_timeout", "execution_timeout", "deadline"}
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
