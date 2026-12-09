package gateway

import (
	"errors"
	"fmt"
	"slices"

	"github.com/whippet/corgi/internal/agentresources"
)

func newAgentResourceUpgradeResult(target agentResourceUpgradeTarget) agentResourceUpgradeResult {
	return agentResourceUpgradeResult{
		agentResourceUpgradeTarget: target, Status: upgradeReady,
		Changes: []agentResourceUpgradeChange{}, Blockers: []AgentResourceProblem{},
	}
}

func unavailableAgentResourceUpgradeTarget(target agentResourceUpgradeTarget) agentResourceUpgradeResult {
	result := newAgentResourceUpgradeResult(target)
	result.Status = upgradeBlocked
	result.Blockers = append(result.Blockers, AgentResourceProblem{Code: errNotFound.Code})
	return result
}

func (r *agentResourceUpgradeResult) block(err error) error {
	problem, ok := previewResourceProblem(err, "")
	if !ok {
		return err
	}
	r.Status = upgradeBlocked
	r.Blockers = append(r.Blockers, problem)
	return nil
}

// A Project resource can only occur in assignments in its own Project. Check
// scope grants before looking up the target, then use release settings visibility.
func (op *operation) readAgentResourceUpgradeTarget(projectID string, target ReleaseTarget) error {
	if projectID != "" && target.ProjectID != projectID {
		return errNotFound
	}
	platform := op.authorize(workbenchPlatformPolicyWrite, target.Scope) == nil
	if target.ProjectID == "" {
		if !platform {
			return errNotFound
		}
		_, err := op.companyAgent(target.AgentID)
		return err
	}
	if !platform && op.authorize(workbenchProjectWrite, target.Scope) != nil {
		return errNotFound
	}
	assignment, err := op.workspaceAgent(target.ProjectID, target.WorkspaceID, target.AgentID)
	if err != nil {
		return err
	}
	if !platform && !assignment.AllowProjectCustomization {
		return errNotFound
	}
	return nil
}

func (op *operation) checkAgentResourceUpgradeVersions(resource storedAgentResource, revisions agentResourceUpgradeRevisions) error {
	from := AgentResourceReference{ResourceID: resource.ResourceID, Revision: revisions.FromRevision}
	if _, err := op.lookupAgentResourceVersion(resource.ProjectID, from, false, false); err != nil {
		return referenceProblem(err, "/from_revision")
	}
	to := AgentResourceReference{ResourceID: resource.ResourceID, Revision: revisions.ToRevision}
	version, err := op.lookupAgentResourceVersion(resource.ProjectID, to, false, false)
	switch {
	case err != nil:
		return referenceProblem(err, "/to_revision")
	case version.Revocation != nil:
		return referenceProblem(errResourceRevoked, "/to_revision")
	case version.Archive != nil:
		return referenceProblem(errAgentResourceArchived, "/to_revision")
	}
	return nil
}

func (op *operation) planAgentResourceUpgrade(resource storedAgentResource, revisions agentResourceUpgradeRevisions, target agentResourceUpgradeTarget, versionsErr error) (agentResourceUpgradeResult, releaseSettings, error) {
	result := newAgentResourceUpgradeResult(target)
	if err := op.readAgentResourceUpgradeTarget(resource.ProjectID, target.Target); err != nil {
		if errors.Is(err, errNotFound) {
			return unavailableAgentResourceUpgradeTarget(target), releaseSettings{}, nil
		}
		return result, releaseSettings{}, err
	}
	candidate, err := op.agentResourceUpgradeCandidate(resource.ResourceID, revisions, &result, versionsErr)
	if err != nil {
		err = result.block(err)
	}
	return result, candidate, err
}

func (op *operation) agentResourceUpgradeCandidate(resourceID string, revisions agentResourceUpgradeRevisions, result *agentResourceUpgradeResult, versionsErr error) (releaseSettings, error) {
	if !op.namedReleaseActor() {
		return releaseSettings{}, errForbidden
	}
	active, err := op.latestReleaseRevision(result.Target)
	if err != nil {
		return releaseSettings{}, err
	}
	if active.Revision != result.ExpectedRevision {
		return releaseSettings{}, errReleaseBase
	}
	before, err := decodeReleaseSettings(result.Target, active.Settings)
	if err != nil {
		return releaseSettings{}, err
	}
	from := agentresources.Ref{ResourceID: resourceID, Revision: revisions.FromRevision}
	to := agentresources.Ref{ResourceID: resourceID, Revision: revisions.ToRevision}
	after := result.replacePinnedRefs(before, from, to)
	if versionsErr != nil {
		return releaseSettings{}, versionsErr
	}
	if len(result.Changes) == 0 {
		return releaseSettings{}, referenceProblem(errState, "/from_revision")
	}
	if _, _, err := op.releaseCandidateGrant(result.Target, before, after); err != nil {
		return releaseSettings{}, err
	}
	// The shared release preflight checks both resource settings validators and
	// the current policy and dependencies. The draft still needs its own preflight.
	preflight, _, err := op.computeReleasePreflight(ReleaseDraft{Target: result.Target, BaseRevision: result.ExpectedRevision}, before, after)
	if err != nil {
		return releaseSettings{}, err
	}
	if preflight.Blocked {
		for _, check := range preflight.WorkspaceChecks {
			if check.After.ReasonCode == errPolicy.Code {
				return releaseSettings{}, errPolicy
			}
		}
		return releaseSettings{}, errReleaseBlocked
	}
	return after, nil
}

func (r *agentResourceUpgradeResult) replacePinnedRefs(before releaseSettings, from, to agentresources.Ref) releaseSettings {
	replace := func(field string, refs []agentresources.Ref) []agentresources.Ref {
		next := slices.Clone(refs)
		for i, ref := range refs {
			if ref == from {
				next[i] = to
				r.Changes = append(r.Changes, agentResourceUpgradeChange{Field: fmt.Sprintf("%s/%d", field, i), Before: from, After: to})
			}
		}
		return next
	}
	after := before
	if before.agent != nil && before.agent.Resources != nil {
		agent := *before.agent
		resources := *agent.Resources
		resources.HarnessRefs = replace("/agent_resources/harness_refs", resources.HarnessRefs)
		resources.AllowedHarnessRefs = replace("/agent_resources/allowed_harness_refs", resources.AllowedHarnessRefs)
		resources.RequiredSkillRefs = replace("/agent_resources/required_skill_refs", resources.RequiredSkillRefs)
		resources.AllowedSkillRefs = replace("/agent_resources/allowed_skill_refs", resources.AllowedSkillRefs)
		resources.DefaultSkillRefs = replace("/agent_resources/default_skill_refs", resources.DefaultSkillRefs)
		agent.Resources = &resources
		after.agent = &agent
	}
	if before.assignment != nil && before.assignment.Customization.Resources != nil {
		assignment := *before.assignment
		resources := *assignment.Customization.Resources
		resources.HarnessRefs = replace("/customization/agent_resources/harness_refs", resources.HarnessRefs)
		resources.PlatformSkillRefs = replace("/customization/agent_resources/platform_skill_refs", resources.PlatformSkillRefs)
		resources.ProjectSkillRefs = replace("/customization/agent_resources/project_skill_refs", resources.ProjectSkillRefs)
		assignment.Customization.Resources = &resources
		after.assignment = &assignment
	}
	return after
}

func (op *operation) createAgentResourceUpgradeDraft(resourceID string, result *agentResourceUpgradeResult, candidate releaseSettings) error {
	// Omit lifecycle metadata so the release writer inherits it from the base.
	candidate.lifecycle = AgentLifecycle{}
	body := createReleaseRequest{BaseRevision: &result.ExpectedRevision, ChangeReasonCode: "agent_resource_upgrade"}
	draftReply, err := op.insertReleaseDraft(result.Target, body, candidate.json(), 0)
	if err != nil {
		return result.block(err)
	}
	draft := draftReply.body.(ReleaseDraft)
	result.Status, result.DraftID, result.DraftVersion = upgradeDraftCreated, draft.DraftID, draft.DraftVersion
	op.event.ProjectID, op.event.WorkspaceID, op.event.AgentID = draft.Target.ProjectID, draft.Target.WorkspaceID, draft.Target.AgentID
	op.event.Action, op.event.ResourceID = "revision.draft.create", resourceID
	return op.audit(op.event)
}
