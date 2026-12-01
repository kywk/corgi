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
}

func (op *operation) agentResourceOptions(catalog agentresources.Catalog) (map[string][]agentResourceOption, error) {
	options := make(map[string][]agentResourceOption, 4)
	for key, refs := range map[string][]agentresources.Ref{
		"allowed_harness_refs": catalog.AllowedHarnessRefs,
		"required_skill_refs":  catalog.RequiredSkillRefs,
		"allowed_skill_refs":   catalog.AllowedSkillRefs,
		"default_skill_refs":   catalog.DefaultSkillRefs,
	} {
		values := make([]agentResourceOption, 0, len(refs))
		for _, ref := range refs {
			v, err := op.lookupAgentResourceVersion("", AgentResourceReference(ref), false, false)
			if err != nil {
				return nil, err
			}
			status := v.Status
			if status == "published" && v.Archive != nil {
				status = "archived"
			}
			values = append(values, agentResourceOption{Ref: ref, Slug: v.Slug, Name: v.Name, Status: status})
		}
		options[key] = values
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
	target, err := op.releaseTarget(RolePlatformAdmin, RoleProjectAdmin)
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
	}
	if next.Revision != *input.AssignmentRevision {
		return reply{}, errVersion
	}

	permissions := op.authorize(target.Scope, RolePlatformAdmin) == nil
	if input.Catalog != nil {
		if err := op.authorize(Scope{}, RolePlatformAdmin); err != nil {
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
	out.PlatformOptions, err = op.agentResourceOptions(catalogResourceSettings(&next.Agent))
	if err != nil {
		if problem, ok := previewResourceProblem(err, "/catalog/agent_resources"); ok {
			out.PlatformOptions = map[string][]agentResourceOption{}
			out.Blockers = append(out.Blockers, problem)
			return respond(http.StatusOK, out), nil
		}
		return reply{}, err
	}

	p, err := op.project(target.ProjectID)
	if err != nil {
		return reply{}, err
	}
	if !next.Agent.allowedBy(p.Policy) || !subset(next.Customization.Skills, next.Agent.Skills) {
		out.Blockers = append(out.Blockers, AgentResourceProblem{Code: errPolicy.Code, Field: "/assignment"})
		return respond(http.StatusOK, out), nil
	}
	if input.Catalog != nil {
		if err := op.validateCatalogResources(&a, &next.Agent); err != nil {
			if problem, ok := previewResourceProblem(err, "/catalog"); ok {
				out.Blockers = append(out.Blockers, problem)
				return respond(http.StatusOK, out), nil
			}
			return reply{}, err
		}
	}
	if input.Assignment != nil {
		if err := op.validateAssignmentResources(previous, &next); err != nil {
			if problem, ok := previewResourceProblem(err, "/assignment"); ok {
				out.Blockers = append(out.Blockers, problem)
				return respond(http.StatusOK, out), nil
			}
			return reply{}, err
		}
	}
	m, err := op.resourceManifest(p, next)
	if err != nil {
		if problem, ok := previewResourceProblem(err, "/resolution"); ok {
			out.Blockers = append(out.Blockers, problem)
			return respond(http.StatusOK, out), nil
		}
		return reply{}, err
	}
	out.Requirements = resourceRequirements(&m)
	if !permissions && !next.AllowProjectCustomization {
		m = m.Metadata()
	}
	out.Resolution = &m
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
