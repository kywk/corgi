package gateway

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
)

var errWorkflowExpired = &apiError{http.StatusConflict, "workflow_expired", "Workflow deadline has passed"}

func (g *Gateway) workflowRoutes() {
	g.route("POST /v1/workflow-runs", RoleProject, "workflow.start", startWorkflowRun)
	g.route("GET /v1/workflow-runs/{run_id}", RoleProject, "", getWorkflowRun)
	g.route("POST /v1/workflow-runs/{run_id}/steps/{step}/dispatch", RoleProject, "workflow.dispatch", dispatchWorkflowStep)
	g.route("POST /v1/workflow-runs/{run_id}/reports", RoleProject, "workflow.report", reportWorkflowEffect)
	read := workbenchWorkspaceRoute(workbenchSettingsRead, RoleOperator)
	g.route("GET /v1/admin/workflow-runs", adminTaskRead, "", listAdminWorkflowRuns, read)
	g.route("GET /v1/admin/workflow-runs/{run_id}", adminTaskRead, "", getAdminWorkflowRun, read)
	g.route("POST /v1/admin/workflow-runs/{run_id}/approval", RoleProjectAdmin, "workflow.approve", approveWorkflowRun)
}

type startWorkflow struct {
	WorkspaceID       string    `json:"workspace_id"`
	WorkflowID        string    `json:"workflow_id"`
	WorkflowVersion   int64     `json:"workflow_version"`
	ParentAgentID     string    `json:"parent_agent_id"`
	SummaryAgentID    string    `json:"summary_agent_id"`
	DraftAgentID      string    `json:"draft_agent_id"`
	ApproverID        string    `json:"approver_id"`
	ApprovalDeadline  time.Time `json:"approval_deadline"`
	ModelRequestLimit *int64    `json:"model_request_limit"`
	IdempotencyKey    string    `json:"idempotency_key"`
}

func (op *operation) decodeWorkflow(body any) error {
	if op.request.URL.RawQuery != "" {
		return invalid("Workflow commands do not accept query parameters")
	}
	return decode(op.request, body, false)
}

func (op *operation) setWorkflowEvent(run storedWorkflow) {
	view := run.view
	op.event.ProjectID, op.event.WorkspaceID = view.Scope.ProjectID, view.Scope.WorkspaceID
	op.event.UserID, op.event.TaskID, op.event.AgentID = run.userID, view.ParentTaskID, run.parentAgentID
	op.event.RequestID, op.event.PolicyVersion = view.ID, view.PolicyVersion
}

func startWorkflowRun(op *operation) (reply, error) {
	var body startWorkflow
	if err := op.decodeWorkflow(&body); err != nil {
		return reply{}, err
	}
	for _, id := range []string{body.WorkspaceID, body.WorkflowID, body.ParentAgentID, body.SummaryAgentID,
		body.DraftAgentID, body.ApproverID, body.IdempotencyKey} {
		if !validID(id) {
			return reply{}, invalid("Invalid workflow identifier")
		}
	}
	if body.WorkflowVersion < 1 || body.ModelRequestLimit == nil || *body.ModelRequestLimit < 0 {
		return reply{}, invalid("A positive workflow_version and nonnegative model_request_limit are required")
	}
	if body.ApprovalDeadline.IsZero() {
		return reply{}, invalid("An approval_deadline is required")
	}
	if body.ApproverID == op.actor.UserID {
		return reply{}, errForbidden
	}
	body.ApprovalDeadline = body.ApprovalDeadline.UTC().Truncate(time.Microsecond)
	project, err := op.workspace(body.WorkspaceID, false)
	if err != nil {
		return reply{}, err
	}
	hash := jsonHash(body)
	var existingID string
	var existingHash []byte
	err = op.row(`SELECT id,start_hash FROM gateway_workflow_runs
		WHERE project_id=$1 AND workspace_id=$2 AND user_id=$3 AND start_key=$4`,
		project.ID, body.WorkspaceID, op.actor.UserID, body.IdempotencyKey).Scan(&existingID, &existingHash)
	if err == nil {
		run, err := op.workflow(existingID)
		if err != nil {
			return reply{}, err
		}
		if err := op.authorizeWorkflowLineage(project, run); err != nil {
			return reply{}, err
		}
		if !bytes.Equal(hash, existingHash) {
			return reply{}, errConflict
		}
		op.event.Action = ""
		return respond(http.StatusOK, run.view), nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return reply{}, err
	}
	if !body.ApprovalDeadline.After(op.now) {
		return reply{}, errWorkflowExpired
	}
	parent, err := op.resolveCompanyAgent(project, body.WorkspaceID, body.ParentAgentID)
	if err != nil {
		return reply{}, err
	}
	if parent.ModelRoute == routeExternal || *body.ModelRequestLimit > parent.ModelRequests {
		return reply{}, errPolicy
	}
	agents := [2]string{body.SummaryAgentID, body.DraftAgentID}
	var steps [2]CompanyAgentSnapshot
	remaining := *body.ModelRequestLimit
	for i, id := range agents {
		step, err := op.resolveWorkflowChild(project, body.WorkspaceID, id, &parent)
		if err != nil {
			return reply{}, err
		}
		if !withinWorkflowParent(step, parent) || (i == 0 && len(step.Tools) != 0) {
			return reply{}, errPolicy
		}
		if step.ModelRequests > remaining {
			return reply{}, errBudget
		}
		remaining -= step.ModelRequests
		steps[i] = step
	}
	return op.insertWorkflow(project, body, hash, parent, steps)
}

func withinWorkflowParent(child, parent CompanyAgentSnapshot) bool {
	return child.Capability == parent.Capability && child.Harness == parent.Harness &&
		withinParentResources(workflowStandardResources(child), workflowStandardResources(parent)) &&
		subset(child.Tools, parent.Tools) && subset(child.Skills, parent.Skills) &&
		(child.ModelRoute == routeNone || child.ModelRoute == parent.ModelRoute && child.ModelID == parent.ModelID)
}

func workflowStandardResources(snapshot CompanyAgentSnapshot) *agentresources.Manifest {
	if snapshot.ResourcePolicy == nil || snapshot.Resources == nil {
		return snapshot.Resources
	}
	layers := snapshot.ResourcePolicy.Resolution.InstructionLayers
	if len(layers) != 2 || len(layers[0].Entries) > len(snapshot.Resources.Entries) {
		return snapshot.Resources
	}
	manifest := *snapshot.Resources
	manifest.Entries = manifest.Entries[len(layers[0].Entries):]
	if hasResourceManifestEntries(manifest.Entries) {
		return &manifest
	}
	return nil
}

func (op *operation) resolveWorkflowChild(project Project, workspaceID, agentID string, parent *CompanyAgentSnapshot) (CompanyAgentSnapshot, error) {
	assignment, err := op.authorizedCompanyAgent(project, workspaceID, agentID)
	if err != nil {
		return CompanyAgentSnapshot{}, err
	}
	return op.snapshotCompanyAgentUnderParent(project, assignment, parent)
}

func (op *operation) insertWorkflow(project Project, body startWorkflow, hash []byte, parent CompanyAgentSnapshot, steps [2]CompanyAgentSnapshot) (reply, error) {
	runID, err := randomID("run-")
	if err != nil {
		return reply{}, err
	}
	parentID, err := randomID("task-")
	if err != nil {
		return reply{}, err
	}
	task := submitTask{WorkspaceID: body.WorkspaceID, AgentID: parent.AgentID, Input: json.RawMessage(`{}`), IdempotencyKey: parentID}
	if err := op.insertTask(parentID, project, task, parent, op.actor.keyID, hash, nil); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_tasks SET status='waiting_input',reason_code='workflow_managed' WHERE id=$1`, parentID); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`INSERT INTO gateway_workflow_runs
		(id,project_id,workspace_id,user_id,parent_task_id,workflow_id,workflow_version,approver_id,
		 approval_deadline,model_request_limit,start_key,start_hash,created_at,updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$13)`,
		runID, project.ID, body.WorkspaceID, op.actor.UserID, parentID, body.WorkflowID, body.WorkflowVersion,
		body.ApproverID, body.ApprovalDeadline, *body.ModelRequestLimit, body.IdempotencyKey, hash, op.now); err != nil {
		return reply{}, err
	}
	for i, step := range steps {
		if _, err := op.exec(`INSERT INTO gateway_workflow_steps
			(run_id,step,agent_id,agent_revision,assignment_revision,model_requests) VALUES ($1,$2,$3,$4,$5,$6)`,
			runID, i+1, step.AgentID, step.AgentRevision, step.AssignmentRevision, step.ModelRequests); err != nil {
			return reply{}, err
		}
	}
	run, err := op.workflow(runID)
	if err != nil {
		return reply{}, err
	}
	op.setWorkflowEvent(run)
	return respond(http.StatusCreated, run.view), nil
}

func (r storedWorkflow) canAdvance() error {
	if !r.closed && r.parentStatus == "waiting_input" {
		return nil
	}
	switch r.view.ReasonCode {
	case "workflow_expired":
		return errWorkflowExpired
	case "workflow_version_changed":
		return errVersion
	default:
		return errState
	}
}

type workflowDispatch struct {
	WorkflowVersion int64           `json:"workflow_version"`
	IdempotencyKey  string          `json:"idempotency_key"`
	Input           json.RawMessage `json:"input,omitempty"`
}

func dispatchWorkflowStep(op *operation) (reply, error) {
	var body workflowDispatch
	if err := op.decodeWorkflow(&body); err != nil {
		return reply{}, err
	}
	if body.WorkflowVersion < 1 || !validID(body.IdempotencyKey) {
		return reply{}, invalid("Invalid workflow_version or idempotency_key")
	}
	var step int
	switch op.request.PathValue("step") {
	case "1":
		step = 1
		input, err := canonicalJSON(body.Input)
		if err != nil {
			return reply{}, err
		}
		body.Input = input
	case "2":
		step = 2
		if len(body.Input) != 0 {
			return reply{}, invalid("The draft uses the approved summary reference")
		}
	default:
		return reply{}, errNotFound
	}
	run, err := op.ownedWorkflow()
	if err != nil {
		return reply{}, err
	}
	op.setWorkflowEvent(run)
	if run.view.WorkflowVersion != body.WorkflowVersion {
		return reply{}, errVersion
	}
	hash := jsonHash(body)
	var existingStep int
	var previous []byte
	err = op.row(`SELECT step,dispatch_hash FROM gateway_workflow_steps WHERE run_id=$1 AND dispatch_key=$2`,
		run.view.ID, body.IdempotencyKey).Scan(&existingStep, &previous)
	if err == nil {
		if step != existingStep || !bytes.Equal(hash, previous) {
			return reply{}, errConflict
		}
		op.event.Action = ""
		return respond(http.StatusAccepted, run.view), nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return reply{}, err
	}
	if err := run.canAdvance(); err != nil {
		return reply{}, err
	}
	if (step == 1 && run.view.Status != "ready") || (step == 2 && run.view.Status != "approved") {
		return reply{}, errState
	}
	input := body.Input
	if step == 2 {
		summaryID := run.view.Steps[0].TaskID
		summary, err := op.task(summaryID)
		if err != nil {
			return reply{}, err
		}
		if summary.ResultRef == "" {
			return reply{}, errState
		}
		if err := op.checkTaskResultReference(summary); err != nil {
			return reply{}, err
		}
		input, err = json.Marshal(map[string]string{"prior_task_id": summaryID, "prior_result_ref": summary.ResultRef})
		if err != nil {
			return reply{}, err
		}
	}
	return op.insertWorkflowStep(run, step, body.IdempotencyKey, input, hash)
}

func (op *operation) insertWorkflowStep(run storedWorkflow, step int, key string, input json.RawMessage, hash []byte) (reply, error) {
	workspace := run.view.Scope.WorkspaceID
	project, err := op.workspace(workspace, false)
	if err != nil {
		return reply{}, err
	}
	pin := run.view.Steps[step-1]
	parent, err := op.task(run.view.ParentTaskID)
	if err != nil {
		return reply{}, err
	}
	if parent.AgentSnapshot == nil {
		return reply{}, errVersion
	}
	if err := op.checkWorkflowResourceFences(parent); err != nil {
		return reply{}, err
	}
	snapshot, err := op.resolveWorkflowChild(project, workspace, pin.AgentID, parent.AgentSnapshot)
	if err != nil {
		return reply{}, err
	}
	if snapshot.PolicyVersion != run.view.PolicyVersion || snapshot.AgentRevision != pin.AgentRevision ||
		snapshot.AssignmentRevision != pin.AssignmentRevision {
		return reply{}, errVersion
	}
	if (snapshot.ResourcePolicy != nil || parent.AgentSnapshot.ResourcePolicy != nil) &&
		(!withinWorkflowParent(snapshot, *parent.AgentSnapshot) || step == 1 && len(snapshot.Tools) != 0) {
		return reply{}, errPolicy
	}
	if !budgetFits(project, snapshot.ModelRequests) {
		return reply{}, errBudget
	}
	taskID, err := randomID("task-")
	if err != nil {
		return reply{}, err
	}
	task := submitTask{WorkspaceID: workspace, AgentID: pin.AgentID, Input: input, IdempotencyKey: taskID}
	if err := op.insertTask(taskID, project, task, snapshot, run.keyID, hash, nil); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_workflow_steps SET task_id=$3,dispatch_key=$4,dispatch_hash=$5
		WHERE run_id=$1 AND step=$2`, run.view.ID, step, taskID, key, hash); err != nil {
		return reply{}, err
	}
	op.event.TaskID, op.event.AgentID = taskID, pin.AgentID
	if err := op.observeQueuedTask(taskID); err != nil {
		return reply{}, err
	}
	return op.respondWorkflow(http.StatusAccepted, run.view.ID)
}

func approveWorkflowRun(op *operation) (reply, error) {
	var body struct {
		WorkflowVersion int64 `json:"workflow_version"`
		ApprovalVersion int64 `json:"approval_version"`
	}
	if err := op.decodeWorkflow(&body); err != nil {
		return reply{}, err
	}
	if body.WorkflowVersion < 1 || body.ApprovalVersion < 1 {
		return reply{}, invalid("Positive workflow_version and approval_version are required")
	}
	if op.actor.Actor.Kind != "human" || len(op.adminGrants(PermissionWorkflowApprove)) == 0 {
		return reply{}, errForbidden
	}
	run, err := op.adminWorkflow(Scope{})
	if err != nil {
		return reply{}, err
	}
	if err := op.authorizePermission(PermissionWorkflowApprove, run.view.Scope); err != nil {
		return reply{}, err
	}
	op.setWorkflowEvent(run)
	if op.actor.Actor.ID != run.approverID || op.actor.Actor.ID == run.userID {
		return reply{}, errForbidden
	}
	for _, grant := range op.adminGrants(PermissionWorkflowApprove) {
		if grant.Scope.covers(run.view.Scope) {
			op.event.Actor.Role = grant.Role
			break
		}
	}
	if run.view.WorkflowVersion != body.WorkflowVersion {
		return reply{}, errVersion
	}
	if run.approvedVersion != 0 {
		if run.approvedVersion != body.ApprovalVersion {
			return reply{}, errVersion
		}
		op.event.Action = ""
		return respond(http.StatusOK, run.view), nil
	}
	if err := run.canAdvance(); err != nil {
		return reply{}, err
	}
	if run.view.Status != "waiting_approval" {
		return reply{}, errState
	}
	if run.view.Approval.Version != body.ApprovalVersion {
		return reply{}, errVersion
	}
	if _, err := op.exec(`UPDATE gateway_workflow_runs SET approved_version=$2,approved_at=$3,updated_at=$3 WHERE id=$1`,
		run.view.ID, body.ApprovalVersion, op.now); err != nil {
		return reply{}, err
	}
	op.event.ReasonCode = "approved"
	return op.respondWorkflow(http.StatusOK, run.view.ID)
}

type workflowReport struct {
	WorkflowVersion int64  `json:"workflow_version"`
	EventID         string `json:"event_id"`
	TaskID          string `json:"task_id"`
	AttemptID       string `json:"attempt_id"`
	Outcome         string `json:"outcome"`
}

func reportWorkflowEffect(op *operation) (reply, error) {
	var body workflowReport
	if err := op.decodeWorkflow(&body); err != nil {
		return reply{}, err
	}
	if body.WorkflowVersion < 1 || !validID(body.EventID) || !validID(body.TaskID) || !validID(body.AttemptID) {
		return reply{}, invalid("Invalid workflow report version or identifier")
	}
	switch body.Outcome {
	case "unknown", "applied", "not_applied":
	default:
		return reply{}, invalid("Invalid workflow report outcome")
	}
	run, err := op.ownedWorkflow()
	if err != nil {
		return reply{}, err
	}
	op.setWorkflowEvent(run)
	if run.view.WorkflowVersion != body.WorkflowVersion {
		return reply{}, errVersion
	}
	draft := run.view.Steps[1]
	if draft.TaskID != body.TaskID || draft.AttemptID != body.AttemptID {
		return reply{}, errState
	}
	op.event.TaskID, op.event.AttemptID, op.event.AgentID = draft.TaskID, draft.AttemptID, draft.AgentID
	hash := jsonHash(body)
	var previous []byte
	err = op.row(`SELECT report_hash FROM gateway_workflow_reports WHERE run_id=$1 AND event_id=$2`,
		run.view.ID, body.EventID).Scan(&previous)
	if err == nil {
		if !bytes.Equal(hash, previous) {
			return reply{}, errConflict
		}
		op.event.Action = ""
		return respond(http.StatusOK, run.view), nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return reply{}, err
	}
	if run.view.Reconciliation != "pending_host" && (run.view.Reconciliation != "unknown" || body.Outcome == "unknown") {
		return reply{}, errState
	}
	if _, err := op.exec(`INSERT INTO gateway_workflow_reports (run_id,event_id,report_hash,outcome) VALUES ($1,$2,$3,$4)`,
		run.view.ID, body.EventID, hash, body.Outcome); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_workflow_runs SET reconciliation=$2,updated_at=$3 WHERE id=$1`,
		run.view.ID, body.Outcome, op.now); err != nil {
		return reply{}, err
	}
	op.event.ReasonCode = body.Outcome
	return op.respondWorkflow(http.StatusOK, run.view.ID)
}
