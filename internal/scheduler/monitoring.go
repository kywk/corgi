package scheduler

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Only fixed codes enter the event stream. Messages and artifacts stay in V1.
type observation struct {
	kind, reason, attribution, evidence string
}

// The transition owns the task lock. Read the exact attempt, never the most
// recent one. A publication member pins the configured version. Resource load
// evidence stays in scheduler_task_resources under the same attempt key.
// Neither dispatch nor a lease renewal proves when execution actually started.
const observeSQL = `INSERT INTO monitoring_events
 (workspace_id,project_id,task_id,source_seq,parent_task_id,publication_project_id,alias,revision,
 event_kind,status,reason,attribution,evidence,accepted_at,occurred_at,
 attempt_id,agent_id,agent_version,dispatched_at,finished_at)
 SELECT t.workspace_id,t.project_id,t.task_id,t.version,t.parent_task_id,t.publication_project_id,t.alias,t.revision,
 $5,t.status,$6,$7,$8,
 CASE WHEN $8='remote' THEN coalesce(
   (SELECT first_event.accepted_at FROM monitoring_events first_event
    WHERE (first_event.workspace_id,first_event.project_id,first_event.task_id,first_event.source_seq)
    = (t.workspace_id,t.project_id,t.task_id,1)),least(t.created_at,a.created_at))
 ELSE t.created_at END,t.updated_at,
 a.attempt_id,a.agent_id,m.agent_version,a.created_at,a.finished_at
 FROM scheduler_tasks t
 LEFT JOIN scheduler_task_attempts a ON (a.workspace_id,a.project_id,a.task_id,a.attempt_id)
 = (t.workspace_id,t.project_id,t.task_id,nullif($4,''))
 LEFT JOIN catalog_publication_members m ON (m.workspace_id,m.project_id,m.alias,m.revision,m.agent_id)
 = (t.workspace_id,t.publication_project_id,t.alias,t.revision,a.agent_id)
 WHERE t.workspace_id=$1 AND t.project_id=$2 AND t.task_id=$3 AND ($4='' OR a.attempt_id IS NOT NULL)
 ON CONFLICT (workspace_id,project_id,task_id,source_seq) DO NOTHING`

func (o observation) write(ctx context.Context, tx pgx.Tx, k TaskKey, id string) error {
	tag, err := tx.Exec(ctx, observeSQL, k.WorkspaceID, k.ProjectID, k.TaskID, id, o.kind, o.reason, o.attribution, o.evidence)
	// Direct agents may report working repeatedly without advancing the version.
	if err == nil && tag.RowsAffected() == 0 && !(o.evidence == "remote" && o.kind == "dispatched") {
		return ErrConflict
	}
	return err
}

func agentResult(status Status, source string) observation {
	switch status {
	case Working:
		return observation{"dispatched", "working", "none", source}
	case InputRequired, "auth-required":
		return observation{"waiting", string(status), "waiting", source}
	case Completed:
		return observation{"terminal", "completed", "success", source}
	case Failed:
		return observation{"terminal", "failed", "agent_failure", source}
	case Canceled:
		return observation{"terminal", "canceled", "canceled", source}
	default:
		return observation{"terminal", "rejected", "unknown", source}
	}
}

// ObserveRemote records a direct response, which can be terminal on first contact.
func ObserveRemote(ctx context.Context, tx pgx.Tx, k TaskKey, id string, status Status) error {
	return agentResult(status, "remote").write(ctx, tx, k, id)
}

// ObserveDispatchReset records a failed delivery before the task is offered again.
func ObserveDispatchReset(ctx context.Context, tx pgx.Tx, a Attempt) error {
	return observation{"retry", "delivery_failed", "gateway", "outbound"}.write(ctx, tx, a.TaskKey, a.AttemptID)
}
