package gateway

import (
	"bytes"
	"encoding/json"
	"slices"

	"github.com/whippet/corgi/internal/agentresources"
)

type nodeReadiness struct {
	ReadyModelIDs json.RawMessage `json:"ready_model_ids"`
	ReadyModels   json.RawMessage `json:"ready_models"`

	AgentResourceCapabilities json.RawMessage `json:"agent_resource_capabilities"`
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
	var models []ProjectReadyModels
	if err := json.Unmarshal(report.ReadyModels, &models); err != nil || models == nil ||
		(n.ModelRoute != routeNodeDirect && !(n.ModelRoute == routeExternal && len(models) == 0)) {
		return nil, nil, invalid("Invalid ready_models for node route")
	}
	for i, reported := range models {
		if !n.allows(reported.WorkspaceID, reported.ProjectID) || reported.ModelIDs == nil ||
			slices.ContainsFunc(models[:i], func(prior ProjectReadyModels) bool { return prior.NodeProject == reported.NodeProject }) {
			return nil, nil, invalid("Ready models require one entry per node project with a model ID array")
		}
		normalized, err := ids(reported.ModelIDs)
		if err != nil {
			return nil, nil, err
		}
		models[i].ModelIDs = normalized
	}
	raw, err := json.Marshal(models)
	encoded := string(raw)
	return modelIDs, &encoded, err
}

// A nil encoded value means no heartbeat update. JSON null clears negotiation.
func parseNodeAgentResourceCapabilities(raw json.RawMessage) (*agentresources.Capabilities, *string, error) {
	if raw == nil {
		return nil, nil, nil
	}
	encoded := string(raw)
	var report *struct {
		agentresources.Capabilities
		PackageHosts        json.RawMessage `json:"package_hosts"`
		ReadyPackages       json.RawMessage `json:"ready_packages"`
		RuntimeCapabilities json.RawMessage `json:"runtime_capabilities"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&report); err != nil {
		return nil, nil, invalid("Invalid agent_resource_capabilities")
	}
	if report == nil {
		return nil, &encoded, nil
	}
	if !slices.Equal(report.ManifestVersions, []int{agentresources.PolicyVersion}) ||
		!slices.Equal(report.ContentFormats, []string{agentresources.TextFormat}) ||
		report.MaxResolvedTextBytes < 1 || report.MaxResolvedTextBytes > agentresources.MaxResolveBytes {
		return nil, nil, invalid("Agent resource capabilities require manifest version 2, text/plain content format and valid text capacity")
	}
	if json.Unmarshal(report.RuntimeCapabilities, &report.Capabilities.RuntimeCapabilities) != nil ||
		!validResourceRuntimeCapabilities(report.Capabilities.RuntimeCapabilities) {
		return nil, nil, invalid("Invalid agent resource runtime_capabilities")
	}
	if err := decodeAgentResourcePackageCapabilities(&report.Capabilities, report.PackageHosts, report.ReadyPackages); err != nil {
		return nil, nil, err
	}
	return &report.Capabilities, &encoded, nil
}

func (op *operation) incompatibleAgentResourceLeases(n Node, capabilities *agentresources.Capabilities) ([]string, error) {
	if n.AgentResourceCapabilities == nil {
		return nil, nil
	}
	rows, err := op.rows(`SELECT a.id,t.project_id,gateway_agent_resource_metadata(t.agent_snapshot->'agent_resources')
		FROM gateway_attempts a JOIN gateway_tasks t ON t.attempt_id=a.id
		WHERE a.node_id=$1 AND a.reclaimed_at IS NULL AND t.status='running'
		AND a.agent_resource_manifest_sha256 IS NOT NULL AND a.agent_resource_policy_snapshot_digest IS NULL`, n.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var incompatible []string
	for rows.Next() {
		var attemptID, projectID string
		var raw []byte
		if err := rows.Scan(&attemptID, &projectID, &raw); err != nil {
			return nil, err
		}
		var manifest agentresources.Manifest
		if err := json.Unmarshal(raw, &manifest); err != nil {
			return nil, err
		}
		if !capabilities.Supports(projectID, &manifest) {
			incompatible = append(incompatible, attemptID)
		}
	}
	return incompatible, rows.Err()
}

func (op *operation) incompatibleResourcePolicyLeases() ([]string, error) {
	rows, err := op.rows(`SELECT a.id,t.project_id,t.workspace_id,a.node_id,n.model_route,n.agent_resource_capabilities,
		gateway_agent_resource_metadata(t.agent_snapshot->'agent_resources'),t.agent_snapshot->'agent_resource_policy'
		FROM gateway_attempts a JOIN gateway_tasks t ON t.attempt_id=a.id
		JOIN gateway_nodes n ON n.id=a.node_id
		WHERE a.reclaimed_at IS NULL AND a.agent_resource_policy_snapshot_digest IS NOT NULL AND t.status='running'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var incompatible []string
	for rows.Next() {
		var node Node
		var attemptID, projectID, workspaceID string
		var capabilities, manifest, policy []byte
		if err := rows.Scan(&attemptID, &projectID, &workspaceID, &node.ID, &node.ModelRoute, &capabilities, &manifest, &policy); err != nil {
			return nil, err
		}
		var requirements resourceSchedulingRequirements
		if capabilities != nil {
			if err := json.Unmarshal(capabilities, &node.AgentResourceCapabilities); err != nil {
				return nil, err
			}
		}
		if err := requirements.scan(manifest, policy); err != nil {
			return nil, err
		}
		if requirements.policy == nil || !requirements.policy.RequiresV2() ||
			requirements.blocker(op.gateway, node, projectID, workspaceID) != "" {
			incompatible = append(incompatible, attemptID)
		}
	}
	return incompatible, rows.Err()
}

func explicitNodeRoute(route string) bool {
	return route == routeNodeDirect || route == routeExternal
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

func (n Node) reportedModels(workspaceID, project string) []string {
	switch n.ModelRoute {
	case routeGateway:
		return n.ReadyModelIDs
	case routeNodeDirect:
		if n.ReadyModels != nil {
			for _, ready := range *n.ReadyModels {
				if ready.WorkspaceID == workspaceID && ready.ProjectID == project {
					return ready.ModelIDs
				}
			}
		}
	}
	return nil
}

func (n Node) readyForModel(workspaceID, project, id string, model schedulingModel) bool {
	return model.readyOn(n.ModelRoute) && slices.Contains(n.reportedModels(workspaceID, project), id)
}
