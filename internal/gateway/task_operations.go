package gateway

import "net/url"

type operationsTarget struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

type taskOperations struct {
	WorkbenchScope   *Scope            `json:"workbench_scope"`
	Target           *operationsTarget `json:"target"`
	EffectiveAgentID *string           `json:"effective_agent_id"`
	ExecutionKind    string            `json:"execution_kind"`
	PublicationRev   *int64            `json:"publication_revision"`
	WorkflowRunID    *string           `json:"workflow_run_id"`
	WorkflowStep     *int              `json:"workflow_step"`
}

type adminTask struct {
	Task
	taskOperations
}

type adminTaskRow struct {
	taskState
	taskOperations
}

type operationsTaskFilter struct {
	targetType, targetID, executionKind string
	effectiveAgentID                    string
}

func parseOperationsTaskFilter(q url.Values) (operationsTaskFilter, error) {
	f := operationsTaskFilter{
		targetType: q.Get("target_type"), targetID: q.Get("target_id"),
		executionKind: q.Get("execution_kind"), effectiveAgentID: q.Get("effective_agent_id"),
	}
	if f.targetType != "" && f.targetType != "agent" && f.targetType != "group" ||
		q.Has("target_id") && !validID(f.targetID) ||
		q.Has("effective_agent_id") && !validID(f.effectiveAgentID) {
		return f, invalid("Invalid task target or effective Agent")
	}
	switch f.executionKind {
	case "", "production", "rehearsal", "evaluation":
		return f, nil
	}
	return f, invalid("Invalid execution_kind")
}

const (
	taskTargetID   = `COALESCE(d.target_id,NULLIF(t.agent_id,''))`
	taskTargetType = `COALESCE(d.target_type,
		CASE WHEN t.agent_id<>'' THEN 'agent' END)`
	taskExecutionKind  = `COALESCE(NULLIF(t.agent_snapshot->>'execution_kind',''),'production')`
	taskOriginalAgent  = `COALESCE(d.initial_snapshot #>> '{agent_snapshot,agent_id}',t.agent_id)`
	taskEffectiveAgent = `CASE WHEN d.target_id IS NOT NULL THEN NULLIF(da.agent_snapshot->>'agent_id','')
		WHEN a.id IS NOT NULL THEN NULLIF(t.agent_id,'') END`
	attemptConfiguration = `CASE WHEN d.target_id IS NOT NULL THEN da.agent_snapshot ELSE t.agent_snapshot END`
)

const taskOperationsColumns = `, m.project_id AS workbench_project_id,m.workspace_id AS workbench_workspace_id,
	` + taskTargetType + ` AS target_type,` + taskTargetID + ` AS target_id,
	` + taskEffectiveAgent + ` AS effective_agent_id,` + taskExecutionKind + ` AS execution_kind,d.publication_revision,
	COALESCE(wr.id,ws.run_id) AS workflow_run_id,ws.step AS workflow_step`

const taskOperationsJoins = `
	LEFT JOIN gateway_workbench_scope_mappings m ON m.legacy_project_id=t.project_id AND m.legacy_workspace_id=t.workspace_id
	LEFT JOIN gateway_workflow_runs wr ON wr.parent_task_id=t.id AND wr.project_id=t.project_id AND wr.workspace_id=t.workspace_id
	LEFT JOIN (gateway_workflow_steps ws JOIN gateway_workflow_runs sr ON sr.id=ws.run_id)
		ON ws.task_id=t.id AND sr.project_id=t.project_id AND sr.workspace_id=t.workspace_id`

// PW06 owns the dispatch tables. An installation with legacy schemas still
// serves the same projection with empty dispatch columns.
func (op *operation) operationsDispatchJoins() string {
	if op.gateway != nil && op.gateway.operationsDispatch {
		return `
		LEFT JOIN gateway_workbench_dispatches d ON d.task_id=t.id
		LEFT JOIN gateway_workbench_dispatch_attempts da ON da.task_id=t.id AND da.attempt_id=a.id`
	}
	return `
	LEFT JOIN (SELECT NULL::text AS target_type,NULL::text AS target_id,NULL::bigint AS publication_revision,
		NULL::jsonb AS initial_snapshot,NULL::jsonb AS skipped,NULL::text AS strategy,
		NULL::text[] AS candidate_ids,NULL::text AS provider_id,NULL::text AS provider_model_id) d ON true
	LEFT JOIN (SELECT NULL::jsonb AS agent_snapshot,NULL::text AS provider_id,NULL::text AS provider_model_id,
		NULL::bigint AS model_version,
		NULL::text AS outcome,NULL::text AS reason_code) da ON true`
}
