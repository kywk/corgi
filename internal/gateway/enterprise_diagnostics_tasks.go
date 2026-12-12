package gateway

import (
	"encoding/json"
	"errors"
	"log"
	"slices"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
)

type diagnosticConfig struct {
	PolicyVersion         int64   `json:"policy_version"`
	DecisionPolicyVersion int64   `json:"decision_policy_version,omitempty"`
	AgentRevision         int64   `json:"agent_revision,omitempty"`
	AssignmentRevision    int64   `json:"assignment_revision,omitempty"`
	ModelID               string  `json:"model_id,omitempty"`
	ModelRoute            string  `json:"model_route,omitempty"`
	ModelVersion          int64   `json:"model_version,omitempty"`
	ProviderID            *string `json:"provider_id"`
	ProviderModelID       *string `json:"provider_model_id"`
	PolicySnapshotDigest  string  `json:"policy_snapshot_digest,omitempty"`
}

type diagnosticReadiness struct {
	ReasonCode      string     `json:"reason_code"`
	NodeID          string     `json:"node_id,omitempty"`
	NodeStatus      string     `json:"node_status,omitempty"`
	LastHeartbeatAt *time.Time `json:"last_heartbeat_at,omitempty"`
}

type diagnosticQueue struct {
	ReasonCode   string               `json:"reason_code,omitempty"`
	WaitingSince time.Time            `json:"waiting_since"`
	ObservedAt   time.Time            `json:"observed_at"`
	DurationMS   int64                `json:"duration_ms"`
	Readiness    *diagnosticReadiness `json:"readiness,omitempty"`
}

type diagnosticReceipt struct {
	RequestID string `json:"request_id"`
	Status    string `json:"status"`
}

type diagnosticAttempt struct {
	AttemptLease
	ClaimedAt             *time.Time                   `json:"claimed_at,omitempty"`
	ReclaimedAt           *time.Time                   `json:"reclaimed_at,omitempty"`
	AgentID               *string                      `json:"effective_agent_id"`
	ProviderID            *string                      `json:"provider_id"`
	ModelID               *string                      `json:"model_id"`
	ModelVersion          int64                        `json:"model_version,omitempty"`
	ModelRoute            string                       `json:"model_route"`
	Outcome               *string                      `json:"outcome"`
	ReasonCode            *string                      `json:"reason_code"`
	Snapshot              *attemptSnapshot             `json:"snapshot"`
	Readiness             *diagnosticReadiness         `json:"readiness,omitempty"`
	ModelReceipts         []diagnosticReceipt          `json:"model_receipts"`
	PendingReconciliation bool                         `json:"pending_reconciliation"`
	PolicyDelivery        *agentResourcePolicyDelivery `json:"agent_resource_policy_delivery,omitempty"`
	modelBindingID        string
	resourcePolicy        *agentresources.PolicySnapshot
}

type attemptSnapshot struct {
	PolicyVersion       *int64                   `json:"policy_version"`
	AgentRevision       *int64                   `json:"agent_revision"`
	AssignmentRevision  *int64                   `json:"assignment_revision"`
	PublicationRevision *int64                   `json:"publication_revision"`
	AgentResources      *agentresources.Manifest `json:"agent_resources"`
}

type diagnosticTaskFee struct {
	AttemptID   *string   `json:"attempt_id"`
	Currency    string    `json:"currency"`
	AmountMinor string    `json:"amount_minor"`
	ChargedAt   time.Time `json:"charged_at"`
}

type diagnosticDispatch struct {
	Strategy          string   `json:"strategy"`
	CandidateAgentIDs []string `json:"candidate_agent_ids"`
	Skipped           []struct {
		AgentID    string `json:"agent_id"`
		ReasonCode string `json:"reason_code"`
	} `json:"skipped"`
}

type diagnosticTask struct {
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
	Attempt       *AttemptLease `json:"attempt,omitempty"`
	taskOperations
}

type taskDiagnostic struct {
	Task       diagnosticTask      `json:"task"`
	Config     diagnosticConfig    `json:"config"`
	Queue      *diagnosticQueue    `json:"queue,omitempty"`
	Attempts   []diagnosticAttempt `json:"attempts"`
	Dispatch   *diagnosticDispatch `json:"dispatch"`
	TaskFee    *diagnosticTaskFee  `json:"task_fee"`
	Events     []telemetryEvent    `json:"events"`
	NextCursor string              `json:"next_cursor,omitempty"`
}

type queueDecision struct {
	reason       string
	readiness    *diagnosticReadiness
	modelVersion int64
	modelRoute   string
}

// The same scheduling facts drive the existing task summary and diagnostics.
// A node is attributed when exactly one otherwise eligible node has an
// observed readiness blocker.
func (v *schedulingProject) queueDecision(op *operation, t taskState) (queueDecision, error) {
	p := v.project
	result := queueDecision{modelRoute: t.ModelRoute}
	model, err := op.claimProviderModel(t.WorkspaceID, t.ID, t.ModelID, t.ModelRoute, t.workbench)
	if err != nil && !errors.Is(err, errPolicy) {
		return result, err
	}
	result.modelVersion = model.version
	keyLimit, err := op.taskKeyLimit(t.ID)
	if err != nil {
		return result, err
	}
	reason, err := v.taskBlocker(op, t.ModelRequests, keyLimit)
	if err != nil || reason != "" {
		result.reason = reason
		return result, err
	}
	if t.workbench && t.ModelRoute == routeExternal && !model.readyOn(routeExternal) {
		result.reason = reasonModelNotReady
		result.readiness = &diagnosticReadiness{ReasonCode: "model_not_configured"}
		return result, nil
	}
	if err := v.loadSchedulingNodes(op); err != nil {
		return result, err
	}
	result.reason = reasonNoNode
	configurationBlocked, readinessBlocked := 0, 0
	resourceBlocked := 0
	var blockedNode, resourceBlockedNode Node
	for _, node := range v.nodes {
		if !node.eligible(p, t) {
			continue
		}
		if t.ModelRoute == routeExternal {
			// Only the pools that accept the task count as capacity.
			node.AvailableSlots = node.freeWorkerSlots(t.externalWorkerModel())
		}
		reason, err := v.nodeBlockerWithModel(op, node, t.WorkspaceID, t.ModelID, model, t.resourceSchedulingRequirements())
		if err != nil {
			return result, err
		}
		if reason == "" {
			result.reason = ""
			break
		}
		if reason == reasonModelNotReady {
			if model.readyOn(node.ModelRoute) {
				readinessBlocked++
				blockedNode = node
			} else {
				configurationBlocked++
			}
		}
		resourceReadiness := reason == reasonResourcePolicyHostNotReady
		if resourceReadiness {
			resourceBlocked++
			resourceBlockedNode = node
		}
		if result.reason == reasonNoNode || reason == reasonCapacity || (resourceReadiness && result.reason != reasonCapacity) {
			result.reason = reason
		}
	}
	if result.reason == reasonResourcePolicyHostNotReady {
		result.readiness = &diagnosticReadiness{ReasonCode: result.reason}
		if resourceBlocked == 1 {
			result.modelRoute = resourceBlockedNode.ModelRoute
			result.readiness = nodeReadinessView(resourceBlockedNode, result.reason)
		}
		return result, nil
	}
	if result.reason != reasonModelNotReady {
		return result, nil
	}
	switch {
	case model.version == 0:
		result.readiness = &diagnosticReadiness{ReasonCode: "model_not_configured"}
	case !model.enabled:
		result.readiness = &diagnosticReadiness{ReasonCode: "model_disabled"}
	case readinessBlocked == 0:
		result.readiness = &diagnosticReadiness{ReasonCode: "gateway_credential_missing"}
	case configurationBlocked == 0 && readinessBlocked == 1:
		result.modelRoute = blockedNode.ModelRoute
		result.readiness = nodeReadinessView(blockedNode, "node_model_not_reported")
	case configurationBlocked == 0:
		result.readiness = &diagnosticReadiness{ReasonCode: "no_candidate_reported_model_ready"}
	default:
		result.readiness = &diagnosticReadiness{ReasonCode: reasonModelNotReady}
	}
	return result, nil
}

func (v *schedulingProject) loadSchedulingNodes(op *operation) error {
	if v.nodes != nil {
		return nil
	}
	var err error
	v.nodes, err = op.nodesForProject(v.project.WorkspaceID, v.project.ID)
	return err
}

func nodeReadinessView(n Node, reason string) *diagnosticReadiness {
	return &diagnosticReadiness{
		ReasonCode: reason, NodeID: n.ID, NodeStatus: n.Status, LastHeartbeatAt: n.LastHeartbeatAt,
	}
}

func (op *operation) attemptReadiness(n Node, workspaceID, projectID string, model schedulingModel, a diagnosticAttempt) *diagnosticReadiness {
	reason := "ready"
	var resources *agentresources.Manifest
	if a.Snapshot != nil {
		resources = a.Snapshot.AgentResources
	}
	switch {
	case n.Status == "offline" || n.Status == "draining":
		reason = "node_" + n.Status
	case n.ModelRoute != a.ModelRoute:
		reason = "node_route_changed"
	case a.modelBindingID != "" && model.version == 0:
		reason = "model_not_configured"
	case a.modelBindingID != "" && model.version != a.ModelVersion:
		reason = "model_version_changed"
	case a.modelBindingID != "" && !n.readyForModel(workspaceID, projectID, a.modelBindingID, model):
		reason = reasonModelNotReady
	case resources != nil || a.resourcePolicy != nil:
		requirements := resourceSchedulingRequirements{manifest: resources, policy: a.resourcePolicy}
		if blocked := requirements.blocker(op.gateway, n, projectID, workspaceID); blocked != "" {
			reason = blocked
		}
	}
	return nodeReadinessView(n, reason)
}

func (op *operation) taskDiagnostics(t adminTaskRow, position *eventPosition, limit int) (taskDiagnostic, error) {
	d := taskDiagnostic{
		Task: diagnosticTask{
			ID: t.ID, ProjectID: t.ProjectID, WorkspaceID: t.WorkspaceID, UserID: t.UserID, AgentID: t.AgentID,
			Capability: t.Capability, Status: t.Status, PolicyVersion: t.PolicyVersion, CreatedAt: t.CreatedAt,
			UpdatedAt: t.UpdatedAt, ReasonCode: t.ReasonCode, Attempt: t.Attempt,
			taskOperations: t.taskOperations,
		},
		Config: diagnosticConfig{PolicyVersion: t.PolicyVersion, ModelID: t.ModelID, ModelRoute: t.ModelRoute},
	}
	var strategy *string
	var skipped []byte
	var candidates []string
	if err := op.row(`SELECT COALESCE((submitted.snapshot->>'policy_version')::bigint,t.policy_version),
		COALESCE((submitted.snapshot->>'agent_revision')::bigint,0),COALESCE((submitted.snapshot->>'assignment_revision')::bigint,0),
		d.strategy,d.skipped,d.candidate_ids,d.provider_id,d.provider_model_id,
		COALESCE(submitted.snapshot#>>'{agent_resource_policy,policy_snapshot_digest}','')
		FROM gateway_tasks t`+operationsDispatchJoin+`
		CROSS JOIN LATERAL (SELECT `+submittedSnapshot+` AS snapshot) submitted WHERE t.id=$1`, t.ID).
		Scan(&d.Config.PolicyVersion, &d.Config.AgentRevision, &d.Config.AssignmentRevision, &strategy, &skipped,
			pq.Array(&candidates), &d.Config.ProviderID, &d.Config.ProviderModelID, &d.Config.PolicySnapshotDigest); err != nil {
		return d, err
	}
	if strategy != nil {
		d.Dispatch = &diagnosticDispatch{Strategy: *strategy, CandidateAgentIDs: candidates}
		if err := json.Unmarshal(skipped, &d.Dispatch.Skipped); err != nil {
			return d, err
		}
	}
	p, err := op.project(t.WorkspaceID, t.ProjectID)
	if err != nil {
		return d, err
	}
	view := schedulingProject{project: p}
	if t.managedQueued {
		decision, err := view.queueDecision(op, t.taskState)
		if err != nil {
			return d, err
		}
		d.Task.ReasonCode, d.Task.Attempt = decision.reason, nil
		d.Config.DecisionPolicyVersion = p.PolicyVersion
		d.Config.ModelRoute, d.Config.ModelVersion = decision.modelRoute, decision.modelVersion
		d.Queue = &diagnosticQueue{
			ReasonCode: decision.reason, WaitingSince: t.UpdatedAt, ObservedAt: op.now,
			DurationMS: max(0, op.now.Sub(t.UpdatedAt).Milliseconds()), Readiness: decision.readiness,
		}
	}
	d.Attempts, err = op.diagnosticAttempts(t.taskState, &view)
	if err != nil {
		return d, err
	}
	if t.Status != "queued" && t.Attempt != nil && len(d.Attempts) > 0 {
		latest := d.Attempts[0]
		d.Config.ModelRoute, d.Config.ModelVersion = latest.ModelRoute, latest.ModelVersion
		d.Config.ProviderID, d.Config.ProviderModelID = latest.ProviderID, nil
		if latest.ProviderID != nil {
			d.Config.ProviderModelID = latest.ModelID
		}
	}
	d.TaskFee, err = op.diagnosticTaskFee(t.ID)
	if err != nil {
		return d, err
	}
	d.Events, err = op.diagnosticTimeline(t.taskState, position, limit+1)
	if len(d.Events) > limit {
		d.Events = d.Events[:limit]
		d.NextCursor = d.Events[limit-1].cursor()
	}
	return d, err
}

func (op *operation) diagnosticTaskFee(taskID string) (*diagnosticTaskFee, error) {
	var fee diagnosticTaskFee
	err := op.row(`SELECT a.id,c.currency,c.amount_minor::text,c.charged_at
		FROM gateway_task_charges c JOIN gateway_tasks t ON t.id=c.task_id
		LEFT JOIN gateway_attempts a ON a.id=t.attempt_id AND a.task_id=t.id AND t.status='succeeded' WHERE c.task_id=$1`, taskID).
		Scan(&fee.AttemptID, &fee.Currency, &fee.AmountMinor, &fee.ChargedAt)
	if errors.Is(missing(err), errNotFound) {
		return nil, nil
	}
	asUTC(&fee.ChargedAt)
	return &fee, err
}

func (op *operation) diagnosticAttempts(t taskState, view *schedulingProject) ([]diagnosticAttempt, error) {
	rows, err := op.rows(`SELECT a.id,a.node_id,a.lease_version,a.expires_at,a.claimed_at,a.reclaimed_at,COALESCE(da.model_version,a.model_version),a.model_route,
		`+taskEffectiveAgent+`,da.provider_id,`+attemptModelID+`,
		COALESCE(da.outcome,a.finish_response->>'status',CASE WHEN a.reclaimed_at IS NULL THEN 'running' END),
		COALESCE(NULLIF(da.reason_code,''),NULLIF(a.finish_response->>'reason_code','')),
		CASE WHEN jsonb_typeof(attempt.snapshot)='object' THEN jsonb_build_object(
			'policy_version',COALESCE(attempt.snapshot->'policy_version',CASE WHEN d.target_id IS NULL THEN to_jsonb(t.policy_version) END),
			'agent_revision',attempt.snapshot->'agent_revision','assignment_revision',attempt.snapshot->'assignment_revision',
			'publication_revision',d.publication_revision,
			'agent_resources',gateway_agent_resource_metadata(attempt.snapshot->'agent_resources')) END,
		attempt.snapshot->'agent_resource_policy',
		COALESCE(attempt.snapshot->>'model_id',CASE WHEN d.target_id IS NULL THEN t.model_id END,''),
		(EXISTS (SELECT 1 FROM gateway_model_ledger l WHERE l.attempt_id=a.id AND l.state='pending')
            OR a.reclaimed_at IS NOT NULL AND EXISTS (
                SELECT 1 FROM gateway_model_calls m WHERE m.attempt_id=a.id AND m.status IN ('pending','reserved','unknown')
                AND NOT EXISTS (SELECT 1 FROM gateway_model_ledger l WHERE l.attempt_id=m.attempt_id AND l.request_id=m.request_id)))
		,a.worker_pool,a.worker_slot,a.worker_provider_id,a.worker_model
		FROM gateway_attempts a JOIN gateway_tasks t ON t.id=a.task_id`+operationsDispatchJoins+`
		CROSS JOIN LATERAL (SELECT `+attemptConfiguration+` AS snapshot) attempt
		WHERE a.kind='managed' AND a.task_id=$1 ORDER BY a.lease_version DESC`, t.ID)
	if err != nil {
		return nil, err
	}
	attempts, err := collect(rows, func(row scanner) (diagnosticAttempt, error) {
		a := diagnosticAttempt{ModelReceipts: []diagnosticReceipt{}}
		a.AttemptWorker = new(AttemptWorker)
		var snapshot, policy []byte
		err := row.Scan(&a.ID, &a.NodeID, &a.LeaseVersion, &a.ExpiresAt,
			&a.ClaimedAt, &a.ReclaimedAt, &a.ModelVersion, &a.ModelRoute,
			&a.AgentID, &a.ProviderID, &a.ModelID, &a.Outcome, &a.ReasonCode, &snapshot, &policy, &a.modelBindingID, &a.PendingReconciliation,
			&a.WorkerPool, &a.WorkerSlot, &a.WorkerProviderID, &a.WorkerModel)
		if err == nil {
			err = decodeAgentResourcePolicyColumns(policyJSONColumn{snapshot, &a.Snapshot},
				policyJSONColumn{policy, &a.resourcePolicy})
		}
		asUTC(&a.ExpiresAt)
		asUTC(a.ClaimedAt)
		asUTC(a.ReclaimedAt)
		return a, err
	})
	if err != nil || len(attempts) == 0 {
		return attempts, err
	}
	if err := view.loadSchedulingNodes(op); err != nil {
		return nil, err
	}
	if slices.ContainsFunc(attempts, func(a diagnosticAttempt) bool { return a.modelBindingID != "" }) {
		if err := view.loadSchedulingModels(op); err != nil {
			return nil, err
		}
	}
	byID := make(map[string]*diagnosticAttempt, len(attempts))
	nodes := make(map[string]Node, len(view.nodes))
	for _, node := range view.nodes {
		if node.allows(t.WorkspaceID, t.ProjectID) {
			nodes[node.ID] = node
		}
	}
	for i := range attempts {
		a := &attempts[i]
		byID[a.ID] = a
		if node, ok := nodes[a.NodeID]; ok {
			a.Readiness = op.attemptReadiness(node, t.WorkspaceID, t.ProjectID, view.models[a.modelBindingID], *a)
		}
	}
	deliveries, err := op.taskAgentResourcePolicyDeliveries(t.ID)
	if err != nil {
		return nil, err
	}
	for i := range deliveries {
		delivery := &deliveries[i]
		if attempt := byID[delivery.AttemptID]; attempt != nil {
			attempt.PolicyDelivery = delivery
		}
	}
	rows, err = op.rows(`SELECT m.attempt_id,m.request_id,m.status FROM gateway_attempts a
		JOIN gateway_model_calls m ON m.attempt_id=a.id WHERE a.kind='managed' AND a.task_id=$1 ORDER BY m.attempt_id,m.request_id`, t.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var attemptID string
		var receipt diagnosticReceipt
		if err := rows.Scan(&attemptID, &receipt.RequestID, &receipt.Status); err != nil {
			return nil, err
		}
		a := byID[attemptID]
		a.ModelReceipts = append(a.ModelReceipts, receipt)
	}
	return attempts, rows.Err()
}

func (op *operation) diagnosticTimeline(t taskState, position *eventPosition, limit int) ([]telemetryEvent, error) {
	var at any
	var id any
	if position != nil {
		at, id = position.at, position.id
	}
	rows, err := op.rows(`SELECT `+telemetryColumns+` FROM gateway_diagnostic_events e
		WHERE e.audit_retained AND e.task_id=$1 AND e.project_id=$2 AND e.workspace_id=$3
		AND ($4::timestamptz IS NULL OR (e.at,e.event_id)<($4,$5::uuid))
		ORDER BY e.at DESC,e.event_id DESC LIMIT $6`, t.ID, t.ProjectID, t.WorkspaceID, at, id, limit)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (telemetryEvent, error) {
		var event telemetryEvent
		err := row.Scan(event.destinations()...)
		asUTC(&event.At)
		return event, err
	})
}

func (op *operation) observeQueuedTask(id string) error {
	t, err := scanAdminTask(op.row(op.adminTaskSelect()+` WHERE `+managedQueue+` AND t.id=$1`, id))
	if errors.Is(err, errNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	p, err := op.project(t.WorkspaceID, t.ProjectID)
	if err != nil {
		return err
	}
	return op.recordQueueObservation(&schedulingProject{project: p}, t.taskState)
}

func (op *operation) observeQueueDuringSweep() error {
	if _, err := op.exec("SAVEPOINT gateway_queue_observation"); err != nil {
		return err
	}
	if err := op.observeQueuedTasks(); err != nil {
		if _, rollbackErr := op.exec("ROLLBACK TO SAVEPOINT gateway_queue_observation"); rollbackErr != nil {
			return rollbackErr
		}
		log.Printf("gateway: queue observations could not commit (%T)", err)
	}
	return nil
}

func (op *operation) observeQueuedTasks() error {
	rows, err := op.rows(op.adminTaskSelect()+` WHERE `+managedQueue+`
		AND (t.queue_observed_at IS NULL OR t.queue_observed_at<=$1)
		ORDER BY t.queue_observed_at NULLS FIRST,t.queue_order LIMIT 64`, op.now.Add(-op.gateway.heartbeat))
	if err != nil {
		return err
	}
	tasks, err := collect(rows, scanAdminTask)
	if err != nil {
		return err
	}
	views := make(map[Scope]*schedulingProject)
	for _, task := range tasks {
		scope := Scope{WorkspaceID: task.WorkspaceID, ProjectID: task.ProjectID}
		view := views[scope]
		if view == nil {
			project, err := op.project(task.WorkspaceID, task.ProjectID)
			if err != nil {
				return err
			}
			view = &schedulingProject{project: project}
			views[scope] = view
		}
		if err := op.recordQueueObservation(view, task.taskState); err != nil {
			return err
		}
	}
	return nil
}

func (op *operation) recordQueueObservation(view *schedulingProject, t taskState) error {
	decision, err := view.queueDecision(op, t)
	if err != nil {
		return err
	}
	var changed bool
	if err := op.row(`WITH prior AS (SELECT queue_observed_reason FROM gateway_tasks WHERE id=$1)
		UPDATE gateway_tasks SET queue_observed_at=$2,queue_observed_reason=$3 FROM prior WHERE id=$1
		RETURNING prior.queue_observed_reason IS DISTINCT FROM $3`, t.ID, op.now, decision.reason).Scan(&changed); err != nil {
		return err
	}
	if !changed {
		return nil
	}
	reason, outcome := decision.reason, "blocked"
	if reason == "" {
		reason, outcome = "ready_to_dispatch", "ok"
	}
	var nodeID string
	if decision.readiness != nil {
		nodeID = decision.readiness.NodeID
	}
	_, err = op.exec(`INSERT INTO gateway_audit
		(at,action,outcome,reason_code,project_id,workspace_id,user_id,task_id,attempt_id,node_id,tool_id,
		 policy_version,decision_policy_version,agent_id,actor_kind,actor_id,model_id,model_route,model_version,
		 agent_revision,assignment_revision)
		SELECT $2,'task.queue',$3,$4,t.project_id,t.workspace_id,t.user_id,t.id,'',$5,'',
		 t.policy_version,$6,t.agent_id,'system','gateway',t.model_id,$7,$8,
		 COALESCE((t.agent_snapshot->>'agent_revision')::bigint,0),
		 COALESCE((t.agent_snapshot->>'assignment_revision')::bigint,0)
		FROM gateway_tasks t WHERE t.id=$1`, t.ID, op.now, outcome, reason, nodeID, view.project.PolicyVersion,
		decision.modelRoute, decision.modelVersion)
	return err
}
