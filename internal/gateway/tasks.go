package gateway

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
)

type Task struct {
	ID            string        `json:"task_id"`
	ProjectID     string        `json:"project_id"`
	WorkspaceID   string        `json:"workspace_id"`
	UserID        string        `json:"user_id,omitempty"`
	AgentID       string        `json:"agent_id,omitempty"`
	Capability    string        `json:"capability"`
	Status        string        `json:"status"`
	PolicyVersion int64         `json:"policy_version"`
	CreatedAt     time.Time     `json:"created_at"`
	UpdatedAt     time.Time     `json:"updated_at"`
	ReasonCode    string        `json:"reason_code,omitempty"`
	ResultRef     string        `json:"result_ref,omitempty"`
	Attempt       *AttemptLease `json:"attempt,omitempty"`

	// AgentResourceDelivery is populated by the administrative task projection.
	AgentResourceDelivery *agentResourceDelivery `json:"agent_resource_delivery,omitempty"`
}

type AttemptLease struct {
	ID           string    `json:"attempt_id"`
	NodeID       string    `json:"node_id"`
	LeaseVersion int64     `json:"lease_version"`
	ExpiresAt    time.Time `json:"expires_at"`
	*AttemptWorker
}

type taskState struct {
	Task
	keyID                         string
	keyLineageID                  string
	externalModels                []string
	workbench                     bool
	Tools                         []string
	ResourcePools                 []string
	Input                         json.RawMessage
	ResumeInput                   json.RawMessage
	Background                    string
	PriorResultRef                string
	ModelID                       string
	ModelRequests                 int64
	ModelRoute                    string
	AttemptModelRoute             string
	attemptModelVersion           int64
	attemptResourceManifestSHA256 *string
	AgentSnapshot                 *CompanyAgentSnapshot
	agentResources                *agentresources.Manifest
	resourcePolicy                *agentresources.PolicySnapshot
}

const taskSelect = `SELECT t.id,t.project_id,t.workspace_id,t.user_id,t.agent_id,t.capability,t.status,
	t.policy_version,t.created_at,t.updated_at,t.reason_code,t.result_ref,
	t.tools,t.input,t.resume_input,t.background,t.prior_result_ref,t.model_id,t.model_requests,t.agent_snapshot,
	a.id,a.node_id,a.lease_version,a.expires_at,COALESCE(a.model_route,''),a.agent_resource_manifest_sha256,
	ARRAY(SELECT jsonb_array_elements_text(v.policy->'resource_pools')),COALESCE(t.key_id,''),
	EXISTS (SELECT 1 FROM gateway_workbench_dispatches d WHERE d.task_id=t.id),COALESCE(a.model_version,0),
	COALESCE(t.key_lineage_id,'')
	FROM gateway_tasks t JOIN gateway_policy_versions v ON v.workspace_id=t.workspace_id AND v.project_id=t.project_id AND v.version=t.policy_version
	LEFT JOIN gateway_attempts a ON a.id=t.attempt_id`

func scanTask(row scanner) (taskState, error) {
	var t taskState
	var input, resumeInput, snapshot []byte
	var attemptID, nodeID *string
	var version *int64
	var expiry *time.Time
	err := row.Scan(&t.ID, &t.ProjectID, &t.WorkspaceID, &t.UserID, &t.AgentID, &t.Capability, &t.Status,
		&t.PolicyVersion, &t.CreatedAt, &t.UpdatedAt, &t.ReasonCode, &t.ResultRef,
		pq.Array(&t.Tools), &input, &resumeInput, &t.Background, &t.PriorResultRef, &t.ModelID, &t.ModelRequests, &snapshot,
		&attemptID, &nodeID, &version, &expiry, &t.AttemptModelRoute, &t.attemptResourceManifestSHA256, pq.Array(&t.ResourcePools),
		&t.keyID, &t.workbench, &t.attemptModelVersion, &t.keyLineageID)
	if err != nil {
		return t, missing(err)
	}
	t.Input, t.ResumeInput = input, resumeInput
	if snapshot != nil {
		var configuration CompanyAgentSnapshot
		if err := json.Unmarshal(snapshot, &configuration); err != nil {
			return t, err
		}
		t.setAgentSnapshot(&configuration)
	}
	asUTC(&t.CreatedAt)
	asUTC(&t.UpdatedAt)
	if attemptID != nil {
		t.Attempt = &AttemptLease{ID: *attemptID, NodeID: *nodeID, LeaseVersion: *version, ExpiresAt: expiry.UTC()}
	}
	return t, nil
}

func (t *taskState) setAgentSnapshot(snapshot *CompanyAgentSnapshot) {
	t.AgentSnapshot = snapshot
	t.ModelRoute, t.agentResources, t.resourcePolicy = snapshot.ModelRoute, snapshot.Resources, snapshot.ResourcePolicy
	t.externalModels = nil
	if snapshot.ModelRoute == routeExternal {
		t.externalModels = []string{snapshot.ModelID}
	}
}

func (g *Gateway) taskRoutes() {
	g.route("GET /v1/agents", gateConsumer, "", listAgents)
	g.route("POST /v1/tasks", gateConsumer, "task.create", createTask)
	g.route("GET /v1/tasks/{id}", gateConsumer, "", getTask)
	g.route("POST /v1/tasks/{id}/cancel", gateConsumer, "task.cancel", cancelTask)
	g.route("POST /v1/tasks/{id}/resume", gateConsumer, "task.resume", resumeTask)
	g.route("GET /v1/admin/tasks", workbenchSettingsRead, "", listTasks)
	g.route("GET /v1/admin/tasks/{id}", workbenchSettingsRead, "", getAdminTask)
	g.route("POST /v1/tool-grants/{id}/consume", gateConsumer, "tool.consume", consumeGrant)
	g.workbenchDispatchRoutes()
}

func listAgents(op *operation) (reply, error) {
	query, err := url.ParseQuery(op.request.URL.RawQuery)
	id := query.Get("workspace_id")
	if err != nil || len(query) != 1 || len(query["workspace_id"]) != 1 || !validID(id) {
		return reply{}, invalid("A single workspace_id is required")
	}
	p, err := op.workspace(id, false)
	if err != nil {
		return reply{}, err
	}
	agents, err := op.listCompanyAgents(p, id)
	return respond(200, map[string][]CompanyAgentSummary{"agents": agents}), err
}

type submitTask struct {
	WorkspaceID    string          `json:"workspace_id"`
	AgentID        string          `json:"agent_id"`
	Input          json.RawMessage `json:"input"`
	IdempotencyKey string          `json:"idempotency_key"`
}

func taskSubmissionHash(userID string, body submitTask, a2aContext *string) []byte {
	return jsonHash(struct {
		UserID     string
		Task       submitTask
		A2AContext *string `json:",omitempty"`
	}{userID, body, a2aContext})
}

func (op *operation) taskSubmission(projectID, key string) (string, []byte, error) {
	var id, lineageID string
	var hash []byte
	p := Project{ID: projectID}
	// Keep a prior receipt from this lineage when enabling the transition after
	// two lineages have already used the same key. Historical receipts are next.
	err := op.row(`SELECT t.id,t.request_hash,COALESCE(t.key_lineage_id,''),p.legacy_visibility_until
		FROM gateway_tasks t JOIN gateway_projects p ON p.id=t.project_id
		WHERE t.project_id=$1 AND t.idempotency_key=$2
			AND (t.key_lineage_id IS NULL OR t.key_lineage_id=$3 OR $3='' OR p.legacy_visibility_until>$4)
		ORDER BY CASE WHEN t.key_lineage_id=$3 THEN 0 WHEN t.key_lineage_id IS NULL THEN 1 ELSE 2 END,
			t.created_at,t.id LIMIT 1`, projectID, key, op.actor.keyLineageID, op.now).
		Scan(&id, &hash, &lineageID, &p.LegacyVisibilityUntil)
	if err != nil {
		return "", nil, err
	}
	event := op.event
	event.Action, event.ProjectID, event.TaskID = "task.read", projectID, id
	// The caller checks the request hash and policy before committing this read.
	return id, hash, op.authorizeConsumerLineage(p, lineageID, event)
}

func createTask(op *operation) (reply, error) {
	if op.request.URL.RawQuery != "" {
		return reply{}, invalid("Task submission does not accept query parameters")
	}
	var body submitTask
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if !validID(body.IdempotencyKey) {
		return reply{}, invalid("Invalid task idempotency_key")
	}
	id, err := op.enqueueTask(body, nil)
	if err != nil {
		return reply{}, err
	}
	return accepted(id), nil
}

func (op *operation) enqueueTask(body submitTask, a2aContext *string) (string, error) {
	if !validID(body.WorkspaceID) || !validID(body.AgentID) {
		return "", invalid("Invalid task workspace_id or agent_id")
	}
	var err error
	body.Input, err = canonicalJSON(body.Input)
	if err != nil {
		return "", err
	}
	p, err := op.workspace(body.WorkspaceID, false)
	if err != nil {
		return "", err
	}
	op.event.AgentID = body.AgentID
	assignment, err := op.authorizedCompanyAgent(p, body.WorkspaceID, body.AgentID)
	if err != nil {
		return "", err
	}
	if err := p.checkCreation(); err != nil {
		return "", err
	}
	hash := taskSubmissionHash(op.actor.UserID, body, a2aContext)
	existingID, existingHash, err := op.taskSubmission(p.ID, body.IdempotencyKey)
	if err == nil {
		if !bytes.Equal(hash, existingHash) {
			return "", errConflict
		}
		op.event.TaskID = existingID
		if err := op.authorizeWorkbenchLegacyReplay(existingID, p.ID); err != nil {
			return "", err
		}
		// A completed v1 submission keeps its receipt after a version
		// revocation. The emergency policy fence also covers replays.
		if err := op.checkTaskResourcePolicyByID(existingID); err != nil && !errors.Is(err, errResourceRevoked) {
			return "", err
		}
		if err := op.directAgentResourceFence(p, body.WorkspaceID, body.AgentID, true); err != nil {
			return "", err
		}
		return existingID, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if err := op.directAgentResourceFence(p, body.WorkspaceID, body.AgentID, false); err != nil {
		return "", err
	}
	snapshot, err := op.snapshotCompanyAgent(p, assignment)
	if err != nil {
		return "", err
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
	if err := op.insertTask(id, p, body, snapshot, op.actor.keyID, hash, a2aContext); err != nil {
		return "", err
	}
	op.event.TaskID = id
	return id, nil
}

func (op *operation) insertTask(id string, p Project, body submitTask, snapshot CompanyAgentSnapshot, keyID string, hash []byte, a2aContext *string) error {
	if err := p.checkCreation(); err != nil {
		return err
	}
	var model schedulingModel
	if snapshot.ModelID != "" {
		var err error
		model, err = op.findProviderModel(body.WorkspaceID, snapshot.ModelID, snapshot.ModelRoute)
		if err != nil {
			return err
		}
	}
	storedSnapshot, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	_, err = op.exec(`INSERT INTO gateway_tasks (id,project_id,workspace_id,user_id,key_id,capability,tools,model_id,
		model_requests,input,background,policy_version,status,idempotency_key,request_hash,created_at,updated_at,
		a2a_context_id,agent_id,agent_snapshot,key_lineage_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,'queued',$13,$14,$15,$15,$16,$17,$18,
			(SELECT COALESCE(lineage_id,id) FROM gateway_keys WHERE id=$5))`,
		id, p.ID, body.WorkspaceID, op.actor.UserID, nilID(keyID), snapshot.Capability, pq.Array(snapshot.Tools),
		snapshot.ModelID, snapshot.ModelRequests, []byte(body.Input), p.Background, p.PolicyVersion,
		body.IdempotencyKey, hash, op.now, a2aContext, snapshot.AgentID, storedSnapshot)
	if err != nil {
		return err
	}
	if model.enabled {
		if _, err := op.exec(`INSERT INTO gateway_task_model_bindings (task_id,provider_id,model_id) VALUES ($1,$2,$3)`,
			id, model.providerID, model.modelID); err != nil {
			return err
		}
	}
	if err := op.checkTaskResourcePolicyByID(id); err != nil {
		return err
	}
	return op.notifyQueuedTask(p.ID, body.WorkspaceID, snapshot.Capability, snapshot.ModelRoute)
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
		err = op.authorizeTaskLineage(t, p)
	}
	if err == nil {
		op.setTaskScope(t)
	}
	return t, p, err
}

func (op *operation) authorizeTaskLineage(t taskState, p Project) error {
	event := op.event
	event.Action, event.TaskID, event.AgentID = "task.read", t.ID, t.AgentID
	event.ProjectID, event.WorkspaceID, event.PolicyVersion = t.ProjectID, t.WorkspaceID, t.PolicyVersion
	return op.authorizeConsumerLineage(p, t.keyLineageID, event)
}

func (op *operation) setTaskScope(t taskState) {
	e := &op.event
	e.TaskID, e.ProjectID, e.WorkspaceID, e.UserID, e.PolicyVersion =
		t.ID, t.ProjectID, t.WorkspaceID, t.UserID, t.PolicyVersion
	e.AgentID = t.AgentID
	if t.Attempt != nil {
		e.AttemptID, e.NodeID = t.Attempt.ID, t.Attempt.NodeID
	}
}

func getTask(op *operation) (reply, error) {
	t, p, err := op.ownedTask()
	if err != nil {
		return reply{}, err
	}
	view, err := op.taskWithResult(t, p)
	return respond(200, view), err
}

func (op *operation) consumerTaskView(t taskState, p Project) (Task, error) {
	if err := op.authorizeTaskLineage(t, p); err != nil {
		return Task{}, err
	}
	return op.taskWithResult(t, p)
}

func (op *operation) taskWithResult(t taskState, p Project) (Task, error) {
	var err error
	t.ResultRef, err = op.taskResultReference(t)
	if err != nil {
		return Task{}, err
	}
	project := schedulingProject{project: p}
	return project.taskView(op, t)
}

func cancelTask(op *operation) (reply, error) {
	if err := decode(op.request, &struct{}{}, true); err != nil {
		return reply{}, err
	}
	t, _, err := op.ownedTask()
	if err != nil {
		return reply{}, err
	}
	t.ResultRef, err = op.taskResultReference(t)
	if err != nil {
		return reply{}, err
	}
	view, err := op.cancel(t.Task)
	if err == nil {
		err = op.expireWorkflowRuns()
	}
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
	if err == nil && t.Status == "cancelling" && t.Attempt != nil {
		err = op.interruptManagedModels(t.Attempt.ID)
		if err == nil {
			err = op.notifyNode(t.Attempt.NodeID, WakeLease)
		}
	}
	return t, err
}

func resumeTask(op *operation) (reply, error) {
	if op.request.URL.RawQuery != "" {
		return reply{}, invalid("Task resume does not accept query parameters")
	}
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
	if err := op.requeue(t, input, body.IdempotencyKey); err != nil {
		return reply{}, err
	}
	return accepted(t.ID), nil
}

func (op *operation) requeue(t taskState, input json.RawMessage, key string) error {
	if err := op.checkTaskResourcePolicy(t); err != nil {
		return err
	}
	if t.ResultRef != "" {
		if err := op.checkTaskResultReference(t); err != nil {
			return err
		}
	}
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
	if err := op.allowWorkflowResume(t.ID); err != nil {
		return err
	}
	if _, err := op.exec(`INSERT INTO gateway_resumes (task_id,idempotency_key,request_hash) VALUES ($1,$2,$3)`,
		t.ID, key, hash); err != nil {
		return err
	}
	_, err = op.exec(`UPDATE gateway_tasks SET status='queued',reason_code='',prior_result_ref=result_ref,
		result_ref='',resume_input=$2,queue_order=nextval('gateway_queue_order'),updated_at=$3,
		queue_observed_at=NULL,queue_observed_reason=NULL WHERE id=$1`,
		t.ID, []byte(input), op.now)
	if err != nil {
		return err
	}
	route := ""
	if t.AgentSnapshot != nil {
		route = t.AgentSnapshot.ModelRoute
	}
	return op.notifyQueuedTask(t.ProjectID, t.WorkspaceID, t.Capability, route)
}

func (op *operation) chargeTask(t taskState) error {
	if t.AgentSnapshot == nil || t.AgentSnapshot.Pricing.Kind != "fixed" {
		return nil
	}
	price := t.AgentSnapshot.Pricing
	_, err := op.exec(`INSERT INTO gateway_task_charges (task_id,amount_minor,currency,charged_at)
		VALUES ($1,$2,$3,$4) ON CONFLICT (task_id) DO NOTHING`, t.ID, price.AmountMinor, price.Currency, op.now)
	return err
}

const (
	reasonProjectConcurrency = "project_concurrency_exhausted"
	reasonModelBudget        = "model_budget_exhausted"
	reasonNoNode             = "no_eligible_node"
	reasonModelNotReady      = "model_not_ready"
	reasonCapacity           = "capacity_exhausted"
)

func (v *schedulingProject) taskView(op *operation, t taskState) (Task, error) {
	if t.Status == "queued" {
		decision, err := v.queueDecision(op, t)
		if err != nil {
			return Task{}, err
		}
		t.ReasonCode = decision.reason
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
		+ (SELECT count(*) FROM gateway_resource_leases WHERE project_id=$1 AND status IN ('active','cancelling'))
		+ (SELECT count(*) FROM gateway_rudy_sandbox_runs WHERE project_id=$1 AND status IN ('queued','running'))`,
		id).Scan(&occupied)
	return occupied, err
}

func (op *operation) expire(incompatibleResourceAttempts ...string) error {
	incompatible, err := op.incompatibleResourcePolicyLeases()
	if err != nil {
		return err
	}
	incompatible = append(incompatible, incompatibleResourceAttempts...)
	var expired uint64
	var stoppedNodes []string
	// Revoking the submitting Key stops its work. Credential expiry applies to
	// later authentication, so in-flight attempts can still finish.
	err = op.row(`WITH checked AS (
		SELECT t.id,a.node_id,a.lease_version,a.model_version,a.model_route,p.policy_version AS decision_version,CASE
			WHEN t.reason_code<>'resource_policy_emergency_disabled' AND `+taskResourcePolicyEmergency+`
				THEN 'resource_policy_emergency_disabled'
			WHEN t.status='cancelling' THEN ''
			WHEN `+taskPinnedResourceRevoked+` THEN 'resource_revoked'
			WHEN w.status<>'active' OR k.revoked_at IS NOT NULL
				OR ((t.status<>'queued' OR d.task_id IS NULL) AND (
					NOT (p.policy->'capabilities' ? t.capability) OR NOT (p.policy->'tools' ?& t.tools)
					OR (t.model_id<>'' AND NOT (p.policy->'model_ids' ? t.model_id))
					OR (d.task_id IS NULL AND t.model_id<>'' AND NOT EXISTS (
						SELECT 1 FROM gateway_provider_grants g
						JOIN gateway_providers pr ON pr.id=g.provider_id
						JOIN gateway_provider_models m ON m.provider_id=g.provider_id
						LEFT JOIN gateway_provider_availability avail ON avail.provider_id=pr.id
						WHERE g.workspace_id=t.workspace_id AND g.enabled AND pr.enabled
							AND m.provider_id=b.provider_id AND m.model_id=b.model_id AND m.enabled
							AND ('node_direct'=ANY(m.routes) OR ('gateway'=ANY(m.routes) AND m.present
								AND avail.provider_id IS NOT NULL AND (avail.available_until IS NULL OR avail.available_until>$1)))))
					OR (t.agent_snapshot ? 'agent_revision' AND NOT EXISTS (
						SELECT 1 FROM gateway_project_agents s JOIN gateway_company_agents c ON c.id=s.agent_id
						WHERE s.workspace_id=t.workspace_id AND s.project_id=t.project_id AND s.agent_id=t.agent_id
							AND c.enabled AND c.deleted_at IS NULL)))) THEN 'policy_revoked'
			WHEN t.status='running' AND (
				NOT n.enabled OR NOT EXISTS (SELECT 1 FROM gateway_node_projects np WHERE np.node_id=n.id
					AND np.workspace_id=t.workspace_id AND np.project_id=t.project_id)
				OR NOT (p.policy->'resource_pools' ? n.pool_id)
				OR (n.model_route='external' AND (EXISTS (
					SELECT 1 FROM gateway_cost_budgets b WHERE b.workspace_id=t.workspace_id AND b.project_id=t.project_id AND b.mode='hard')))
				OR (t.agent_snapshot IS NOT NULL AND n.model_route IS DISTINCT FROM t.agent_snapshot->>'model_route')
				OR CASE WHEN t.agent_snapshot #>> '{agent_resource_policy,resolution,manifest_version}'='2'
					THEN a.agent_resource_policy_snapshot_digest IS NULL OR a.agent_resource_policy_snapshot_digest
						IS DISTINCT FROM (t.agent_snapshot #>> '{agent_resource_policy,policy_snapshot_digest}')
					ELSE a.agent_resource_policy_snapshot_digest IS NOT NULL OR a.agent_resource_manifest_sha256
						IS DISTINCT FROM (t.agent_snapshot #>> '{agent_resources,manifest_sha256}') END
				OR COALESCE(a.id=ANY($3::text[]),false)
				OR NOT (v.policy->'resource_pools' ? n.pool_id)
				OR NOT (t.capability=ANY(n.capabilities))
				OR (t.model_id<>'' AND (n.model_route<>a.model_route OR NOT EXISTS (
					SELECT 1 FROM gateway_provider_grants g
					JOIN gateway_providers pr ON pr.id=g.provider_id
					JOIN gateway_provider_models m ON m.provider_id=g.provider_id
					LEFT JOIN gateway_provider_availability avail ON avail.provider_id=pr.id
					WHERE g.workspace_id=t.workspace_id AND g.enabled AND pr.enabled AND m.enabled
						AND m.version=a.model_version AND a.model_route=ANY(m.routes)
						AND m.provider_id=COALESCE(da.provider_id,b.provider_id)
						AND m.model_id=COALESCE(da.provider_model_id,b.model_id)
						AND (a.model_route<>'gateway'
							OR (m.present AND avail.provider_id IS NOT NULL
								AND (avail.available_until IS NULL OR avail.available_until>$1))))))) THEN 'policy_revoked'
			WHEN t.status='running' AND (a.expires_at <= $1 OR n.heartbeat_at <= $2) THEN 'lease_expired'
			ELSE '' END AS reason
		FROM gateway_tasks t
		JOIN gateway_projects p ON p.workspace_id=t.workspace_id AND p.id=t.project_id
		JOIN gateway_policy_versions v ON v.workspace_id=t.workspace_id AND v.project_id=t.project_id AND v.version=t.policy_version
		JOIN gateway_workspaces w ON w.id=t.workspace_id
		LEFT JOIN gateway_keys k ON k.id=t.key_id
		LEFT JOIN gateway_attempts a ON a.id=t.attempt_id
		LEFT JOIN gateway_nodes n ON n.id=a.node_id
		LEFT JOIN gateway_workbench_dispatches d ON d.task_id=t.id
		LEFT JOIN gateway_workbench_dispatch_attempts da ON da.attempt_id=a.id
		LEFT JOIN gateway_task_model_bindings b ON b.task_id=t.id
		WHERE t.status IN ('queued','running','waiting_input')
			OR (t.status='cancelling' AND t.reason_code<>'resource_policy_emergency_disabled')
	), changed AS (
		UPDATE gateway_tasks t SET status=CASE WHEN t.status IN ('running','cancelling') THEN 'cancelling' ELSE 'cancelled' END,
			reason_code=c.reason, result_ref='',
			prior_result_ref=CASE WHEN c.reason='resource_policy_emergency_disabled' THEN '' ELSE t.prior_result_ref END,
			updated_at=$1 FROM checked c WHERE t.id=c.id AND c.reason<>''
		RETURNING t.project_id,t.workspace_id,t.user_id,t.id,t.attempt_id,c.node_id,t.policy_version,t.reason_code,t.agent_id,
			t.model_id,c.model_version,c.model_route,c.lease_version,c.decision_version,
			COALESCE((t.agent_snapshot->>'agent_revision')::bigint,0) AS agent_revision,
			COALESCE((t.agent_snapshot->>'assignment_revision')::bigint,0) AS assignment_revision
	), `+interruptModelLedger(`SELECT attempt_id FROM changed WHERE attempt_id IS NOT NULL`)+`, audited AS (
		INSERT INTO gateway_audit (`+auditFields+`,agent_id,actor_kind,actor_id,model_id,model_version,model_route,
			lease_version,decision_policy_version,agent_revision,assignment_revision)
		SELECT $1,'task.stop',reason_code,project_id,workspace_id,user_id,id,coalesce(attempt_id,''),coalesce(node_id,''),'',
			policy_version,agent_id,'system','gateway',model_id,coalesce(model_version,0),coalesce(model_route,''),
			coalesce(lease_version,0),decision_version,agent_revision,assignment_revision
		FROM changed
	)
	SELECT count(*) FILTER (WHERE reason_code='lease_expired'),
		COALESCE(array_agg(DISTINCT node_id) FILTER (WHERE node_id IS NOT NULL),'{}')::text[] FROM changed`,
		op.now, op.now.Add(-op.gateway.leaseTTL), pq.Array(incompatible)).Scan(&expired, pq.Array(&stoppedNodes))
	if err != nil {
		return err
	}
	op.metrics.taskExpired += expired
	// Nodes holding a stopped attempt learn it from their session at once.
	if err := op.notifyNodes(stoppedNodes, WakeLease); err != nil {
		return err
	}
	if err := op.expireResources(); err != nil {
		return err
	}
	return op.expireWorkflowRuns()
}
