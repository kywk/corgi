package gateway

import (
	"bytes"
	"encoding/json"
	"math"
	"slices"
	"time"

	"github.com/lib/pq"
)

type Agent struct {
	ID              string     `json:"node_id"`
	Name            string     `json:"name"`
	Kind            string     `json:"kind"`
	Mode            string     `json:"mode"`
	ModelRoute      string     `json:"model_route,omitempty"`
	PoolID          string     `json:"pool_id"`
	Capabilities    []string   `json:"capabilities"`
	ReadyModelIDs   []string   `json:"ready_model_ids"`
	Status          string     `json:"status"`
	AvailableSlots  int        `json:"available_slots"`
	LastHeartbeatAt *time.Time `json:"last_heartbeat_at"`
}

type Node struct {
	Agent
	Capacity     int                  `json:"capacity"`
	ProjectIDs   []string             `json:"project_ids"`
	Enabled      bool                 `json:"enabled"`
	WorkspaceIDs []string             `json:"workspace_ids,omitempty"`
	ReadyModels  *map[string][]string `json:"ready_models,omitempty"`
	draining     bool
}

type assignment struct {
	TaskID          string    `json:"task_id"`
	AttemptID       string    `json:"attempt_id"`
	LeaseVersion    int64     `json:"lease_version"`
	ExpiresAt       time.Time `json:"expires_at"`
	CancelRequested bool      `json:"cancel_requested"`
	ReasonCode      string    `json:"reason_code,omitempty"`
	*AssignmentWork
}

type AssignmentWork struct {
	ProjectID      string          `json:"project_id"`
	WorkspaceID    string          `json:"workspace_id"`
	UserID         string          `json:"user_id"`
	Capability     string          `json:"capability"`
	Input          json.RawMessage `json:"input"`
	Background     string          `json:"background"`
	Tools          []string        `json:"tools"`
	PolicyVersion  int64           `json:"policy_version"`
	ResumeInput    json.RawMessage `json:"resume_input,omitempty"`
	PriorResultRef string          `json:"prior_result_ref,omitempty"`
	ModelID        string          `json:"model_id,omitempty"`
	ModelRequests  int64           `json:"model_requests,omitempty"`
	ModelRoute     string          `json:"model_route,omitempty"`
}

type nodeHeartbeat struct {
	Agent                    Agent        `json:"agent"`
	Assignments              []assignment `json:"assignments"`
	HeartbeatIntervalSeconds int64        `json:"heartbeat_interval_seconds"`
	LeaseTTLSeconds          int64        `json:"lease_ttl_seconds"`
}

type leaseReference struct {
	AttemptID    string `json:"attempt_id"`
	LeaseVersion int64  `json:"lease_version"`
}

type attemptState struct {
	AttemptLease
	TaskID       string
	ModelVersion int64
	ModelRoute   string
	Reserved     int64
	Used         int64
	ReclaimedAt  *time.Time
	FinishHash   []byte
	FinishReply  json.RawMessage
}

func (g *Gateway) nodeRoutes() {
	g.route("GET /v1/agents", RoleProject, "", listAgents)
	g.route("GET /v1/admin/nodes", RolePlatformAdmin, "", listNodes)
	g.route("POST /v1/admin/nodes", RolePlatformAdmin, "node.create", createNode)
	g.route("PUT /v1/admin/nodes/{node_id}", RolePlatformAdmin, "node.update", updateNode)
	g.route("POST /v1/nodes/{node_id}/register", roleNode, "node.register", registerNode)
	g.route("POST /v1/nodes/{node_id}/heartbeat", roleNode, "", heartbeatNode)
	g.route("POST /v1/nodes/{node_id}/claim", roleNode, "attempt.claim", claimTask)
	g.route("POST /v1/nodes/{node_id}/attempts/{attempt_id}/finish", roleNode, "attempt.finish", finishAttempt)
	g.route("POST /v1/nodes/{node_id}/attempts/{attempt_id}/tool-grants", roleNode, "tool.grant", grantTool)
	g.route("POST /v1/nodes/{node_id}/attempts/{attempt_id}/model/reserve", roleNode, "model.reserve", reserveModelCall)
	g.route("POST /v1/nodes/{node_id}/attempts/{attempt_id}/model/settle", roleNode, "model.settle", settleModelCall)
}

const nodeSelect = `SELECT n.id,n.name,n.kind,n.mode,n.model_route,n.pool_id,n.capabilities,n.ready_model_ids,n.heartbeat_at,
	n.capacity,n.project_ids,n.enabled,n.draining,n.workspace_ids,n.ready_models,
	(SELECT count(*) FROM gateway_attempts WHERE node_id=n.id AND reclaimed_at IS NULL) +
	(SELECT count(*) FROM gateway_resource_leases WHERE node_id=n.id AND status IN ('active','cancelling')),
	p.capacity, COALESCE(o.occupied_slots,0)
	FROM gateway_nodes n
	LEFT JOIN gateway_resource_pools p ON p.pool_id=n.pool_id
	LEFT JOIN gateway_pool_occupancy o ON o.pool_id=p.pool_id`

func (op *operation) scanNode(row scanner) (Node, error) {
	var n Node
	var nodeOccupied, poolOccupied int
	var poolCapacity *int
	var readyModels []byte
	err := row.Scan(&n.ID, &n.Name, &n.Kind, &n.Mode, &n.ModelRoute, &n.PoolID, pq.Array(&n.Capabilities),
		pq.Array(&n.ReadyModelIDs), &n.LastHeartbeatAt, &n.Capacity, pq.Array(&n.ProjectIDs),
		&n.Enabled, &n.draining, pq.Array(&n.WorkspaceIDs), &readyModels, &nodeOccupied, &poolCapacity, &poolOccupied)
	if err != nil {
		return n, missing(err)
	}
	if n.ModelRoute == routeNodeDirect {
		if err := json.Unmarshal(readyModels, &n.ReadyModels); err != nil {
			return n, err
		}
	}
	asUTC(n.LastHeartbeatAt)
	n.AvailableSlots = max(0, n.Capacity-nodeOccupied)
	if poolCapacity != nil {
		n.AvailableSlots = min(n.AvailableSlots, max(0, *poolCapacity-poolOccupied))
	}
	switch {
	case !n.Enabled || n.LastHeartbeatAt == nil || !n.LastHeartbeatAt.After(op.now.Add(-op.gateway.leaseTTL)):
		n.Status, n.AvailableSlots = "offline", 0
	case n.draining:
		n.Status, n.AvailableSlots = "draining", 0
	case n.AvailableSlots == 0:
		n.Status = "busy"
	default:
		n.Status = "online"
	}
	return n, nil
}

func (op *operation) node(id string) (Node, error) {
	return op.scanNode(op.row(nodeSelect+" WHERE n.id=$1", id))
}

func (op *operation) nodesForProject(id string) ([]Node, error) {
	rows, err := op.rows(nodeSelect+" WHERE $1=ANY(n.project_ids) ORDER BY n.id", id)
	if err != nil {
		return nil, err
	}
	return collect(rows, op.scanNode)
}

func listNodes(op *operation) (reply, error) {
	rows, err := op.rows(nodeSelect + " ORDER BY n.id")
	if err != nil {
		return reply{}, err
	}
	nodes, err := collect(rows, op.scanNode)
	return respond(200, map[string][]Node{"nodes": nodes}), err
}

func listAgents(op *operation) (reply, error) {
	id := op.request.URL.Query().Get("workspace_id")
	if !validID(id) {
		return reply{}, invalid("workspace_id is required")
	}
	p, err := op.workspace(id, false)
	if err != nil {
		return reply{}, err
	}
	nodes, err := op.nodesForProject(p.ID)
	if err != nil {
		return reply{}, err
	}
	occupied, err := op.projectOccupied(p.ID)
	if err != nil {
		return reply{}, err
	}
	models, err := op.schedulingModels(p)
	if err != nil {
		return reply{}, err
	}
	agents := []Agent{}
	for _, n := range nodes {
		if !slices.Contains(p.Policy.ResourcePools, n.PoolID) || !n.allowsWorkspace(id) {
			continue
		}
		a := n.Agent
		a.ModelRoute = ""
		a.Capabilities = intersection(a.Capabilities, p.Policy.Capabilities)
		a.ReadyModelIDs = []string{}
		if n.Status != "offline" {
			for _, id := range n.reportedModels(p.ID) {
				if models[id].readyOn(n.ModelRoute) {
					a.ReadyModelIDs = append(a.ReadyModelIDs, id)
				}
			}
		}
		a.AvailableSlots = min(a.AvailableSlots, max(0, p.Policy.MaxConcurrency-occupied))
		if a.Status == "online" && a.AvailableSlots == 0 {
			a.Status = "busy"
		}
		agents = append(agents, a)
	}
	return respond(200, map[string][]Agent{"agents": agents}), nil
}

type nodeForm struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Kind       string   `json:"kind"`
	Mode       string   `json:"mode"`
	PoolID     string   `json:"pool_id"`
	Capacity   int      `json:"capacity"`
	ProjectIDs []string `json:"project_ids"`
	Enabled    *bool    `json:"enabled"`
	modelRoute string
	workspaces []string
}

func (op *operation) nodeForm(create bool) (nodeForm, error) {
	var body struct {
		nodeForm
		ModelRoute   json.RawMessage `json:"model_route"`
		WorkspaceIDs json.RawMessage `json:"workspace_ids"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return nodeForm{}, err
	}
	n := body.nodeForm
	if !create {
		id := op.request.PathValue("node_id")
		if n.ID != "" && n.ID != id {
			return n, invalid("Node body id differs from path")
		}
		n.ID = id
	}
	if !validID(n.ID) || !validLabel(n.Name, 256) || !validID(n.PoolID) || n.Capacity < 1 ||
		n.Capacity > math.MaxInt32 || (n.Kind != "manager" && n.Kind != "worker") ||
		(n.Mode != "managed" && n.Mode != "self_managed") {
		return n, invalid("Invalid node id, name, pool, capacity, kind or mode")
	}
	n.modelRoute = routeNone
	if n.Mode == "managed" {
		n.modelRoute = routeGateway
	}
	if body.ModelRoute != nil {
		var route string
		if err := json.Unmarshal(body.ModelRoute, &route); err != nil ||
			!slices.Contains([]string{routeGateway, routeNodeDirect, routeNone, routeExternal}, route) {
			return n, invalid("Invalid model_route")
		}
		n.modelRoute = route
	}
	if body.WorkspaceIDs != nil {
		if err := json.Unmarshal(body.WorkspaceIDs, &n.workspaces); err != nil || n.workspaces == nil {
			return n, invalid("Invalid workspace_ids")
		}
	}
	if !create {
		current, err := op.node(n.ID)
		if err != nil {
			return n, err
		}
		if explicitNodeRoute(current.ModelRoute) {
			if n.Kind != current.Kind || n.Mode != current.Mode ||
				(body.ModelRoute != nil && n.modelRoute != current.ModelRoute) {
				return n, errState
			}
			n.modelRoute = current.ModelRoute
		} else if explicitNodeRoute(n.modelRoute) {
			return n, errState
		}
		if n.workspaces == nil {
			n.workspaces = current.WorkspaceIDs
		}
	}
	switch n.modelRoute {
	case routeGateway, routeNodeDirect:
		if n.Mode != "managed" || body.WorkspaceIDs != nil {
			return n, invalid("Managed routes require managed mode and no workspace_ids")
		}
	case routeNone:
		if n.Mode != "self_managed" || body.WorkspaceIDs != nil {
			return n, invalid("The none route requires self_managed mode and no workspace_ids")
		}
	case routeExternal:
		if n.Kind != "worker" || n.Mode != "self_managed" || n.Capacity != 1 ||
			len(n.ProjectIDs) != 1 || len(n.workspaces) == 0 {
			return n, invalid("External nodes require a self_managed worker with capacity one, one project and workspaces")
		}
	}
	var err error
	n.ProjectIDs, err = ids(n.ProjectIDs)
	if err != nil {
		return n, err
	}
	var found int
	if err := op.row("SELECT count(*) FROM gateway_projects WHERE id=ANY($1)", pq.Array(n.ProjectIDs)).
		Scan(&found); err != nil {
		return n, err
	}
	if found != len(n.ProjectIDs) {
		return n, errNotFound
	}
	n.workspaces, err = ids(n.workspaces)
	if err != nil {
		return n, err
	}
	if n.modelRoute == routeExternal {
		if err := op.row("SELECT count(*) FROM gateway_workspaces WHERE project_id=$1 AND id=ANY($2)",
			n.ProjectIDs[0], pq.Array(n.workspaces)).Scan(&found); err != nil {
			return n, err
		}
		if found != len(n.workspaces) {
			return n, invalid("External node workspaces must belong to its project")
		}
	}
	op.event.NodeID = n.ID
	return n, nil
}

func createNode(op *operation) (reply, error) {
	f, err := op.nodeForm(true)
	if err != nil {
		return reply{}, err
	}
	token, err := randomID("gw_node_")
	if err != nil {
		return reply{}, err
	}
	result, err := op.exec(`INSERT INTO gateway_nodes
		(id,name,kind,mode,pool_id,capacity,project_ids,token_hash,enabled,model_route,workspace_ids)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,COALESCE($9,true),$10,$11) ON CONFLICT (id) DO NOTHING`,
		f.ID, f.Name, f.Kind, f.Mode, f.PoolID, f.Capacity, pq.Array(f.ProjectIDs), tokenHash(token), f.Enabled,
		f.modelRoute, pq.Array(f.workspaces))
	if err != nil {
		return reply{}, err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return reply{}, errState
	}
	n, err := op.node(f.ID)
	return respond(201, struct {
		Node  Node   `json:"node"`
		Token string `json:"token"`
	}{n, token}), err
}

func updateNode(op *operation) (reply, error) {
	f, err := op.nodeForm(false)
	if err != nil {
		return reply{}, err
	}
	_, err = op.exec(`UPDATE gateway_nodes SET name=$2,kind=$3,mode=$4,pool_id=$5,capacity=$6,
		project_ids=$7,enabled=COALESCE($8,enabled),model_route=$9,workspace_ids=$10,
		ready_models=(SELECT COALESCE(jsonb_object_agg(key,value),'{}'::jsonb)
			FROM jsonb_each(ready_models) WHERE key=ANY($7))
		WHERE id=$1`,
		f.ID, f.Name, f.Kind, f.Mode, f.PoolID, f.Capacity, pq.Array(f.ProjectIDs), f.Enabled,
		f.modelRoute, pq.Array(f.workspaces))
	if err != nil {
		return reply{}, err
	}
	if err := op.expire(); err != nil {
		return reply{}, err
	}
	n, err := op.node(f.ID)
	return respond(200, n), err
}

func registerNode(op *operation) (reply, error) {
	var body struct {
		nodeReadiness
		Capabilities []string `json:"capabilities"`
		Kind         *string  `json:"kind"`
		ModelRoute   *string  `json:"model_route"`
		Draining     bool     `json:"draining"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	n, err := op.node(op.actor.nodeID)
	if err != nil {
		return reply{}, err
	}
	if (body.Kind != nil && *body.Kind != n.Kind) || (body.ModelRoute != nil && *body.ModelRoute != n.ModelRoute) ||
		(explicitNodeRoute(n.ModelRoute) && (body.Kind == nil || body.ModelRoute == nil)) {
		return reply{}, errState
	}
	capabilities, err := ids(body.Capabilities)
	if err != nil {
		return reply{}, err
	}
	modelIDs, models, err := n.parseReadiness(body.nodeReadiness)
	if err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_nodes SET capabilities=$2,ready_model_ids=COALESCE($3::text[],'{}'),
		draining=$4,heartbeat_at=$5,ready_models=COALESCE($6::jsonb,'{}') WHERE id=$1`,
		n.ID, pq.Array(capabilities), pq.Array(modelIDs), body.Draining, op.now, models); err != nil {
		return reply{}, err
	}
	if err := op.expire(); err != nil {
		return reply{}, err
	}
	return op.heartbeatReply()
}

func heartbeatNode(op *operation) (reply, error) {
	var body struct {
		nodeReadiness
		Draining *bool            `json:"draining"`
		Leases   []leaseReference `json:"leases"`
	}
	if err := decode(op.request, &body, true); err != nil {
		return reply{}, err
	}
	n, err := op.node(op.actor.nodeID)
	if err != nil {
		return reply{}, err
	}
	if n.LastHeartbeatAt == nil {
		return reply{}, errState
	}
	modelIDs, models, err := n.parseReadiness(body.nodeReadiness)
	if err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_nodes SET draining=COALESCE($2,draining),
		ready_model_ids=COALESCE($3,ready_model_ids),heartbeat_at=$4,ready_models=COALESCE($5,ready_models) WHERE id=$1`,
		n.ID, body.Draining, pq.Array(modelIDs), op.now, models); err != nil {
		return reply{}, err
	}
	for _, lease := range body.Leases {
		if !validID(lease.AttemptID) || lease.LeaseVersion <= 0 {
			return reply{}, invalid("Invalid heartbeat lease")
		}
		if _, err := op.exec(`UPDATE gateway_attempts a SET expires_at=$4
			FROM gateway_tasks t WHERE a.id=$1 AND a.node_id=$2 AND a.lease_version=$3
			AND a.reclaimed_at IS NULL AND t.attempt_id=a.id AND t.status='running'`,
			lease.AttemptID, op.actor.nodeID, lease.LeaseVersion, op.now.Add(op.gateway.leaseTTL)); err != nil {
			return reply{}, err
		}
	}
	return op.heartbeatReply()
}

type nodeReadiness struct {
	ReadyModelIDs json.RawMessage `json:"ready_model_ids"`
	ReadyModels   json.RawMessage `json:"ready_models"`
}

func (n Node) parseReadiness(report nodeReadiness) ([]string, *string, error) {
	var modelIDs []string
	if report.ReadyModelIDs != nil {
		if err := json.Unmarshal(report.ReadyModelIDs, &modelIDs); err != nil ||
			(explicitNodeRoute(n.ModelRoute) && (modelIDs == nil || len(modelIDs) > 0)) {
			return nil, nil, invalid("Invalid ready_model_ids for node route")
		}
		if modelIDs != nil {
			var err error
			modelIDs, err = ids(modelIDs)
			if err != nil {
				return nil, nil, err
			}
		}
	}
	if report.ReadyModels == nil {
		return modelIDs, nil, nil
	}
	var models map[string][]string
	if err := json.Unmarshal(report.ReadyModels, &models); err != nil || models == nil ||
		(n.ModelRoute != routeNodeDirect && !(n.ModelRoute == routeExternal && len(models) == 0)) {
		return nil, nil, invalid("Invalid ready_models for node route")
	}
	for project, reported := range models {
		if !slices.Contains(n.ProjectIDs, project) || reported == nil {
			return nil, nil, invalid("Ready models require a node project and a model ID array")
		}
		normalized, err := ids(reported)
		if err != nil {
			return nil, nil, err
		}
		models[project] = normalized
	}
	raw, err := json.Marshal(models)
	encoded := string(raw)
	return modelIDs, &encoded, err
}

func (op *operation) heartbeatReply() (reply, error) {
	n, err := op.node(op.actor.nodeID)
	if err != nil {
		return reply{}, err
	}
	rows, err := op.rows(taskSelect+` WHERE a.node_id=$1 AND a.reclaimed_at IS NULL
		AND t.status IN ('running','cancelling') ORDER BY t.queue_order`, n.ID)
	if err != nil {
		return reply{}, err
	}
	tasks, err := collect(rows, scanTask)
	if err != nil {
		return reply{}, err
	}
	assignments := make([]assignment, 0, len(tasks))
	for _, t := range tasks {
		assignments = append(assignments, t.assignment())
	}
	return respond(200, nodeHeartbeat{
		Agent: n.Agent, Assignments: assignments,
		HeartbeatIntervalSeconds: int64(op.gateway.heartbeat / time.Second),
		LeaseTTLSeconds:          int64(op.gateway.leaseTTL / time.Second),
	}), nil
}

func (t taskState) assignment() assignment {
	a := assignment{
		TaskID: t.ID, AttemptID: t.Attempt.ID, LeaseVersion: t.Attempt.LeaseVersion,
		ExpiresAt: t.Attempt.ExpiresAt, CancelRequested: t.Status == "cancelling", ReasonCode: t.ReasonCode,
	}
	if !a.CancelRequested {
		a.AssignmentWork = &AssignmentWork{
			ProjectID: t.ProjectID, WorkspaceID: t.WorkspaceID, UserID: t.UserID, Capability: t.Capability,
			Input: t.Input, Background: t.Background, Tools: t.Tools, PolicyVersion: t.PolicyVersion,
			ResumeInput: t.ResumeInput, PriorResultRef: t.PriorResultRef, ModelID: t.ModelID, ModelRequests: t.ModelRequests,
		}
		if explicitNodeRoute(t.AttemptModelRoute) {
			a.ModelRoute = t.AttemptModelRoute
		}
	}
	return a
}

func (n Node) eligible(p Project, t taskState) bool {
	return (n.Status == "online" || n.Status == "busy") &&
		slices.Contains(n.ProjectIDs, p.ID) && slices.Contains(p.Policy.ResourcePools, n.PoolID) &&
		slices.Contains(t.ResourcePools, n.PoolID) && slices.Contains(n.Capabilities, t.Capability) &&
		n.allowsWorkspace(t.WorkspaceID) && n.acceptsTaskModel(t.ModelID)
}

func explicitNodeRoute(route string) bool {
	return route == routeNodeDirect || route == routeExternal
}

func (n Node) allowsWorkspace(id string) bool {
	return n.ModelRoute != routeExternal || slices.Contains(n.WorkspaceIDs, id)
}

func (n Node) acceptsTaskModel(modelID string) bool {
	switch n.ModelRoute {
	case routeGateway:
		return true
	case routeNodeDirect:
		return modelID != ""
	default:
		return modelID == ""
	}
}

func (n Node) reportedModels(project string) []string {
	switch n.ModelRoute {
	case routeGateway:
		return n.ReadyModelIDs
	case routeNodeDirect:
		if n.ReadyModels != nil {
			return (*n.ReadyModels)[project]
		}
	}
	return nil
}

func (n Node) readyForModel(project, id string, model schedulingModel) bool {
	return model.readyOn(n.ModelRoute) && slices.Contains(n.reportedModels(project), id)
}

func claimTask(op *operation) (reply, error) {
	var body struct {
		RequestID string          `json:"request_id"`
		TaskID    json.RawMessage `json:"task_id"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if !validID(body.RequestID) {
		return reply{}, invalid("Invalid claim request_id")
	}
	var requestedTaskID string
	if len(body.TaskID) != 0 {
		if err := json.Unmarshal(body.TaskID, &requestedTaskID); err != nil || !validID(requestedTaskID) {
			return reply{}, invalid("Invalid claim task_id")
		}
	}
	nodeID := op.actor.nodeID
	if _, err := op.exec(`INSERT INTO gateway_claim_requests (node_id,request_id,requested_task_id) VALUES ($1,$2,$3)
		ON CONFLICT (node_id,request_id) DO NOTHING`, nodeID, body.RequestID, requestedTaskID); err != nil {
		return reply{}, err
	}
	var recordedTaskID, taskID, attemptID string
	if err := op.row(`SELECT r.requested_task_id,COALESCE(a.task_id,''),COALESCE(a.id,'')
		FROM gateway_claim_requests r LEFT JOIN gateway_attempts a ON a.node_id=r.node_id AND a.claim_id=r.request_id
		WHERE r.node_id=$1 AND r.request_id=$2`, nodeID, body.RequestID).
		Scan(&recordedTaskID, &taskID, &attemptID); err != nil {
		return reply{}, err
	}
	if recordedTaskID != requestedTaskID {
		return reply{}, errConflict
	}
	if attemptID != "" {
		t, err := op.task(taskID)
		if err != nil {
			return reply{}, err
		}
		op.setTaskScope(t)
		if t.Status != "running" || t.Attempt == nil || t.Attempt.ID != attemptID {
			return reply{}, errStale
		}
		return claimed(t), nil
	}
	node, err := op.node(nodeID)
	if err != nil {
		return reply{}, err
	}
	if node.Status == "online" {
		selectedID, modelVersion, err := op.nextClaimableTask(node, requestedTaskID)
		if err != nil {
			return reply{}, err
		}
		if selectedID != "" {
			t, err := op.task(selectedID)
			if err != nil {
				return reply{}, err
			}
			return op.assign(t, node, body.RequestID, modelVersion)
		}
	}
	op.event.Action = ""
	return respond(204, nil), nil
}

const claimCandidatePageSize = 64

type claimCandidate struct {
	id, projectID, modelID    string
	modelRequests, queueOrder int64
}

func scanClaimCandidate(row scanner) (claimCandidate, error) {
	var c claimCandidate
	err := row.Scan(&c.id, &c.projectID, &c.modelID, &c.modelRequests, &c.queueOrder)
	return c, err
}

func (op *operation) nextClaimableTask(node Node, requestedTaskID string) (string, int64, error) {
	// The transaction's scheduling lock keeps these values valid across pages.
	projects := make(map[string]Project)
	projectOccupancy := make(map[string]int)
	projectModels := make(map[string]map[string]schedulingModel)
	after := claimCandidate{queueOrder: math.MinInt64}
	for {
		rows, err := op.rows(`SELECT t.id,t.project_id,t.model_id,t.model_requests,t.queue_order
			FROM gateway_tasks t
			JOIN gateway_policy_versions v ON v.project_id=t.project_id AND v.version=t.policy_version
			WHERE t.status='queued' AND t.project_id=ANY($1) AND t.capability=ANY($2)
			AND ($3='' OR t.id=$3) AND v.policy->'resource_pools' ? $4
			AND ($8 OR t.workspace_id=ANY($9))
			AND (t.queue_order,t.id)>($5,$6) ORDER BY t.queue_order,t.id LIMIT $7`,
			pq.Array(node.ProjectIDs), pq.Array(node.Capabilities), requestedTaskID, node.PoolID,
			after.queueOrder, after.id, claimCandidatePageSize, node.ModelRoute != routeExternal, pq.Array(node.WorkspaceIDs))
		if err != nil {
			return "", 0, err
		}
		candidates, err := collect(rows, scanClaimCandidate)
		if err != nil {
			return "", 0, err
		}
		for _, c := range candidates {
			if !node.acceptsTaskModel(c.modelID) {
				continue
			}
			p, ok := projects[c.projectID]
			if !ok {
				p, err = op.project(c.projectID)
				if err != nil {
					return "", 0, err
				}
				projects[c.projectID] = p
			}
			if !slices.Contains(p.Policy.ResourcePools, node.PoolID) || !budgetFits(p, c.modelRequests) {
				continue
			}
			occupied, ok := projectOccupancy[p.ID]
			if !ok {
				occupied, err = op.projectOccupied(p.ID)
				if err != nil {
					return "", 0, err
				}
				projectOccupancy[p.ID] = occupied
			}
			if occupied >= p.Policy.MaxConcurrency {
				continue
			}
			if c.modelID == "" {
				return c.id, 0, nil
			}
			models, ok := projectModels[p.ID]
			if !ok {
				models, err = op.schedulingModels(p)
				if err != nil {
					return "", 0, err
				}
				projectModels[p.ID] = models
			}
			model := models[c.modelID]
			if node.readyForModel(p.ID, c.modelID, model) {
				return c.id, model.version, nil
			}
		}
		if len(candidates) < claimCandidatePageSize {
			return "", 0, nil
		}
		after = candidates[len(candidates)-1]
	}
}

func claimed(t taskState) reply {
	return respond(200, map[string]assignment{"assignment": t.assignment()})
}

func (op *operation) assign(t taskState, node Node, claimID string, modelVersion int64) (reply, error) {
	id, err := randomID("attempt-")
	if err != nil {
		return reply{}, err
	}
	version := int64(1)
	if t.Attempt != nil {
		version = t.Attempt.LeaseVersion + 1
	}
	expiry := op.now.Add(op.gateway.leaseTTL)
	if _, err := op.exec(`INSERT INTO gateway_attempts
		(id,task_id,node_id,pool_id,claim_id,lease_version,expires_at,model_version,model_reserved,model_route)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, id, t.ID, node.ID, node.PoolID, claimID, version,
		expiry, modelVersion, t.ModelRequests, node.ModelRoute); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_projects SET model_reserved=model_reserved+$2 WHERE id=$1`,
		t.ProjectID, t.ModelRequests); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_tasks SET status='running',reason_code='',attempt_id=$2,updated_at=$3 WHERE id=$1`,
		t.ID, id, op.now); err != nil {
		return reply{}, err
	}
	t.Status, t.ReasonCode, t.UpdatedAt = "running", "", op.now
	t.Attempt = &AttemptLease{ID: id, NodeID: node.ID, LeaseVersion: version, ExpiresAt: expiry}
	t.AttemptModelRoute = node.ModelRoute
	op.setTaskScope(t)
	return claimed(t), nil
}

func scanAttempt(row scanner) (attemptState, error) {
	var a attemptState
	var finishReply []byte
	err := row.Scan(&a.ID, &a.NodeID, &a.TaskID, &a.LeaseVersion, &a.ExpiresAt, &a.ModelVersion,
		&a.Reserved, &a.Used, &a.ReclaimedAt, &a.FinishHash, &finishReply, &a.ModelRoute)
	asUTC(&a.ExpiresAt)
	a.FinishReply = finishReply
	return a, missing(err)
}

const attemptSelect = `SELECT id,node_id,task_id,lease_version,expires_at,model_version,model_reserved,
	model_used,reclaimed_at,finish_hash,finish_response,model_route FROM gateway_attempts`

func (op *operation) ownedAttempt(version int64) (attemptState, taskState, error) {
	a, err := scanAttempt(op.row(attemptSelect+" WHERE id=$1 AND node_id=$2",
		op.request.PathValue("attempt_id"), op.actor.nodeID))
	if err != nil {
		return a, taskState{}, err
	}
	t, err := op.task(a.TaskID)
	if err != nil {
		return a, t, err
	}
	op.setTaskScope(t)
	op.event.AttemptID, op.event.NodeID = a.ID, a.NodeID
	if version != a.LeaseVersion {
		return a, t, errStale
	}
	return a, t, nil
}

func (op *operation) runningAttempt(a attemptState, t taskState) error {
	if a.ReclaimedAt != nil || t.Attempt == nil || t.Attempt.ID != a.ID {
		return errStale
	}
	if t.Status == "cancelling" && t.ReasonCode == "policy_revoked" {
		return errPolicy
	}
	if t.Status != "running" || !a.ExpiresAt.After(op.now) {
		return errStale
	}
	return nil
}

func finishAttempt(op *operation) (reply, error) {
	var body struct {
		Version   int64  `json:"lease_version"`
		Status    string `json:"status"`
		Reclaimed bool   `json:"reclaimed"`
		ResultRef string `json:"result_ref"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.Version <= 0 || !body.Reclaimed || (body.ResultRef != "" && !resultRef.MatchString(body.ResultRef)) {
		return reply{}, invalid("Invalid lease version, result reference or reclamation confirmation")
	}
	switch body.Status {
	case "succeeded", "failed", "waiting_input", "cancelled":
	default:
		return reply{}, invalid("Invalid completion status")
	}
	a, t, err := op.ownedAttempt(body.Version)
	if err != nil {
		return reply{}, err
	}
	hash := jsonHash(body)
	if a.ReclaimedAt != nil {
		if bytes.Equal(hash, a.FinishHash) {
			op.event.Action = ""
			return respond(200, a.FinishReply), nil
		}
		return reply{}, errStale
	}
	if t.Attempt == nil || t.Attempt.ID != a.ID {
		return reply{}, errStale
	}
	if t.Status == "cancelling" {
		if body.Status != "cancelled" {
			return reply{}, errStale
		}
	} else if err := op.runningAttempt(a, t); err != nil {
		return reply{}, err
	}
	switch body.Status {
	case "cancelled":
		if t.ReasonCode == "" {
			t.ReasonCode = "cancelled"
		}
		body.ResultRef = ""
	case "waiting_input":
		t.ReasonCode = "input_required"
	case "failed":
		t.ReasonCode = "execution_failed"
	}
	t.Status, t.ResultRef, t.UpdatedAt = body.Status, body.ResultRef, op.now
	data, _ := json.Marshal(t.Task)
	if err := op.reclaimModelCalls(a, t); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_attempts SET reclaimed_at=$2,finish_hash=$3,finish_response=$4 WHERE id=$1`,
		a.ID, op.now, hash, data); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_projects SET model_reserved=model_reserved-$2,model_used=model_used+$3 WHERE id=$1`,
		t.ProjectID, a.Reserved, a.Used); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_tasks SET status=$2,reason_code=$3,result_ref=$4,updated_at=$5 WHERE id=$1`,
		t.ID, t.Status, t.ReasonCode, t.ResultRef, t.UpdatedAt); err != nil {
		return reply{}, err
	}
	op.event.Outcome = t.Status
	return respond(200, t.Task), nil
}
