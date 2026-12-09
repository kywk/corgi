package gateway

import (
	"database/sql"
	"errors"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
)

// resolveAgentResourcePolicyStep exposes only the approved digest to policy
// governance. The caller holds the Gateway transaction's advisory lock.
func (op *operation) resolveAgentResourcePolicyStep(scope Scope, step agentresources.PlatformPolicyStep) (string, bool, error) {
	if step.StepType != redactLiteralsStep || step.ContractRevision != 1 || !validID(step.StepID) {
		return "", false, nil
	}
	profile, err := op.approvedRedactionProfile(scope, step.ProfileID, step.ProfileRevision)
	return profile.digest, profile.digest != "", err
}

func (op *operation) approvedRedactionProfile(scope Scope, profileID string, revision int64) (redactionProfile, error) {
	if !scope.valid() || !validID(profileID) || revision < 1 {
		return redactionProfile{}, nil
	}
	var literals []string
	var digest string
	err := op.row(`SELECT p.literals,a.sha256
		FROM gateway_agent_resource_redaction_profiles p
		JOIN gateway_agent_resource_policy_step_profiles a USING(profile_id,profile_revision)
		WHERE (a.workspace_id IS NULL OR (a.workspace_id=$1 AND a.project_id=$2)) AND p.profile_id=$3 AND p.profile_revision=$4
		AND a.revoked_at IS NULL`, scope.WorkspaceID, scope.ProjectID, profileID, revision).
		Scan(pq.Array(&literals), &digest)
	if errors.Is(err, sql.ErrNoRows) {
		return redactionProfile{}, nil
	}
	if err != nil {
		return redactionProfile{}, err
	}
	profile, ok := newRedactionProfile(literals)
	if !ok || profile.digest != digest {
		return redactionProfile{}, nil
	}
	return profile, nil
}
