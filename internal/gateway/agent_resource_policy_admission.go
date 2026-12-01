package gateway

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/whippet/corgi/internal/agentresources"
)

const reasonResourcePolicyHostNotReady = "resource_policy_host_not_ready"

var (
	errResourcePolicyEmergencyDisabled = &apiError{409, "resource_policy_emergency_disabled", "Agent resource policy is emergency disabled"}
	errResourcePolicyLoadRequired      = &apiError{409, "resource_policy_load_required", "The active lease must report a successful resource load"}
)

// AgentResourcePolicyHostApproval is supplied by the deployment. Each entry
// is an exact scope. Change the deployment configuration and restart the
// Gateways serving that scope to revoke an approval.
type AgentResourcePolicyHostApproval struct {
	NodeID              string   `json:"node_id"`
	ProjectID           string   `json:"project_id"`
	WorkspaceID         string   `json:"workspace_id"`
	ModelRoute          string   `json:"model_route"`
	RuntimeCapabilities []string `json:"runtime_capabilities"`
}

type resourcePolicyHostKey struct {
	nodeID, projectID, workspaceID, route string
}

func validResourceRuntimeCapabilities(capabilities []string) bool {
	if capabilities == nil || len(capabilities) > 4 {
		return false
	}
	for i, capability := range capabilities {
		switch capability {
		case agentresources.LayeredLoad, agentresources.GatewayToolsOnly, "egress_isolation", agentresources.GatewayVerifiedFinish:
		default:
			return false
		}
		if slices.Contains(capabilities[:i], capability) {
			return false
		}
	}
	return true
}

func configureResourcePolicyHosts(entries []AgentResourcePolicyHostApproval) (map[resourcePolicyHostKey][]string, error) {
	approvals := make(map[resourcePolicyHostKey][]string, len(entries))
	for _, entry := range entries {
		if !validID(entry.NodeID) || !validID(entry.ProjectID) || !validID(entry.WorkspaceID) ||
			(entry.ModelRoute != routeNone && entry.ModelRoute != routeGateway && !explicitNodeRoute(entry.ModelRoute)) ||
			!validResourceRuntimeCapabilities(entry.RuntimeCapabilities) || len(entry.RuntimeCapabilities) == 0 {
			return nil, fmt.Errorf("invalid agent resource policy host approval")
		}
		key := resourcePolicyHostKey{entry.NodeID, entry.ProjectID, entry.WorkspaceID, entry.ModelRoute}
		if _, exists := approvals[key]; exists {
			return nil, fmt.Errorf("repeated agent resource policy host approval")
		}
		approvals[key] = slices.Clone(entry.RuntimeCapabilities)
	}
	return approvals, nil
}

type resourceSchedulingRequirements struct {
	manifest *agentresources.Manifest
	policy   *agentresources.PolicySnapshot
}

func (r *resourceSchedulingRequirements) scan(manifest, policy []byte) error {
	if manifest != nil {
		if err := json.Unmarshal(manifest, &r.manifest); err != nil {
			return err
		}
	}
	if policy != nil {
		return json.Unmarshal(policy, &r.policy)
	}
	return nil
}

func (r resourceSchedulingRequirements) blocker(g *Gateway, node Node, projectID, workspaceID string) string {
	capabilities := node.AgentResourceCapabilities
	if r.policy != nil && (r.policy.PolicyFormatVersion != agentresources.PolicyVersion ||
		(r.policy.Resolution.ManifestVersion != agentresources.Version && !r.policy.RequiresV2()) ||
		r.policy.ProjectID != projectID || r.policy.WorkspaceID != workspaceID) {
		return reasonResourcePolicyHostNotReady
	}
	if r.policy == nil || !r.policy.RequiresV2() {
		if !capabilities.Supports(projectID, r.manifest) {
			return reasonAgentResourcesNotReady
		}
		return ""
	}
	if r.manifest == nil || capabilities == nil {
		return reasonResourcePolicyHostNotReady
	}
	manifest := *r.manifest
	manifest.ManifestVersion = agentresources.PolicyVersion
	approved := g.resourcePolicyHosts[resourcePolicyHostKey{node.ID, projectID, workspaceID, node.ModelRoute}]
	declared := capabilities.RuntimeCapabilities
	required := r.policy.Resolution.RequiredHostCapabilities
	if !slices.Contains(approved, agentresources.LayeredLoad) || !slices.Contains(declared, agentresources.LayeredLoad) ||
		!subset(required, approved) || !subset(required, declared) || !capabilities.Supports(projectID, &manifest) {
		return reasonResourcePolicyHostNotReady
	}
	return ""
}

func (t taskState) resourceSchedulingRequirements() resourceSchedulingRequirements {
	return resourceSchedulingRequirements{manifest: t.agentResources, policy: t.resourcePolicy}
}

func (op *operation) requireTaskResourcePolicyLoaded(a attemptState, t taskState) error {
	if t.resourcePolicy == nil || !t.resourcePolicy.RequiresV2() {
		if a.resourcePolicySnapshotDigest != nil {
			return errStale
		}
		return nil
	}
	if a.resourcePolicySnapshotDigest == nil || *a.resourcePolicySnapshotDigest != t.resourcePolicy.PolicySnapshotDigest ||
		a.resourceManifestSHA256 == nil {
		return errStale
	}
	if a.resourceLoadReceipt == nil {
		return errResourcePolicyLoadRequired
	}
	var receipt agentresources.LoadReceipt
	if json.Unmarshal(a.resourceLoadReceipt, &receipt) != nil ||
		receipt.AttemptID != a.ID ||
		receipt.PolicySnapshotDigest != *a.resourcePolicySnapshotDigest ||
		receipt.ManifestSHA256 != *a.resourceManifestSHA256 {
		return errStale
	}
	if receipt.Status != "loaded" {
		return errResourcePolicyLoadRequired
	}
	return nil
}

// A direct model receipt can describe an old v1 reservation without granting
// a new dispatch. v2 reserve/start require the active loaded lease on every call.
func (op *operation) checkModelPermitReplay(a attemptState, t taskState) error {
	if a.resourcePolicySnapshotDigest != nil || t.resourcePolicy != nil && t.resourcePolicy.RequiresV2() {
		return op.checkAttemptPolicy(a, t)
	}
	return op.checkTaskResourcePolicy(t)
}
