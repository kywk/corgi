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
	g.route("POST /v1/projects/{project}/workflow-runs", gateConsumer, "workflow.start", startWorkflowRun)
	g.route("GET /v1/projects/{project}/workflow-runs/{run_id}", gateConsumer, "", getWorkflowRun)
	g.route("POST /v1/projects/{project}/workflow-runs/{run_id}/steps/{step}/dispatch", gateConsumer, "workflow.dispatch", dispatchWorkflowStep)
	g.route("POST /v1/projects/{project}/workflow-runs/{run_id}/cancel", gateConsumer, "workflow.cancel", cancelWorkflowRun)
	g.route("POST /v1/projects/{project}/workflow-runs/{run_id}/steps/1/resume", gateConsumer, "workflow.resume", resumeWorkflowSummary)
	g.route("POST /v1/projects/{project}/workflow-runs/{run_id}/reports", gateConsumer, "workflow.report", reportWorkflowEffect)
	g.route("GET /v1/admin/workflow-runs", workbenchSettingsRead, "", listAdminWorkflowRuns)
	g.route("GET /v1/admin/workflow-runs/{run_id}", workbenchSettingsRead, "", getAdminWorkflowRun)
	g.route("POST /v1/admin/workflow-runs/{run_id}/approval", workbenchWorkflowApprove, "workflow.approve", approveWorkflowRun)
}

type startWorkflow struct {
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
	for _, id := range []string{body.WorkflowID, body.ParentAgentID, body.SummaryAgentID,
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
	if !op.actor.hasConsumerAction("invoke") {
		return reply{}, errForbidden
	}
	body.ApprovalDeadline = body.ApprovalDeadline.UTC().Truncate(time.Microsecond)
	project, err := op.workflowProject()
	if err != nil {
		return reply{}, err
	}
	if err := op.checkWorkflowApprovers(body.ApproverID); err != nil {
		return reply{}, err
	}
	hash := jsonHash(body)
	var existingID string
	var existingHash []byte
	err = op.row(`SELECT id,start_hash FROM gateway_workflow_runs
		WHERE workspace_id=$1 AND project_id=$2 AND user_id=$3 AND consumer_id=$4 AND start_key=$5`,
		project.WorkspaceID, project.ID, op.actor.UserID, op.actor.consumerID, body.IdempotencyKey).Scan(&existingID, &existingHash)
	if err == nil {
		if !bytes.Equal(hash, existingHash) {
			return reply{}, errConflict
		}
		op.event.Action = ""
		run, err := op.workflow(existingID)
		if err != nil {
			return reply{}, err
		}
		if err := op.checkWorkflowBindings(&run, "invoke"); err != nil {
			return reply{}, err
		}
		return respond(http.StatusOK, run.view), nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return reply{}, err
	}
	if err := project.checkCreation(); err != nil {
		return reply{}, err
	}
	if !body.ApprovalDeadline.After(op.now) {
		return reply{}, errWorkflowExpired
	}
	pins, err := op.workflowBindings("", "invoke", [3]string{body.ParentAgentID, body.SummaryAgentID, body.DraftAgentID}, [3]string{})
	if err != nil {
		return reply{}, err
	}
	parent, err := op.workflowSnapshot(project, body.ParentAgentID, pins[0], nil)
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
		step, err := op.workflowSnapshot(project, id, pins[i+1], &parent)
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
	for _, pin := range pins {
		if err := op.admitRunBinding(project, pin); err != nil {
			return reply{}, err
		}
	}
	return op.insertWorkflow(project, body, hash, parent, steps, pins)
}

func withinWorkflowParent(child, parent CompanyAgentSnapshot) bool {
	return child.Capability == parent.Capability && child.Harness == parent.Harness &&
		withinParentResources(workflowStandardResources(child), workflowStandardResources(parent)) &&
		subset(child.Tools, parent.Tools) && subset(child.Skills, parent.Skills) &&
		child.ModelRoute == parent.ModelRoute && child.ProviderID == parent.ProviderID && child.ModelID == parent.ModelID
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

func (op *operation) insertWorkflow(project Project, body startWorkflow, hash []byte, parent CompanyAgentSnapshot, steps [2]CompanyAgentSnapshot, pins [3]runBinding) (reply, error) {
	runID, err := randomID("run-")
	if err != nil {
		return reply{}, err
	}
	parentID, err := randomID("task-")
	if err != nil {
		return reply{}, err
	}
	if err := op.insertTask(parentID, project, parent, json.RawMessage(`{}`), op.actor.keyID, parentID, hash, nil); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_tasks SET status='waiting_input',reason_code='workflow_managed' WHERE id=$1`, parentID); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`INSERT INTO gateway_workflow_runs
		(id,project_id,workspace_id,user_id,parent_task_id,workflow_id,workflow_version,approver_id,
		 approval_deadline,model_request_limit,start_key,start_hash,consumer_id,created_at,updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$14)`,
		runID, project.ID, project.WorkspaceID, op.actor.UserID, parentID, body.WorkflowID, body.WorkflowVersion,
		body.ApproverID, body.ApprovalDeadline, *body.ModelRequestLimit, body.IdempotencyKey, hash, op.actor.consumerID, op.now); err != nil {
		return reply{}, err
	}
	for i, pin := range pins {
		task := ""
		if i == 0 {
			task = parentID
		}
		if err := op.saveRunBinding("workflow", runID, workflowNodes[i], task, pin); err != nil {
			return reply{}, err
		}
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
	run, err := op.ownedWorkflow("invoke")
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
	scope := run.view.Scope
	project, err := op.project(scope.WorkspaceID, scope.ProjectID)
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
	snapshot, err := op.workflowSnapshot(project, pin.AgentID, run.bindings[step], parent.AgentSnapshot)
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
	if err := op.admitRunBinding(project, run.bindings[step]); err != nil {
		return reply{}, err
	}
	taskID, err := randomID("task-")
	if err != nil {
		return reply{}, err
	}
	if err := op.insertTask(taskID, project, snapshot, input, op.actor.keyID, taskID, hash, nil); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_workflow_steps SET task_id=$3,dispatch_key=$4,dispatch_hash=$5
		WHERE run_id=$1 AND step=$2`, run.view.ID, step, taskID, key, hash); err != nil {
		return reply{}, err
	}
	if err := op.attachRunTask("workflow", run.view.ID, workflowNodes[step], taskID); err != nil {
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
	if op.actor.Actor.Kind != "human" || !op.hasAction(workbenchWorkflowApprove) {
		return reply{}, errForbidden
	}
	run, err := op.adminWorkflow(Scope{})
	if err != nil {
		return reply{}, err
	}
	if err := op.authorize(workbenchWorkflowApprove, run.view.Scope); err != nil {
		return reply{}, err
	}
	op.setWorkflowEvent(run)
	if op.actor.Actor.ID != run.approverID || op.actor.Actor.ID == run.userID {
		return reply{}, errForbidden
	}
	owner, err := op.runOwner(run.view.Scope, "workflow", run.view.ID, "parent")
	if err != nil {
		return reply{}, err
	}
	if err := owner.checkWorkflowBindings(&run, "invoke"); err != nil {
		return reply{}, err
	}
	for _, grant := range op.assignmentsFor([]string{workbenchWorkflowApprove}, run.view.Scope) {
		{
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
	run, err := op.ownedWorkflow("invoke")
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

func (op *operation) workflowProject() (Project, error) {
	a := op.actor
	if a.keyLineageID == "" || a.keyID == "" || a.accessClientID == "" || a.consumerID == "" || a.principalID == "" || a.UserID != a.principalID {
		return Project{}, errUnauthenticated
	}
	p, err := op.project(a.WorkspaceID, a.ProjectID)
	if err != nil {
		return Project{}, err
	}
	op.event.WorkspaceID, op.event.ProjectID, op.event.PolicyVersion = p.WorkspaceID, p.ID, p.PolicyVersion
	return p, nil
}

// Delegated subjects can also be named administrators. Compare both IDs
// without trusting a caller-supplied user identity.
func (op *operation) checkWorkflowApprovers(approvers ...string) error {
	a := op.actor
	var subject string
	if len(approvers) > 0 && a.principalKind == "delegated" {
		if err := op.row(`SELECT subject FROM gateway_principals
 WHERE workspace_id=$1 AND project_id=$2 AND consumer_id=$3 AND id=$4`,
			a.WorkspaceID, a.ProjectID, a.consumerID, a.principalID).Scan(&subject); err != nil {
			return err
		}
	}
	for _, id := range approvers {
		if id == a.principalID || id == subject {
			return errForbidden
		}
	}
	return nil
}

func cancelWorkflowRun(op *operation) (reply, error) {
	if err := op.decodeWorkflow(&struct{}{}); err != nil {
		return reply{}, err
	}
	run, err := op.ownedWorkflow("cancel")
	if err != nil {
		return reply{}, err
	}
	op.setWorkflowEvent(run)
	if run.closed {
		op.event.Action = ""
		return respond(http.StatusOK, run.view), nil
	}
	parent, err := op.task(run.view.ParentTaskID)
	if err != nil {
		return reply{}, err
	}
	if _, err = op.cancel(parent.Task); err != nil {
		return reply{}, err
	}
	if err = op.expireWorkflowRuns(); err != nil {
		return reply{}, err
	}
	return op.respondWorkflow(http.StatusOK, run.view.ID)
}

func resumeWorkflowSummary(op *operation) (reply, error) {
	var body struct {
		Input json.RawMessage `json:"input"`
		Key   string          `json:"idempotency_key"`
	}
	if err := op.decodeWorkflow(&body); err != nil {
		return reply{}, err
	}
	if !validID(body.Key) {
		return reply{}, invalid("Invalid resume idempotency_key")
	}
	input, err := canonicalJSON(body.Input)
	if err != nil {
		return reply{}, err
	}
	run, err := op.ownedWorkflow("resume")
	if err != nil {
		return reply{}, err
	}
	step := run.view.Steps[0]
	if step.TaskID == "" {
		return reply{}, errState
	}
	op.setWorkflowEvent(run)
	op.event.TaskID, op.event.AgentID = step.TaskID, step.AgentID
	t, err := op.task(step.TaskID)
	if err != nil {
		return reply{}, err
	}
	if err = op.requeue(t, input, body.Key); err != nil {
		return reply{}, err
	}
	return op.respondWorkflow(http.StatusAccepted, run.view.ID)
}
