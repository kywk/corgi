package gateway

import (
	"cmp"
	"slices"

	"github.com/whippet/corgi/internal/agentresources"
)

type projectResourceNodeDependencies struct {
	Approvals []AgentResourcePolicyHostApproval
	Models    map[string]int64
}

func (op *operation) projectResourceMigrationEligibleNodes(p Project, plans []projectResourceMigrationPlan) (
	count int, missingNodes bool, dependencies projectResourceNodeDependencies, err error) {
	if len(plans) == 0 {
		return 0, false, dependencies, nil
	}
	if slices.ContainsFunc(plans, func(plan projectResourceMigrationPlan) bool { return len(plan.requiredHost) != 0 }) {
		for key, capabilities := range op.gateway.resourcePolicyHosts {
			if key.projectID == p.ID {
				sorted := slices.Clone(capabilities)
				slices.Sort(sorted)
				dependencies.Approvals = append(dependencies.Approvals, AgentResourcePolicyHostApproval{
					NodeID: key.nodeID, ProjectID: key.projectID, WorkspaceID: key.workspaceID, ModelRoute: key.route,
					RuntimeCapabilities: sorted,
				})
			}
		}
		slices.SortFunc(dependencies.Approvals, func(a, b AgentResourcePolicyHostApproval) int {
			return cmp.Or(cmp.Compare(a.NodeID, b.NodeID), cmp.Compare(a.WorkspaceID, b.WorkspaceID), cmp.Compare(a.ModelRoute, b.ModelRoute))
		})
	}
	view := schedulingProject{project: p}
	if err := view.loadSchedulingModels(op); err != nil {
		return 0, false, dependencies, err
	}
	nodes, err := op.nodesForProject(p.WorkspaceID, p.ID)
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
		requirements := resourceSchedulingRequirements{manifest: plan.manifest}
		if len(plan.requiredHost) != 0 {
			requirements.policy = &agentresources.PolicySnapshot{
				PolicyFormatVersion: agentresources.PolicyVersion, ProjectID: p.ID, WorkspaceID: a.WorkspaceID,
				Resolution: agentresources.PolicyResolution{ManifestVersion: agentresources.PolicyVersion, RequiredHostCapabilities: plan.requiredHost},
			}
		}
		match := false
		for _, node := range nodes {
			if !node.eligible(p, t) {
				continue
			}
			reason, err := view.nodeBlocker(op, node, t.WorkspaceID, t.ModelID, view.models[t.ModelID], requirements)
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
