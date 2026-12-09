package gateway

import (
	"database/sql"
	"errors"
)

// The same transaction that issues a worker lease spends the run's allocation.
// Managed calls still use the project reservation and the E5 cost ledger.
func (op *operation) reserveWorkflowClaim(t taskState) error {
	_, err := op.exec(`UPDATE gateway_workflow_runs r SET
		model_requests_allocated=r.model_requests_allocated+$2,
		reconciliation=CASE WHEN s.step=2 THEN 'pending_host' ELSE r.reconciliation END,
		updated_at=$3
		FROM gateway_workflow_steps s WHERE s.task_id=$1 AND r.id=s.run_id`,
		t.ID, t.ModelRequests, op.now)
	return err
}

func (op *operation) allowWorkflowResume(taskID string) error {
	var step int
	var closed bool
	var available, required int64
	err := op.row(`SELECT m.step,r.closed_at IS NOT NULL,
		r.model_request_limit-r.model_requests_allocated-draft.model_requests, COALESCE(s.model_requests,0)
		FROM (
			SELECT id AS run_id,0 AS step FROM gateway_workflow_runs WHERE parent_task_id=$1
			UNION ALL SELECT run_id,step FROM gateway_workflow_steps WHERE task_id=$1
		) m JOIN gateway_workflow_runs r ON r.id=m.run_id
		JOIN gateway_workflow_steps draft ON draft.run_id=r.id AND draft.step=2
		LEFT JOIN gateway_workflow_steps s ON s.run_id=r.id AND s.step=m.step`, taskID).
		Scan(&step, &closed, &available, &required)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if closed || step != 1 {
		return errState
	}
	if required > available {
		return errBudget
	}
	return nil
}

type stoppedWorkflow struct {
	id, project, workspace, user, parent, agent string
	first, second, reason                       string
	version                                     int64
}

func scanStoppedWorkflow(row scanner) (stoppedWorkflow, error) {
	var s stoppedWorkflow
	err := row.Scan(&s.id, &s.project, &s.workspace, &s.user, &s.parent, &s.agent, &s.first, &s.second, &s.version, &s.reason)
	return s, err
}

// Check the live E2 revisions before the draft is issued, including while a
// child is queued. Once issued, the draft uses its normal v1 lease and E5 rules.
const workflowStops = `SELECT r.id,r.project_id,r.workspace_id,r.user_id,p.id,p.agent_id,
	COALESCE(t1.id,''),COALESCE(t2.id,''),p.policy_version, stop.reason
	FROM gateway_workflow_runs r JOIN gateway_tasks p ON p.id=r.parent_task_id
	JOIN gateway_projects project ON project.workspace_id=r.workspace_id AND project.id=r.project_id
	JOIN gateway_workspaces w ON w.id=r.workspace_id
	JOIN gateway_workflow_steps s1 ON s1.run_id=r.id AND s1.step=1
	JOIN gateway_workflow_steps s2 ON s2.run_id=r.id AND s2.step=2
	LEFT JOIN gateway_tasks t1 ON t1.id=s1.task_id
	LEFT JOIN gateway_tasks t2 ON t2.id=s2.task_id
	LEFT JOIN gateway_keys k ON k.id=p.key_id
	CROSS JOIN LATERAL (SELECT CASE
		WHEN p.status='cancelled' THEN p.reason_code
		WHEN t1.status='succeeded' AND EXISTS (
			SELECT 1 FROM gateway_tasks t WHERE t.id=t1.id AND ` + taskResourcePolicyEmergency + `)
			THEN 'resource_policy_emergency_disabled'
		WHEN t1.status='succeeded' AND EXISTS (
			SELECT 1 FROM gateway_tasks t WHERE t.id=t1.id AND ` + taskPinnedResourceRevoked + `)
			THEN 'resource_revoked'
		WHEN t2.status='succeeded' THEN 'workflow_completed'
		WHEN t1.status='failed' OR t2.status='failed' THEN 'execution_failed'
		WHEN t2.status='waiting_input' THEN 'workflow_draft_input'
		WHEN t1.status='succeeded' AND t1.result_ref='' THEN 'workflow_summary_missing'
		WHEN t1.status IN ('cancelling','cancelled') THEN t1.reason_code
		WHEN t2.status IN ('cancelling','cancelled') THEN t2.reason_code
		WHEN w.status<>'active' OR project.status='archived' OR k.revoked_at IS NOT NULL OR k.expires_at <= $1 THEN 'policy_revoked'
		WHEN t2.attempt_id IS NULL AND r.approval_deadline <= $1 THEN 'workflow_expired'
		WHEN t2.attempt_id IS NULL AND (project.policy_version <> p.policy_version OR EXISTS (
			SELECT 1 FROM (
				SELECT agent_id,agent_revision,assignment_revision FROM gateway_workflow_steps WHERE run_id=r.id
				UNION ALL SELECT p.agent_id,(p.agent_snapshot->>'agent_revision')::bigint,
					(p.agent_snapshot->>'assignment_revision')::bigint
			) pins WHERE NOT EXISTS (
				SELECT 1 FROM gateway_project_agents s JOIN gateway_company_agents a ON a.id=s.agent_id
				WHERE s.workspace_id=r.workspace_id AND s.project_id=r.project_id AND s.agent_id=pins.agent_id
				AND a.enabled AND a.deleted_at IS NULL AND pins.agent_revision=(
					SELECT max(v.revision) FROM gateway_release_revisions v
					WHERE v.project_id='' AND v.workspace_id='' AND v.agent_id=s.agent_id)
				AND pins.assignment_revision=(
					SELECT max(v.revision) FROM gateway_release_revisions v
					WHERE v.project_id=s.project_id AND v.workspace_id=s.workspace_id AND v.agent_id=s.agent_id)
			)
		)) THEN 'workflow_version_changed'
		ELSE '' END AS reason) stop
	WHERE r.closed_at IS NULL AND stop.reason <> ''`

func (op *operation) expireWorkflowRuns() error {
	rows, err := op.rows(workflowStops, op.now)
	if err != nil {
		return err
	}
	stops, err := collect(rows, scanStoppedWorkflow)
	if err != nil {
		return err
	}
	for _, stop := range stops {
		if err := op.closeWorkflow(stop); err != nil {
			return err
		}
	}
	return nil
}

func (op *operation) closeWorkflow(stop stoppedWorkflow) error {
	status, reason := "cancelled", stop.reason
	switch stop.reason {
	case "workflow_completed":
		status, reason = "succeeded", ""
	case "execution_failed", "workflow_draft_input", "workflow_summary_missing":
		status = "failed"
	}
	if _, err := op.exec(`UPDATE gateway_tasks SET status=$2,reason_code=$3,updated_at=$4
		WHERE id=$1 AND status='waiting_input'`, stop.parent, status, reason, op.now); err != nil {
		return err
	}
	if _, err := op.exec(`UPDATE gateway_workflow_runs SET closed_at=$2,updated_at=$2 WHERE id=$1`, stop.id, op.now); err != nil {
		return err
	}
	if status != "succeeded" {
		for _, id := range []string{stop.first, stop.second} {
			if id == "" {
				continue
			}
			task, err := op.task(id)
			if err != nil {
				return err
			}
			if _, err := op.cancel(task.Task); err != nil {
				return err
			}
		}
	}
	return op.audit(AuditEvent{
		At: op.now, Action: "workflow.close", Outcome: status, ReasonCode: stop.reason, RequestID: stop.id,
		ProjectID: stop.project, WorkspaceID: stop.workspace, UserID: stop.user, TaskID: stop.parent, AgentID: stop.agent,
		PolicyVersion: stop.version, Actor: &Actor{Kind: "system", ID: "gateway"},
	})
}
