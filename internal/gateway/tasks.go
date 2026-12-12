package gateway

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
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
	managedQueued                 bool
	keyID                         string
	keyLineageID                  string
	externalModels                []string
	workbench                     bool
	outputRequired                bool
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

// Managed external routes use an empty model ID. A NULL model has no worker route.
const managedQueue = `t.status='queued' AND t.model_id IS NOT NULL
	AND t.cancel_requested_at IS NULL AND NOT t.reconciliation_pending`

const taskSelect = `SELECT t.id,t.project_id,t.workspace_id,t.user_id,t.agent_id,t.capability,t.status,
	t.policy_version,t.created_at,t.updated_at,t.reason_code,t.result_ref,
	t.tools,t.input,t.resume_input,t.background,t.prior_result_ref,COALESCE(t.model_id,''),t.model_requests,t.agent_snapshot,
	a.id,a.node_id,a.lease_version,a.expires_at,COALESCE(a.model_route,''),a.agent_resource_manifest_sha256,
	ARRAY(SELECT jsonb_array_elements_text(v.policy->'resource_pools')),COALESCE(t.key_id,''),
	EXISTS (SELECT 1 FROM gateway_dispatches d WHERE d.task_id=t.id),COALESCE(a.model_version,0),
	COALESCE(t.key_lineage_id,''),` + managedQueue + `,t.publication_id IS NOT NULL
	FROM gateway_tasks t JOIN gateway_policy_versions v ON v.workspace_id=t.workspace_id AND v.project_id=t.project_id AND v.version=t.policy_version
	LEFT JOIN gateway_attempts a ON a.id=t.attempt_id AND a.kind='managed'`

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
		&t.keyID, &t.workbench, &t.attemptModelVersion, &t.keyLineageID, &t.managedQueued, &t.outputRequired)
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

// The host model remains in the snapshot. Only managed routes request model calls.
func (s CompanyAgentSnapshot) managedModelID() string {
	if s.ModelRoute == routeExternal {
		return ""
	}
	return s.ModelID
}

func (g *Gateway) taskRoutes() {
	g.route("GET /v1/targets", gateConsumer, "", listTargets)
	g.route("POST /v1/tasks", gateConsumer, "task.create", createTask)
	g.route("GET /v1/tasks/{id}", gateConsumer, "", getTask)
	g.route("POST /v1/tasks/{id}/cancel", gateConsumer, "task.cancel", cancelTask)
	g.route("POST /v1/tasks/{id}/resume", gateConsumer, "task.resume", resumeTask)
	g.route("GET /v1/admin/tasks", workbenchSettingsRead, "", listTasks)
	g.route("GET /v1/admin/tasks/{id}", workbenchSettingsRead, "", getAdminTask)
	g.route("POST /v1/tool-grants/{id}/consume", gateConsumer, "tool.consume", consumeGrant)
}

func (op *operation) consumerProject() (Project, error) {
	if op.actor.keyID == "" || op.actor.keyLineageID == "" {
		return Project{}, errUnauthenticated
	}
	scope := Scope{WorkspaceID: op.actor.WorkspaceID, ProjectID: op.actor.ProjectID}
	if !validWorkbenchScope(scope) {
		return Project{}, errNotFound
	}
	p, err := op.project(scope.WorkspaceID, scope.ProjectID)
	if err != nil {
		return Project{}, err
	}
	op.event.WorkspaceID, op.event.ProjectID, op.event.PolicyVersion = p.WorkspaceID, p.ID, p.PolicyVersion
	return p, nil
}

func (op *operation) taskSubmission(scope Scope, key string) (string, []byte, error) {
	var id string
	var hash []byte
	err := op.row(`SELECT id,request_hash
		FROM gateway_tasks
		WHERE workspace_id=$1 AND project_id=$2 AND user_id=$3
			AND consumer_id IS NULL AND key_lineage_id=$4 AND idempotency_key=$5`,
		scope.WorkspaceID, scope.ProjectID, op.actor.UserID, op.actor.keyLineageID, key).Scan(&id, &hash)
	return id, hash, err
}

func (op *operation) insertTask(id string, p Project, snapshot CompanyAgentSnapshot, input json.RawMessage,
	keyID, idempotencyKey string, hash []byte, a2aContext *string) error {
	if keyID == "" || op.actor.keyLineageID == "" {
		return errUnauthenticated
	}
	if err := p.checkCreation(); err != nil {
		return err
	}
	ref := ProviderModelRef{ProviderID: snapshot.ProviderID, ModelID: snapshot.ModelID}
	if !ref.valid() {
		return errPolicy
	}
	if _, err := op.readyProviderModel(p.WorkspaceID, ref, snapshot.ModelRoute); err != nil {
		return err
	}
	storedSnapshot, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	_, err = op.exec(`INSERT INTO gateway_tasks (id,project_id,workspace_id,user_id,key_id,capability,tools,model_id,
		model_requests,input,background,policy_version,status,idempotency_key,request_hash,created_at,updated_at,
		a2a_context_id,agent_id,agent_snapshot,key_lineage_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,'queued',$13,$14,$15,$15,$16,$17,$18,$19)`,
		id, p.ID, p.WorkspaceID, op.actor.UserID, keyID, snapshot.Capability, pq.Array(snapshot.Tools),
		snapshot.managedModelID(), snapshot.ModelRequests, []byte(input), p.Background, p.PolicyVersion,
		idempotencyKey, hash, op.now, a2aContext, snapshot.AgentID, storedSnapshot, op.actor.keyLineageID)
	if err != nil {
		return err
	}
	if _, err := op.exec(`INSERT INTO gateway_task_model_bindings (task_id,provider_id,model_id) VALUES ($1,$2,$3)`,
		id, ref.ProviderID, ref.ModelID); err != nil {
		return err
	}
	if err := op.checkTaskResourcePolicyByID(id); err != nil {
		return err
	}
	return op.notifyQueuedTask(p.ID, p.WorkspaceID, snapshot.Capability, snapshot.ModelRoute)
}

func accepted(id string) reply { return respond(202, map[string]string{"task_id": id}) }

func (op *operation) task(id string) (taskState, error) {
	return scanTask(op.row(taskSelect+" WHERE t.id=$1", id))
}

func (op *operation) ownedTask() (taskState, Project, error) {
	p, err := op.consumerProject()
	if err != nil {
		return taskState{}, Project{}, err
	}
	t, err := scanTask(op.row(taskSelect+` WHERE t.id=$1 AND t.workspace_id=$2 AND t.project_id=$3 AND t.user_id=$4 AND t.consumer_id IS NULL`,
		op.request.PathValue("id"), p.WorkspaceID, p.ID, op.actor.UserID))
	if err != nil {
		return t, Project{}, err
	}
	if err := op.authorizeConsumerLineage(t.keyLineageID); err != nil {
		return taskState{}, Project{}, err
	}
	op.setTaskScope(t)
	return t, p, nil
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
	case "queued", "waiting_input", "waiting_auth":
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
	var linear bool
	if err := op.row("SELECT EXISTS(SELECT 1 FROM gateway_linear_steps WHERE task_id=$1)", t.ID).Scan(&linear); err != nil {
		return err
	}
	if linear {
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
	if t.managedQueued {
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

func (op *operation) projectOccupied(scope Scope) (int, error) {
	var occupied int
	err := op.row(`SELECT
		(SELECT count(*) FROM gateway_attempts a JOIN gateway_tasks t ON t.id=a.task_id
			WHERE t.workspace_id=$1 AND t.project_id=$2 AND a.kind='managed' AND a.reclaimed_at IS NULL)
		+ (SELECT count(*) FROM gateway_resource_leases WHERE workspace_id=$1 AND project_id=$2 AND status IN ('active','cancelling'))
		+ (SELECT count(*) FROM gateway_rudy_sandbox_runs WHERE workspace_id=$1 AND project_id=$2 AND status IN ('queued','running'))`,
		scope.WorkspaceID, scope.ProjectID).Scan(&occupied)
	return occupied, err
}

func (op *operation) expire() error {
	incompatible, err := op.incompatibleResourcePolicyLeases()
	if err != nil {
		return err
	}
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
			WHEN w.status<>'active' OR p.status='archived' OR k.revoked_at IS NOT NULL
				OR ((t.status<>'queued' OR d.task_id IS NULL) AND (
					NOT (p.policy->'capabilities' ? t.capability) OR NOT (p.policy->'tools' ?& t.tools)
					OR NOT (p.policy->'model_ids' ? COALESCE(t.agent_snapshot->>'model_id',NULLIF(t.model_id,'')))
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
				OR (n.model_route='external' AND EXISTS (
					SELECT 1 FROM gateway_cost_budgets b WHERE b.workspace_id=t.workspace_id AND b.project_id=t.project_id AND b.mode='hard'))
				OR (t.agent_snapshot IS NOT NULL AND n.model_route IS DISTINCT FROM t.agent_snapshot->>'model_route')
				OR a.agent_resource_policy_snapshot_digest IS DISTINCT FROM (t.agent_snapshot #>> '{agent_resource_policy,policy_snapshot_digest}')
				OR COALESCE(a.id=ANY($3::text[]),false)
				OR NOT (v.policy->'resource_pools' ? n.pool_id)
				OR NOT (t.capability=ANY(n.capabilities))
				OR ((t.model_id<>'' OR (d.task_id IS NOT NULL AND a.model_route='external')) AND (n.model_route<>a.model_route OR NOT EXISTS (
					SELECT 1 FROM gateway_provider_grants g
					JOIN gateway_providers pr ON pr.id=g.provider_id
					JOIN gateway_provider_models m ON m.provider_id=g.provider_id
					LEFT JOIN gateway_provider_availability avail ON avail.provider_id=pr.id
					WHERE g.workspace_id=t.workspace_id AND g.enabled AND pr.enabled AND m.enabled
						AND m.version=a.model_version
						AND m.provider_id=COALESCE(da.provider_id,b.provider_id)
						AND m.model_id=COALESCE(da.provider_model_id,b.model_id)
						AND (CASE WHEN a.model_route='external' THEN pr.kind='mcp_manager' ELSE a.model_route=ANY(m.routes) END)
						AND (a.model_route='node_direct'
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
		LEFT JOIN gateway_dispatches d ON d.task_id=t.id
		LEFT JOIN gateway_dispatch_attempts da ON da.attempt_id=a.id
		LEFT JOIN gateway_task_model_bindings b ON b.task_id=t.id
		WHERE t.model_id IS NOT NULL AND (a.id IS NULL OR a.kind='managed')
			AND (t.status IN ('queued','running','waiting_input','waiting_auth')
				OR (t.status='cancelling' AND t.reason_code<>'resource_policy_emergency_disabled'))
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
	if err := op.expireLinear(); err != nil {
		return err
	}
	return op.expireWorkflowRuns()
}
