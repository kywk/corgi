package gateway

import (
	"database/sql"
	"time"
)

type retentionCutoffs struct {
	TaskPayloadBefore   *time.Time `json:"task_payload_before,omitempty"`
	TaskReplayBefore    *time.Time `json:"task_replay_before,omitempty"`
	AuditBefore         *time.Time `json:"audit_before,omitempty"`
	ExportBefore        *time.Time `json:"export_before,omitempty"`
	AgentResourceBefore *time.Time `json:"agent_resource_before,omitempty"`
	Limit               int        `json:"limit,omitempty"`
}

type retentionResult struct {
	Class  string    `json:"retention_class"`
	Cutoff time.Time `json:"cutoff_at"`
	Count  int64     `json:"purged_count"`
}

type retentionReport struct {
	BatchID string            `json:"batch_id"`
	Scope   Scope             `json:"scope"`
	Results []retentionResult `json:"results"`
}

func (c *retentionCutoffs) classes(now time.Time) ([]retentionResult, error) {
	if (c.TaskPayloadBefore == nil) != (c.TaskReplayBefore == nil) {
		return nil, invalid("Task payload and replay cutoffs must be supplied together")
	}
	var results []retentionResult
	if c.TaskPayloadBefore != nil {
		if c.TaskPayloadBefore.After(now) || c.TaskReplayBefore.After(now) {
			return nil, invalid("Retention cutoff must not be in the future")
		}
		cutoff := c.TaskPayloadBefore
		if c.TaskReplayBefore.Before(*cutoff) {
			cutoff = c.TaskReplayBefore
		}
		results = append(results, retentionResult{Class: "task_payload", Cutoff: cutoff.UTC()})
	}
	if c.AuditBefore != nil {
		results = append(results, retentionResult{Class: "audit_event", Cutoff: c.AuditBefore.UTC()})
	}
	if c.ExportBefore != nil {
		results = append(results, retentionResult{Class: "audit_export", Cutoff: c.ExportBefore.UTC()})
	}
	if c.AgentResourceBefore != nil {
		results = append(results, retentionResult{Class: "agent_resource_body", Cutoff: c.AgentResourceBefore.UTC()})
	}
	if len(results) == 0 {
		return nil, invalid("At least one retention cutoff is required")
	}
	for _, result := range results {
		if result.Cutoff.Year() < 1 || result.Cutoff.After(now) {
			return nil, invalid("Invalid retention cutoff")
		}
	}
	if c.Limit == 0 {
		c.Limit = 500
	}
	if c.Limit < 1 || c.Limit > 1000 {
		return nil, invalid("Invalid retention limit")
	}
	return results, nil
}

func (op *operation) purgeRetention(report *retentionReport, limit int) error {
	pruneEvents := false
	for i := range report.Results {
		entry := &report.Results[i]
		var result sql.Result
		var err error
		args := []any{report.Scope.ProjectID, report.Scope.WorkspaceID, entry.Cutoff, limit}
		switch entry.Class {
		case "task_payload":
			result, err = op.exec(purgeTaskPayloadSQL, append(args, op.now)...)
		case "agent_resource_body":
			if report.Scope.WorkspaceID != "" && report.Scope.ProjectID == "" {
				return invalid("Agent resource body retention requires the platform or a complete Workspace and Project target")
			}
			result, err = op.exec(purgeAgentResourceBodySQL, append(args, op.now)...)
			if err == nil {
				_, err = op.exec(purgeUnreferencedAgentResourceBlobs)
			}
		case "audit_event":
			pruneEvents = true
			result, err = op.exec(purgeAuditSQL, args...)
		case "audit_export":
			pruneEvents = true
			result, err = op.exec(purgeExportSQL, append(args, op.now)...)
		}
		if err != nil {
			return err
		}
		entry.Count, err = result.RowsAffected()
		if err != nil {
			return err
		}
	}
	if pruneEvents {
		_, err := op.exec(`DELETE FROM gateway_audit WHERE NOT audit_retained AND NOT export_retained`)
		return err
	}
	return nil
}

func (op *operation) recordRetention(report retentionReport, actor eventActor, outcome string) error {
	for _, entry := range report.Results {
		count := entry.Count
		if outcome == "failed" {
			count = 0
		}
		_, err := op.exec(`INSERT INTO gateway_audit
			(at,action,outcome,project_id,workspace_id,user_id,task_id,attempt_id,node_id,tool_id,policy_version,
			 actor_kind,actor_id,actor_role,retention_class,batch_id,cutoff_at,purged_count)
			VALUES ($1,'retention.purge',$2,$3,$4,'','','','','',0,$5,$6,$7,$8,$9,$10,$11)`,
			op.now, outcome, report.Scope.ProjectID, report.Scope.WorkspaceID, actor.Kind, actor.ID,
			actor.Role, entry.Class, report.BatchID, entry.Cutoff, count)
		if err != nil {
			return err
		}
	}
	return nil
}

const purgeTaskPayloadSQL = `WITH eligible AS MATERIALIZED (
	SELECT t.id FROM gateway_tasks t
	WHERE t.payload_purged_at IS NULL AND t.status IN ('succeeded','failed','cancelled','rejected') AND NOT t.reconciliation_pending AND t.updated_at<$3
	AND ($1='' OR t.project_id=$1) AND ($2='' OR t.workspace_id=$2)
	AND NOT EXISTS (SELECT 1 FROM gateway_linear_steps s JOIN gateway_linear_runs r ON r.id=s.run_id
		WHERE s.task_id=t.id AND r.state->>'status' IN ('ready','running','waiting_approval','reconciliation_required'))
	AND NOT EXISTS (SELECT 1 FROM gateway_workflow_steps s JOIN gateway_workflow_runs r ON r.id=s.run_id
		WHERE s.task_id=t.id AND s.step=1 AND r.closed_at IS NULL)
	AND NOT EXISTS (SELECT 1 FROM gateway_attempts a WHERE a.task_id=t.id AND (a.reclaimed_at IS NULL OR a.reclaimed_at >= $3))
	AND NOT EXISTS (SELECT 1 FROM gateway_attempts a JOIN gateway_model_calls m ON m.attempt_id=a.id
		WHERE a.task_id=t.id AND m.status IN ('pending','reserved','unknown'))
	AND NOT EXISTS (SELECT 1 FROM gateway_attempts a JOIN gateway_model_ledger l ON l.attempt_id=a.id
		WHERE a.task_id=t.id AND (l.state IN ('reserved','started') OR l.state='pending' AND l.price_snapshot IS NOT NULL))
	ORDER BY t.updated_at,t.id LIMIT $4
), finishes AS (
	UPDATE gateway_attempts a SET finish_response=a.finish_response-'result_ref',consumer_tool_call=NULL
	FROM eligible WHERE a.task_id=eligible.id AND (a.finish_response ? 'result_ref' OR a.consumer_tool_call IS NOT NULL)
), verified_results AS (
	UPDATE gateway_agent_resource_verified_results r SET result_ref=NULL,output=NULL
	FROM eligible WHERE r.task_id=eligible.id AND r.output IS NOT NULL
), responses AS (
	UPDATE gateway_model_calls m SET response=NULL
	FROM gateway_attempts a JOIN eligible ON a.task_id=eligible.id WHERE m.attempt_id=a.id AND m.response IS NOT NULL
)
UPDATE gateway_tasks t SET input=convert_to('null','UTF8'),resume_input=NULL,
	background='',result_ref='',prior_result_ref='',payload_purged_at=$5,
	agent_snapshot=CASE WHEN t.agent_snapshot IS NOT NULL THEN jsonb_strip_nulls(jsonb_build_object(
		'agent_id',t.agent_id,'capability',t.capability,'model_id',t.model_id,'model_requests',t.model_requests,
		'model_route',t.agent_snapshot->'model_route','agent_revision',t.agent_snapshot->'agent_revision',
		'assignment_revision',t.agent_snapshot->'assignment_revision','policy_version',t.agent_snapshot->'policy_version',
		'agent_resources',gateway_agent_resource_metadata(t.agent_snapshot->'agent_resources'),
		'agent_resource_policy',t.agent_snapshot->'agent_resource_policy',
		'pricing',jsonb_build_object(
			'kind',t.agent_snapshot->'pricing'->'kind','amount_minor',t.agent_snapshot->'pricing'->'amount_minor',
			'currency',t.agent_snapshot->'pricing'->'currency'))) END
FROM eligible WHERE t.id=eligible.id`

const purgeAuditSQL = `WITH selected AS (
	SELECT id FROM gateway_audit WHERE audit_retained AND at<$3
	AND ($1='' OR project_id=$1) AND ($2='' OR workspace_id=$2)
	ORDER BY at,id LIMIT $4
)
UPDATE gateway_audit e SET audit_retained=false FROM selected WHERE e.id=selected.id`

// Check a subscription against the exact batch being removed, including its
// immutable filters. Acknowledged events and unrelated gaps never expire it.
var purgeExportSQL = `WITH selected AS MATERIALIZED (
	SELECT id FROM gateway_audit WHERE export_retained AND at<$3
	AND ($1='' OR project_id=$1) AND ($2='' OR workspace_id=$2)
	ORDER BY at,id LIMIT $4
), expire AS (
	UPDATE gateway_audit_checkpoints c SET expired_at=$5
	WHERE c.expired_at IS NULL AND EXISTS (
		SELECT 1 FROM gateway_diagnostic_events e JOIN selected ON selected.id=e.id
		CROSS JOIN jsonb_to_record(c.filters)` + eventFilterRecord + `
		WHERE ` + checkpointScopePredicate + ` AND ` + checkpointSnapshotPredicate + `
		AND e.id>c.acknowledged_id AND ` + eventFilterPredicate + `
	)
)
UPDATE gateway_audit e SET export_retained=false FROM selected WHERE e.id=selected.id`
