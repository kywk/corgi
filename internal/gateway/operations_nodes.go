package gateway

import (
	"slices"
	"time"
)

type operationsNode struct {
	ID              string     `json:"node_id"`
	Name            string     `json:"name"`
	Kind            string     `json:"kind"`
	Mode            string     `json:"mode"`
	ModelRoute      string     `json:"model_route"`
	Status          string     `json:"status"`
	Capacity        int        `json:"capacity"`
	AvailableSlots  int        `json:"available_slots"`
	LastHeartbeatAt *time.Time `json:"last_heartbeat_at"`
	ReadyModelIDs   []string   `json:"ready_model_ids"`
}

func listOperationsNodes(op *operation) (reply, error) {
	q, err := eventQueryValues(op.request.URL.RawQuery, "project_id", "workspace_id", "workbench_project_id", "workbench_workspace_id")
	if err != nil {
		return reply{}, err
	}
	selection, err := op.queryOperationsScope(q)
	if err != nil {
		return reply{}, err
	}
	scope := selection.Scope
	if selection.workbench != nil {
		if selection.workbench.ProjectID == "" {
			return reply{}, invalid("Node capacity requires a Workbench Project")
		}
		err := op.row(`SELECT legacy_project_id,legacy_workspace_id FROM gateway_workbench_scope_mappings
			WHERE project_id=$1 AND workspace_id=$2`, selection.workbench.ProjectID, selection.workbench.WorkspaceID).
			Scan(&scope.ProjectID, &scope.WorkspaceID)
		if err != nil {
			return reply{}, missing(err)
		}
	}
	if scope.ProjectID == "" {
		return reply{}, invalid("Node capacity requires a Project")
	}
	if err := op.authorize(scope); err != nil {
		return reply{}, err
	}
	if err := op.requireExistingScope(scope); err != nil {
		return reply{}, err
	}
	project, err := op.project(scope.ProjectID)
	if err != nil {
		return reply{}, err
	}
	nodes, err := op.nodesForProject(scope.ProjectID)
	if err != nil {
		return reply{}, err
	}
	out := make([]operationsNode, 0, len(nodes))
	for _, n := range nodes {
		if !slices.Contains(project.Policy.ResourcePools, n.PoolID) || scope.WorkspaceID != "" && !n.allowsWorkspace(scope.WorkspaceID) {
			continue
		}
		var ready []string
		if n.ReadyModels != nil {
			ready = (*n.ReadyModels)[scope.ProjectID]
		} else if len(n.ProjectIDs) == 1 {
			ready = n.ReadyModelIDs
		}
		out = append(out, operationsNode{
			ID: n.ID, Name: n.Name, Kind: n.Kind, Mode: n.Mode, ModelRoute: n.ModelRoute, Status: n.Status,
			Capacity: n.Capacity, AvailableSlots: n.AvailableSlots, LastHeartbeatAt: n.LastHeartbeatAt, ReadyModelIDs: ready,
		})
	}
	return respond(200, map[string][]operationsNode{"nodes": out}), nil
}
