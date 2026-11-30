package gateway

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/lib/pq"
)

type Task struct {
	ID            string        `json:"task_id"`
	ProjectID     string        `json:"project_id"`
	WorkspaceID   string        `json:"workspace_id"`
	UserID        string        `json:"user_id"`
	Capability    string        `json:"capability"`
	Status        string        `json:"status"`
	PolicyVersion int64         `json:"policy_version"`
	CreatedAt     time.Time     `json:"created_at"`
	UpdatedAt     time.Time     `json:"updated_at"`
	ReasonCode    string        `json:"reason_code,omitempty"`
	ResultRef     string        `json:"result_ref,omitempty"`
	Attempt       *AttemptLease `json:"attempt,omitempty"`
}

type AttemptLease struct {
	ID           string    `json:"attempt_id"`
	NodeID       string    `json:"node_id"`
	LeaseVersion int64     `json:"lease_version"`
	ExpiresAt    time.Time `json:"expires_at"`
}

type taskState struct {
	Task
	Tools             []string
	ResourcePools     []string
	Input             json.RawMessage
	ResumeInput       json.RawMessage
	Background        string
	PriorResultRef    string
	ModelID           string
	ModelRequests     int64
	AttemptModelRoute string
}

const taskSelect = `SELECT t.id,t.project_id,t.workspace_id,t.user_id,t.capability,t.status,
	t.policy_version,t.created_at,t.updated_at,t.reason_code,t.result_ref,
	t.tools,t.input,t.resume_input,t.background,t.prior_result_ref,t.model_id,t.model_requests,
	a.id,a.node_id,a.lease_version,a.expires_at,COALESCE(a.model_route,''),
	ARRAY(SELECT jsonb_array_elements_text(v.policy->'resource_pools'))
	FROM gateway_tasks t JOIN gateway_policy_versions v ON v.project_id=t.project_id AND v.version=t.policy_version
	LEFT JOIN gateway_attempts a ON a.id=t.attempt_id`

func scanTask(row scanner) (taskState, error) {
	var t taskState
	var input, resumeInput []byte
	var attemptID, nodeID *string
	var version *int64
	var expiry *time.Time
	err := row.Scan(&t.ID, &t.ProjectID, &t.WorkspaceID, &t.UserID, &t.Capability, &t.Status,
		&t.PolicyVersion, &t.CreatedAt, &t.UpdatedAt, &t.ReasonCode, &t.ResultRef,
		pq.Array(&t.Tools), &input, &resumeInput, &t.Background, &t.PriorResultRef, &t.ModelID, &t.ModelRequests,
		&attemptID, &nodeID, &version, &expiry, &t.AttemptModelRoute, pq.Array(&t.ResourcePools))
	if err != nil {
		return t, missing(err)
	}
	t.Input, t.ResumeInput = input, resumeInput
	asUTC(&t.CreatedAt)
	asUTC(&t.UpdatedAt)
	if attemptID != nil {
		t.Attempt = &AttemptLease{ID: *attemptID, NodeID: *nodeID, LeaseVersion: *version, ExpiresAt: expiry.UTC()}
	}
	return t, nil
}

func (g *Gateway) taskRoutes() {
	g.route("POST /v1/tasks", RoleProject, "task.create", createTask)
	g.route("GET /v1/tasks/{id}", RoleProject, "", getTask)
	g.route("POST /v1/tasks/{id}/cancel", RoleProject, "task.cancel", cancelTask)
	g.route("POST /v1/tasks/{id}/resume", RoleProject, "task.resume", resumeTask)
	g.route("GET /v1/admin/tasks", RoleProjectAdmin, "", listTasks)
	g.route("GET /v1/admin/tasks/{id}", RoleProjectAdmin, "", getAdminTask)
	g.route("POST /v1/tool-grants/{id}/consume", RoleProject, "tool.consume", consumeGrant)
}

type submitTask struct {
	WorkspaceID    string          `json:"workspace_id"`
	Capability     string          `json:"capability"`
	Input          json.RawMessage `json:"input"`
	IdempotencyKey string          `json:"idempotency_key"`
	Tools          []string        `json:"tools"`
	ModelID        string          `json:"model_id"`
	ModelRequests  int64           `json:"model_requests"`
}

func createTask(op *operation) (reply, error) {
	var body submitTask
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if !validID(body.IdempotencyKey) {
		return reply{}, invalid("Invalid task workspace, capability, idempotency key or model limit")
	}
	id, err := op.enqueueTask(body, nil)
	if err != nil {
		return reply{}, err
	}
	return accepted(id), nil
}

func (op *operation) enqueueTask(body submitTask, a2aContext *string) (string, error) {
	if !validID(body.WorkspaceID) || !validID(body.Capability) ||
		body.ModelRequests < 0 || (body.ModelID == "") != (body.ModelRequests == 0) ||
		(body.ModelID != "" && !validID(body.ModelID)) {
		return "", invalid("Invalid task workspace, capability, idempotency key or model limit")
	}
	var err error
	body.Input, err = canonicalJSON(body.Input)
	if err != nil {
		return "", err
	}
	body.Tools, err = ids(body.Tools)
	if err != nil {
		return "", err
	}
	p, err := op.workspace(body.WorkspaceID, false)
	if err != nil {
		return "", err
	}
	hash := jsonHash(struct {
		UserID     string
		Task       submitTask
		A2AContext *string `json:",omitempty"`
	}{op.actor.UserID, body, a2aContext})
	var existingID string
	var existingHash []byte
	err = op.row(`SELECT id,request_hash FROM gateway_tasks WHERE project_id=$1 AND idempotency_key=$2`,
		p.ID, body.IdempotencyKey).Scan(&existingID, &existingHash)
	if err == nil {
		if !bytes.Equal(hash, existingHash) {
			return "", errConflict
		}
		op.event.TaskID = existingID
		return existingID, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if !slices.Contains(p.Policy.Capabilities, body.Capability) || !subset(body.Tools, p.Policy.Tools) ||
		(body.ModelID != "" && !slices.Contains(p.Policy.ModelIDs, body.ModelID)) {
		return "", errPolicy
	}
	id, err := randomID("task-")
	if err != nil {
		return "", err
	}
	if a2aContext != nil && *a2aContext == "" {
		contextID, err := randomID("ctx-")
		if err != nil {
			return "", err
		}
		a2aContext = &contextID
	}
	if _, err := op.exec(`INSERT INTO gateway_tasks (id,project_id,workspace_id,user_id,key_id,capability,tools,model_id,
		model_requests,input,background,policy_version,status,idempotency_key,request_hash,created_at,updated_at,a2a_context_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,'queued',$13,$14,$15,$15,$16)`,
		id, p.ID, body.WorkspaceID, op.actor.UserID, nilID(op.actor.keyID), body.Capability, pq.Array(body.Tools),
		body.ModelID, body.ModelRequests, []byte(body.Input), p.Background, p.PolicyVersion,
		body.IdempotencyKey, hash, op.now, a2aContext); err != nil {
		return "", err
	}
	op.event.TaskID = id
	return id, nil
}

func accepted(id string) reply { return respond(202, map[string]string{"task_id": id}) }

func (op *operation) task(id string) (taskState, error) {
	return scanTask(op.row(taskSelect+" WHERE t.id=$1", id))
}

func (op *operation) ownedTask() (taskState, Project, error) {
	t, err := scanTask(op.row(taskSelect+` WHERE t.id=$1 AND t.project_id=$2 AND t.user_id=$3`,
		op.request.PathValue("id"), op.actor.ProjectID, op.actor.UserID))
	if err != nil {
		return t, Project{}, err
	}
	p, err := op.workspace(t.WorkspaceID, false)
	if err == nil {
		op.setTaskScope(t)
	}
	return t, p, err
}

func (op *operation) setTaskScope(t taskState) {
	e := &op.event
	e.TaskID, e.ProjectID, e.WorkspaceID, e.UserID, e.PolicyVersion =
		t.ID, t.ProjectID, t.WorkspaceID, t.UserID, t.PolicyVersion
	if t.Attempt != nil {
		e.AttemptID, e.NodeID = t.Attempt.ID, t.Attempt.NodeID
	}
}

func getTask(op *operation) (reply, error) {
	t, p, err := op.ownedTask()
	if err != nil {
		return reply{}, err
	}
	project := taskViewProject{project: p}
	view, err := project.taskView(op, t)
	return respond(200, view), err
}

func cancelTask(op *operation) (reply, error) {
	if err := decode(op.request, &struct{}{}, true); err != nil {
		return reply{}, err
	}
	t, _, err := op.ownedTask()
	if err != nil {
		return reply{}, err
	}
	view, err := op.cancel(t.Task)
	return respond(200, view), err
}

func (op *operation) cancel(t Task) (Task, error) {
	switch t.Status {
	case "running":
		t.Status = "cancelling"
	case "queued", "waiting_input":
		t.Status = "cancelled"
	default:
		return t, nil
	}
	t.ReasonCode, t.ResultRef, t.UpdatedAt = "cancelled", "", op.now
	_, err := op.exec(`UPDATE gateway_tasks SET status=$2,reason_code=$3,result_ref='',updated_at=$4 WHERE id=$1`,
		t.ID, t.Status, t.ReasonCode, t.UpdatedAt)
	return t, err
}

func resumeTask(op *operation) (reply, error) {
	var body struct {
		Input          json.RawMessage `json:"input"`
		IdempotencyKey string          `json:"idempotency_key"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	input, err := canonicalJSON(body.Input)
	if err != nil {
		return reply{}, err
	}
	if !validID(body.IdempotencyKey) {
		return reply{}, invalid("Invalid resume idempotency_key")
	}
	t, _, err := op.ownedTask()
	if err != nil {
		return reply{}, err
	}
	if err := op.requeue(t.Task, input, body.IdempotencyKey); err != nil {
		return reply{}, err
	}
	return accepted(t.ID), nil
}

func (op *operation) requeue(t Task, input json.RawMessage, key string) error {
	hash := jsonHash(input)
	var prior []byte
	err := op.row(`SELECT request_hash FROM gateway_resumes WHERE task_id=$1 AND idempotency_key=$2`,
		t.ID, key).Scan(&prior)
	if err == nil {
		if !bytes.Equal(hash, prior) {
			return errConflict
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if t.Status != "waiting_input" {
		return errState
	}
	if _, err := op.exec(`INSERT INTO gateway_resumes (task_id,idempotency_key,request_hash) VALUES ($1,$2,$3)`,
		t.ID, key, hash); err != nil {
		return err
	}
	_, err = op.exec(`UPDATE gateway_tasks SET status='queued',reason_code='',prior_result_ref=result_ref,
		result_ref='',resume_input=$2,queue_order=nextval('gateway_queue_order'),updated_at=$3 WHERE id=$1`,
		t.ID, []byte(input), op.now)
	return err
}

// taskViewProject keeps live scheduling data within one read operation.
type taskViewProject struct {
	project  Project
	occupied *int
	nodes    []Node
	models   map[string]schedulingModel
}

const (
	reasonProjectConcurrency = "project_concurrency_exhausted"
	reasonModelBudget        = "model_budget_exhausted"
	reasonNoNode             = "no_eligible_node"
	reasonModelNotReady      = "model_not_ready"
	reasonCapacity           = "capacity_exhausted"
)

func (v *taskViewProject) taskView(op *operation, t taskState) (Task, error) {
	if t.Status != "queued" {
		return t.Task, nil
	}
	p := v.project
	t.ReasonCode = ""
	if p.Policy.MaxConcurrency == 0 {
		t.ReasonCode = reasonProjectConcurrency
		return t.Task, nil
	}
	if v.occupied == nil {
		occupied, err := op.projectOccupied(p.ID)
		if err != nil {
			return t.Task, err
		}
		v.occupied = &occupied
	}
	if *v.occupied >= p.Policy.MaxConcurrency {
		t.ReasonCode = reasonProjectConcurrency
		return t.Task, nil
	}
	if !budgetFits(p, t.ModelRequests) {
		t.ReasonCode = reasonModelBudget
		return t.Task, nil
	}
	if v.nodes == nil {
		nodes, err := op.nodesForProject(p.ID)
		if err != nil {
			return t.Task, err
		}
		v.nodes = nodes
	}
	if t.ModelID != "" && v.models == nil {
		models, err := op.schedulingModels(p)
		if err != nil {
			return t.Task, err
		}
		v.models = models
	}
	model := v.models[t.ModelID]
	t.ReasonCode = reasonNoNode
	for _, node := range v.nodes {
		if !node.eligible(p, t) {
			continue
		}
		if t.ModelID != "" && len(model.routes) != 0 && !slices.Contains(model.routes, node.ModelRoute) {
			continue
		}
		if t.ModelID != "" && !node.readyForModel(p.ID, t.ModelID, model) {
			if t.ReasonCode == reasonNoNode {
				t.ReasonCode = reasonModelNotReady
			}
			continue
		}
		if node.AvailableSlots == 0 {
			t.ReasonCode = reasonCapacity
			continue
		}
		t.ReasonCode = ""
		break
	}
	return t.Task, nil
}

func budgetFits(p Project, requests int64) bool {
	if requests == 0 {
		return true
	}
	left := p.Policy.ModelRequestBudget - p.ModelRequestsUsed
	return left >= p.ModelRequestsReserved && requests <= left-p.ModelRequestsReserved
}

func (op *operation) projectOccupied(id string) (int, error) {
	var occupied int
	err := op.row(`SELECT
		(SELECT count(*) FROM gateway_attempts a JOIN gateway_tasks t ON t.id=a.task_id
			WHERE t.project_id=$1 AND a.reclaimed_at IS NULL)
		+ (SELECT count(*) FROM gateway_resource_leases WHERE project_id=$1 AND status IN ('active','cancelling'))`,
		id).Scan(&occupied)
	return occupied, err
}

func (op *operation) expire() error {
	_, err := op.exec(`WITH checked AS (
		SELECT t.id, a.node_id, CASE
			WHEN NOT w.enabled OR NOT (p.policy->'workspace_ids' ? t.workspace_id)
				OR NOT (p.policy->'capabilities' ? t.capability) OR NOT (p.policy->'tools' ?& t.tools)
				OR (t.model_id<>'' AND NOT (p.policy->'model_ids' ? t.model_id))
				OR k.revoked_at IS NOT NULL THEN 'policy_revoked'
			WHEN t.status='running' AND (
				NOT n.enabled OR NOT (t.project_id=ANY(n.project_ids)) OR NOT (p.policy->'resource_pools' ? n.pool_id)
				OR (n.model_route='external' AND NOT (t.workspace_id=ANY(n.workspace_ids)))
				OR NOT (v.policy->'resource_pools' ? n.pool_id)
				OR NOT (t.capability=ANY(n.capabilities))
				OR (t.model_id<>'' AND
					(n.model_route<>a.model_route OR m.version IS DISTINCT FROM a.model_version
					OR NOT m.enabled OR NOT (a.model_route=ANY(m.routes))
					OR (a.model_route='gateway' AND m.credential IS NULL)))) THEN 'policy_revoked'
			WHEN t.status='running' AND (a.expires_at <= $1 OR n.heartbeat_at <= $2) THEN 'lease_expired'
			ELSE '' END AS reason
		FROM gateway_tasks t
		JOIN gateway_projects p ON p.id=t.project_id
		JOIN gateway_policy_versions v ON v.project_id=t.project_id AND v.version=t.policy_version
		JOIN gateway_workspaces w ON w.project_id=t.project_id AND w.id=t.workspace_id
		LEFT JOIN gateway_keys k ON k.id=t.key_id
		LEFT JOIN gateway_attempts a ON a.id=t.attempt_id
		LEFT JOIN gateway_nodes n ON n.id=a.node_id
		LEFT JOIN gateway_models m ON m.project_id=t.project_id AND m.id=t.model_id
		WHERE t.status IN ('queued','running','waiting_input')
	), changed AS (
		UPDATE gateway_tasks t SET status=CASE WHEN t.status='running' THEN 'cancelling' ELSE 'cancelled' END,
			reason_code=c.reason, result_ref='', updated_at=$1 FROM checked c WHERE t.id=c.id AND c.reason<>''
		RETURNING t.project_id,t.workspace_id,t.user_id,t.id,t.attempt_id,c.node_id,t.policy_version,t.reason_code
	)
	INSERT INTO gateway_audit (`+auditFields+`)
	SELECT $1,'task.stop',reason_code,project_id,workspace_id,user_id,id,coalesce(attempt_id,''),coalesce(node_id,''),'',policy_version
	FROM changed`, op.now, op.now.Add(-op.gateway.leaseTTL))
	if err != nil {
		return err
	}
	return op.expireResources()
}
