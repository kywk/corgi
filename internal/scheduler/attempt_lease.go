package scheduler

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type AttemptRenewal struct {
	Agent     AgentKey
	AttemptID string
	Version   int64
	Lease     time.Duration
}

// RenewAttempt extends only the authenticated agent's execution lease.
// The working task version identifies its generation and stays unchanged.
func (e *Engine) RenewAttempt(ctx context.Context, r AttemptRenewal) (time.Time, error) {
	if r.Agent.WorkspaceID == "" || r.Agent.ProjectID == "" || r.Agent.AgentID == "" || r.AttemptID == "" || r.Version < 1 || r.Lease < time.Second || r.Lease > 600*time.Second {
		return time.Time{}, ErrInvalid
	}
	var until time.Time
	err := e.transaction(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, renewAttemptSQL, r.Agent.WorkspaceID, r.Agent.ProjectID, r.Agent.AgentID, r.AttemptID, r.Version, r.Lease.Microseconds(), e.TaskTimeout.Microseconds()).Scan(&until)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, ErrConflict
	}
	if err != nil {
		return time.Time{}, err
	}
	return until, nil
}

// Lock in the same order as Finish. Sample database time only after both
// locks, so a waiter cannot revive an expired lease or exceed task lifetime.
const renewAttemptSQL = `WITH candidate AS MATERIALIZED (
 SELECT t.project_id,t.task_id,t.created_at
 FROM scheduler_tasks t JOIN scheduler_task_attempts a USING(workspace_id,project_id,task_id)
 WHERE t.workspace_id=$1 AND a.publication_project_id=$2 AND a.agent_id=$3 AND a.attempt_id=$4
 AND t.status='working' AND t.version=$5 AND a.finished_at IS NULL
 FOR UPDATE OF t
), locked AS MATERIALIZED (
 SELECT c.*,a.lease_expires_at FROM candidate c JOIN scheduler_task_attempts a USING(project_id,task_id)
 WHERE a.workspace_id=$1 AND a.attempt_id=$4 AND a.finished_at IS NULL
 FOR UPDATE OF a
), sampled AS MATERIALIZED (
 SELECT l.*,clock_timestamp() AS at_time,l.created_at+$7::bigint * interval '1 microsecond' AS deadline FROM locked l
)
UPDATE scheduler_task_attempts a SET lease_expires_at=least(s.deadline,
 greatest(s.lease_expires_at,s.at_time+$6::bigint * interval '1 microsecond'))
FROM sampled s WHERE a.workspace_id=$1 AND a.project_id=s.project_id AND a.task_id=s.task_id
 AND a.attempt_id=$4 AND a.agent_id=$3 AND a.publication_project_id=$2 AND a.finished_at IS NULL
 AND s.lease_expires_at>s.at_time AND s.deadline>s.at_time
RETURNING a.lease_expires_at`
