package store

import (
	"context"
	"errors"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/dataplane/a2a"
	"github.com/whippet/corgi/internal/protocol"
	"github.com/whippet/corgi/internal/scheduler"
)

// recordRemoteUsage ignores a missing or invalid report.
func recordRemoteUsage(ctx context.Context, tx pgx.Tx, run scheduler.Execution, result sdk.SendMessageResult) {
	report, _, _ := billing.ParseUsageExtension(a2a.ResultMeta(result))
	if report == nil {
		return
	}
	task := billing.Task{WorkspaceID: run.WorkspaceID, ProjectID: run.ProjectID, TaskID: run.TaskID}
	billing.RecordUsage(ctx, tx, task, run.AgentID, run.AttemptID, *report)
}

// Usage picks the latest attempt the same way as Evidence. An earlier attempt
// never stands in for one without a report.
func (s Tasks) Usage(ctx context.Context, t protocol.Task) (*a2a.TaskUsage, error) {
	var u a2a.TaskUsage
	err := s.Pool.QueryRow(ctx, `SELECT u.attempt_id,coalesce(u.model_profile,''),u.input_tokens,u.output_tokens,u.amount::text,u.currency
 FROM (SELECT t.workspace_id,t.project_id,t.task_id,a.attempt_id FROM scheduler_tasks t JOIN scheduler_task_attempts a USING(workspace_id,project_id,task_id)
  WHERE `+owner+` AND t.task_id=$5 AND t.version=$6 ORDER BY a.created_at DESC LIMIT 1) latest
 JOIN billing_cost_ledger u USING(workspace_id,project_id,task_id,attempt_id)
 WHERE u.source='usage_ext'`, s.args(t.ID, t.Version)...).
		Scan(&u.AttemptID, &u.ModelProfile, &u.InputTokens, &u.OutputTokens, &u.EstimatedCost, &u.Currency)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}
