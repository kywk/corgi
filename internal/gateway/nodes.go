package gateway

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/internal/modelmeter"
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

	AgentResourceCapabilities *agentresources.Capabilities `json:"agent_resource_capabilities,omitempty"`
	// Set for external managers and for external workers that declared a pool.
	WorkerPools []AgentWorkerPool `json:"worker_pools,omitempty"`
}

// NodeProject is one Project a node may serve, always with its Workspace.
type NodeProject struct {
	WorkspaceID string `json:"workspace_id"`
	ProjectID   string `json:"project_id"`
}

// ProjectReadyModels lists the model IDs a node-direct node reported for one Project.
type ProjectReadyModels struct {
	NodeProject
	ModelIDs []string `json:"model_ids"`
}

type Node struct {
	Agent
	Capacity    int                   `json:"capacity"`
	Projects    []NodeProject         `json:"projects"`
	Enabled     bool                  `json:"enabled"`
	ReadyModels *[]ProjectReadyModels `json:"ready_models,omitempty"`
	// Session projection (node-sessions-v1 "管理端節點投影").
	ConnectionState string     `json:"connection_state"`
	Transport       *string    `json:"transport"`
	LastSeenAt      *time.Time `json:"last_seen_at"`
	SessionEpoch    *int64     `json:"session_epoch"`
	// Effective pools of an external node, declared or inferred.
	WorkerPools     []WorkerPoolStatus `json:"worker_pools,omitempty"`
	poolsDeclared   bool
	draining        bool
	modelAccounting bool
}

type assignment struct {
	TaskID           string    `json:"task_id"`
	AttemptID        string    `json:"attempt_id"`
	LeaseVersion     int64     `json:"lease_version"`
	ExpiresAt        time.Time `json:"expires_at"`
	CancelRequested  bool      `json:"cancel_requested"`
	ReasonCode       string    `json:"reason_code,omitempty"`
	WorkerPool       *string   `json:"worker_pool,omitempty"`
	WorkerSlot       *int      `json:"worker_slot,omitempty"`
	WorkerProviderID *string   `json:"worker_provider_id,omitempty"`
	WorkerModel      *string   `json:"worker_model,omitempty"`
	*AssignmentWork
}

type AssignmentWork struct {
	ConsumerTools      json.RawMessage `json:"consumer_tools,omitempty"`
	OutputRequired     bool            `json:"output_required,omitempty"`
	ProjectID          string          `json:"project_id"`
	WorkspaceID        string          `json:"workspace_id"`
	UserID             string          `json:"user_id"`
	AgentID            string          `json:"agent_id,omitempty"`
	Capability         string          `json:"capability"`
	Input              json.RawMessage `json:"input"`
	Background         string          `json:"background"`
	Tools              []string        `json:"tools"`
	PolicyVersion      int64           `json:"policy_version"`
	ResumeInput        json.RawMessage `json:"resume_input,omitempty"`
	PriorResultRef     string          `json:"prior_result_ref,omitempty"`
	ModelID            string          `json:"model_id,omitempty"`
	ModelRequests      int64           `json:"model_requests,omitempty"`
	ModelRoute         string          `json:"model_route,omitempty"`
	Harness            string          `json:"harness,omitempty"`
	DomainInstructions string          `json:"domain_instructions,omitempty"`
	Skills             []string        `json:"skills,omitempty"`

	PolicyAgentResources *agentresources.PolicyManifest `json:"agent_resources,omitempty"`
}

type nodeHeartbeat struct {
	Agent                    Agent        `json:"agent"`
	Assignments              []assignment `json:"assignments"`
	HeartbeatIntervalSeconds int64        `json:"heartbeat_interval_seconds"`
	LeaseTTLSeconds          int64        `json:"lease_ttl_seconds"`
	ModelCallTimeoutSeconds  int64        `json:"model_call_timeout_seconds"`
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

	resourceManifestSHA256       *string
	resourcePolicySnapshotDigest *string
	resourceLoadReceipt          []byte
}

func (g *Gateway) nodeRoutes() {
	g.route("GET /v1/admin/nodes", workbenchPlatformPolicyWrite, "", listNodes)
	g.route("GET /v1/admin/nodes/availability", workbenchSettingsRead, "", listOperationsNodes)
	g.route("POST /v1/admin/nodes", workbenchPlatformPolicyWrite, "node.create", createNode)
	g.route("PUT /v1/admin/nodes/{node_id}", workbenchPlatformPolicyWrite, "node.update", updateNode)
	g.route("GET /v1/admin/nodes/{node_id}/credentials", workbenchPlatformPolicyWrite, "", listNodeCredentials)
	g.route("POST /v1/admin/nodes/{node_id}/credentials", workbenchPlatformPolicyWrite, "credential.issue", issueNodeCredential)
	g.route("POST /v1/admin/nodes/{node_id}/credentials/{credential_id}/rotate", workbenchPlatformPolicyWrite, "credential.rotate", rotateNodeCredential)
	g.route("DELETE /v1/admin/nodes/{node_id}/credentials/{credential_id}", workbenchPlatformPolicyWrite, "credential.revoke", revokeNodeCredential)
	g.route("POST /v1/nodes/{node_id}/register", gateNode, "node.register", registerNode)
	g.route("POST /v1/nodes/{node_id}/claim", gateNode, "attempt.claim", claimTask)
	g.nodeSessionRoutes()
	g.route("POST /v1/nodes/{node_id}/attempts/{attempt_id}/finish", gateNode, "attempt.finish", finishAttempt)
	g.route("POST /v1/nodes/{node_id}/attempts/{attempt_id}/agent-resources/loaded", gateNode, "attempt.agent_resources.loaded", reportAgentResourcesLoaded)
	g.route("POST /v1/nodes/{node_id}/attempts/{attempt_id}/tool-grants", gateNode, "tool.grant", grantTool)
	g.route("POST /v1/nodes/{node_id}/attempts/{attempt_id}/model/reserve", gateNode, "model.reserve", reserveModelCall)
	g.route("POST /v1/nodes/{node_id}/attempts/{attempt_id}/model/start", gateNode, "model.start", startModelCall)
	g.route("POST /v1/nodes/{node_id}/attempts/{attempt_id}/model/settle", gateNode, "model.settle", settleModelCall)
}

const nodeSelect = `SELECT n.id,n.name,n.kind,n.mode,n.model_route,n.pool_id,n.capabilities,n.ready_model_ids,n.heartbeat_at,
	n.capacity,(SELECT COALESCE(jsonb_agg(jsonb_build_object('workspace_id',np.workspace_id,'project_id',np.project_id)
		ORDER BY np.workspace_id,np.project_id),'[]'::jsonb) FROM gateway_node_projects np WHERE np.node_id=n.id),n.enabled,n.draining,n.ready_models,n.model_accounting,n.agent_resource_capabilities,
	(SELECT count(*) FROM gateway_attempts WHERE node_id=n.id AND reclaimed_at IS NULL) +
	(SELECT count(*) FROM gateway_resource_leases WHERE node_id=n.id AND status IN ('active','cancelling')),
	p.capacity, COALESCE(o.occupied_slots,0), ns.transport, ns.last_seen_at, ns.epoch, ns.closed_at,
	n.worker_pools, ` + workerBusyColumn + `
	FROM gateway_nodes n
	LEFT JOIN gateway_node_sessions ns ON ns.node_id=n.id
	LEFT JOIN gateway_resource_pools p ON p.pool_id=n.pool_id
	LEFT JOIN gateway_pool_occupancy o ON o.pool_id=p.pool_id`

func (op *operation) scanNode(row scanner) (Node, error) {
	var n Node
	var nodeOccupied, poolOccupied int
	var poolCapacity *int
	var sessionLastSeen, sessionClosed *time.Time
	var projects, readyModels, resourceCapabilities, declaredPools, busyPools []byte
	err := row.Scan(&n.ID, &n.Name, &n.Kind, &n.Mode, &n.ModelRoute, &n.PoolID, pq.Array(&n.Capabilities),
		pq.Array(&n.ReadyModelIDs), &n.LastHeartbeatAt, &n.Capacity, &projects,
		&n.Enabled, &n.draining, &readyModels, &n.modelAccounting, &resourceCapabilities,
		&nodeOccupied, &poolCapacity, &poolOccupied, &n.Transport, &sessionLastSeen, &n.SessionEpoch, &sessionClosed,
		&declaredPools, &busyPools)
	if err != nil {
		return n, missing(err)
	}
	session := projectSession(op.now, op.gateway.leaseTTL, n.Transport, sessionLastSeen, n.SessionEpoch, sessionClosed)
	n.ConnectionState, n.Transport, n.LastSeenAt, n.SessionEpoch = session.ConnectionState, session.Transport, session.LastSeenAt, session.SessionEpoch
	if err := json.Unmarshal(projects, &n.Projects); err != nil {
		return n, err
	}
	if n.ModelRoute == routeNodeDirect {
		if err := json.Unmarshal(readyModels, &n.ReadyModels); err != nil {
			return n, err
		}
	}
	if resourceCapabilities != nil {
		if err := json.Unmarshal(resourceCapabilities, &n.AgentResourceCapabilities); err != nil {
			return n, err
		}
	}
	asUTC(n.LastHeartbeatAt)
	n.AvailableSlots = max(0, n.Capacity-nodeOccupied)
	if poolCapacity != nil {
		n.AvailableSlots = min(n.AvailableSlots, max(0, *poolCapacity-poolOccupied))
	}
	if n.ModelRoute == routeExternal {
		if n.WorkerPools, err = workerPoolStatuses(n.Capacity, declaredPools, busyPools); err != nil {
			return n, err
		}
		n.poolsDeclared = declaredPools != nil
		if n.poolsDeclared {
			n.AvailableSlots = n.freeWorkerSlots(ProviderModelRef{})
		}
		if n.poolsDeclared || n.Kind == "manager" {
			for _, p := range n.WorkerPools {
				n.Agent.WorkerPools = append(n.Agent.WorkerPools, AgentWorkerPool{
					PoolID: p.PoolID, ProviderID: p.ProviderID, Model: p.Model, Capacity: p.Capacity, Busy: p.Busy,
				})
			}
		}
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

func (op *operation) nodesForProject(workspaceID, projectID string) ([]Node, error) {
	rows, err := op.rows(nodeSelect+` WHERE EXISTS (SELECT 1 FROM gateway_node_projects np
		WHERE np.node_id=n.id AND np.workspace_id=$1 AND np.project_id=$2) ORDER BY n.id`, workspaceID, projectID)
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

type nodeForm struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	Kind       string         `json:"kind"`
	Mode       string         `json:"mode"`
	PoolID     string         `json:"pool_id"`
	Capacity   int            `json:"capacity"`
	Projects   *[]NodeProject `json:"projects"`
	Enabled    *bool          `json:"enabled"`
	ExpiresAt  *time.Time     `json:"expires_at"`
	modelRoute string
	projects   []NodeProject
}

func (op *operation) nodeForm(create bool) (nodeForm, error) {
	var body struct {
		nodeForm
		ModelRoute json.RawMessage `json:"model_route"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return nodeForm{}, err
	}
	n := body.nodeForm
	if !create {
		if n.ExpiresAt != nil {
			return n, invalid("Set expires_at when issuing a node credential")
		}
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
	if n.Projects != nil {
		n.projects = *n.Projects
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
		if n.Projects == nil {
			n.projects = current.Projects
		}
	}
	switch n.modelRoute {
	case routeGateway, routeNodeDirect:
		if n.Mode != "managed" {
			return n, invalid("Managed routes require managed mode")
		}
	case routeNone:
		if n.Mode != "self_managed" {
			return n, invalid("The none route requires self_managed mode")
		}
	case routeExternal:
		capacityLimit := 1
		if n.Kind == "manager" {
			capacityLimit = maxExternalNodeCapacity
		}
		if n.Mode != "self_managed" || n.Capacity > capacityLimit ||
			len(n.projects) != 1 {
			return n, invalid("External nodes require self_managed mode, exactly one project and capacity one for a worker or at most 64 for a manager")
		}
	}
	slices.SortFunc(n.projects, func(a, b NodeProject) int {
		return cmp.Or(strings.Compare(a.WorkspaceID, b.WorkspaceID), strings.Compare(a.ProjectID, b.ProjectID))
	})
	for i, p := range n.projects {
		if !validID(p.WorkspaceID) || !validID(p.ProjectID) || i > 0 && p == n.projects[i-1] {
			return n, invalid("Node projects require unique workspace_id and project_id pairs")
		}
	}
	var found int
	workspaces, projects := make([]string, len(n.projects)), make([]string, len(n.projects))
	for i, p := range n.projects {
		workspaces[i], projects[i] = p.WorkspaceID, p.ProjectID
	}
	if err := op.row(`SELECT count(*) FROM gateway_projects p JOIN unnest($1::text[],$2::text[]) AS t(workspace_id,id)
		ON p.workspace_id=t.workspace_id AND p.id=t.id`, pq.Array(workspaces), pq.Array(projects)).Scan(&found); err != nil {
		return n, err
	}
	if found != len(n.projects) {
		return n, errNotFound
	}
	op.event.NodeID = n.ID
	return n, nil
}

func createNode(op *operation) (reply, error) {
	f, err := op.nodeForm(true)
	if err != nil {
		return reply{}, err
	}
	expires, err := credentialExpiry(op.now, f.ExpiresAt)
	if err != nil {
		return reply{}, err
	}
	token, err := randomID("gw_node_")
	if err != nil {
		return reply{}, err
	}
	result, err := op.exec(`INSERT INTO gateway_nodes
		(id,name,kind,mode,pool_id,capacity,token_hash,enabled,model_route)
		VALUES ($1,$2,$3,$4,$5,$6,$7,COALESCE($8,true),$9) ON CONFLICT (id) DO NOTHING`,
		f.ID, f.Name, f.Kind, f.Mode, f.PoolID, f.Capacity, tokenHash(token), f.Enabled, f.modelRoute)
	if err != nil {
		return reply{}, err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return reply{}, errState
	}
	if err := op.replaceNodeProjects(f.ID, f.projects); err != nil {
		return reply{}, err
	}
	// The insert trigger creates the node's initial credential row.
	credential, err := scanNodeCredential(op.row(`UPDATE gateway_node_credentials SET issued_at=$3,expires_at=$4
		WHERE node_id=$1 AND token_hash=$2 RETURNING `+nodeCredentialFields, f.ID, tokenHash(token), op.now, expires))
	if err != nil {
		return reply{}, err
	}
	op.event.CredentialID = credential.ID
	n, err := op.node(f.ID)
	return respond(201, struct {
		Node       Node           `json:"node"`
		Token      string         `json:"token"`
		Credential NodeCredential `json:"credential"`
	}{n, token, credential}), err
}

func updateNode(op *operation) (reply, error) {
	f, err := op.nodeForm(false)
	if err != nil {
		return reply{}, err
	}
	if err := op.replaceNodeProjects(f.ID, f.projects); err != nil {
		return reply{}, err
	}
	_, err = op.exec(`UPDATE gateway_nodes SET name=$2,kind=$3,mode=$4,pool_id=$5,capacity=$6,
		enabled=COALESCE($7,enabled),model_route=$8,
		ready_models=(SELECT COALESCE(jsonb_agg(r),'[]'::jsonb) FROM jsonb_array_elements(ready_models) r
			WHERE EXISTS (SELECT 1 FROM gateway_node_projects np WHERE np.node_id=$1
				AND np.workspace_id=r->>'workspace_id' AND np.project_id=r->>'project_id'))
		WHERE id=$1`,
		f.ID, f.Name, f.Kind, f.Mode, f.PoolID, f.Capacity, f.Enabled, f.modelRoute)
	if err != nil {
		return reply{}, err
	}
	if err := op.expire(); err != nil {
		return reply{}, err
	}
	// Enabling, scope and capacity changes reach a connected node at once.
	if err := op.notifyNode(f.ID, WakePolicy); err != nil {
		return reply{}, err
	}
	n, err := op.node(f.ID)
	return respond(200, n), err
}

// replaceNodeProjects makes the node's authorized Projects exactly the given list.
func (op *operation) replaceNodeProjects(nodeID string, projects []NodeProject) error {
	workspaces, ids := make([]string, len(projects)), make([]string, len(projects))
	for i, p := range projects {
		workspaces[i], ids[i] = p.WorkspaceID, p.ProjectID
	}
	if _, err := op.exec(`DELETE FROM gateway_node_projects WHERE node_id=$1`, nodeID); err != nil {
		return err
	}
	_, err := op.exec(`INSERT INTO gateway_node_projects (node_id,workspace_id,project_id)
		SELECT $1,workspace_id,project_id FROM unnest($2::text[],$3::text[]) AS t(workspace_id,project_id)`,
		nodeID, pq.Array(workspaces), pq.Array(ids))
	return err
}

func registerNode(op *operation) (reply, error) {
	var body struct {
		nodeReadiness
		Capabilities []string `json:"capabilities"`
		Kind         *string  `json:"kind"`
		ModelRoute   *string  `json:"model_route"`
		Draining     bool     `json:"draining"`

		WorkerPools *[]workerPool `json:"worker_pools"`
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
	resourceCaps, resourceReport, err := parseNodeAgentResourceCapabilities(body.AgentResourceCapabilities)
	if err != nil {
		return reply{}, err
	}
	if err := op.validateAgentResourcePackageCapabilities(n, resourceCaps); err != nil {
		return reply{}, err
	}
	pools, err := op.parseWorkerPools(n, body.WorkerPools)
	if err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_nodes SET capabilities=$2,ready_model_ids=COALESCE($3::text[],'{}'),
		draining=$4,heartbeat_at=$5,ready_models=COALESCE($6::jsonb,'[]'),model_accounting=$7,
		agent_resource_capabilities=NULLIF($8::jsonb,'null'::jsonb),worker_pools=$9::jsonb WHERE id=$1`,
		n.ID, pq.Array(capabilities), pq.Array(modelIDs), body.Draining, op.now, models,
		op.request.Header.Get(modelmeter.AccountingHeader) == "1", resourceReport, pools); err != nil {
		return reply{}, err
	}
	if err := op.expire(); err != nil {
		return reply{}, err
	}
	return op.heartbeatReply()
}

func applyNodeHeartbeat(op *operation) (reply, error) {
	var body struct {
		nodeReadiness
		Draining *bool            `json:"draining"`
		Leases   []leaseReference `json:"leases"`

		WorkerPools *[]workerPool `json:"worker_pools"`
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
	resourceCaps, resourceReport, err := parseNodeAgentResourceCapabilities(body.AgentResourceCapabilities)
	if err != nil {
		return reply{}, err
	}
	if err := op.validateAgentResourcePackageCapabilities(n, resourceCaps); err != nil {
		return reply{}, err
	}
	pools, err := op.parseWorkerPools(n, body.WorkerPools)
	if err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_nodes SET draining=COALESCE($2,draining),
		ready_model_ids=COALESCE($3,ready_model_ids),heartbeat_at=$4,ready_models=COALESCE($5,ready_models),model_accounting=model_accounting OR $6,
		agent_resource_capabilities=CASE WHEN $7::jsonb IS NULL THEN agent_resource_capabilities ELSE NULLIF($7::jsonb,'null'::jsonb) END,
		worker_pools=CASE WHEN $8 THEN $9::jsonb ELSE worker_pools END
		WHERE id=$1`,
		n.ID, body.Draining, pq.Array(modelIDs), op.now, models,
		op.request.Header.Get(modelmeter.AccountingHeader) == "1", resourceReport,
		body.WorkerPools != nil, pools); err != nil {
		return reply{}, err
	}
	if resourceReport != nil {
		if err := op.expire(); err != nil {
			return reply{}, err
		}
	}
	for _, lease := range body.Leases {
		if !validID(lease.AttemptID) || lease.LeaseVersion <= 0 {
			return reply{}, invalid("Invalid heartbeat lease")
		}
		if _, err := op.exec(`UPDATE gateway_attempts a SET expires_at=$4
			FROM gateway_tasks t WHERE a.id=$1 AND a.node_id=$2 AND a.lease_version=$3
			AND a.reclaimed_at IS NULL AND t.attempt_id=a.id AND t.status='running'
			AND EXISTS (SELECT FROM gateway_task_bindings(t.id) eb WHERE eb.agent_id=t.agent_id)`,
			lease.AttemptID, op.actor.nodeID, lease.LeaseVersion, op.now.Add(op.gateway.leaseTTL)); err != nil {
			return reply{}, err
		}
	}
	return op.heartbeatReply()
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
		if t.Status == "running" {
			err := op.checkWorkbenchLease(t, t.attemptModelVersion)
			if workbenchCandidateDenied(err) {
				if op.lockFree {
					return reply{}, errNeedsLock
				}
				if err := op.stopWorkbenchLease(t); err != nil {
					return reply{}, err
				}
				t.Status, t.ReasonCode = "cancelling", "policy_revoked"
			} else if err != nil {
				return reply{}, err
			}
		}
		a, err := op.assignment(t, n)
		if err != nil {
			return reply{}, err
		}
		assignments = append(assignments, a)
	}
	out := respond(200, nodeHeartbeat{
		Agent: n.Agent, Assignments: assignments,
		HeartbeatIntervalSeconds: int64(op.gateway.heartbeat / time.Second),
		LeaseTTLSeconds:          int64(op.gateway.leaseTTL / time.Second),
		ModelCallTimeoutSeconds:  int64(op.gateway.callTimeout() / time.Second),
	})
	return out, nil
}

func (op *operation) assignment(t taskState, node Node) (assignment, error) {
	a := assignment{
		TaskID: t.ID, AttemptID: t.Attempt.ID, LeaseVersion: t.Attempt.LeaseVersion,
		ExpiresAt: t.Attempt.ExpiresAt, CancelRequested: t.Status == "cancelling", ReasonCode: t.ReasonCode,
	}
	if node.ModelRoute == routeExternal {
		w, err := op.attemptWorker(a.AttemptID)
		if err != nil {
			return assignment{}, err
		}
		a.WorkerPool, a.WorkerSlot = w.WorkerPool, w.WorkerSlot
		a.WorkerProviderID, a.WorkerModel = w.WorkerProviderID, w.WorkerModel
	}
	if a.CancelRequested {
		return a, nil
	}
	if err := op.checkTaskResourcePolicy(t); err != nil {
		return assignment{}, err
	}
	if t.resourceSchedulingRequirements().blocker(op.gateway, node, t.ProjectID, t.WorkspaceID) != "" {
		return assignment{}, errStale
	}
	a.AssignmentWork = &AssignmentWork{
		OutputRequired: t.outputRequired,
		ProjectID:      t.ProjectID, WorkspaceID: t.WorkspaceID, UserID: t.UserID, AgentID: t.AgentID, Capability: t.Capability,
		Input: t.Input, Background: t.Background, Tools: t.Tools, PolicyVersion: t.PolicyVersion,
		ResumeInput: t.ResumeInput, PriorResultRef: t.PriorResultRef, ModelID: t.ModelID, ModelRequests: t.ModelRequests,
	}
	if t.outputRequired {
		var tools []byte
		if err := op.row("SELECT authorization_snapshot->'consumerTools' FROM gateway_task_binding_pins WHERE task_id=$1", t.ID).Scan(&tools); err != nil && err != sql.ErrNoRows {
			return assignment{}, err
		}
		a.ConsumerTools = tools
	}
	if snapshot := t.AgentSnapshot; snapshot != nil {
		a.ModelRoute = snapshot.ModelRoute
		a.Skills = snapshot.Skills
		if t.resourcePolicy == nil {
			return assignment{}, errStale
		}
		resources, err := op.bindAttemptAgentResourceAssets(*t.Attempt, snapshot.Resources)
		if err != nil {
			return assignment{}, err
		}
		manifest, err := t.resourcePolicy.WorkerManifest(resources)
		if err != nil {
			return assignment{}, err
		}
		if t.attemptResourceManifestSHA256 == nil || manifest.ManifestSHA256 != *t.attemptResourceManifestSHA256 ||
			!slices.Equal(t.Tools, manifest.ToolAllowlist) {
			return assignment{}, errStale
		}
		a.PolicyAgentResources = &manifest
	} else if explicitNodeRoute(t.AttemptModelRoute) {
		a.ModelRoute = t.AttemptModelRoute
	}
	return a, nil
}

func (t taskState) externalWorkerModel() ProviderModelRef {
	if len(t.externalModels) == 0 {
		return ProviderModelRef{}
	}
	return ProviderModelRef{ProviderID: t.AgentSnapshot.ProviderID, ModelID: t.externalModels[0]}
}

func (n Node) eligible(p Project, t taskState) bool {
	return (n.Status == "online" || n.Status == "busy") &&
		n.allows(t.WorkspaceID, p.ID) && slices.Contains(p.Policy.ResourcePools, n.PoolID) &&
		slices.Contains(t.ResourcePools, n.PoolID) && slices.Contains(n.Capabilities, t.Capability) &&
		n.acceptsTaskModel(t.ModelID) &&
		(t.ModelRoute == "" || t.ModelRoute == n.ModelRoute) && n.declaresModel(t.externalWorkerModel())
}

// allows reports whether the node is authorized for the Project in its Workspace.
func (n Node) allows(workspaceID, projectID string) bool {
	return slices.Contains(n.Projects, NodeProject{WorkspaceID: workspaceID, ProjectID: projectID})
}

func claimTask(op *operation) (reply, error) {
	var body struct {
		RequestID string          `json:"request_id"`
		TaskID    json.RawMessage `json:"task_id"`

		WorkerPool *string `json:"worker_pool"`
		WorkerSlot *int    `json:"worker_slot"`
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
	if (body.WorkerPool == nil) != (body.WorkerSlot == nil) {
		return reply{}, invalid("worker_pool and worker_slot must be given together")
	}
	if body.WorkerPool != nil && (!validID(*body.WorkerPool) || *body.WorkerSlot < 0 || *body.WorkerSlot >= maxWorkerPoolCapacity) {
		return reply{}, invalid("Invalid worker_pool or worker_slot")
	}
	nodeID := op.actor.nodeID
	if _, err := op.exec(`INSERT INTO gateway_claim_requests
		(node_id,request_id,requested_task_id,requested_worker_pool,requested_worker_slot) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (node_id,request_id) DO NOTHING`,
		nodeID, body.RequestID, requestedTaskID, body.WorkerPool, body.WorkerSlot); err != nil {
		return reply{}, err
	}
	var recordedTaskID, taskID, attemptID string
	var reclaimed, sameSlot bool
	if err := op.row(`SELECT r.requested_task_id,COALESCE(a.task_id,''),COALESCE(a.id,''),a.reclaimed_at IS NOT NULL,
		r.requested_worker_pool IS NOT DISTINCT FROM $3::text AND r.requested_worker_slot IS NOT DISTINCT FROM $4::integer
		FROM gateway_claim_requests r LEFT JOIN gateway_attempts a ON a.node_id=r.node_id AND a.claim_id=r.request_id
		WHERE r.node_id=$1 AND r.request_id=$2`, nodeID, body.RequestID, body.WorkerPool, body.WorkerSlot).
		Scan(&recordedTaskID, &taskID, &attemptID, &reclaimed, &sameSlot); err != nil {
		return reply{}, err
	}
	if recordedTaskID != requestedTaskID || !sameSlot {
		return reply{}, errConflict
	}
	if attemptID != "" {
		t, err := op.task(taskID)
		if err != nil {
			return reply{}, err
		}
		op.setTaskScope(t)
		if reclaimed || t.Status != "running" || t.Attempt == nil || t.Attempt.ID != attemptID || !t.Attempt.ExpiresAt.After(op.now) {
			return reply{}, errStale
		}
		node, err := op.node(nodeID)
		if err != nil {
			return reply{}, err
		}
		return op.claimed(t, node)
	}
	node, err := op.node(nodeID)
	if err != nil {
		return reply{}, err
	}
	if dedicatedRudySandboxWorker(node) {
		op.event.Action = ""
		return respond(204, nil), nil
	}
	worker, err := op.claimSlot(node, body.WorkerPool, body.WorkerSlot)
	if err != nil {
		return reply{}, err
	}
	if node.Status == "online" {
		node.modelAccounting = node.modelAccounting && op.request.Header.Get(modelmeter.AccountingHeader) == "1"
		selectedID, modelVersion, err := op.nextClaimableTask(node, worker, requestedTaskID)
		if err != nil {
			return reply{}, err
		}
		if selectedID != "" {
			t, err := op.task(selectedID)
			if err != nil {
				return reply{}, err
			}
			return op.assign(t, node, worker, body.RequestID, modelVersion)
		}
	}
	op.event.Action = ""
	return respond(204, nil), nil
}

const claimCandidatePageSize = 64

type claimCandidate struct {
	id, projectID, workspaceID, modelID      string
	modelRequests, queueOrder, policyVersion int64
	resources                                resourceSchedulingRequirements
	keyLimit                                 schedulingKeyLimit
	workbench                                bool
}

func scanClaimCandidate(row scanner) (claimCandidate, error) {
	var c claimCandidate
	var manifest, policy []byte
	err := row.Scan(&c.id, &c.projectID, &c.workspaceID, &c.modelID, &c.modelRequests, &c.queueOrder, &manifest, &policy,
		&c.workbench, &c.policyVersion, &c.keyLimit.lineageID, &c.keyLimit.limit)
	if err == nil {
		err = c.resources.scan(manifest, policy)
	}
	return c, err
}

func (op *operation) nextClaimableTask(node Node, worker *claimSlot, requestedTaskID string) (string, int64, error) {
	var workerModel ProviderModelRef
	if worker != nil {
		workerModel = worker.model
	}
	// The transaction's scheduling lock keeps these values valid across pages.
	type schedulingScope struct {
		Scope
		policy int64
	}
	projects := make(map[schedulingScope]*schedulingProject)
	after := claimCandidate{queueOrder: math.MinInt64}
	for {
		rows, err := op.rows(`SELECT t.id,t.project_id,t.workspace_id,t.model_id,t.model_requests,t.queue_order,
			gateway_agent_resource_metadata(t.agent_snapshot->'agent_resources'),t.agent_snapshot->'agent_resource_policy',d.task_id IS NOT NULL, CASE WHEN closed.epoch IS NOT NULL THEN t.policy_version ELSE 0 END, `+schedulingKeyLimitFields+`
			FROM gateway_tasks t
			JOIN gateway_policy_versions v ON v.workspace_id=t.workspace_id AND v.project_id=t.project_id AND v.version=t.policy_version
			LEFT JOIN gateway_dispatches d ON d.task_id=t.id`+closedTaskEpochJoin+schedulingKeyLimitJoin+`
			WHERE `+managedQueue+` AND `+managedDispatchableBinding+` AND ($3='' OR t.id=$3)
			AND EXISTS (SELECT 1 FROM gateway_node_projects np WHERE np.node_id=$1
				AND np.workspace_id=t.workspace_id AND np.project_id=t.project_id)
			AND (d.target_type='group' OR (t.capability=ANY($2)
				AND v.policy->'resource_pools' ? $4 AND (t.agent_snapshot IS NULL OR t.agent_snapshot->>'model_route'=$8)
				AND (NOT COALESCE(t.agent_snapshot ? 'agent_resources',false) OR $9)
				AND (t.agent_snapshot->>'model_route' IS DISTINCT FROM 'external'
					OR (t.agent_snapshot->>'provider_id',t.agent_snapshot->>'model_id')=($10,$11))))
			AND (t.queue_order,t.id)>($5,$6) ORDER BY t.queue_order,t.id LIMIT $7`,
			node.ID, pq.Array(node.Capabilities), requestedTaskID, node.PoolID,
			after.queueOrder, after.id, claimCandidatePageSize, node.ModelRoute,
			node.AgentResourceCapabilities != nil, workerModel.ProviderID, workerModel.ModelID)
		if err != nil {
			return "", 0, err
		}
		candidates, err := collect(rows, scanClaimCandidate)
		if err != nil {
			return "", 0, err
		}
		for _, c := range candidates {
			if c.workbench {
				t, err := op.task(c.id)
				if err != nil {
					return "", 0, err
				}
				t, ready, err := op.refreshWorkbenchCandidate(t)
				if err != nil {
					return "", 0, err
				}
				model := t.externalWorkerModel()
				if !ready || t.ModelRoute != node.ModelRoute ||
					!slices.Contains(node.Capabilities, t.Capability) || !slices.Contains(t.ResourcePools, node.PoolID) ||
					(model != (ProviderModelRef{}) && model != workerModel) {
					continue
				}
				c.modelID, c.modelRequests, c.resources = t.ModelID, t.ModelRequests, t.resourceSchedulingRequirements()
			}
			if !node.acceptsTaskModel(c.modelID) {
				continue
			}
			scope := schedulingScope{Scope: Scope{WorkspaceID: c.workspaceID, ProjectID: c.projectID}, policy: c.policyVersion}
			view := projects[scope]
			if view == nil {
				p, err := op.taskProject(c.workspaceID, c.projectID, c.id)
				if err != nil {
					return "", 0, err
				}
				view = &schedulingProject{project: p}
				projects[scope] = view
			}
			if !slices.Contains(view.project.Policy.ResourcePools, node.PoolID) {
				continue
			}
			reason, err := view.taskBlocker(op, c.modelRequests, c.keyLimit)
			if err != nil {
				return "", 0, err
			}
			if reason != "" {
				continue
			}
			model, err := op.claimProviderModel(c.workspaceID, c.id, c.modelID, node.ModelRoute, c.workbench)
			if errors.Is(err, errPolicy) {
				continue
			}
			if err != nil {
				return "", 0, err
			}
			reason, err = view.nodeBlockerWithModel(op, node, c.workspaceID, c.modelID, model, c.resources)
			if err != nil {
				return "", 0, err
			}
			if reason == "" {
				return c.id, model.version, nil
			}
		}
		if len(candidates) < claimCandidatePageSize {
			return "", 0, nil
		}
		after = candidates[len(candidates)-1]
	}
}

func (op *operation) claimed(t taskState, node Node) (reply, error) {
	if err := op.checkWorkbenchLease(t, t.attemptModelVersion); err != nil {
		return reply{}, err
	}
	a, err := op.assignment(t, node)
	if err != nil {
		return reply{}, err
	}
	return respond(200, map[string]assignment{"assignment": a}), nil
}

func (op *operation) assign(t taskState, node Node, worker *claimSlot, claimID string, modelVersion int64) (reply, error) {
	if err := op.checkExecutionBinding(t.ID, t.AgentID, false); err != nil {
		return reply{}, err
	}
	if !t.managedQueued {
		return reply{}, errStale
	}
	model, err := op.claimProviderModel(t.WorkspaceID, t.ID, t.ModelID, node.ModelRoute, t.workbench)
	if err != nil {
		return reply{}, err
	}
	if model.version != modelVersion {
		return reply{}, errPolicy
	}
	if err := op.checkTaskResourcePolicy(t); err != nil {
		return reply{}, err
	}
	id, err := randomID("attempt-")
	if err != nil {
		return reply{}, err
	}
	version := int64(1)
	if t.Attempt != nil {
		version = t.Attempt.LeaseVersion + 1
	}
	expiry := op.now.Add(op.gateway.leaseTTL)
	var manifestSHA256, policySnapshotDigest *string
	if t.resourcePolicy != nil {
		if t.resourcePolicy.AgentID != t.AgentID || t.resourcePolicy.Capability != t.Capability {
			return reply{}, errState
		}
		resources, err := t.resourcePolicy.WorkerManifest(t.agentResources)
		if err != nil {
			return reply{}, err
		}
		manifestSHA256, policySnapshotDigest = &resources.ManifestSHA256, &resources.PolicySnapshotDigest
	} else if t.AgentSnapshot != nil {
		return reply{}, errState
	}
	var workerPoolID, workerProviderID, workerModel *string
	var workerSlot *int
	if worker != nil {
		workerPoolID, workerSlot = &worker.pool, &worker.slot
		if worker.model.ProviderID != "" {
			workerProviderID, workerModel = &worker.model.ProviderID, &worker.model.ModelID
		}
	}
	if _, err := op.exec(`INSERT INTO gateway_attempts
		(id,task_id,node_id,pool_id,claim_id,lease_version,expires_at,model_version,model_reserved,model_route,claimed_at,
		 agent_resource_manifest_sha256,agent_resource_policy_snapshot_digest,worker_pool,worker_slot,worker_provider_id,worker_model)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`, id, t.ID, node.ID, node.PoolID, claimID, version,
		expiry, modelVersion, t.ModelRequests, node.ModelRoute, op.now, manifestSHA256, policySnapshotDigest,
		workerPoolID, workerSlot, workerProviderID, workerModel); err != nil {
		return reply{}, err
	}
	if err := op.recordExecutionMember(t.ID, id); err != nil {
		return reply{}, err
	}
	if t.workbench {
		if err := op.recordWorkbenchAttempt(t, id, modelVersion); err != nil {
			return reply{}, err
		}
	}
	if _, err := op.exec(`UPDATE gateway_projects SET model_reserved=model_reserved+$3 WHERE workspace_id=$1 AND id=$2`,
		t.WorkspaceID, t.ProjectID, t.ModelRequests); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_tasks SET status='running',reason_code='',attempt_id=$2,updated_at=$3 WHERE id=$1`,
		t.ID, id, op.now); err != nil {
		return reply{}, err
	}
	if err := op.reserveWorkflowClaim(t); err != nil {
		return reply{}, err
	}
	t.Status, t.ReasonCode, t.UpdatedAt = "running", "", op.now
	t.Attempt = &AttemptLease{ID: id, NodeID: node.ID, LeaseVersion: version, ExpiresAt: expiry}
	t.AttemptModelRoute = node.ModelRoute
	t.attemptModelVersion = modelVersion
	t.attemptResourceManifestSHA256 = manifestSHA256
	op.setTaskScope(t)
	op.metrics.taskIssued++
	return op.claimed(t, node)
}

func scanAttempt(row scanner) (attemptState, error) {
	var a attemptState
	var finishReply []byte
	err := row.Scan(&a.ID, &a.NodeID, &a.TaskID, &a.LeaseVersion, &a.ExpiresAt, &a.ModelVersion,
		&a.Reserved, &a.Used, &a.ReclaimedAt, &a.FinishHash, &finishReply, &a.ModelRoute, &a.resourceManifestSHA256,
		&a.resourcePolicySnapshotDigest, &a.resourceLoadReceipt)
	asUTC(&a.ExpiresAt)
	a.FinishReply = finishReply
	return a, missing(err)
}

const attemptSelect = `SELECT id,node_id,task_id,lease_version,expires_at,model_version,model_reserved,
	model_used,reclaimed_at,finish_hash,finish_response,model_route,agent_resource_manifest_sha256,
	agent_resource_policy_snapshot_digest,agent_resource_load_receipt
	FROM gateway_attempts`

func (op *operation) ownedAttempt(version int64) (attemptState, taskState, error) {
	a, err := scanAttempt(op.row(attemptSelect+" WHERE kind='managed' AND id=$1 AND node_id=$2",
		op.request.PathValue("attempt_id"), op.actor.nodeID))
	if err != nil {
		return a, taskState{}, err
	}
	t, err := op.task(a.TaskID)
	if err != nil {
		return a, t, err
	}
	if t.workbench && (a.ReclaimedAt != nil || t.Attempt == nil || t.Attempt.ID != a.ID) {
		if err := op.loadWorkbenchAttemptSnapshot(a, &t); err != nil {
			return a, t, err
		}
	}
	op.setTaskScope(t)
	op.event.AttemptID, op.event.NodeID = a.ID, a.NodeID
	if version != a.LeaseVersion {
		return a, t, errStale
	}
	return a, t, nil
}

func (op *operation) runningAttempt(a attemptState, t taskState) error {
	if a.ReclaimedAt != nil || t.Attempt == nil || t.Attempt.ID != a.ID || t.Attempt.LeaseVersion != a.LeaseVersion {
		return errStale
	}
	if t.Status == "cancelling" && t.ReasonCode == errResourcePolicyEmergencyDisabled.Code {
		return errResourcePolicyEmergencyDisabled
	}
	if t.Status == "cancelling" && t.ReasonCode == "policy_revoked" {
		return errPolicy
	}
	if t.Status != "running" || !a.ExpiresAt.After(op.now) {
		return errStale
	}
	return nil
}

// Agent-resource reads and reports use the same active lease and policy checks.
func (op *operation) activeAgentResourceAttempt(version int64) (attemptState, taskState, error) {
	a, t, err := op.ownedAttempt(version)
	if err == nil {
		err = op.runningAttempt(a, t)
		if err == errPolicy {
			err = errStale
		}
	}
	if err == nil {
		err = op.checkTaskResourcePolicy(t)
	}
	return a, t, err
}

var agentResourceDigestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
var errResourceLoadDigestMismatch = &apiError{409, "resource_digest_mismatch", "Manifest digest does not match the assignment"}

func reportAgentResourcesLoaded(op *operation) (reply, error) {
	var body struct {
		agentresources.LoadEvent
		LeaseVersion int64           `json:"lease_version"`
		ErrorCode    json.RawMessage `json:"error_code"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.LeaseVersion <= 0 || !validID(body.EventID) || !agentResourceDigestPattern.MatchString(body.ManifestSHA256) ||
		!agentResourceDigestPattern.MatchString(body.PolicySnapshotDigest) {
		return reply{}, invalid("Invalid lease version, event id or resource digest")
	}
	switch body.Status {
	case "loaded":
		if body.ErrorCode != nil {
			return reply{}, invalid("A successful load must omit error_code")
		}
	case "failed":
		if err := json.Unmarshal(body.ErrorCode, &body.LoadEvent.ErrorCode); err != nil {
			return reply{}, invalid("A failed load requires error_code")
		}
		switch body.LoadEvent.ErrorCode {
		case "digest_mismatch", "asset_unavailable", "unsupported_format", "package_not_ready", "load_failed":
		default:
			return reply{}, invalid("Invalid agent resource load error_code")
		}
	default:
		return reply{}, invalid("Invalid agent resource load status")
	}
	a, _, err := op.activeAgentResourceAttempt(body.LeaseVersion)
	if err != nil {
		return reply{}, err
	}
	op.event.RequestID = body.EventID
	if a.resourceManifestSHA256 == nil || a.resourcePolicySnapshotDigest == nil {
		return reply{}, errState
	}
	if body.PolicySnapshotDigest != *a.resourcePolicySnapshotDigest {
		return reply{}, errResourceLoadDigestMismatch
	}
	if a.resourceLoadReceipt != nil {
		var receipt agentresources.LoadReceipt
		if err := json.Unmarshal(a.resourceLoadReceipt, &receipt); err != nil {
			return reply{}, err
		}
		if receipt.EventID != body.EventID {
			return reply{}, errState
		}
		if receipt.LoadEvent != body.LoadEvent {
			return reply{}, errConflict
		}
		op.event.Action = ""
		return respond(200, receipt), nil
	}
	if *a.resourceManifestSHA256 != body.ManifestSHA256 {
		return reply{}, errResourceLoadDigestMismatch
	}
	receipt := agentresources.LoadReceipt{AttemptID: a.ID, LoadEvent: body.LoadEvent, ReportedAt: op.now}
	raw, err := json.Marshal(receipt)
	if err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_attempts SET agent_resource_load_receipt=$2 WHERE id=$1`, a.ID, raw); err != nil {
		return reply{}, err
	}
	return respond(200, receipt), nil
}

func finishAttempt(op *operation) (reply, error) {
	body, err := decodeFinishAttempt(op.request)
	if err != nil {
		return reply{}, err
	}
	a, t, err := op.ownedAttempt(body.Version)
	if err != nil {
		return reply{}, err
	}
	if body.DispatchOutcome != nil && !t.workbench {
		return reply{}, invalid("Dispatch outcome requires a Workbench task")
	}
	verified := wantsVerifiedResult(taskDeliveryPolicy(t))
	published := t.outputRequired
	input, hash, err := body.deliveryInput(verified || published)
	if err != nil {
		return reply{}, err
	}
	if a.ReclaimedAt != nil {
		return op.replayAttemptFinish(a, t, body, hash)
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
	if body.Status == "succeeded" || body.Status == "waiting_input" || body.Status != "cancelled" && body.ResultRef != "" {
		if err := op.checkTaskResourcePolicy(t); err != nil {
			return reply{}, err
		}
	}
	if body.Status == "succeeded" || body.Status == "waiting_input" {
		if err := op.checkWorkbenchLease(t, a.ModelVersion); err != nil {
			return reply{}, err
		}
		if err := op.requireTaskResourcePolicyLoaded(a, t); err != nil {
			return reply{}, err
		}
	}
	switch body.Status {
	case "succeeded":
		if verified {
			body.ResultRef, err = op.publishVerifiedTaskResult(a, t, input)
			if err != nil {
				return reply{}, err
			}
		}
		if published {
			out := []byte(input)
			if verified {
				out = nil
			}
			if err = op.attachManagedArtifact(a, t, body.ResultRef, out); err != nil {
				return reply{}, err
			}
			body.ResultRef = ""
		}
	case "cancelled":
		if t.ReasonCode == "" {
			t.ReasonCode = "cancelled"
		}
		body.ResultRef = ""
		if err := op.finishBindingRevocation(t.ID, "cancelled"); err != nil {
			return reply{}, err
		}
		if err := op.confirmResourcePolicyCancellation(a); err != nil {
			return reply{}, err
		}
	case "waiting_input":
		if body.ToolCall != nil {
			if err := op.recordConsumerToolCall(t.ID, a.ID, body.ToolCall); err != nil {
				return reply{}, err
			}
		}
		t.ReasonCode = "input_required"
	case "failed":
		t.ReasonCode = "execution_failed"
	}
	t.Status, t.ResultRef, t.UpdatedAt = body.Status, body.ResultRef, op.now
	var completion workbenchCompletion
	if t.workbench {
		completion, err = op.workbenchCompletion(a, body)
		if err != nil {
			return reply{}, err
		}
	}
	if err := op.reclaimModelCalls(a, t); err != nil {
		return reply{}, err
	}
	used := a.Used
	if t.workbench {
		used, err = op.workbenchChargedModelRequests(a)
		if err != nil {
			return reply{}, err
		}
		if err := op.finishWorkbenchDispatch(a, &t, completion); err != nil {
			return reply{}, err
		}
	}
	data, _ := json.Marshal(t.Task)
	if _, err := op.exec(`UPDATE gateway_attempts SET reclaimed_at=$2,finish_hash=$3,finish_response=$4 WHERE id=$1`,
		a.ID, op.now, hash, data); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_projects SET model_reserved=model_reserved-$3,model_used=model_used+$4 WHERE workspace_id=$1 AND id=$2`,
		t.WorkspaceID, t.ProjectID, a.Reserved, used); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_tasks SET status=$2,reason_code=$3,result_ref=$4,updated_at=$5 WHERE id=$1`,
		t.ID, t.Status, t.ReasonCode, t.ResultRef, t.UpdatedAt); err != nil {
		return reply{}, err
	}
	if t.Status == "succeeded" {
		if err := op.chargeTask(t); err != nil {
			return reply{}, err
		}
	}
	op.event.Outcome = body.Status
	return respond(200, t.Task), nil
}
