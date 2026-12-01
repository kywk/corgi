package gateway

import (
	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
)

// The built-in evaluator can load verified text layers. Suite fixtures do not
// satisfy Gateway tool enforcement, host isolation or trusted step evidence.
func checkAgentResourcePolicyEvaluationRuntime(policy *agentresources.PolicySnapshot, contents *agentresources.Manifest) (*agentresources.PolicyManifest, error) {
	if policy == nil {
		return nil, nil
	}
	if policy.PolicyFormatVersion != agentresources.PolicyVersion || policy.Resolution.ResultMode != agentresources.HostReference ||
		len(policy.Resolution.RequiredSteps) != 0 {
		return nil, errResourcePolicyResolutionRuntime
	}
	digest, err := policy.Hash()
	if err != nil || digest != policy.PolicySnapshotDigest {
		return nil, errResourcePolicyResolutionRuntime
	}
	if !policy.RequiresV2() {
		if policy.Resolution.ManifestVersion != agentresources.Version || len(policy.Resolution.RequiredHostCapabilities) != 0 {
			return nil, errResourcePolicyResolutionRuntime
		}
		return nil, nil
	}
	if len(policy.Resolution.RequiredHostCapabilities) != 1 || policy.Resolution.RequiredHostCapabilities[0] != agentresources.LayeredLoad ||
		contents == nil || len(resourceRequirements(contents).Packages) != 0 {
		return nil, errResourcePolicyResolutionRuntime
	}
	manifest, err := policy.WorkerManifest(contents)
	if err != nil || len(manifest.InstructionLayers) != 2 ||
		manifest.InstructionLayers[0].Layer != agentresources.PlatformRequired ||
		manifest.InstructionLayers[1].Layer != agentresources.StandardInstructions {
		return nil, errResourcePolicyResolutionRuntime
	}
	return &manifest, nil
}

func (x *evaluationExecution) resourcePolicy(side int) *agentresources.PolicySnapshot {
	if x.ResourcePolicies == nil {
		return nil
	}
	return x.ResourcePolicies[side]
}

func (x *evaluationExecution) loadedResourcePolicies() ([2]*agentresources.PolicyManifest, error) {
	var manifests [2]*agentresources.PolicyManifest
	for side := range manifests {
		manifest, err := checkAgentResourcePolicyEvaluationRuntime(x.resourcePolicy(side), x.ResourceManifests[side])
		if err != nil {
			return manifests, err
		}
		manifests[side] = manifest
	}
	return manifests, nil
}

// The execution snapshot is authenticated by the run's ciphertext. Keep its
// immutable resource pins fenced after an emergency block is cleared.
func (op *operation) checkEvaluationFences(run evaluationRun, execution *evaluationExecution) error {
	target := run.Target
	enabled, err := op.deliveryWorkspaceEnabled(target.ProjectID, target.WorkspaceID)
	if err != nil {
		return err
	}
	if !enabled {
		return errPolicy
	}
	pins := make(map[agentresources.Ref]struct{})
	for side, manifest := range execution.ResourceManifests {
		if manifest != nil {
			for _, entry := range manifest.Entries {
				if entry.Ref != nil {
					pins[*entry.Ref] = struct{}{}
				}
			}
		}
		if policy := execution.resourcePolicy(side); policy != nil {
			if policy.ProjectID != target.ProjectID || policy.WorkspaceID != target.WorkspaceID || policy.AgentID != target.AgentID ||
				policy.Capability != execution.Agents[side].Capability {
				return errResourcePolicyResolutionRuntime
			}
			for _, decision := range policy.Decisions {
				if decision.Included || decision.HardControls {
					pins[agentresources.Ref{ResourceID: decision.ResourceID, Revision: decision.ResourceRevision}] = struct{}{}
				}
			}
		}
	}
	if len(pins) == 0 {
		return nil
	}
	ids, revisions := make([]string, 0, len(pins)), make([]int64, 0, len(pins))
	for ref := range pins {
		ids = append(ids, ref.ResourceID)
		revisions = append(revisions, ref.Revision)
	}
	if err := op.checkResourcePolicyEmergency(target.ProjectID, run.CreatedAt, ids); err != nil {
		return err
	}
	var revoked bool
	err = op.row(`SELECT EXISTS (SELECT 1 FROM unnest($1::text[],$2::bigint[]) AS p(resource_id,revision)
		JOIN gateway_agent_resource_revocations r USING(resource_id,revision))`, pq.Array(ids), pq.Array(revisions)).Scan(&revoked)
	if err != nil {
		return err
	}
	if revoked {
		return errResourceRevoked
	}
	return nil
}
