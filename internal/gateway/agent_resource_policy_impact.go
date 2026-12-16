package gateway

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
)

type agentResourcePolicyImpactInputs struct {
	Projects []agentResourcePolicyProject
	Peers    []agentResourcePolicyPeer
	Blocks   []agentResourcePolicyBlock
}

type agentResourcePolicyProject struct {
	Scope
	PolicyVersion int64
	Policy        Policy
	Assignments   []agentResourcePolicyAssignment
	Selections    map[string]storedAgentResourcePolicySelection
}

type agentResourcePolicyPeer struct {
	ResourceID string
	Revision   int64
	Settings   agentresources.PlatformPolicyRules
}

type agentResourcePolicyAssignment struct {
	Scope
	AgentID           string
	Capability        string
	Tools             []string
	ManualSkillTools  []string
	ModelRoute        string
	Active            bool
	WorkspaceVersion  int64
	AgentVersion      int64
	AssignmentVersion int64
	References        []agentResourcePolicyConfiguredRef
}

type agentResourcePolicyConfiguredRef struct {
	Ref    agentresources.Ref
	Field  string
	Active bool
}

func (op *operation) loadAgentResourcePolicyImpactInputs(resourceID string) (agentResourcePolicyImpactInputs, error) {
	var input agentResourcePolicyImpactInputs
	rows, err := op.rows(`SELECT p.workspace_id,p.id,p.policy_version,p.policy
		FROM ` + managedProjectRows + ` p ORDER BY p.workspace_id,p.id`)
	if err != nil {
		return input, err
	}
	input.Projects, err = collect(rows, func(row scanner) (agentResourcePolicyProject, error) {
		var p agentResourcePolicyProject
		var policy []byte
		err := row.Scan(&p.WorkspaceID, &p.ProjectID, &p.PolicyVersion, &policy)
		if err != nil {
			return p, err
		}
		p.Selections = make(map[string]storedAgentResourcePolicySelection)
		return p, json.Unmarshal(policy, &p.Policy)
	})
	if err != nil {
		return input, err
	}
	projects := make(map[Scope]*agentResourcePolicyProject, len(input.Projects))
	for i := range input.Projects {
		p := &input.Projects[i]
		projects[p.Scope] = p
	}
	rows, err = op.rows(`SELECT s.project_id,s.workspace_id,s.agent_id,a.capability,a.tools,a.model_route,
		a.enabled AND p.status='active' AND w.status='active',p.release_version,s.allow_project_customization,
		COALESCE((SELECT max(v.revision) FROM gateway_release_revisions v WHERE
			v.workspace_id IS NULL AND v.project_id IS NULL AND v.agent_id=a.id),0),
		COALESCE((SELECT max(v.revision) FROM gateway_release_revisions v WHERE
			v.workspace_id=s.workspace_id AND v.project_id=s.project_id AND v.agent_id=s.agent_id),0),
		a.agent_resources-'manual_skills',s.agent_resources-ARRAY['manual_harness','manual_skills'],
		jsonb_path_query_array(a.agent_resources,'$.manual_skills[*].required_tools[*]'),
		jsonb_path_query_array(s.agent_resources,'$.manual_skills[*].required_tools[*]')
		FROM gateway_project_agents s
		JOIN gateway_projects p ON p.workspace_id=s.workspace_id AND p.id=s.project_id
		JOIN gateway_workspaces w ON w.id=p.workspace_id
		JOIN gateway_company_agents a ON a.id=s.agent_id AND a.deleted_at IS NULL
		ORDER BY s.project_id,s.workspace_id,s.agent_id`)
	if err != nil {
		return input, err
	}
	assignments, err := collect(rows, scanAgentResourcePolicyAssignment)
	if err != nil {
		return input, err
	}
	for _, a := range assignments {
		p := projects[a.Scope]
		if p == nil { // Assignment belongs to a historical projection.
			continue
		}
		a.Active = a.Active && slices.Contains(p.Policy.Capabilities, a.Capability)
		p.Assignments = append(p.Assignments, a)
	}
	rows, err = op.rows(`SELECT workspace_id,project_id,selection,selection_version,policy_revision,resource_id
		FROM gateway_agent_resource_policy_selections ORDER BY workspace_id,project_id,resource_id`)
	if err != nil {
		return input, err
	}
	if err := readAgentResourcePolicyImpactSelections(rows, projects); err != nil {
		return input, err
	}
	rows, err = op.rows(`SELECT `+agentResourcePolicyVersionFields+`,NULL FROM gateway_agent_resource_policy_versions v
		JOIN gateway_agent_resource_policy_current c ON c.resource_id=v.resource_id AND c.revision=v.revision
		WHERE v.resource_id<>$1 ORDER BY v.resource_id`, resourceID)
	if err != nil {
		return input, err
	}
	input.Peers, err = collect(rows, func(row scanner) (agentResourcePolicyPeer, error) {
		p, err := scanAgentResourcePolicyVersion(row)
		return agentResourcePolicyPeer{p.ResourceID, p.Revision, p.Settings.PlatformPolicyRules}, err
	})
	if err != nil {
		return input, err
	}
	input.Blocks, err = op.agentResourcePolicyBlocks(resourceID)
	return input, err
}

func readAgentResourcePolicyImpactSelections(rows *sql.Rows, projects map[Scope]*agentResourcePolicyProject) error {
	defer rows.Close()
	for rows.Next() {
		var s storedAgentResourcePolicySelection
		var resourceID string
		if err := rows.Scan(&s.WorkspaceID, &s.ProjectID, &s.Selection, &s.SelectionVersion, &s.PolicyRevision, &resourceID); err != nil {
			return err
		}
		if p := projects[s.Scope]; p != nil {
			p.Selections[resourceID] = s
		}
	}
	return rows.Err()
}

func scanAgentResourcePolicyAssignment(row scanner) (agentResourcePolicyAssignment, error) {
	var a agentResourcePolicyAssignment
	var catalogJSON, customJSON, catalogToolsJSON, customToolsJSON []byte
	var customAllowed bool
	if err := row.Scan(&a.ProjectID, &a.WorkspaceID, &a.AgentID, &a.Capability, pq.Array(&a.Tools), &a.ModelRoute,
		&a.Active, &a.WorkspaceVersion, &customAllowed, &a.AgentVersion, &a.AssignmentVersion, &catalogJSON, &customJSON,
		&catalogToolsJSON, &customToolsJSON); err != nil {
		return a, err
	}
	var catalog agentresources.Catalog
	var custom agentresources.Customization
	var customTools []string
	if !customAllowed {
		customJSON, customToolsJSON = nil, nil
	}
	if err := decodeAgentResourcePolicyColumns(policyJSONColumn{catalogJSON, &catalog}, policyJSONColumn{customJSON, &custom},
		policyJSONColumn{catalogToolsJSON, &a.ManualSkillTools}, policyJSONColumn{customToolsJSON, &customTools}); err != nil {
		return a, err
	}
	a.ManualSkillTools = append(a.ManualSkillTools, customTools...)
	for _, group := range []struct {
		Refs   []agentresources.Ref
		Path   string
		Active bool
	}{
		{catalog.HarnessRefs, "/agent_resources/harness_refs", true},
		{catalog.AllowedHarnessRefs, "/agent_resources/allowed_harness_refs", false},
		{catalog.RequiredSkillRefs, "/agent_resources/required_skill_refs", true},
		{catalog.AllowedSkillRefs, "/agent_resources/allowed_skill_refs", false},
		{catalog.DefaultSkillRefs, "/agent_resources/default_skill_refs", custom.PlatformSkillRefs == nil},
		{custom.HarnessRefs, "/customization/agent_resources/harness_refs", true},
		{custom.PlatformSkillRefs, "/customization/agent_resources/platform_skill_refs", true},
		{custom.ProjectSkillRefs, "/customization/agent_resources/project_skill_refs", true},
	} {
		for i, ref := range group.Refs {
			a.References = append(a.References, agentResourcePolicyConfiguredRef{ref, fmt.Sprintf("%s/%d", group.Path, i), group.Active})
		}
	}
	return a, nil
}

func (a agentResourcePolicyAssignment) hasActiveReference(resourceID string) bool {
	return slices.ContainsFunc(a.References, func(ref agentResourcePolicyConfiguredRef) bool {
		return ref.Active && ref.Ref.ResourceID == resourceID
	})
}

func selectedAgentResourcePolicyContent(rule agentresources.PlatformPolicyRule, selection string, activeReference bool) bool {
	switch rule.State {
	case agentresources.PlatformPolicyRequired:
		return true
	case agentresources.PlatformPolicyDefaultOn:
		return selection != "off"
	case agentresources.PlatformPolicyOptional:
		return selection == "on" || selection != "off" && activeReference
	}
	return false
}

func (p *agentResourcePolicyReport) assessAgentResourcePolicyImpact(before, after agentresources.PlatformPolicyRules,
	input agentResourcePolicyImpactInputs, metadata *agentResourcePolicyPinCache) error {
	targets := agentResourcePolicyRuleTargets(after)
	byProject := make(map[Scope]agentResourcePolicyRuleTarget, len(targets))
	for _, target := range targets {
		byProject[target.Scope] = target
	}
	// The baseline must also be compatible for Projects that do not exist yet.
	if err := p.checkAgentResourcePolicyOverlaps(Scope{}, targets[0], input.Peers, metadata); err != nil {
		return err
	}
	for _, project := range input.Projects {
		rule, found := byProject[project.Scope]
		if !found {
			rule = targets[0]
		}
		if err := p.checkAgentResourcePolicyOverlaps(project.Scope, rule, input.Peers, metadata); err != nil {
			return err
		}
		old := before.RuleForProject(project.WorkspaceID, project.ProjectID)
		n := len(p.details)
		for _, assignment := range project.Assignments {
			if err := p.assessAgentResourcePolicyAssignment(project, assignment, old, rule, input.Peers, metadata); err != nil {
				return err
			}
		}
		if !slices.ContainsFunc(p.details[n:], func(row agentResourcePolicyImpact) bool {
			return row.Kind == "added" || row.Kind == "removed" || row.Kind == "required"
		}) {
			// Unconditional rules can alter a Project's options before it has
			// any matching assignment or when its optional resource is unused.
			visible := func(r agentresources.PlatformPolicyRule) bool {
				return r.State != agentresources.PlatformPolicyBlocked && len(r.AgentIDs) == 0 && len(r.Capabilities) == 0
			}
			p.addAgentResourcePolicyChange(project.ProjectID, project.WorkspaceID, "", old, rule.Rule, visible(old), visible(rule.Rule))
		}
	}
	return nil
}

func (p *agentResourcePolicyReport) addAgentResourcePolicyChange(projectID, workspaceID, agentID string,
	before, after agentresources.PlatformPolicyRule, includedBefore, includedAfter bool) {
	changedPin := before.ResourceRevision != after.ResourceRevision
	add := func(kind string, revision int64) {
		p.details = append(p.details, agentResourcePolicyImpact{ProjectID: projectID, WorkspaceID: workspaceID, AgentID: agentID,
			Kind: kind, ResourceRevision: revision})
	}
	if includedBefore && (!includedAfter || changedPin) {
		add("removed", before.ResourceRevision)
	}
	if includedAfter && (!includedBefore || changedPin) {
		add("added", after.ResourceRevision)
	}
	if includedAfter && after.State == agentresources.PlatformPolicyRequired &&
		(!includedBefore || before.State != agentresources.PlatformPolicyRequired || changedPin) {
		add("required", after.ResourceRevision)
	}
}

func (p *agentResourcePolicyReport) assessAgentResourcePolicyAssignment(project agentResourcePolicyProject,
	a agentResourcePolicyAssignment, old agentresources.PlatformPolicyRule, target agentResourcePolicyRuleTarget,
	peers []agentResourcePolicyPeer, metadata *agentResourcePolicyPinCache) error {
	next := target.Rule
	oldMatches := a.Active && old.Matches(a.AgentID, a.Capability)
	applies := a.Active && next.State != agentresources.PlatformPolicyBlocked && next.Matches(a.AgentID, a.Capability)
	selection := project.Selections[p.ResourceID].Selection
	reference := a.hasActiveReference(p.ResourceID)
	had := oldMatches && selectedAgentResourcePolicyContent(old, selection, reference)
	has := applies && selectedAgentResourcePolicyContent(next, selection, reference)
	p.addAgentResourcePolicyChange(a.ProjectID, a.WorkspaceID, a.AgentID, old, next, had, has)
	for _, ref := range a.References {
		if ref.Ref.ResourceID != p.ResourceID {
			continue
		}
		switch {
		case has && ref.Active && ref.Ref.Revision != next.ResourceRevision:
			p.addProblem(a.ProjectID, a.WorkspaceID, a.AgentID, agentResourcePolicyProblem{Code: "resource_reference_conflict",
				Field: ref.Field, ResourceRevision: next.ResourceRevision})
		case !applies || ref.Ref.Revision != next.ResourceRevision || selection == "off" && policyAllowsProjectSelection(next):
			p.details = append(p.details, agentResourcePolicyImpact{ProjectID: a.ProjectID, WorkspaceID: a.WorkspaceID, AgentID: a.AgentID,
				Kind: "stale_configuration", Field: ref.Field, ResourceRevision: ref.Ref.Revision})
		}
	}
	if !applies {
		return nil
	}
	return p.checkAgentResourcePolicyAssignmentRequirements(project, a, target, has, peers, metadata)
}

func (p *agentResourcePolicyReport) checkAgentResourcePolicyOverlaps(scope Scope, candidate agentResourcePolicyRuleTarget,
	peers []agentResourcePolicyPeer, metadata *agentResourcePolicyPinCache) error {
	next := candidate.Rule
	if next.State == agentresources.PlatformPolicyBlocked {
		return nil
	}
	for _, peer := range peers {
		other := peer.Settings.RuleForProject(scope.WorkspaceID, scope.ProjectID)
		if other.State == agentresources.PlatformPolicyBlocked || !agentResourcePolicyRulesOverlap(next, other) {
			continue
		}
		if next.ToolAllowlist != nil && other.State == agentresources.PlatformPolicyRequired {
			need, err := metadata.load(peer.ResourceID, other.ResourceRevision)
			if err != nil {
				return err
			}
			if !subset(need.RequiredTools, *next.ToolAllowlist) {
				p.addProblem(scope.ProjectID, scope.WorkspaceID, "", agentResourcePolicyProblem{Code: "resource_policy_requirements_conflict", Field: candidate.Field + "/tool_allowlist"})
			}
		}
		if next.State == agentresources.PlatformPolicyRequired && other.ToolAllowlist != nil {
			need, err := metadata.load(p.ResourceID, next.ResourceRevision)
			if err != nil {
				return err
			}
			if !subset(need.RequiredTools, *other.ToolAllowlist) {
				p.addProblem(scope.ProjectID, scope.WorkspaceID, "", agentResourcePolicyProblem{Code: "resource_policy_requirements_conflict",
					Field: candidate.Field + "/resource_revision", ResourceRevision: next.ResourceRevision})
			}
		}
	}
	return nil
}

func agentResourcePolicyRulesOverlap(a, b agentresources.PlatformPolicyRule) bool {
	intersect := func(x, y []string) bool {
		return len(x) == 0 || len(y) == 0 || slices.ContainsFunc(x, func(id string) bool { return slices.Contains(y, id) })
	}
	return intersect(a.AgentIDs, b.AgentIDs) && intersect(a.Capabilities, b.Capabilities)
}

func (p *agentResourcePolicyReport) checkAgentResourcePolicyAssignmentRequirements(project agentResourcePolicyProject,
	a agentResourcePolicyAssignment, target agentResourcePolicyRuleTarget, included bool,
	peers []agentResourcePolicyPeer, metadata *agentResourcePolicyPinCache) error {
	next := target.Rule
	problem := func(code, field string) {
		p.addProblem(a.ProjectID, a.WorkspaceID, a.AgentID, agentResourcePolicyProblem{Code: code,
			Field: target.Field + "/" + field, ResourceRevision: next.ResourceRevision})
	}
	pin, err := metadata.load(p.ResourceID, next.ResourceRevision)
	if err != nil {
		return err
	}
	if included && (!subset(pin.RequiredTools, project.Policy.Tools) || !subset(pin.RequiredTools, a.Tools)) {
		problem("resource_policy_requirements_conflict", "resource_revision")
	}
	if next.ToolAllowlist != nil {
		if !subset(a.ManualSkillTools, *next.ToolAllowlist) {
			problem("resource_policy_requirements_conflict", "tool_allowlist")
		}
		for _, ref := range a.References {
			if !ref.Active || !strings.HasPrefix(ref.Field, "/customization/") || ref.Ref.ResourceID == p.ResourceID {
				continue
			}
			local, err := metadata.load(ref.Ref.ResourceID, ref.Ref.Revision)
			if err != nil {
				return err
			}
			if local.ProjectID == a.ProjectID && !subset(local.RequiredTools, *next.ToolAllowlist) {
				problem("resource_policy_requirements_conflict", "tool_allowlist")
			}
		}
	}
	if a.ModelRoute == "node_direct" && slices.Contains(next.RequiredHostCapabilities, "egress_isolation") {
		problem("resource_policy_requirements_conflict", "required_host_capabilities")
	}
	stepCount := len(next.RequiredSteps)
	textBytes, attachmentBytes, entries := 0, int64(0), 0
	if included {
		textBytes, attachmentBytes, entries = pin.TextBytes, pin.AttachmentBytes, 1
	}
	for _, peer := range peers {
		other := peer.Settings.RuleForProject(a.WorkspaceID, a.ProjectID)
		if other.State == agentresources.PlatformPolicyBlocked || !other.Matches(a.AgentID, a.Capability) {
			continue
		}
		stepCount += len(other.RequiredSteps)
		if included && other.ToolAllowlist != nil && !subset(pin.RequiredTools, *other.ToolAllowlist) {
			problem("resource_policy_requirements_conflict", "resource_revision")
		}
		if !selectedAgentResourcePolicyContent(other, project.Selections[peer.ResourceID].Selection, a.hasActiveReference(peer.ResourceID)) {
			continue
		}
		if !included && next.ToolAllowlist == nil {
			continue
		}
		otherPin, err := metadata.load(peer.ResourceID, other.ResourceRevision)
		if err != nil {
			return err
		}
		if next.ToolAllowlist != nil && !subset(otherPin.RequiredTools, *next.ToolAllowlist) {
			problem("resource_policy_requirements_conflict", "tool_allowlist")
		}
		textBytes += otherPin.TextBytes
		attachmentBytes += otherPin.AttachmentBytes
		entries++
	}
	if len(next.RequiredSteps) != 0 && stepCount > 64 {
		problem("resource_policy_requirements_conflict", "required_steps")
	}
	if included {
		for _, limit := range []struct {
			Actual, Limit int64
		}{
			{int64(textBytes), agentresources.MaxResolveBytes},
			{attachmentBytes, agentresources.MaxResolveAssetsBytes},
		} {
			if limit.Actual > limit.Limit {
				p.addProblem(a.ProjectID, a.WorkspaceID, a.AgentID, agentResourcePolicyProblem{Code: "resource_content_too_large",
					Field: target.Field + "/resource_revision", ResourceRevision: next.ResourceRevision,
					LimitBytes: limit.Limit, ActualBytes: limit.Actual})
			}
		}
		if entries > agentresources.MaxEntries {
			problem("resource_policy_requirements_conflict", "resource_revision")
		}
	}
	return nil
}
