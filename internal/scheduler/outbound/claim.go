package outbound

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/scheduler"
)

const FrameClaim = "execution.claim"

type Claim struct {
	ExecutionRef
	Version int64 `json:"version"`
}

type claimRecorder interface {
	recordClaim(context.Context, scheduler.AgentKey, attemptMeta) error
}

func (h *Hub) handleClaim(ctx context.Context, a scheduler.AgentKey, session string, f Frame) Frame {
	var c Claim
	reject := errorFrame(f.CorrelationID, "claim_rejected", "inactive execution")
	if json.Unmarshal(f.Payload, &c) != nil || c.Version <= 0 || c.AttemptID == "" {
		return reject
	}
	m, err := h.resolveAttemptMeta(ctx, a, c.AttemptID, A2AEventPayload{Version: c.Version})
	if err != nil || m.Session != session || m.ProjectID != c.ProjectID || m.TaskID != c.TaskID {
		return reject
	}
	store, ok := h.tasks.(claimRecorder)
	if !ok {
		return reject
	}
	if err = h.hold(ctx, a, m, "claim"); err != nil {
		return reject
	}
	if err = store.recordClaim(ctx, a, m); err != nil {
		return reject
	}
	return ackFrame(f.CorrelationID, AckPayload{Status: "claimed", TaskID: m.TaskID, AttemptID: m.AttemptID})
}

// Enrich the dispatch event under the same task lock as cancellation. The
// primary key permits one event per version. Never derive a claim from stop.
func (s pgTaskStore) recordClaim(ctx context.Context, a scheduler.AgentKey, m attemptMeta) error {
	return database.WithTx(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := a.LockStopReporter(ctx, tx); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `WITH active AS (
 SELECT t.workspace_id,t.project_id,t.task_id,t.version,x.agent_id,x.attempt_id
 FROM scheduler_tasks t JOIN scheduler_task_attempts x USING(workspace_id,project_id,task_id)
 WHERE t.workspace_id=$1 AND t.project_id=$2 AND t.task_id=$3 AND t.version=$4 AND t.status='working'
 AND x.publication_project_id=$5 AND x.agent_id=$6 AND x.attempt_id=$7
 AND x.finished_at IS NULL AND x.lease_expires_at>clock_timestamp() FOR UPDATE OF t,x)
 UPDATE scheduler_task_events e SET payload=e.payload || jsonb_build_object('claim',
 coalesce(e.payload->'claim',jsonb_build_object('taskId',x.task_id,'attemptId',x.attempt_id,
 'agentId',x.agent_id,'claimedAtMs',floor(extract(epoch from clock_timestamp())*1000)::bigint)))
 FROM active x WHERE (e.workspace_id,e.project_id,e.task_id,e.version)=(x.workspace_id,x.project_id,x.task_id,x.version)
 AND e.event_type='outbound.dispatch' AND e.payload->>'attemptId'=x.attempt_id`,
			m.WorkspaceID, m.ProjectID, m.TaskID, m.Version, m.PublicationProjectID, m.AgentID, m.AttemptID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return scheduler.ErrConflict
		}
		return a.CheckStopExpiry(ctx, tx)
	})
}
