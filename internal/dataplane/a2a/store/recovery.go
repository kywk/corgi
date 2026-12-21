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
	return t, err == nil, err
}
