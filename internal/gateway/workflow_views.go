package gateway

import (
	"net/http"
	"time"

	"github.com/lib/pq"
)

// workflowRun is the allowlisted projection shared by consumers and the admin console.
type workflowRun struct {
	ID              string           `json:"run_id"`
	Scope           Scope            `json:"scope"`
	WorkflowID      string           `json:"workflow_id"`
	WorkflowVersion int64            `json:"workflow_version"`
	ParentTaskID    string           `json:"parent_task_id"`
	PolicyVersion   int64            `json:"policy_version"`
	Status          string           `json:"status"`
	ReasonCode      string           `json:"reason_code,omitempty"`
	Approval        workflowApproval `json:"approval"`
	Steps           [2]workflowStep  `json:"steps"`
	Reconciliation  string           `json:"reconciliation"`
	CreatedAt       time.Time        `json:"created_at"`
	UpdatedAt       time.Time        `json:"updated_at"`
}

type workflowApproval struct {
	Status     string     `json:"status"`
	Deadline   time.Time  `json:"deadline"`
	Version    int64      `json:"version,omitempty"`
	ApprovedAt *time.Time `json:"approved_at,omitempty"`
}

type workflowStep struct {
	Number             int    `json:"step"`
	AgentID            string `json:"agent_id"`
	AgentRevision      int64  `json:"agent_revision"`
	AssignmentRevision int64  `json:"assignment_revision"`
	Status             string `json:"status"`
	TaskID             string `json:"task_id,omitempty"`
	AttemptID          string `json:"attempt_id,omitempty"`
}

type storedWorkflow struct {
	view            workflowRun
	userID          string
	keyID           string
	approverID      string
	parentAgentID   string
	parentStatus    string
	closed          bool
	approvedVersion int64
}

const workflowSelect = `SELECT r.id,r.project_id,r.workspace_id,r.workflow_id,r.workflow_version,p.id,p.policy_version,
	p.status,p.reason_code,p.agent_id,r.user_id,COALESCE(p.key_id,''),r.approver_id,r.approval_deadline,
	COALESCE(r.approved_version,0),r.approved_at,r.reconciliation,r.created_at,
	GREATEST(r.updated_at,p.updated_at,t1.updated_at,t2.updated_at),r.closed_at IS NOT NULL,
	s1.agent_id,s1.agent_revision,s1.assignment_revision,COALESCE(t1.status,'undispatched'),
	COALESCE(t1.id,''),COALESCE(t1.attempt_id,''),COALESCE(a1.lease_version,0),
	s2.agent_id,s2.agent_revision,s2.assignment_revision,COALESCE(t2.status,'undispatched'),
	COALESCE(t2.id,''),COALESCE(t2.attempt_id,'')
	FROM gateway_workflow_runs r JOIN gateway_tasks p ON p.id=r.parent_task_id
	JOIN gateway_workflow_steps s1 ON s1.run_id=r.id AND s1.step=1
	JOIN gateway_workflow_steps s2 ON s2.run_id=r.id AND s2.step=2
	LEFT JOIN gateway_tasks t1 ON t1.id=s1.task_id
	LEFT JOIN gateway_attempts a1 ON a1.id=t1.attempt_id
	LEFT JOIN gateway_tasks t2 ON t2.id=s2.task_id`

func scanWorkflow(row scanner) (storedWorkflow, error) {
	var run storedWorkflow
	var summaryVersion int64
	v := &run.view
	first, second := &v.Steps[0], &v.Steps[1]
	first.Number, second.Number = 1, 2
	err := row.Scan(&v.ID, &v.Scope.ProjectID, &v.Scope.WorkspaceID, &v.WorkflowID, &v.WorkflowVersion,
		&v.ParentTaskID, &v.PolicyVersion, &run.parentStatus, &v.ReasonCode, &run.parentAgentID, &run.userID, &run.keyID,
		&run.approverID, &v.Approval.Deadline, &run.approvedVersion, &v.Approval.ApprovedAt, &v.Reconciliation,
		&v.CreatedAt, &v.UpdatedAt, &run.closed,
		&first.AgentID, &first.AgentRevision, &first.AssignmentRevision, &first.Status, &first.TaskID, &first.AttemptID, &summaryVersion,
		&second.AgentID, &second.AgentRevision, &second.AssignmentRevision, &second.Status, &second.TaskID, &second.AttemptID)
	if err != nil {
		return run, missing(err)
	}
	asUTC(&v.CreatedAt)
	asUTC(&v.UpdatedAt)
	asUTC(&v.Approval.Deadline)
	if v.Approval.ApprovedAt != nil {
		asUTC(v.Approval.ApprovedAt)
	}
	switch {
	case v.ReasonCode == "workflow_expired":
		v.Status = "expired"
	case run.closed:
		v.Status = run.parentStatus
	case second.TaskID != "":
		v.Status = "drafting"
	case run.approvedVersion > 0:
		v.Status = "approved"
	case first.Status == "succeeded":
		v.Status = "waiting_approval"
	case first.Status == "waiting_input":
		v.Status = "waiting_input"
	case first.TaskID != "":
		v.Status = "summarizing"
	default:
		v.Status = "ready"
	}
	switch {
	case run.approvedVersion > 0:
		v.Approval.Status, v.Approval.Version = "approved", run.approvedVersion
	case v.Status == "expired":
		v.Approval.Status = "expired"
	case run.closed:
		v.Approval.Status = "closed"
	case v.Status == "waiting_approval":
		v.Approval.Status, v.Approval.Version = "waiting", summaryVersion
	default:
		v.Approval.Status = "not_ready"
	}
	if !run.closed {
		v.ReasonCode = ""
	}
	return run, nil
}

func (op *operation) workflow(id string) (storedWorkflow, error) {
	return scanWorkflow(op.row(workflowSelect+" WHERE r.id=$1", id))
}

func (op *operation) ownedWorkflow() (storedWorkflow, error) {
	id := op.request.PathValue("run_id")
	if !validID(id) {
		return storedWorkflow{}, errNotFound
	}
	return scanWorkflow(op.row(workflowSelect+` WHERE r.id=$1 AND r.project_id=$2
		AND r.user_id=$3 AND r.workspace_id=ANY($4)`, id, op.actor.ProjectID, op.actor.UserID, pq.Array(op.actor.WorkspaceIDs)))
}

func (op *operation) adminWorkflow(scope Scope) (storedWorkflow, error) {
	id := op.request.PathValue("run_id")
	if !validID(id) {
		return storedWorkflow{}, errNotFound
	}
	args := []any{id, scope.ProjectID, scope.WorkspaceID}
	access := op.scopeFilter("r.project_id", "r.workspace_id", &args)
	return scanWorkflow(op.row(workflowSelect+` WHERE r.id=$1
		AND ($2='' OR r.project_id=$2) AND ($3='' OR r.workspace_id=$3) AND (`+access+`)`, args...))
}

func (op *operation) respondWorkflow(status int, id string) (reply, error) {
	run, err := op.workflow(id)
	return respond(status, run.view), err
}

func getWorkflowRun(op *operation) (reply, error) {
	if op.request.URL.RawQuery != "" {
		return reply{}, invalid("Workflow lookup does not accept query parameters")
	}
	run, err := op.ownedWorkflow()
	return respond(http.StatusOK, run.view), err
}

func getAdminWorkflowRun(op *operation) (reply, error) {
	if _, err := eventQueryValues(op.request.URL.RawQuery, "project_id", "workspace_id"); err != nil {
		return reply{}, err
	}
	scope, err := op.queryScope()
	if err != nil {
		return reply{}, err
	}
	run, err := op.adminWorkflow(scope)
	return respond(http.StatusOK, run.view), err
}

func listAdminWorkflowRuns(op *operation) (reply, error) {
	query, err := eventQueryValues(op.request.URL.RawQuery, "project_id", "workspace_id", "limit")
	if err != nil {
		return reply{}, err
	}
	scope, err := op.queryScope()
	if err != nil {
		return reply{}, err
	}
	limit, err := eventPageLimit(query)
	if err != nil {
		return reply{}, err
	}
	args := []any{scope.ProjectID, scope.WorkspaceID, limit}
	access := op.scopeFilter("r.project_id", "r.workspace_id", &args)
	rows, err := op.rows(workflowSelect+` WHERE ($1='' OR r.project_id=$1) AND ($2='' OR r.workspace_id=$2)
		AND (`+access+`) ORDER BY r.created_at DESC,r.id DESC LIMIT $3`, args...)
	if err != nil {
		return reply{}, err
	}
	runs, err := collect(rows, func(row scanner) (workflowRun, error) {
		run, err := scanWorkflow(row)
		return run.view, err
	})
	return respond(http.StatusOK, map[string][]workflowRun{"runs": runs}), err
}
