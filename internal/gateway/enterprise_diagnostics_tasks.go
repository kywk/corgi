package gateway

import (
	"errors"
	"log"
	"slices"
	"time"
)

type diagnosticConfig struct {
	PolicyVersion         int64  `json:"policy_version"`
	DecisionPolicyVersion int64  `json:"decision_policy_version,omitempty"`
	AgentRevision         int64  `json:"agent_revision,omitempty"`
	AssignmentRevision    int64  `json:"assignment_revision,omitempty"`
	ModelID               string `json:"model_id,omitempty"`
	ModelRoute            string `json:"model_route,omitempty"`
	ModelVersion          int64  `json:"model_version,omitempty"`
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
	ClaimedAt     *time.Time           `json:"claimed_at,omitempty"`
	ReclaimedAt   *time.Time           `json:"reclaimed_at,omitempty"`
	ModelVersion  int64                `json:"model_version,omitempty"`
	ModelRoute    string               `json:"model_route"`
	Readiness     *diagnosticReadiness `json:"readiness,omitempty"`
	ModelReceipts []diagnosticReceipt  `json:"model_receipts"`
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
}

type taskDiagnostic struct {
	Task       diagnosticTask      `json:"task"`
	Config     diagnosticConfig    `json:"config"`
	Queue      *diagnosticQueue    `json:"queue,omitempty"`
	Attempts   []diagnosticAttempt `json:"attempts"`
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
// A node is attributed only when the model is configured and exactly one
// otherwise eligible node has an observed readiness blocker.
func (v *taskViewProject) queueDecision(op *operation, t taskState) (queueDecision, error) {
	p := v.project
	result := queueDecision{modelRoute: t.ModelRoute}
	if t.ModelID != "" {
		if err := v.loadSchedulingModels(op); err != nil {
			return result, err
		}
		result.modelVersion = v.models[t.ModelID].version
	}
	if p.Policy.MaxConcurrency == 0 {
		result.reason = reasonProjectConcurrency
		return result, nil
	}
	if v.occupied == nil {
		occupied, err := op.projectOccupied(p.ID)
		if err != nil {
			return result, err
		}
		v.occupied = &occupied
	}
	if *v.occupied >= p.Policy.MaxConcurrency {
		result.reason = reasonProjectConcurrency
		return result, nil
	}
	if !budgetFits(p, t.ModelRequests) {
		result.reason = reasonModelBudget
		return result, nil
	}
	if err := v.loadSchedulingNodes(op); err != nil {
		return result, err
	}
	if v.hardCost == nil {
		hard, err := op.hasHardCostBudget(p.ID)
		if err != nil {
			return result, err
		}
		v.hardCost = &hard
	}
	model := v.models[t.ModelID]
	result.reason = reasonNoNode
	configurationBlocked, readinessBlocked := 0, 0
	var blockedNode Node
	for _, node := range v.nodes {
		if !node.eligible(p, t) {
			continue
		}
		if t.ModelID != "" && len(model.routes) != 0 && !slices.Contains(model.routes, node.ModelRoute) {
			continue
		}
		if t.ModelID != "" && !node.readyForModel(p.ID, t.ModelID, model) {
			if result.reason == reasonNoNode {
				result.reason = reasonModelNotReady
			}
			if model.readyOn(node.ModelRoute) {
				readinessBlocked++
				blockedNode = node
			} else {
				configurationBlocked++
			}
			continue
		}
		costEligible, err := op.costRouteEligible(p.ID, t.ModelID, model.version, node, *v.hardCost)
		if err != nil {
			return result, err
		}
		if !costEligible {
			if result.reason == reasonNoNode {
				result.reason = errCostRoute.Code
			}
			continue
		}
		if node.AvailableSlots == 0 {
			result.reason = reasonCapacity
			continue
		}
		result.reason = ""
		break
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

func (v *taskViewProject) loadSchedulingModels(op *operation) error {
	if v.models != nil {
		return nil
	}
	var err error
	v.models, err = op.schedulingModels(v.project)
	return err
}

func (v *taskViewProject) loadSchedulingNodes(op *operation) error {
	if v.nodes != nil {
		return nil
	}
	var err error
	v.nodes, err = op.nodesForProject(v.project.ID)
	return err
}

func nodeReadinessView(n Node, reason string) *diagnosticReadiness {
	return &diagnosticReadiness{
		ReasonCode: reason, NodeID: n.ID, NodeStatus: n.Status, LastHeartbeatAt: n.LastHeartbeatAt,
	}
}

func attemptReadiness(n Node, t taskState, model schedulingModel, a diagnosticAttempt) *diagnosticReadiness {
	reason := "ready"
	switch {
	case n.Status == "offline" || n.Status == "draining":
		reason = "node_" + n.Status
	case n.ModelRoute != a.ModelRoute:
		reason = "node_route_changed"
	case t.ModelID != "" && model.version == 0:
		reason = "model_not_configured"
	case t.ModelID != "" && model.version != a.ModelVersion:
		reason = "model_version_changed"
	case t.ModelID != "" && !n.readyForModel(t.ProjectID, t.ModelID, model):
		reason = reasonModelNotReady
	}
	return nodeReadinessView(n, reason)
}

func (op *operation) taskDiagnostics(t taskState, position *eventPosition, limit int) (taskDiagnostic, error) {
	d := taskDiagnostic{
		Task: diagnosticTask{
			ID: t.ID, ProjectID: t.ProjectID, WorkspaceID: t.WorkspaceID, UserID: t.UserID, AgentID: t.AgentID,
			Capability: t.Capability, Status: t.Status, PolicyVersion: t.PolicyVersion, CreatedAt: t.CreatedAt,
			UpdatedAt: t.UpdatedAt, ReasonCode: t.ReasonCode, Attempt: t.Attempt,
		},
		Config: diagnosticConfig{PolicyVersion: t.PolicyVersion, ModelID: t.ModelID, ModelRoute: t.ModelRoute},
	}
	if err := op.row(`SELECT COALESCE((agent_snapshot->>'agent_revision')::bigint,0),
		COALESCE((agent_snapshot->>'assignment_revision')::bigint,0) FROM gateway_tasks WHERE id=$1`, t.ID).
		Scan(&d.Config.AgentRevision, &d.Config.AssignmentRevision); err != nil {
		return d, err
	}
	p, err := op.project(t.ProjectID)
	if err != nil {
		return d, err
	}
	view := taskViewProject{project: p}
	if t.Status == "queued" {
		decision, err := view.queueDecision(op, t)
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
	d.Attempts, err = op.diagnosticAttempts(t, &view)
	if err != nil {
		return d, err
	}
	if t.Status != "queued" && t.Attempt != nil && len(d.Attempts) > 0 {
		latest := d.Attempts[0]
		d.Config.ModelRoute, d.Config.ModelVersion = latest.ModelRoute, latest.ModelVersion
	}
	d.Events, err = op.diagnosticTimeline(t, position, limit+1)
	if len(d.Events) > limit {
		d.Events = d.Events[:limit]
		d.NextCursor = d.Events[limit-1].cursor()
	}
	return d, err
}

func (op *operation) diagnosticAttempts(t taskState, view *taskViewProject) ([]diagnosticAttempt, error) {
	rows, err := op.rows(`SELECT id,node_id,lease_version,expires_at,claimed_at,reclaimed_at,model_version,model_route
		FROM gateway_attempts WHERE task_id=$1 ORDER BY lease_version DESC`, t.ID)
	if err != nil {
		return nil, err
	}
	attempts, err := collect(rows, func(row scanner) (diagnosticAttempt, error) {
		a := diagnosticAttempt{ModelReceipts: []diagnosticReceipt{}}
		err := row.Scan(&a.ID, &a.NodeID, &a.LeaseVersion, &a.ExpiresAt,
			&a.ClaimedAt, &a.ReclaimedAt, &a.ModelVersion, &a.ModelRoute)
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
	if t.ModelID != "" {
		if err := view.loadSchedulingModels(op); err != nil {
			return nil, err
		}
	}
	byID := make(map[string]*diagnosticAttempt, len(attempts))
	nodes := make(map[string]Node, len(view.nodes))
	for _, node := range view.nodes {
		if node.allowsWorkspace(t.WorkspaceID) {
			nodes[node.ID] = node
		}
	}
	for i := range attempts {
		a := &attempts[i]
		byID[a.ID] = a
		if node, ok := nodes[a.NodeID]; ok {
			a.Readiness = attemptReadiness(node, t, view.models[t.ModelID], *a)
		}
	}
	rows, err = op.rows(`SELECT m.attempt_id,m.request_id,m.status FROM gateway_attempts a
		JOIN gateway_model_calls m ON m.attempt_id=a.id WHERE a.task_id=$1 ORDER BY m.attempt_id,m.request_id`, t.ID)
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
	t, err := scanAdminTask(op.row(adminTaskSelect+` WHERE t.status='queued' AND t.id=$1`, id))
	if errors.Is(err, errNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	p, err := op.project(t.ProjectID)
	if err != nil {
		return err
	}
	return op.recordQueueObservation(&taskViewProject{project: p}, t)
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
	rows, err := op.rows(adminTaskSelect+` WHERE t.status='queued'
		AND (t.queue_observed_at IS NULL OR t.queue_observed_at<=$1)
		ORDER BY t.queue_observed_at NULLS FIRST,t.queue_order LIMIT 64`, op.now.Add(-op.gateway.heartbeat))
	if err != nil {
		return err
	}
	tasks, err := collect(rows, scanAdminTask)
	if err != nil {
		return err
	}
	views := make(map[string]*taskViewProject)
	for _, task := range tasks {
		view := views[task.ProjectID]
		if view == nil {
			project, err := op.project(task.ProjectID)
			if err != nil {
				return err
			}
			view = &taskViewProject{project: project}
			views[task.ProjectID] = view
		}
		if err := op.recordQueueObservation(view, task); err != nil {
			return err
		}
	}
	return nil
}

func (op *operation) recordQueueObservation(view *taskViewProject, t taskState) error {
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
