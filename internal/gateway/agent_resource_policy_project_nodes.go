package gateway

import (
	"encoding/json"
	"slices"

	"github.com/lib/pq"
)

type projectResourceNodeApproval struct {
	NodeID       string
	WorkspaceID  string
	ModelRoute   string
	Capabilities []string
}

func (op *operation) projectResourceNodeApprovals(projectID string) ([]projectResourceNodeApproval, error) {
	// Runtime governance owns this durable admission data. Before P3 supplies
	// it, an advertised version or capability grants no v2 eligibility.
	var available bool
	if err := op.row(`SELECT to_regclass('gateway_agent_resource_policy_node_approvals') IS NOT NULL`).Scan(&available); err != nil {
		return nil, err
	}
	if !available {
		return []projectResourceNodeApproval{}, nil
	}
	rows, err := op.rows(`SELECT node_id,COALESCE(workspace_id,''),model_route,capabilities
		FROM gateway_agent_resource_policy_node_approvals WHERE project_id=$1
		ORDER BY node_id,COALESCE(workspace_id,''),model_route,capabilities`, projectID)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (projectResourceNodeApproval, error) {
		var approval projectResourceNodeApproval
		err := row.Scan(&approval.NodeID, &approval.WorkspaceID, &approval.ModelRoute, pq.Array(&approval.Capabilities))
		return approval, err
	})
}

func (op *operation) projectResourceNodeReports(projectID string) (map[string][]string, error) {
	rows, err := op.rows(`SELECT id,agent_resource_capabilities->'runtime_capabilities'
		FROM gateway_nodes WHERE $1=ANY(project_ids) AND agent_resource_capabilities IS NOT NULL`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	reported := map[string][]string{}
	for rows.Next() {
		var id string
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var values []string
		if len(raw) != 0 && json.Unmarshal(raw, &values) == nil {
			reported[id] = values
		}
	}
	return reported, rows.Err()
}

type projectResourceNodeDependencies struct {
	Approvals []projectResourceNodeApproval
	Models    map[string]int64
}

func (op *operation) projectResourceMigrationEligibleNodes(p Project, plans []projectResourceMigrationPlan) (
	count int, missingNodes bool, dependencies projectResourceNodeDependencies, err error) {
	if len(plans) == 0 {
		return 0, false, dependencies, nil
	}
	var reported map[string][]string
	if slices.ContainsFunc(plans, func(plan projectResourceMigrationPlan) bool { return len(plan.requiredHost) != 0 }) {
		dependencies.Approvals, err = op.projectResourceNodeApprovals(p.ID)
		if err != nil {
			return 0, false, dependencies, err
		}
		reported, err = op.projectResourceNodeReports(p.ID)
		if err != nil {
			return 0, false, dependencies, err
		}
	}
	view := schedulingProject{project: p}
	if err := view.loadSchedulingModels(op); err != nil {
		return 0, false, dependencies, err
	}
	nodes, err := op.nodesForProject(p.ID)
	if err != nil {
		return 0, false, dependencies, err
	}
	dependencies.Models = map[string]int64{}
	eligible := map[string]bool{}
	for _, plan := range plans {
		a := plan.assignment
		t := taskState{Task: Task{WorkspaceID: a.WorkspaceID, Capability: a.Agent.Capability},
			ResourcePools: p.Policy.ResourcePools, ModelID: a.Agent.ModelID, ModelRoute: a.Agent.ModelRoute}
		if t.ModelID != "" {
			dependencies.Models[t.ModelID] = view.models[t.ModelID].version
		}
		match := false
		for _, node := range nodes {
			if !node.eligible(p, t) || !projectResourceNodeApproved(node, t.WorkspaceID, plan.requiredHost, reported, dependencies.Approvals) {
				continue
			}
			reason, err := view.nodeBlocker(op, node, t.ModelID, plan.manifest)
			if err != nil {
				return 0, false, dependencies, err
			}
			if reason == "" || reason == reasonCapacity {
				eligible[node.ID], match = true, true
			}
		}
		missingNodes = missingNodes || !match
	}
	return len(eligible), missingNodes, dependencies, nil
}

func projectResourceNodeApproved(node Node, workspaceID string, requirements []string, reported map[string][]string,
	approvals []projectResourceNodeApproval) bool {
	if len(requirements) == 0 {
		return true
	}
	if !subset(requirements, reported[node.ID]) {
		return false
	}
	return slices.ContainsFunc(approvals, func(a projectResourceNodeApproval) bool {
		return a.NodeID == node.ID && a.ModelRoute == node.ModelRoute &&
			(a.WorkspaceID == "" || a.WorkspaceID == workspaceID) && subset(requirements, a.Capabilities)
	})
}
