package gateway

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

type linearStep struct {
	Node     string `json:"node_id"`
	Task     string `json:"task_id"`
	Attempt  string `json:"attempt_id,omitempty"`
	Status   string `json:"status"`
	Reserved int64  `json:"reserved_requests"`
	Result   string `json:"result_ref,omitempty"`
	Outcome  string `json:"outcome,omitempty"`
}

type linearRun struct {
	ID              string       `json:"run_id"`
	Definition      string       `json:"definition_id"`
	Version         int64        `json:"version"`
	Status          string       `json:"status"`
	Node            string       `json:"node_id"`
	Steps           []linearStep `json:"steps"`
	Deadline        *time.Time   `json:"deadline,omitempty"`
	ApprovalVersion int64        `json:"approval_version,omitempty"`
	Task            string       `json:"task_id,omitempty"`
}

type linearApproval struct {
	Node    string `json:"node_id"`
	Task    string `json:"task_id"`
	Version int64  `json:"approval_version"`
}

type linearState struct {
	linearRun
	Approvals   map[string]linearApproval
	Authorities map[string]agentResourcePolicyAuthority
	Stop        string
	scope       Scope
	user        string
	input       []byte
	graph       linearGraph
	path        []linearNode
	bindings    map[string]runBinding
}

func (r *linearState) enter(n linearNode, at time.Time) {
	r.Node = n.ID
	r.Deadline = nil
	switch n.Kind {
	case "target":
		r.Status = "ready"
	case "approval":
		r.Status = "waiting_approval"
		deadline := at.Add(time.Duration(n.Timeout) * time.Second)
		r.Deadline = &deadline
	case "end":
		r.Status = "succeeded"
	}
}

func (op *operation) linearBindings(id, action string, path []linearNode, steps []linearStep) (map[string]runBinding, error) {
	pins := map[string]runBinding{}
	tasks := map[string]string{}
	for _, step := range steps {
		tasks[step.Node] = step.Task
	}
	for _, n := range path {
		if n.Kind != "target" {
			continue
		}
		pin, err := op.runBinding("linear", id, action, runTarget{n.ID, *n.Target, n.Publication, tasks[n.ID]})
		if err != nil {
			return nil, err
		}
		pins[n.ID] = pin
	}
	return pins, nil
}

func (op *operation) startLinear(p Project, s Scope) (string, error) {
	var b struct {
		Definition string          `json:"definition_id"`
		Version    int64           `json:"version"`
		Key        string          `json:"idempotency_key"`
		Input      json.RawMessage `json:"input"`
	}
	if err := op.decodeWorkflow(&b); err != nil {
		return "", err
	}
	if !validID(b.Definition) || !validID(b.Key) || b.Version < 1 {
		return "", invalid("Invalid start")
	}
	var err error
	b.Input, err = canonicalJSON(b.Input)
	if err != nil {
		return "", err
	}
	hash := jsonHash(b)
	var id string
	var prior []byte
	err = op.row(`SELECT id,start_hash FROM gateway_linear_runs WHERE workspace_id=$1 AND project_id=$2 AND user_id=$3 AND consumer_id=$4 AND start_key=$5`, s.WorkspaceID, s.ProjectID, op.actor.UserID, op.actor.consumerID, b.Key).Scan(&id, &prior)
	if err == nil {
		if !bytes.Equal(hash, prior) {
			return "", errConflict
		}
		op.event.Action = ""
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if err := p.checkCreation(); err != nil {
		return "", err
	}
	d, err := op.linearDefinition(s, b.Definition, b.Version)
	if err != nil {
		return "", err
	}
	path, err := d.Graph.path()
	if err != nil {
		return "", err
	}
	pins, err := op.linearBindings("", "invoke", path, nil)
	if err != nil {
		return "", err
	}
	var approvers []string
	for _, n := range path {
		if n.Kind == "approval" {
			approvers = append(approvers, n.Approver)
		}
	}
	if err := op.checkWorkflowApprovers(approvers...); err != nil {
		return "", err
	}
	if _, err := op.checkLinear(d, false, pins); err != nil {
		return "", err
	}
	for _, n := range path {
		if n.Kind == "target" {
			if err := op.admitRunBinding(p, pins[n.ID]); err != nil {
				return "", err
			}
		}
	}
	id, err = randomID("linear-")
	if err != nil {
		return "", err
	}
	r := linearState{linearRun: linearRun{ID: id, Definition: d.ID, Version: d.Revision, Steps: []linearStep{}}, Approvals: map[string]linearApproval{}}
	r.enter(path[1], op.now)
	raw, err := json.Marshal(r)
	if err != nil {
		return "", err
	}
	_, err = op.exec(`INSERT INTO gateway_linear_runs(id,workspace_id,project_id,definition_id,version,user_id,consumer_id,start_key,start_hash,input,state)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, id, s.WorkspaceID, s.ProjectID, d.ID, d.Revision, op.actor.UserID, op.actor.consumerID, b.Key, hash, []byte(b.Input), raw)
	if err != nil {
		return "", err
	}
	for node, pin := range pins {
		if err := op.saveRunBinding("linear", id, node, "", pin); err != nil {
			return "", err
		}
	}
	return id, nil
}

func (op *operation) loadLinear(id string, s Scope, owner bool) (linearState, error) {
	var r linearState
	var raw []byte
	err := op.row(`SELECT state,user_id,input FROM gateway_linear_runs WHERE id=$1 AND workspace_id=$2 AND project_id=$3
 AND (NOT $4::boolean OR (user_id=$5 AND consumer_id=$6))`, id, s.WorkspaceID, s.ProjectID, owner, op.actor.UserID, op.actor.consumerID).Scan(&raw, &r.user, &r.input)
	if err != nil {
		return r, missing(err)
	}
	if err = json.Unmarshal(raw, &r); err != nil {
		return r, err
	}
	d, err := op.linearDefinition(s, r.Definition, r.Version)
	if err != nil {
		return r, err
	}
	r.scope, r.graph = s, d.Graph
	r.path, err = d.Graph.path()
	return r, err
}

func (op *operation) saveLinear(r *linearState) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = op.exec(`UPDATE gateway_linear_runs SET state=$2,deadline=$3,input=$4 WHERE id=$1`, r.ID, raw, r.Deadline, r.input)
	return err
}

func linearHost(op *operation) (reply, error) {
	if op.request.URL.RawQuery != "" {
		return reply{}, invalid("Unexpected query")
	}
	admin := op.gate == workbenchWorkflowApprove
	var p Project
	var err error
	if admin {
		if !op.namedReleaseActor() {
			return reply{}, errForbidden
		}
		p, err = op.pathProject(workbenchWorkflowApprove)
	} else {
		p, err = op.workflowProject()
	}
	if err != nil {
		return reply{}, err
	}
	s := Scope{WorkspaceID: p.WorkspaceID, ProjectID: p.ID}
	id := op.request.PathValue("run_id")
	action := "invoke"
	switch op.event.Action {
	case "":
		action = "read"
	case "linear.cancel":
		action = "cancel"
	}
	if op.event.Action == "linear.start" {
		id, err = op.startLinear(p, s)
		if err != nil {
			return reply{}, err
		}
	}
	r, err := op.loadLinear(id, s, !admin)
	if err != nil {
		return reply{}, err
	}
	if !admin {
		r.bindings, err = op.linearBindings(id, action, r.path, r.Steps)
		if err != nil {
			return reply{}, err
		}
	}
	op.event.RequestID, op.event.ResourceID, op.event.Revision, op.event.UserID = id, r.Definition, r.Version, r.user
	before := jsonHash(r)
	if err := op.syncLinear(&r); err != nil {
		return reply{}, err
	}
	switch op.event.Action {
	case "linear.dispatch":
		err = op.dispatchLinear(p, &r)
	case "linear.cancel":
		err = op.cancelLinear(&r)
	case "linear.report":
		err = op.reportLinear(&r)
	case "linear.approval":
		err = op.approveLinear(p, &r)
	}
	if err != nil {
		return reply{}, err
	}
	if !bytes.Equal(before, jsonHash(r)) {
		if err := op.saveLinear(&r); err != nil {
			return reply{}, err
		}
	}
	// Never persist a second copy of a result reference or disclose it to
	// an approver via the consumer projection.
	if !admin && action == "read" {
		for i, step := range r.Steps {
			if step.Status != "succeeded" {
				continue
			}
			t, err := op.task(step.Task)
			if err != nil {
				return reply{}, err
			}
			r.Steps[i].Result, err = op.taskResultReference(t)
			if err != nil {
				return reply{}, err
			}
		}
	}
	return respond(200, r.linearRun), nil
}

func (op *operation) dispatchLinear(p Project, r *linearState) error {
	var b struct {
		Node string `json:"node_id"`
	}
	if err := op.decodeWorkflow(&b); err != nil {
		return err
	}
	var used int64
	for _, step := range r.Steps {
		if step.Node == b.Node {
			op.event.Action = ""
			return nil
		}
		used += step.Reserved
	}
	if r.Status == "expired" {
		return errWorkflowExpired
	}
	if r.Status != "ready" || b.Node != r.Node {
		return errVersion
	}
	for _, review := range r.path {
		if a, ok := r.Authorities[review.ID]; ok {
			if err := op.requireLinearReviewer(r.scope, review.Approver, a); err != nil {
				return err
			}
		}
	}
	n := r.current()
	hard, err := op.hasHardCostBudget(p.WorkspaceID, p.ID)
	if err != nil {
		return err
	}
	totals := map[string]int64{}
	requests, err := op.linearBounds(r.scope, n, hard, totals, r.bindings[n.ID])
	if err != nil {
		return err
	}
	if requests > *r.graph.Limit-used || !budgetFits(p, requests) {
		return errBudget
	}
	if err := op.checkLinearCosts(r.scope, totals); err != nil {
		return err
	}
	input := r.input
	if len(r.Steps) > 0 {
		t, err := op.linearResult(r)
		if err != nil {
			return err
		}
		input, err = json.Marshal(map[string]string{"task_id": t.ID, "result_ref": t.ResultRef})
		if err != nil {
			return err
		}
	}
	key, err := randomID("linear-step-")
	if err != nil {
		return err
	}
	task, err := op.enqueueLinearTask(p, r, n, input, key)
	if err != nil {
		return err
	}
	_, err = op.exec(`INSERT INTO gateway_linear_steps(run_id,node_id,task_id,reserved_requests) VALUES($1,$2,$3,$4)`, r.ID, n.ID, task, requests)
	if err != nil {
		return err
	}
	deadline := op.now.Add(time.Duration(n.Timeout) * time.Second)
	r.Status, r.Deadline, r.input = "running", &deadline, nil
	r.Steps = append(r.Steps, linearStep{Node: n.ID, Task: task, Status: "queued", Reserved: requests})
	op.event.ResourceID = n.ID
	return op.observeQueuedTask(task)
}

func (op *operation) linearResult(r *linearState) (taskState, error) {
	t, err := op.task(r.Steps[len(r.Steps)-1].Task)
	if err != nil {
		return t, err
	}
	if t.Status != "succeeded" || t.ResultRef == "" {
		return t, errState
	}
	return t, op.checkTaskResultReference(t)
}

// Persist only reviewed candidates. Failover must never see a wider group
// than the one used to calculate this node's resource budget.
func (op *operation) enqueueLinearTask(p Project, r *linearState, n linearNode, input json.RawMessage, key string) (string, error) {
	pin := r.bindings[n.ID]
	rev, route, err := op.currentWorkbenchRoute(r.scope, *n.Target)
	if err != nil {
		return "", err
	}
	if rev != n.Publication {
		return "", errVersion
	}
	if err := op.admitRunBinding(p, pin); err != nil {
		return "", err
	}
	route.Agents = pin.members
	ids, err := op.workbenchCandidateOrder(r.scope, rev, route)
	if err != nil {
		return "", err
	}
	candidate, skipped, err := op.selectWorkbenchCandidate(r.scope, *n.Target, 0, time.Time{}, ids, 0)
	if err != nil {
		return "", err
	}
	if candidate.PublicationRevision != rev {
		return "", errVersion
	}
	if err := op.applyRunBinding(r.scope, pin, &candidate.Snapshot); err != nil {
		return "", err
	}
	task, err := randomID("task-")
	if err != nil {
		return "", err
	}
	hash := taskSubmissionHash(r.scope, op.actor, WorkbenchTaskSubmission{Target: *n.Target, Input: input, IdempotencyKey: key}, nil)
	if err := op.insertTask(task, p, candidate.Snapshot, input, op.actor.keyID, key, hash, nil); err != nil {
		return "", err
	}
	if err := op.attachRunTask("linear", r.ID, n.ID, task); err != nil {
		return "", err
	}
	if err := op.recordWorkbenchDispatch(task, r.scope, route.Strategy, ids, candidate, skipped); err != nil {
		return "", err
	}
	op.event.TaskID, op.event.AgentID = task, candidate.Snapshot.AgentID
	return task, nil
}
