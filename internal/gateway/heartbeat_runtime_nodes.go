package gateway

import (
	"database/sql"
	"time"
)

const runtimeOnlineTTL = 30 * time.Second

func (op *operation) managedRuntime(view *schedulingProject, key schedulingKeyLimit, snapshot CompanyAgentSnapshot) (runtimeEvidence, error) {
	unknown := runtimeEvidence{online: "unknown"}
	p := view.project
	ref := ProviderModelRef{ProviderID: snapshot.ProviderID, ModelID: snapshot.ModelID}
	model, err := op.readyProviderModel(p.WorkspaceID, ref, snapshot.ModelRoute)
	if err == errPolicy {
		return unknown, nil
	}
	if err != nil {
		return unknown, err
	}
	t := taskState{Task: Task{WorkspaceID: p.WorkspaceID, ProjectID: p.ID, Capability: snapshot.Capability},
		ResourcePools: p.Policy.ResourcePools, ModelID: snapshot.managedModelID(), ModelRoute: snapshot.ModelRoute,
		AgentSnapshot: &snapshot, agentResources: snapshot.Resources, resourcePolicy: snapshot.ResourcePolicy}
	if t.ModelRoute == routeExternal {
		t.externalModels = []string{snapshot.ModelID}
	}
	blocked, err := view.taskBlocker(op, snapshot.ModelRequests, key)
	if err != nil {
		return unknown, err
	}
	if err = view.loadSchedulingNodes(op); err != nil {
		return unknown, err
	}
	var result runtimeEvidence
	for _, node := range view.nodes {
		if !node.Enabled || node.draining {
			continue
		}
		// Check compatibility independently of liveness. scanNode also
		// labels missing and expired heartbeats offline.
		candidate := node
		candidate.Status = "online"
		if !candidate.eligible(p, t) {
			continue
		}
		if t.ModelRoute == routeExternal {
			node.AvailableSlots = node.freeWorkerSlots(ref)
		}
		reason, err := view.nodeBlockerWithModel(op, node, p.WorkspaceID, t.ModelID, model, t.resourceSchedulingRequirements())
		if err != nil {
			return unknown, err
		}
		if reason != "" && reason != reasonCapacity {
			continue
		}
		path, err := op.nodeRuntimeEvidence(node)
		if err != nil {
			return unknown, err
		}
		path.ready = path.online == "online" && blocked == "" && reason == ""
		result.add(path)
	}
	if result.online == "" {
		return unknown, nil
	}
	// External workers perform inference in their own slot. Only the
	// Gateway route requires a separately live inference service.
	if t.ModelRoute == routeGateway && result.online == "online" {
		return op.withInferenceEvidence(result, snapshot.ProviderID)
	}
	return result, nil
}

func (op *operation) nodeRuntimeEvidence(node Node) (runtimeEvidence, error) {
	e := runtimeEvidence{online: "unknown"}
	if node.LastHeartbeatAt == nil || node.LastHeartbeatAt.After(op.now) {
		return e, nil
	}
	e.last = *node.LastHeartbeatAt
	until := e.last.Add(min(runtimeOnlineTTL, op.gateway.leaseTTL))
	// An explicit session close is evidence of disconnection until a
	// newer heartbeat arrives. A silent timeout alone proves nothing.
	if node.LastSeenAt != nil && node.ConnectionState == "disconnected" {
		session, _, err := op.nodeSession(node.ID)
		if err != nil {
			return e, err
		}
		if closed := session.ClosedAt; closed != nil && !closed.Before(e.last) && !closed.After(op.now) {
			if end := closed.Add(runtimeOnlineTTL); op.now.Before(end) {
				e.online, e.until = "offline", end
			}
			return e, nil
		}
	}
	if op.now.Before(until) {
		e.online, e.until = "online", until
	}
	return e, nil
}

func (op *operation) withInferenceEvidence(path runtimeEvidence, provider string) (runtimeEvidence, error) {
	var seen, until time.Time
	var free bool
	// A catalog sync or configured credential alone is not a heartbeat.
	err := op.row(`SELECT s.last_seen_at,least(p.available_until,s.last_seen_at+$2::interval),s.free_slots>0
 FROM gateway_providers p JOIN gateway_model_provider_sessions s ON (s.provider_id,s.epoch)=(p.id,p.session_epoch)
 WHERE p.id=$1 AND p.connection_mode='outbound' AND s.closed_at IS NULL AND p.available_until IS NOT NULL`,
		provider, runtimeOnlineTTL.String()).Scan(&seen, &until, &free)
	if err == sql.ErrNoRows || err == nil && (seen.After(op.now) || !op.now.Before(until)) {
		return runtimeEvidence{online: "unknown"}, nil
	}
	if err != nil {
		return runtimeEvidence{}, err
	}
	if seen.Before(path.last) {
		path.last = seen
	}
	if until.Before(path.until) {
		path.until = until
	}
	path.ready = path.ready && free
	return path, nil
}
