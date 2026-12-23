package scheduler

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
)

// CancelTarget is captured while holding the task lock, before the attempt is closed.
type CancelTarget struct {
	Agent     AgentKey
	AttemptID string
}

func captureCancel(ctx context.Context, tx pgx.Tx, t *Task) error {
	a := CancelTarget{Agent: AgentKey{WorkspaceID: t.WorkspaceID}}
	err := tx.QueryRow(ctx, `SELECT publication_project_id,agent_id,attempt_id FROM scheduler_task_attempts
 WHERE workspace_id=$1 AND project_id=$2 AND task_id=$3 AND finished_at IS NULL FOR UPDATE`,
		t.WorkspaceID, t.ProjectID, t.TaskID).Scan(&a.Agent.ProjectID, &a.Agent.AgentID, &a.AttemptID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	t.CancelTarget = &a
	// Prior attempts may still own resources. Never certify the entire task in that case.
	_, err = tx.Exec(ctx, `INSERT INTO scheduler_task_events(workspace_id,project_id,task_id,version,event_type,payload)
 SELECT t.workspace_id,t.project_id,t.task_id,t.version,'execution.stop',
 jsonb_build_object('taskId',t.task_id,'attemptId',$4::text,'agentId',$5::text,
 'canceledAtMs',floor(extract(epoch from t.updated_at)*1000)::bigint)
 FROM scheduler_tasks t WHERE t.workspace_id=$1 AND t.project_id=$2 AND t.task_id=$3
 AND EXISTS (SELECT 1 FROM scheduler_task_events WHERE workspace_id=$1 AND project_id=$2
 AND task_id=$3 AND event_type='outbound.dispatch' AND payload->>'attemptId'=$4)
 AND NOT EXISTS (SELECT 1 FROM scheduler_task_attempts WHERE workspace_id=$1 AND project_id=$2
 AND task_id=$3 AND attempt_id<>$4)`, t.WorkspaceID, t.ProjectID, t.TaskID, a.AttemptID, a.Agent.AgentID)
	return err
}
