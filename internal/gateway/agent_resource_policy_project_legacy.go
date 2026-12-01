package gateway

import (
	"errors"
	"fmt"
	"slices"

	"github.com/whippet/corgi/internal/agentresources"
)

type projectLegacyResourceRef struct {
	agentresources.Ref
	Kind   string
	Field  string
	Active bool
}

func projectLegacyAssignmentRefs(a WorkspaceAgentAssignment) (live, options []projectLegacyResourceRef) {
	catalog, custom := catalogResourceSettings(&a.Agent), assignmentResourceSettings(&a)
	appendRefs := func(out []projectLegacyResourceRef, refs []agentresources.Ref, kind, field string) []projectLegacyResourceRef {
		for i, ref := range refs {
			out = append(out, projectLegacyResourceRef{Ref: ref, Kind: kind, Field: fmt.Sprintf("%s/%d", field, i)})
		}
		return out
	}
	live = appendRefs(live, catalog.HarnessRefs, "harness", "/agent_resources/harness_refs")
	live = appendRefs(live, catalog.RequiredSkillRefs, "skill", "/agent_resources/required_skill_refs")
	selected, selectionField := catalog.DefaultSkillRefs, "/agent_resources/default_skill_refs"
	if a.AllowProjectCustomization && a.ResourceDelegation != nil {
		if a.ResourceDelegation.HarnessSupplement {
			options = appendRefs(options, catalog.AllowedHarnessRefs, "harness", "/agent_resources/allowed_harness_refs")
			for i, ref := range custom.HarnessRefs {
				if slices.Contains(catalog.AllowedHarnessRefs, ref) {
					live = append(live, projectLegacyResourceRef{Ref: ref, Kind: "harness", Field: fmt.Sprintf("/customization/agent_resources/harness_refs/%d", i)})
				}
			}
		}
		if a.ResourceDelegation.SelectApprovedSkills {
			options = appendRefs(options, catalog.AllowedSkillRefs, "skill", "/agent_resources/allowed_skill_refs")
			if custom.PlatformSkillRefs != nil {
				selected, selectionField = custom.PlatformSkillRefs, "/customization/agent_resources/platform_skill_refs"
			}
		}
	}
	for i, ref := range selected {
		if slices.Contains(catalog.AllowedSkillRefs, ref) {
			live = append(live, projectLegacyResourceRef{Ref: ref, Kind: "skill", Field: fmt.Sprintf("%s/%d", selectionField, i)})
		}
	}
	for i := range live {
		live[i].Active = true
	}
	return live, options
}

func projectLegacyResourceVersions(assignments []WorkspaceAgentAssignment) map[string][]projectLegacyResourceRef {
	versions := map[string][]projectLegacyResourceRef{}
	type refKey struct {
		agentresources.Ref
		Kind string
	}
	indices := map[refKey]int{}
	for _, a := range assignments {
		live, options := projectLegacyAssignmentRefs(a)
		for _, ref := range append(live, options...) {
			key := refKey{ref.Ref, ref.Kind}
			if index, exists := indices[key]; exists {
				versions[ref.ResourceID][index].Active = versions[ref.ResourceID][index].Active || ref.Active
				continue
			}
			indices[key] = len(versions[ref.ResourceID])
			versions[ref.ResourceID] = append(versions[ref.ResourceID], ref)
		}
	}
	return versions
}

func (op *operation) legacyProjectResource(rule projectResourcePolicyRule, refs []projectLegacyResourceRef) (legacyProjectResource, error) {
	if !rule.Legacy || len(refs) == 0 || len(rule.Emergencies) != 0 {
		return legacyProjectResource{}, errNotFound
	}
	out := legacyProjectResource{Mode: projectResourcePolicyLegacy, ReasonCode: "legacy_delegation", AllowedActions: []string{}}
	for _, ref := range refs {
		if rule.Kind != ref.Kind {
			continue
		}
		v, err := op.lookupAgentResourceVersion("", AgentResourceReference(ref.Ref), false, false)
		if errors.Is(err, errNotFound) {
			continue
		}
		if err != nil {
			return out, err
		}
		if v.Revocation != nil || v.BodyPurgedAt != nil || v.Archive != nil && !ref.Active {
			continue
		}
		out.EligibleRevisions = append(out.EligibleRevisions, v.Revision)
		// Display the newest version the Project can actually reference.
		if v.Revision == slices.Max(out.EligibleRevisions) {
			out.projectResourceIdentity = projectResourceMetadata(v)
		}
	}
	if len(out.EligibleRevisions) == 0 {
		return out, errNotFound
	}
	slices.Sort(out.EligibleRevisions)
	return out, nil
}
