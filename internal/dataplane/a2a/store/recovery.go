package store

import (
	"context"
	"errors"

	"github.com/whippet/corgi/internal/protocol"
)

// LookupInitial looks up either an initial message or a supplement. Deleting the task also
// removes its key, so absence never establishes that a send was rejected.
func (s Tasks) LookupInitial(ctx context.Context, alias, messageID string) (protocol.Task, bool, error) {
	t, err := scan(s.Pool.QueryRow(ctx, `SELECT `+fields+`
 FROM scheduler_task_idempotency i JOIN scheduler_tasks t
 USING(workspace_id,project_id,client_id,tenant,task_id)
 WHERE `+owner+` AND t.alias=$5 AND i.idempotency_key=$6
 AND i.expires_at>clock_timestamp()`, s.args(alias, messageID)...))
	if errors.Is(err, protocol.ErrMissing) {
		return protocol.Task{}, false, nil
	}
	if err == nil {
		err = s.loadExecution(ctx, &t)
	}
	return t, err == nil, err
}

func (s Tasks) loadExecution(ctx context.Context, t *protocol.Task) error {
	return s.Pool.QueryRow(ctx, `SELECT (SELECT e.payload FROM scheduler_tasks t
 JOIN scheduler_task_events e USING(workspace_id,project_id,task_id,version)
 WHERE `+owner+` AND t.task_id=$5 AND t.status='canceled' AND e.event_type='execution.stop'),
 (SELECT e.payload->'claim' FROM scheduler_tasks t JOIN scheduler_task_events e USING(workspace_id,project_id,task_id)
 WHERE `+owner+` AND t.task_id=$5 AND e.event_type='outbound.dispatch' AND e.payload ? 'claim'
 AND (SELECT count(*) FROM scheduler_task_attempts x WHERE
 (x.workspace_id,x.project_id,x.task_id)=(t.workspace_id,t.project_id,t.task_id))=1)`, s.args(t.ID)...).Scan(&t.Stop, &t.Claim)
}
