package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/whippet/corgi/internal/agentresources"
)

type agentResourceOption struct {
	Ref    agentresources.Ref `json:"ref"`
	Slug   string             `json:"slug"`
	Name   string             `json:"name"`
	Status string             `json:"status"`
}

type agentResourceRequirements struct {
	ManifestVersion int                                 `json:"manifest_version"`
	ContentFormats  []string                            `json:"content_formats"`
	MinTextBytes    int                                 `json:"min_resolved_text_bytes"`
	Packages        []agentresources.PackageRequirement `json:"packages"`
}

type agentResourcePreview struct {
	PlatformOptions        map[string][]agentResourceOption `json:"platform_options"`
	PlatformSkillSelection string                           `json:"platform_skill_selection"`
	Blockers               []AgentResourceProblem           `json:"blockers"`
	Resolution             *agentresources.Manifest         `json:"resolution,omitempty"`
	Requirements           *agentResourceRequirements       `json:"requirements,omitempty"`
	PolicyResolution       *agentresources.PolicySnapshot   `json:"policy_resolution,omitempty"`
	blockerRevision        int64
}

type agentResourcePreviewProblem struct {
	AgentResourceProblem
	ResourceRevision int64 `json:"resource_revision,omitempty"`
}

func (out *agentResourcePreview) addProblem(err error, field string) bool {
	problem, ok := previewResourceProblem(err, field)
	if !ok {
		return false
	}
	out.Blockers = append(out.Blockers, problem)
	var conflict *resourcePolicyVersionConflict
	if errors.As(err, &conflict) {
		out.blockerRevision = conflict.resourceRevision
	}
	return true
}

func (out agentResourcePreview) MarshalJSON() ([]byte, error) {
	type previewFields agentResourcePreview
	if out.blockerRevision == 0 {
		return json.Marshal(previewFields(out))
	}
	blockers := make([]agentResourcePreviewProblem, len(out.Blockers))
	for i, problem := range out.Blockers {
		blockers[i].AgentResourceProblem = problem
		if problem.Code == errResourceReferenceConflict.Code {
			blockers[i].ResourceRevision = out.blockerRevision
		}
	}
	return json.Marshal(struct {
		previewFields
		Blockers []agentResourcePreviewProblem `json:"blockers"`
	}{previewFields(out), blockers})
}

func (op *operation) agentResourceOptions(catalog agentresources.Catalog, policy *resourcePolicyResolution) (map[string][]agentResourceOption, error) {
	options := make(map[string][]agentResourceOption, 4)
	for _, group := range []struct {
		key  string
		refs []agentresources.Ref
	}{
		{"allowed_harness_refs", catalog.AllowedHarnessRefs},
		{"required_skill_refs", catalog.RequiredSkillRefs},
		{"allowed_skill_refs", catalog.AllowedSkillRefs},
		{"default_skill_refs", catalog.DefaultSkillRefs},
	} {
		values := make([]agentResourceOption, 0, len(group.refs))
		for _, ref := range group.refs {
			if !policy.visibleOption(ref) {
				continue
			}
			v, err := op.lookupAgentResourceVersion("", AgentResourceReference(ref), false, false)
			if err != nil {
				return nil, err
			}
			if policy.managed() && (v.Archive != nil || v.Revocation != nil) {
				continue
			}
			status := v.Status
			if status == "published" && v.Archive != nil {
				status = "archived"
			}
			values = append(values, agentResourceOption{Ref: ref, Slug: v.Slug, Name: v.Name, Status: status})
		}
		options[group.key] = values
	}
	return options, nil
}

func resourceRequirements(m *agentresources.Manifest) *agentResourceRequirements {
	out := &agentResourceRequirements{
		ManifestVersion: agentresources.Version, ContentFormats: []string{agentresources.TextFormat},
		MinTextBytes: m.ResolvedTextSizeBytes, Packages: []agentresources.PackageRequirement{},
	}
	for _, entry := range m.Entries {
		if entry.Package != nil && entry.Ref != nil {
			out.Packages = append(out.Packages, agentresources.PackageRequirement{
				Ref: *entry.Ref, HostType: entry.Package.HostType, PackageSHA256: entry.Package.SHA256,
			})
		}
	}
	return out
}

func previewResourceProblem(err error, field string) (AgentResourceProblem, bool) {
	var detail *agentResourceError
	if errors.As(err, &detail) {
		return detail.AgentResourceProblem, true
	}
	var fault *apiError
	if errors.As(err, &fault) && fault.status != http.StatusInternalServerError {
		return AgentResourceProblem{Code: fault.Code, Field: field}, true
	}
	return AgentResourceProblem{}, false
}

func previewAgentResources(op *operation) (reply, error) {
	target, err := op.releaseTarget()
	if err != nil {
		return reply{}, err
	}
	var input struct {
		AgentRevision      *int64          `json:"agent_revision"`
		AssignmentRevision *int64          `json:"assignment_revision"`
		Catalog            json.RawMessage `json:"catalog"`
		Assignment         json.RawMessage `json:"assignment"`
	}
	if err := decode(op.request, &input, false); err != nil {
		return reply{}, err
	}
	if input.AgentRevision == nil || input.AssignmentRevision == nil || *input.AgentRevision < 1 ||
		*input.AssignmentRevision < 0 || *input.AssignmentRevision == 0 && input.Assignment == nil ||
		bytes.Equal(bytes.TrimSpace(input.Catalog), []byte("null")) || bytes.Equal(bytes.TrimSpace(input.Assignment), []byte("null")) {
		return reply{}, invalid("Expected configuration revisions and optional candidate objects")
	}
	a, err := op.companyAgent(target.AgentID)
	if err != nil {
		return reply{}, err
	}
	if a.Revision != *input.AgentRevision {
		return reply{}, errVersion
	}
	next := WorkspaceAgentAssignment{ProjectID: target.ProjectID, WorkspaceID: target.WorkspaceID, AgentID: target.AgentID, Agent: a}
	active, err := op.workspaceAgent(target.ProjectID, target.WorkspaceID, target.AgentID)
	var previous *WorkspaceAgentAssignment
	if err == nil {
		next, previous = active, &active
	} else if !errors.Is(err, errNotFound) {
		return reply{}, err
	} else if *input.AssignmentRevision > 0 {
		return reply{}, errNotFound
	}
	if next.Revision != *input.AssignmentRevision {
		return reply{}, errVersion
	}

	permissions := op.authorize(workbenchPlatformPolicyWrite, target.Scope) == nil
	if input.Catalog != nil {
		if err := op.authorize(workbenchPlatformPolicyWrite, Scope{}); err != nil {
			return reply{}, err
		}
		candidate, err := decodeReleaseSettings(ReleaseTarget{AgentID: target.AgentID}, input.Catalog)
		if err != nil {
			return reply{}, err
		}
		next.Agent = *candidate.agent
		if next.Agent.Resources == nil {
			next.Agent.Resources = a.Resources
		}
		next.Agent.Revision = *input.AgentRevision
	}
	if input.Assignment != nil {
		candidate, err := decodeReleaseSettings(target, input.Assignment)
		if err != nil {
			return reply{}, err
		}
		proposed := candidate.assignment
		if !permissions && (!active.AllowProjectCustomization || !proposed.AllowProjectCustomization ||
			proposed.ResourceDelegation != nil && !samePreviewDelegation(active.ResourceDelegation, proposed.ResourceDelegation)) {
			return reply{}, errForbidden
		}
		next.AllowProjectCustomization, next.Customization = proposed.AllowProjectCustomization, proposed.Customization
		if next.Customization.Resources == nil {
			next.Customization.Resources = active.Customization.Resources
		}
		if proposed.ResourceDelegation != nil {
			next.ResourceDelegation = proposed.ResourceDelegation
			next.clearRevokedCustomization(active.ResourceDelegation)
		} else if !next.AllowProjectCustomization && active.Customization.Resources != nil {
			return reply{}, errVersion
		}
	}

	out := agentResourcePreview{
		PlatformSkillSelection: "inherit", Blockers: []AgentResourceProblem{},
	}
	if assignmentResourceSettings(&next).PlatformSkillRefs != nil {
		out.PlatformSkillSelection = "explicit"
	}
	p, err := op.project(target.WorkspaceID, target.ProjectID)
	if err != nil {
		return reply{}, err
	}
	policy, err := op.loadResourcePolicyResolution(target.Scope, next.Agent)
	if err != nil {
		return reply{}, err
	}
	out.PlatformOptions, err = op.agentResourceOptions(catalogResourceSettings(&next.Agent), policy)
	if err != nil {
		if out.addProblem(err, "/catalog/agent_resources") {
			out.PlatformOptions = map[string][]agentResourceOption{}
			return respond(http.StatusOK, out), nil
		}
		return reply{}, err
	}

	if !next.Agent.allowedBy(p.Policy) || !subset(next.Customization.Skills, next.Agent.Skills) {
		out.Blockers = append(out.Blockers, AgentResourceProblem{Code: errPolicy.Code, Field: "/assignment"})
		return respond(http.StatusOK, out), nil
	}
	if input.Catalog != nil {
		if err := op.validateCatalogResourceSettings(&a, &next.Agent); err != nil {
			if out.addProblem(err, "/catalog") {
				return respond(http.StatusOK, out), nil
			}
			return reply{}, err
		}
	}
	if input.Assignment != nil || policy.managed() && input.Catalog != nil {
		if err := op.validateAssignmentResourceSettings(previous, &next, policy); err != nil {
			if out.addProblem(err, "/assignment") {
				return respond(http.StatusOK, out), nil
			}
			return reply{}, err
		}
	}
	resolved, err := op.resolveResourceConfiguration(p, next, policy, nil, true)
	if err != nil {
		if out.addProblem(err, "/resolution") {
			return respond(http.StatusOK, out), nil
		}
		return reply{}, err
	}
	if resolved.policy != nil {
		versioned := op.request.Header.Get(agentresources.PolicyProtocolHeader) == "2"
		if !versioned && resolved.policy.RequiresV2() {
			out.Blockers = append(out.Blockers, AgentResourceProblem{Code: errPolicy.Code, Field: "/resolution"})
			return respond(http.StatusOK, out), nil
		}
		if versioned {
			out.PolicyResolution = resolved.policy
		}
		if resolved.policy.RequiresV2() {
			return respond(http.StatusOK, out), nil
		}
	}
	if m := resolved.manifest; m != nil {
		out.Requirements = resourceRequirements(m)
		if !permissions && !next.AllowProjectCustomization {
			metadata := m.Metadata()
			m = &metadata
		}
		out.Resolution = m
	}
	return respond(http.StatusOK, out), nil
}

func samePreviewDelegation(left, right *agentresources.Delegation) bool {
	a, b := agentresources.Delegation{}, agentresources.Delegation{}
	if left != nil {
		a = *left
	}
	if right != nil {
		b = *right
	}
	return a == b
}
