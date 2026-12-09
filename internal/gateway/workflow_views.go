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
	keyLineageID    string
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
	COALESCE(t2.id,''),COALESCE(t2.attempt_id,''),COALESCE(p.key_lineage_id,'')
	FROM gateway_workflow_runs r JOIN gateway_tasks p ON p.id=r.parent_task_id AND p.project_id=r.project_id AND p.workspace_id=r.workspace_id
	JOIN gateway_workflow_steps s1 ON s1.run_id=r.id AND s1.step=1
	JOIN gateway_workflow_steps s2 ON s2.run_id=r.id AND s2.step=2
	LEFT JOIN gateway_tasks t1 ON t1.id=s1.task_id AND t1.project_id=r.project_id AND t1.workspace_id=r.workspace_id
	LEFT JOIN gateway_attempts a1 ON a1.id=t1.attempt_id AND a1.task_id=t1.id
	LEFT JOIN gateway_tasks t2 ON t2.id=s2.task_id AND t2.project_id=r.project_id AND t2.workspace_id=r.workspace_id`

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
		&second.AgentID, &second.AgentRevision, &second.AssignmentRevision, &second.Status, &second.TaskID, &second.AttemptID,
		&run.keyLineageID)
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
	run, err := scanWorkflow(op.row(workflowSelect+` WHERE r.id=$1 AND r.project_id=$2
		AND r.user_id=$3 AND r.workspace_id=ANY($4)`, id, op.actor.ProjectID, op.actor.UserID, pq.Array(op.actor.WorkspaceIDs)))
	if err != nil || !op.actor.outsideKeyLineage(run.keyLineageID) {
		return run, err
	}
	p, err := op.project(run.view.Scope.WorkspaceID, run.view.Scope.ProjectID)
	if err != nil {
		return run, err
	}
	return run, op.authorizeWorkflowLineage(p, run)
}

func (op *operation) authorizeWorkflowLineage(p Project, run storedWorkflow) error {
	event := op.event
	event.Action, event.TaskID, event.RequestID = "workflow.read", run.view.ParentTaskID, run.view.ID
	event.ProjectID, event.WorkspaceID, event.PolicyVersion = p.ID, run.view.Scope.WorkspaceID, run.view.PolicyVersion
	return op.authorizeConsumerLineage(p, run.keyLineageID, event)
}

func (op *operation) adminWorkflow(scope Scope) (storedWorkflow, error) {
	id := op.request.PathValue("run_id")
	if !validID(id) {
		return storedWorkflow{}, errNotFound
	}
	args := []any{id, scope.ProjectID, scope.WorkspaceID}
	access := op.reportScopeFilter("r.project_id", "r.workspace_id", &args)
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
	query, err := eventQueryValues(op.request.URL.RawQuery, "project_id", "workspace_id",
		"workbench_project_id", "workbench_workspace_id")
	if err != nil {
		return reply{}, err
	}
	scope, err := op.operationsReadScope(query, workbenchSettingsRead)
	if err != nil {
		return reply{}, err
	}
	run, err := op.adminWorkflow(scope)
	return respond(http.StatusOK, run.view), err
}

func listAdminWorkflowRuns(op *operation) (reply, error) {
	query, err := eventQueryValues(op.request.URL.RawQuery, "project_id", "workspace_id",
		"workbench_project_id", "workbench_workspace_id", "limit", "cursor", "task_id")
	if err != nil {
		return reply{}, err
	}
	scope, err := op.operationsReadScope(query, workbenchSettingsRead)
	if err != nil {
		return reply{}, err
	}
	limit, err := eventPageLimit(query)
	if err != nil {
		return reply{}, err
	}
	taskID := query.Get("task_id")
	if query.Has("task_id") && !validID(taskID) {
		return reply{}, invalid("Invalid task_id")
	}
	var at, id any
	if raw := query.Get("cursor"); raw != "" {
		cursor, err := decodeTaskCursor(raw)
		if err != nil {
			return reply{}, err
		}
		at, id = cursor.createdAt, cursor.id
	}
	args := []any{scope.ProjectID, scope.WorkspaceID, limit + 1, taskID, at, id}
	access := op.reportScopeFilter("r.project_id", "r.workspace_id", &args)
	rows, err := op.rows(workflowSelect+` WHERE ($1='' OR r.project_id=$1) AND ($2='' OR r.workspace_id=$2)
		AND ($4='' OR p.id=$4 OR t1.id=$4 OR t2.id=$4)
		AND ($5::timestamptz IS NULL OR (r.created_at,r.id)<($5,$6::text))
		AND (`+access+`) ORDER BY r.created_at DESC,r.id DESC LIMIT $3`, args...)
	if err != nil {
		return reply{}, err
	}
	runs, err := collect(rows, func(row scanner) (workflowRun, error) {
		run, err := scanWorkflow(row)
		return run.view, err
	})
	page := struct {
		Runs       []workflowRun `json:"runs"`
		NextCursor string        `json:"next_cursor,omitempty"`
	}{Runs: runs}
	if len(runs) > limit {
		last := runs[limit-1]
		page.Runs = runs[:limit]
		page.NextCursor = encodeCreatedCursor(last.CreatedAt, last.ID)
	}
	return respond(http.StatusOK, page), err
}
