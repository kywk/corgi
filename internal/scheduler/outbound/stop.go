package outbound

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/scheduler"
)

const FrameStop = "execution.stop"

type stopReport struct {
	ProjectID string `json:"projectId"`
	TaskID    string `json:"taskId"`
	AttemptID string `json:"attemptId"`
	Stopped   int64  `json:"stoppedAtMs"`
	Released  *int64 `json:"releasedAtMs,omitempty"`
}

type stopRecorder interface {
	recordDispatch(context.Context, scheduler.Attempt) error
	recordStop(context.Context, scheduler.AgentKey, stopReport) error
}

func (h *Hub) handleStop(ctx context.Context, agent scheduler.AgentKey, f Frame) Frame {
	var r stopReport
	store, ok := h.tasks.(stopRecorder)
	if !ok || json.Unmarshal(f.Payload, &r) != nil || r.ProjectID == "" || r.TaskID == "" || r.AttemptID == "" || r.AttemptID != f.CorrelationID {
		return errorFrame(f.CorrelationID, "invalid_stop", "invalid stop identity")
	}
	if r.Stopped <= 0 || (r.Released != nil && *r.Released < r.Stopped) {
		return errorFrame(f.CorrelationID, "invalid_stop", "invalid observation time")
	}
	if err := store.recordStop(ctx, agent, r); err != nil {
		return errorFrame(f.CorrelationID, "stop_rejected", "unconfirmed observation")
	}
	if r.Released != nil && h.releaseStopped(ctx, agent, r) != nil {
		return errorFrame(f.CorrelationID, "release_pending", "retry original report")
	}
	ack := AckPayload{Status: "recorded", TaskID: r.TaskID, AttemptID: r.AttemptID, StoppedAtMs: r.Stopped}
	if r.Released != nil {
		ack.ReleasedAtMs = *r.Released
	}
	return ackFrame(f.CorrelationID, ack)
}

// The row lock taken by UPDATE serializes retries. A late exit-only observation
// can neither erase a release nor change the first exit time.
func (s pgTaskStore) recordStop(ctx context.Context, a scheduler.AgentKey, r stopReport) error {
	return database.WithTx(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := a.LockStopReporter(ctx, tx); err != nil {
			return err
		}
		if err := updateStop(ctx, tx, a, r); err != nil {
			return err
		}
		return a.CheckStopExpiry(ctx, tx)
	})
}

func updateStop(ctx context.Context, tx pgx.Tx, a scheduler.AgentKey, r stopReport) error {
	tag, err := tx.Exec(ctx, `UPDATE scheduler_task_events e
 SET payload=e.payload || jsonb_strip_nulls(jsonb_build_object('stoppedAtMs',$7::bigint,'releasedAtMs',$8::bigint))
 FROM scheduler_task_attempts x
 WHERE e.workspace_id=$1 AND e.project_id=$2 AND e.task_id=$3 AND e.event_type='execution.stop'
 AND (x.workspace_id,x.project_id,x.task_id)=(e.workspace_id,e.project_id,e.task_id)
 AND x.publication_project_id=$4 AND x.agent_id=$5 AND x.attempt_id=$6 AND x.finished_at IS NOT NULL
 AND e.payload->>'attemptId'=$6 AND e.payload->>'agentId'=$5
 AND (e.payload->>'canceledAtMs')::bigint <= $7
 AND coalesce($8,$7) <= floor(extract(epoch from clock_timestamp())*1000)::bigint
 AND coalesce((e.payload->>'stoppedAtMs')::bigint,$7)=$7
 AND ($8 IS NULL OR coalesce((e.payload->>'releasedAtMs')::bigint,$8)=$8)`,
		a.WorkspaceID, r.ProjectID, r.TaskID, a.ProjectID, a.AgentID, r.AttemptID, r.Stopped, r.Released)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrInvalidPayload
	}
	return nil
}

// Record the transport at dispatch time. A later configuration change must
// never enable stop reports for an attempt sent over another transport.
func (s pgTaskStore) recordDispatch(ctx context.Context, a scheduler.Attempt) error {
	tag, err := s.pool.Exec(ctx, `INSERT INTO scheduler_task_events(workspace_id,project_id,task_id,version,event_type,payload)
 SELECT workspace_id,project_id,task_id,version,'outbound.dispatch',jsonb_build_object('attemptId',$5::text)
 FROM scheduler_tasks WHERE workspace_id=$1 AND project_id=$2 AND task_id=$3 AND version=$4 AND status='working'
 FOR UPDATE`, a.WorkspaceID, a.ProjectID, a.TaskID, a.Version, a.AttemptID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return scheduler.ErrConflict
	}
	return nil
}
