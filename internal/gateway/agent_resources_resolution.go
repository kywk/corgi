package gateway

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/whippet/corgi/internal/agentresources"
)

var (
	errResourceRevoked           = &apiError{409, "resource_revoked", "The Agent resource version is revoked"}
	errResourceReferenceConflict = &apiError{409, "resource_reference_conflict", "Only one version of each resource may be active"}
)

func referenceProblem(err error, field string) error {
	var detailed *agentResourceError
	if errors.As(err, &detailed) {
		return err
	}
	var api *apiError
	if !errors.As(err, &api) {
		return err
	}
	return &agentResourceError{
		AgentResourceProblem: AgentResourceProblem{Code: api.Code, Field: field},
		Message:              api.Message, status: api.status,
	}
}

type resourceReferenceGroup struct {
	field        string
	kind         string
	refs         []agentresources.Ref
	prior        []agentresources.Ref
	platformOnly bool
}

func catalogReferenceGroups(current agentresources.Catalog, prior agentresources.Catalog) []resourceReferenceGroup {
	return []resourceReferenceGroup{
		{"/agent_resources/harness_refs", "harness", current.HarnessRefs, prior.HarnessRefs, true},
		{"/agent_resources/allowed_harness_refs", "harness", current.AllowedHarnessRefs, prior.AllowedHarnessRefs, true},
		{"/agent_resources/required_skill_refs", "skill", current.RequiredSkillRefs, prior.RequiredSkillRefs, true},
		{"/agent_resources/allowed_skill_refs", "skill", current.AllowedSkillRefs, prior.AllowedSkillRefs, true},
		{"/agent_resources/default_skill_refs", "skill", current.DefaultSkillRefs, prior.DefaultSkillRefs, true},
	}
}

func catalogResourceSettings(a *CompanyAgent) agentresources.Catalog {
	if a == nil || a.Resources == nil {
		return agentresources.Catalog{}
	}
	return *a.Resources
}

func assignmentResourceSettings(a *WorkspaceAgentAssignment) agentresources.Customization {
	if a == nil || !a.AllowProjectCustomization || a.Customization.Resources == nil {
		return agentresources.Customization{}
	}
	return *a.Customization.Resources
}

func (op *operation) checkedResource(scope Scope, ref agentresources.Ref, wantKind string, platformOnly bool) (AgentResourceVersionLookup, error) {
	v, err := op.resolveAgentResourceVersion(scope, AgentResourceReference(ref))
	switch {
	case err != nil:
		return v, err
	case v.Kind != wantKind || platformOnly && v.ProjectID != "":
		return v, errNotFound
	case v.Revocation != nil:
		return v, errResourceRevoked
	}
	return v, nil
}

func (op *operation) validateResourceReferences(scope Scope, groups []resourceReferenceGroup) error {
	for _, group := range groups {
		if len(group.refs) > 64 {
			return referenceProblem(invalid("A resource selection can contain at most 64 references"), group.field)
		}
		for index, ref := range group.refs {
			v, err := op.checkedResource(scope, ref, group.kind, group.platformOnly)
			if err == nil && v.Archive != nil && !slices.Contains(group.prior, ref) {
				err = errAgentResourceArchived
			}
			if err != nil {
				return referenceProblem(err, fmt.Sprintf("%s/%d", group.field, index))
			}
		}
	}
	return nil
}

func validManualSkillTools(tools []string) bool {
	if len(tools) > 64 {
		return false
	}
	seen := make(map[string]bool, len(tools))
	for _, id := range tools {
		if !validID(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func validateManualSkills(skills []agentresources.ManualSkill, tools []string, field string) error {
	if len(skills) > 64 {
		return referenceProblem(invalid("At most 64 manual Skills can be configured"), field)
	}
	seen := make(map[string]bool, len(skills))
	for index, skill := range skills {
		item := fmt.Sprintf("%s/%d", field, index)
		if !validID(skill.ID) || seen[skill.ID] || !validLabel(skill.Name, 256) ||
			len(skill.TextBody) == 0 || !validManualSkillTools(skill.RequiredTools) || strings.ContainsRune(skill.TextBody, 0) {
			return referenceProblem(invalid("Invalid manual Skill"), item)
		}
		if len(skill.TextBody) > agentresources.MaxTextBytes {
			return agentResourceContentTooLarge(item+"/text_body", agentresources.MaxTextBytes, len(skill.TextBody))
		}
		if !subset(skill.RequiredTools, tools) {
			return referenceProblem(errPolicy, item+"/required_tools")
		}
		seen[skill.ID] = true
	}
	return nil
}

func referencesWithin(values, allowed []agentresources.Ref) bool {
	for _, ref := range values {
		if !slices.Contains(allowed, ref) {
			return false
		}
	}
	return true
}

func (op *operation) validateCatalogResources(before, next *CompanyAgent) error {
	if next == nil || next.Resources == nil {
		return nil
	}
	settings := *next.Resources
	if !referencesWithin(settings.DefaultSkillRefs, settings.AllowedSkillRefs) {
		return referenceProblem(errPolicy, "/agent_resources/default_skill_refs")
	}
	if err := validateManualSkills(settings.ManualSkills, next.Tools, "/agent_resources/manual_skills"); err != nil {
		return err
	}
	if err := op.validateResourceReferences(Scope{}, catalogReferenceGroups(settings, catalogResourceSettings(before))); err != nil {
		return err
	}
	_, err := op.resourceManifest(Project{}, WorkspaceAgentAssignment{Agent: *next})
	return err
}

// The assignment validation also checks references that are inherited for the first time.
func (op *operation) validateAssignmentResources(before, next *WorkspaceAgentAssignment) error {
	if next == nil {
		return nil
	}
	if next.Agent.Resources == nil && next.Customization.Resources == nil && next.ResourceDelegation == nil {
		return nil
	}
	settings := assignmentResourceSettings(next)
	prior := assignmentResourceSettings(before)
	base := "/customization/agent_resources"
	scope := Scope{ProjectID: next.ProjectID, WorkspaceID: next.WorkspaceID}
	catalog := catalogResourceSettings(&next.Agent)

	if !next.AllowProjectCustomization && (next.Customization.Resources != nil || next.ResourceDelegation != nil && *next.ResourceDelegation != (agentresources.Delegation{})) {
		return referenceProblem(errPolicy, "/allow_project_customization")
	}
	if next.Customization.Resources != nil {
		delegation := agentresources.Delegation{}
		if next.ResourceDelegation != nil {
			delegation = *next.ResourceDelegation
		}
		if !delegation.HarnessSupplement && (len(settings.HarnessRefs) != 0 || settings.ManualHarness != "") ||
			!delegation.SelectApprovedSkills && settings.PlatformSkillRefs != nil ||
			!delegation.UseProjectSkills && len(settings.ProjectSkillRefs) != 0 ||
			!delegation.WriteManualSkills && len(settings.ManualSkills) != 0 {
			return referenceProblem(errPolicy, base)
		}
		if !validAgentInstructions(settings.ManualHarness) {
			return referenceProblem(invalid("Invalid manual Harness"), base+"/manual_harness")
		}
		if err := validateManualSkills(settings.ManualSkills, next.Agent.Tools, base+"/manual_skills"); err != nil {
			return err
		}
	}

	groups := []resourceReferenceGroup{
		{base + "/harness_refs", "harness", settings.HarnessRefs, prior.HarnessRefs, false},
		{base + "/platform_skill_refs", "skill", settings.PlatformSkillRefs, prior.PlatformSkillRefs, true},
		{base + "/project_skill_refs", "skill", settings.ProjectSkillRefs, prior.ProjectSkillRefs, false},
	}
	if before == nil {
		platform := catalogReferenceGroups(catalog, agentresources.Catalog{})
		// The allowed choices are owned by the catalog. Only selections inherited
		// by this assignment create an effective dependency.
		groups = append(groups, platform[0], platform[2])
		if settings.PlatformSkillRefs == nil {
			groups = append(groups, platform[4])
		}
	}
	if err := op.validateResourceReferences(scope, groups); err != nil {
		return err
	}
	p, err := op.project(next.ProjectID)
	if err != nil {
		return err
	}
	_, err = op.resourceManifest(p, *next)
	return err
}

// Legacy-only assignments keep the original snapshot and worker wire format.
func (op *operation) resolveAgentResources(p Project, s WorkspaceAgentAssignment) (*agentresources.Manifest, error) {
	catalog, custom := catalogResourceSettings(&s.Agent), assignmentResourceSettings(&s)
	activeSkills := catalog.DefaultSkillRefs
	if custom.PlatformSkillRefs != nil {
		activeSkills = custom.PlatformSkillRefs
	}
	if len(catalog.HarnessRefs)+len(catalog.RequiredSkillRefs)+len(activeSkills)+len(catalog.ManualSkills)+
		len(custom.HarnessRefs)+len(custom.ProjectSkillRefs)+len(custom.ManualSkills) == 0 && custom.ManualHarness == "" {
		return nil, nil
	}
	resolved, err := op.resourceManifest(p, s)
	return &resolved, err
}

type manifestResolution struct {
	manifest agentresources.Manifest
	seen     map[string]int64
}

func (r *manifestResolution) add(entry agentresources.Entry) error {
	if entry.Ref != nil {
		if revision, exists := r.seen[entry.Ref.ResourceID]; exists {
			if revision != entry.Ref.Revision {
				return errResourceReferenceConflict
			}
			return nil
		}
		r.seen[entry.Ref.ResourceID] = entry.Ref.Revision
	}
	if len(r.manifest.Entries) >= agentresources.MaxEntries {
		return invalid("The Agent resource limit is 128 entries")
	}
	r.manifest.ResolvedTextSizeBytes += entry.TextSizeBytes
	if r.manifest.ResolvedTextSizeBytes > agentresources.MaxResolveBytes {
		return agentResourceContentTooLarge(fmt.Sprintf("/resolution/entries/%d", len(r.manifest.Entries)), agentresources.MaxResolveBytes, r.manifest.ResolvedTextSizeBytes)
	}
	r.manifest.Entries = append(r.manifest.Entries, entry)
	return nil
}

type effectiveResourceGroup struct {
	refs     []agentresources.Ref
	field    string
	kind     string
	trust    string
	required bool
	allowed  []agentresources.Ref
	owner    string
}

func (op *operation) resolveResourceGroup(r *manifestResolution, scope Scope, p Project, agent CompanyAgent, group effectiveResourceGroup) error {
	for i, ref := range group.refs {
		field := fmt.Sprintf("%s/%d", group.field, i)
		v, err := op.checkedResource(scope, ref, group.kind, group.owner == "platform")
		if err != nil {
			return referenceProblem(err, field)
		}
		if group.owner == "project" && (v.ProjectID == "" || scope.ProjectID != v.ProjectID) {
			return referenceProblem(errNotFound, field)
		}
		if group.owner != "project" && group.trust == "project" && v.ProjectID == "" && !slices.Contains(group.allowed, ref) {
			return referenceProblem(errPolicy, field)
		}
		settings := v.Settings
		if settings == nil {
			return referenceProblem(errNotFound, field)
		}
		if !validResourceTools(p, agent, settings.RequiredTools) {
			return referenceProblem(errPolicy, field)
		}
		if err := r.add(agentresources.Entry{
			Kind: v.Kind, Source: v.Scope + "_resource", Trust: group.trust, Required: group.required,
			Ref: &ref, ContentFormat: v.ContentFormat, TextSizeBytes: v.TextSizeBytes,
			TextSHA256: v.TextSHA256, TextBody: settings.TextBody, RequiredTools: settings.RequiredTools, Package: settings.Package,
		}); err != nil {
			return referenceProblem(err, field)
		}
	}
	return nil
}

func validResourceTools(p Project, agent CompanyAgent, tools []string) bool {
	return subset(tools, agent.Tools) && (p.ID == "" || subset(tools, p.Policy.Tools))
}

func resourceTextEntry(kind, source, trust, text string, tools []string) agentresources.Entry {
	if tools == nil {
		tools = []string{}
	}
	return agentresources.Entry{
		Kind: kind, Source: source, Trust: trust, ContentFormat: agentresources.TextFormat,
		TextSizeBytes: len(text), TextSHA256: agentresources.Digest([]byte(text)), TextBody: text, RequiredTools: tools,
	}
}

func (r *manifestResolution) addHarness(source, trust, text string) error {
	if text == "" {
		return nil
	}
	return r.add(resourceTextEntry("harness", source, trust, text, nil))
}

func (op *operation) resourceManifest(p Project, s WorkspaceAgentAssignment) (agentresources.Manifest, error) {
	empty := agentresources.Manifest{}
	catalog, custom := catalogResourceSettings(&s.Agent), assignmentResourceSettings(&s)
	scope := Scope{ProjectID: s.ProjectID, WorkspaceID: s.WorkspaceID}
	r := manifestResolution{seen: make(map[string]int64), manifest: agentresources.Manifest{
		ManifestVersion: agentresources.Version, ResolverVersion: agentresources.Version,
		AgentRevision: s.Agent.Revision, AssignmentRevision: s.Revision, Entries: []agentresources.Entry{},
	}}
	resolve := func(group effectiveResourceGroup) error {
		return op.resolveResourceGroup(&r, scope, p, s.Agent, group)
	}
	if err := resolve(effectiveResourceGroup{refs: catalog.HarnessRefs, field: "/agent_resources/harness_refs", kind: "harness", trust: "platform", owner: "platform"}); err != nil {
		return empty, err
	}
	if err := r.addHarness("catalog_harness", "platform", s.Agent.Harness); err != nil {
		return empty, err
	}
	if err := resolve(effectiveResourceGroup{refs: custom.HarnessRefs, field: "/customization/agent_resources/harness_refs", kind: "harness", trust: "project", allowed: catalog.AllowedHarnessRefs}); err != nil {
		return empty, err
	}
	if s.AllowProjectCustomization {
		if err := r.addHarness("assignment_domain_instructions", "project", s.Customization.DomainInstructions); err != nil {
			return empty, err
		}
		if err := r.addHarness("assignment_harness", "project", custom.ManualHarness); err != nil {
			return empty, err
		}
	}
	selected := effectiveResourceGroup{refs: catalog.DefaultSkillRefs, field: "/agent_resources/default_skill_refs", kind: "skill", trust: "platform", owner: "platform"}
	if custom.PlatformSkillRefs != nil {
		selected.refs, selected.trust = custom.PlatformSkillRefs, "project"
		selected.field, selected.allowed = "/customization/agent_resources/platform_skill_refs", catalog.AllowedSkillRefs
	}
	for _, group := range []effectiveResourceGroup{
		{refs: catalog.RequiredSkillRefs, field: "/agent_resources/required_skill_refs", kind: "skill", trust: "platform", required: true, owner: "platform"},
		selected,
		{refs: custom.ProjectSkillRefs, field: "/customization/agent_resources/project_skill_refs", kind: "skill", trust: "project", owner: "project"},
	} {
		if err := resolve(group); err != nil {
			return empty, err
		}
	}
	for _, group := range []struct {
		skills               []agentresources.ManualSkill
		source, trust, field string
	}{
		{catalog.ManualSkills, "catalog_manual_skill", "platform", "/agent_resources/manual_skills"},
		{custom.ManualSkills, "assignment_manual_skill", "project", "/customization/agent_resources/manual_skills"},
	} {
		for i, skill := range group.skills {
			if !validResourceTools(p, s.Agent, skill.RequiredTools) {
				return empty, referenceProblem(errPolicy, fmt.Sprintf("%s/%d/required_tools", group.field, i))
			}
			entry := resourceTextEntry("skill", group.source, group.trust, skill.TextBody, skill.RequiredTools)
			entry.ManualID = skill.ID
			if err := r.add(entry); err != nil {
				return empty, err
			}
		}
	}
	if err := populateAgentResourcePackageMetadata(&r.manifest); err != nil {
		return empty, err
	}
	r.manifest.ManifestSHA256 = r.manifest.Hash()
	return r.manifest, nil
}

// A workflow step may narrow the set of Skills but may not introduce
// instructions or assets outside the parent task's resolved configuration.
func withinParentResources(child, parent *agentresources.Manifest) bool {
	if child == nil {
		return parent == nil || !slices.ContainsFunc(parent.Entries, func(e agentresources.Entry) bool {
			return e.Kind == "harness" && e.Source != "catalog_harness" && e.Source != "assignment_domain_instructions"
		})
	}
	if parent == nil {
		return false
	}
	sameEntry := func(a, b agentresources.Entry) bool {
		sameRef := a.Ref == nil && b.Ref == nil || a.Ref != nil && b.Ref != nil && *a.Ref == *b.Ref
		return sameRef && a.Kind == b.Kind && a.Source == b.Source && a.Trust == b.Trust &&
			a.ManualID == b.ManualID && a.TextSHA256 == b.TextSHA256
	}
	harnessIndex := 0
	for _, entry := range child.Entries {
		if entry.Kind == "harness" {
			for harnessIndex < len(parent.Entries) && parent.Entries[harnessIndex].Kind != "harness" {
				harnessIndex++
			}
			if harnessIndex >= len(parent.Entries) || !sameEntry(entry, parent.Entries[harnessIndex]) {
				return false
			}
			harnessIndex++
			continue
		}
		if !slices.ContainsFunc(parent.Entries, func(e agentresources.Entry) bool { return sameEntry(entry, e) }) {
			return false
		}
	}
	for _, e := range parent.Entries[harnessIndex:] {
		if e.Kind == "harness" {
			return false
		}
	}
	return true
}
