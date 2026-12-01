package gateway

import (
	"cmp"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/whippet/corgi/internal/agentresources"
)

var errProjectResourceRequirements = &apiError{409, "resource_policy_requirements_conflict",
	"The Project's current configuration cannot honor the resource policy"}

type projectResourceMigrationPlan struct {
	assignment   WorkspaceAgentAssignment
	manifest     *agentresources.Manifest
	requiredHost []string
}

type projectResourceMigrationAnalysis struct {
	projectID    string
	versions     map[agentresources.Ref]AgentResourceVersionLookup
	missingRefs  map[agentresources.Ref]bool
	changes      map[projectResourcePosition]projectResourceMigrationChange
	blockers     []projectResourceMigrationProblem
	blockerKeys  map[string]bool
	legacyActive map[string][]int64
	relevant     map[string]bool
	profiles     map[string]string
}

func migrationResourceProblem(code, field string, revision int64) projectResourceMigrationProblem {
	return projectResourceMigrationProblem{AgentResourceProblem: AgentResourceProblem{Code: code, Field: field},
		ResourceRevision: revision}
}

func (d *projectResourceMigrationAnalysis) block(problem projectResourceMigrationProblem) {
	key := string(jsonHash(problem))
	if !d.blockerKeys[key] {
		d.blockerKeys[key] = true
		d.blockers = append(d.blockers, problem)
	}
}

func (d *projectResourceMigrationAnalysis) record(rule projectResourcePolicyRule, kind string, refs []projectLegacyResourceRef,
	visibleTarget bool, problem *projectResourceMigrationProblem) {
	key := projectResourcePosition{rule.ID, kind}
	change, exists := d.changes[key]
	if !exists {
		change = projectResourceMigrationChange{ResourceID: rule.ID, Kind: kind, LegacyRevs: []int64{}}
	}
	for _, ref := range refs {
		change.LegacyRevs = append(change.LegacyRevs, ref.Revision)
	}
	if visibleTarget {
		change.TargetRevision, change.PolicyRevision = rule.Rule.ResourceRevision, rule.Revision
	}
	if change.Problem == nil {
		change.Problem = problem
	}
	d.changes[key] = change
}

func (d *projectResourceMigrationAnalysis) version(op *operation, ref agentresources.Ref) (AgentResourceVersionLookup, error) {
	if v, ok := d.versions[ref]; ok {
		return v, nil
	}
	if d.missingRefs[ref] {
		return AgentResourceVersionLookup{}, errNotFound
	}
	v, err := op.lookupAgentResourceVersion("", AgentResourceReference(ref), false, true)
	if errors.Is(err, errNotFound) {
		d.missingRefs[ref] = true
	}
	if err == nil {
		d.versions[ref] = v
	}
	return v, err
}

func (d *projectResourceMigrationAnalysis) legacyRefs(op *operation, rules map[string]projectResourcePolicyRule,
	refs []projectLegacyResourceRef, active bool) (map[string][]projectLegacyResourceRef, error) {
	out := make(map[string][]projectLegacyResourceRef)
	for _, ref := range refs {
		rule, ok := rules[ref.ResourceID]
		if !ok || !rule.Legacy || rule.Kind != ref.Kind {
			continue
		}
		v, err := d.version(op, ref.Ref)
		if errors.Is(err, errNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		d.relevant[rule.ID] = true
		if v.Revocation != nil || v.BodyPurgedAt != nil || !active && v.Archive != nil {
			continue
		}
		out[rule.ID] = append(out[rule.ID], ref)
		if active {
			d.legacyActive[rule.ID] = append(d.legacyActive[rule.ID], ref.Revision)
		}
	}
	return out, nil
}

func (op *operation) computeProjectResourceMigration(p Project, mode projectResourcePolicyMode) (projectResourceMigrationPreview, error) {
	out := projectResourceMigrationPreview{
		ProjectID: p.ID, MigrationVersion: mode.Version, Changes: []projectResourceMigrationChange{},
	}
	assignments, err := op.projectResourcePolicyAssignments(p)
	if err != nil {
		return out, err
	}
	rules, err := op.projectResourcePolicyRules(p.ID, "", "")
	if err != nil {
		return out, err
	}
	byID := make(map[string]projectResourcePolicyRule, len(rules))
	for _, r := range rules {
		byID[r.ID] = r
	}
	analysis := projectResourceMigrationAnalysis{
		projectID: p.ID, versions: map[agentresources.Ref]AgentResourceVersionLookup{}, missingRefs: map[agentresources.Ref]bool{},
		changes: map[projectResourcePosition]projectResourceMigrationChange{}, blockers: []projectResourceMigrationProblem{},
		blockerKeys: map[string]bool{}, legacyActive: map[string][]int64{}, relevant: map[string]bool{}, profiles: map[string]string{},
	}
	plans := make([]projectResourceMigrationPlan, 0, len(assignments))
	for _, assignment := range assignments {
		plan, err := analysis.assignment(op, p, assignment, rules, byID)
		if err != nil {
			return out, err
		}
		plans = append(plans, plan)
	}
	if len(assignments) == 0 {
		// Unconditional policies are already in scope for this Project and
		// automatically affect its first assignment.
		for _, rule := range rules {
			if rule.Rule.State == agentresources.PlatformPolicyBlocked || len(rule.Rule.AgentIDs)+len(rule.Rule.Capabilities) != 0 {
				continue
			}
			if _, err := analysis.ruleChange(op, rule, nil, nil, true); err != nil {
				return out, err
			}
			if err := analysis.checkStepApprovals(op, rule.Rule.RequiredSteps); err != nil {
				return out, err
			}
		}
	}
	for id, versions := range analysis.legacyActive {
		slices.Sort(versions)
		versions = slices.Compact(versions)
		if len(versions) > 1 {
			key := projectResourcePosition{id, "conflict"}
			target := analysis.changes[key]
			for _, kind := range []string{"retained", "added", "removed"} {
				k := projectResourcePosition{id, kind}
				if target.TargetRevision == 0 && analysis.changes[k].TargetRevision != 0 {
					target = analysis.changes[k]
				}
				delete(analysis.changes, k)
			}
			problem := migrationResourceProblem(errResourceReferenceConflict.Code, "", target.TargetRevision)
			change := projectResourceMigrationChange{ResourceID: id, Kind: key.second, LegacyRevs: versions,
				TargetRevision: target.TargetRevision, PolicyRevision: target.PolicyRevision, Problem: &problem}
			analysis.changes[key] = change
		}
	}

	for _, change := range analysis.changes {
		slices.Sort(change.LegacyRevs)
		change.LegacyRevs = slices.Compact(change.LegacyRevs)
		out.Changes = append(out.Changes, change)
		if change.Problem != nil {
			analysis.block(*change.Problem)
		}
	}
	slices.SortFunc(out.Changes, func(a, b projectResourceMigrationChange) int {
		return cmp.Or(strings.Compare(a.ResourceID, b.ResourceID), strings.Compare(a.Kind, b.Kind))
	})
	slices.SortFunc(analysis.blockers, func(a, b projectResourceMigrationProblem) int {
		return cmp.Or(strings.Compare(a.Field, b.Field), strings.Compare(a.Code, b.Code),
			cmp.Compare(a.ResourceRevision, b.ResourceRevision), strings.Compare(string(jsonHash(a)), string(jsonHash(b))))
	})
	out.Blockers = analysis.blockers
	if !op.gateway.agentResourcePolicyEnforcementEnabled {
		out.Blockers = append(out.Blockers, migrationResourceProblem(errProjectResourceMigrationRuntime.Code, "", 0))
	}
	count, missingNodes, nodeDependencies, err := op.projectResourceMigrationEligibleNodes(p, plans)
	if err != nil {
		return out, err
	}
	out.EligibleNodeCount = count

	// Bind the real differences and their inputs. Live heartbeat and capacity
	// are observations and are checked separately in the activation transaction.
	relevantRules := []projectResourcePolicyRule{}
	for _, r := range rules {
		if analysis.relevant[r.ID] {
			relevantRules = append(relevantRules, r)
		}
	}
	type versionDependency struct {
		Ref       agentresources.Ref
		Digest    string
		Available bool
		Archived  bool
		Revoked   bool
	}
	versions := []versionDependency{}
	for ref, v := range analysis.versions {
		versions = append(versions, versionDependency{ref, v.TextSHA256, v.Settings != nil, v.Archive != nil, v.Revocation != nil})
	}
	for ref := range analysis.missingRefs {
		versions = append(versions, versionDependency{Ref: ref})
	}
	slices.SortFunc(versions, func(a, b versionDependency) int {
		return cmp.Or(strings.Compare(a.Ref.ResourceID, b.Ref.ResourceID), cmp.Compare(a.Ref.Revision, b.Ref.Revision))
	})
	out.PreviewDigest = hex.EncodeToString(jsonHash([]any{
		"corgi-agent-resource-policy-migration-v1", p.ID, p.PolicyVersion, mode,
		assignments, relevantRules, versions, analysis.profiles, nodeDependencies,
		op.gateway.agentResourcePolicyEnforcementEnabled, out.Changes, out.Blockers,
	}))
	if missingNodes {
		out.Blockers = append(out.Blockers, migrationResourceProblem(errProjectResourceMigrationRuntime.Code, "/eligible_node_count", 0))
	}
	return out, nil
}

func (d *projectResourceMigrationAnalysis) assignment(op *operation, p Project, a WorkspaceAgentAssignment,
	rules []projectResourcePolicyRule, byID map[string]projectResourcePolicyRule) (projectResourceMigrationPlan, error) {
	plan := projectResourceMigrationPlan{assignment: a}
	live, options := projectLegacyAssignmentRefs(a)
	liveByID, err := d.legacyRefs(op, byID, live, true)
	if err != nil {
		return plan, err
	}
	optionsByID, err := d.legacyRefs(op, byID, options, false)
	if err != nil {
		return plan, err
	}
	before, err := op.resourceManifest(p, a, nil, nil)
	if err != nil {
		problem, ok := previewResourceProblem(err, "/agent_resources")
		if !ok {
			return plan, err
		}
		d.block(projectResourceMigrationProblem{AgentResourceProblem: problem})
	}

	after := manifestResolution{
		manifest: agentresources.Manifest{ManifestVersion: agentresources.Version, Entries: []agentresources.Entry{}},
		seen:     map[string]int64{},
	}
	add := func(entry agentresources.Entry) {
		if err := after.add(entry, ""); err != nil {
			problem, _ := previewResourceProblem(err, "/agent_resources")
			d.block(projectResourceMigrationProblem{AgentResourceProblem: problem})
		}
	}
	for _, entry := range before.manifest.Entries {
		if entry.Source != "platform_resource" {
			add(entry)
		}
	}

	tools := slices.Clone(a.Agent.Tools)
	steps := 0
	for _, r := range rules {
		applicable := r.Rule.State != agentresources.PlatformPolicyBlocked && r.Rule.Matches(a.AgentID, a.Agent.Capability)
		if slices.ContainsFunc(r.Emergencies, func(emergency projectResourcePolicyEmergency) bool {
			rule := emergency.Rule
			return (rule.State == agentresources.PlatformPolicyRequired || projectResourceRuleHasControls(rule)) &&
				rule.Matches(a.AgentID, a.Agent.Capability)
		}) {
			d.relevant[r.ID] = true
			d.block(migrationResourceProblem("resource_policy_emergency_disabled", "", 0))
		}
		legacyLive := liveByID[r.ID]
		ref, err := d.ruleChange(op, r, legacyLive, optionsByID[r.ID], applicable)
		if err != nil {
			return plan, err
		}
		if applicable {
			if r.Rule.ToolAllowlist != nil {
				tools = slices.DeleteFunc(tools, func(tool string) bool { return !slices.Contains(*r.Rule.ToolAllowlist, tool) })
				plan.requiredHost = append(plan.requiredHost, "gateway_tools_only")
			}
			plan.requiredHost = append(plan.requiredHost, r.Rule.RequiredHostCapabilities...)
			if len(r.Rule.RequiredSteps) != 0 {
				steps += len(r.Rule.RequiredSteps)
				plan.requiredHost = append(plan.requiredHost, "gateway_verified_finish")
				if err := d.checkStepApprovals(op, r.Rule.RequiredSteps); err != nil {
					return plan, err
				}
			}
			if r.Rule.State == agentresources.PlatformPolicyRequired {
				plan.requiredHost = append(plan.requiredHost, "layered_load")
			}
		}
		if ref == nil {
			continue
		}
		if len(legacyLive) == 0 && legacyAssignmentExplicitlyOmits(a, r.ID) {
			problem := migrationResourceProblem(errProjectResourceRequirements.Code, "/customization/agent_resources/platform_skill_refs", ref.Revision)
			d.record(r, "conflict", nil, true, &problem)
		}
		v := d.versions[*ref]
		add(agentresources.Entry{
			Kind: r.Kind, Ref: ref, ContentFormat: v.ContentFormat, TextSizeBytes: v.TextSizeBytes,
			RequiredTools: v.Settings.RequiredTools, Package: v.Settings.Package,
		})
	}
	if steps > 64 {
		d.block(migrationResourceProblem(errProjectResourceRequirements.Code, "/required_steps", 0))
	}
	for _, entry := range after.manifest.Entries {
		if !subset(entry.RequiredTools, tools) {
			d.block(migrationResourceProblem(errProjectResourceRequirements.Code, "/agent_resources/required_tools", 0))
		}
	}
	if err := populateAgentResourcePackageMetadata(&after.manifest); err != nil {
		problem, _ := previewResourceProblem(err, "/agent_resources")
		d.block(projectResourceMigrationProblem{AgentResourceProblem: problem})
	}
	if len(plan.requiredHost) != 0 {
		plan.requiredHost = append(plan.requiredHost, "layered_load")
		slices.Sort(plan.requiredHost)
		plan.requiredHost = slices.Compact(plan.requiredHost)
		after.manifest.ManifestVersion = 2
	}
	if len(after.manifest.Entries) != 0 || len(plan.requiredHost) != 0 {
		plan.manifest = &after.manifest
	}
	return plan, nil
}

func legacyAssignmentExplicitlyOmits(a WorkspaceAgentAssignment, resourceID string) bool {
	if !a.AllowProjectCustomization || a.ResourceDelegation == nil || !a.ResourceDelegation.SelectApprovedSkills {
		return false
	}
	custom := assignmentResourceSettings(&a).PlatformSkillRefs
	return custom != nil &&
		!slices.ContainsFunc(custom, func(ref agentresources.Ref) bool { return ref.ResourceID == resourceID }) &&
		slices.ContainsFunc(catalogResourceSettings(&a.Agent).DefaultSkillRefs, func(ref agentresources.Ref) bool {
			return ref.ResourceID == resourceID
		})
}

func (d *projectResourceMigrationAnalysis) ruleChange(op *operation, r projectResourcePolicyRule,
	live, options []projectLegacyResourceRef, applicable bool) (*agentresources.Ref, error) {
	if !applicable && len(live)+len(options) == 0 {
		return nil, nil
	}
	d.relevant[r.ID] = true
	if len(options) != 0 {
		d.record(r, "delegated_option", options, applicable, nil)
	}
	if !applicable {
		if len(live)+len(options) != 0 {
			d.record(r, "removed", append(slices.Clone(live), options...), false, nil)
		}
		if len(live) != 0 {
			// A stale live textual reference would make the enforced submission
			// fail. Resolve it in the published assignment or platform policy.
			d.block(migrationResourceProblem(errNotFound.Code, live[0].Field, 0))
		}
		return nil, nil
	}

	rule := r.Rule
	ref := agentresources.Ref{ResourceID: r.ID, Revision: rule.ResourceRevision}
	off := rule.State != agentresources.PlatformPolicyRequired && r.Selection.Value == "off"
	automaticallyIncluded := !off && (rule.State == agentresources.PlatformPolicyRequired ||
		rule.State == agentresources.PlatformPolicyDefaultOn || r.Selection.Value == "on")
	if len(r.Emergencies) != 0 {
		if len(live)+len(options) != 0 {
			d.record(r, "removed", append(slices.Clone(live), options...), true, nil)
		}
		if automaticallyIncluded || len(live) != 0 || projectResourceRuleHasControls(rule) {
			d.block(migrationResourceProblem("resource_policy_emergency_disabled", "", ref.Revision))
		}
		return nil, nil
	}

	v, err := d.version(op, ref)
	var code string
	switch {
	case errors.Is(err, errNotFound):
		code = errNotFound.Code
	case err != nil:
		return nil, err
	case v.Revocation != nil:
		code = errResourceRevoked.Code
	case v.Archive != nil:
		code = errAgentResourceArchived.Code
	case v.Settings == nil:
		code = errNotFound.Code
	}
	if code != "" {
		problem := migrationResourceProblem(code, "/resource_revision", ref.Revision)
		d.record(r, "conflict", live, true, &problem)
		return nil, nil
	}

	for _, old := range live {
		switch {
		case off:
			d.record(r, "removed", []projectLegacyResourceRef{old}, true, nil)
		case old.Revision != ref.Revision:
			problem := migrationResourceProblem(errResourceReferenceConflict.Code, old.Field, ref.Revision)
			d.record(r, "conflict", []projectLegacyResourceRef{old}, true, &problem)
		default:
			d.record(r, "retained", []projectLegacyResourceRef{old}, true, nil)
		}
	}
	for _, option := range options {
		if off || option.Revision != ref.Revision {
			d.record(r, "removed", []projectLegacyResourceRef{option}, true, nil)
		}
	}
	if automaticallyIncluded && len(live) == 0 {
		d.record(r, "added", nil, true, nil)
	}
	if automaticallyIncluded || !off && slices.ContainsFunc(live, func(old projectLegacyResourceRef) bool { return old.Ref == ref }) {
		return &ref, nil
	}
	return nil, nil
}

func projectResourceRuleHasControls(rule agentresources.PlatformPolicyRule) bool {
	return rule.ToolAllowlist != nil || len(rule.RequiredHostCapabilities)+len(rule.RequiredSteps) != 0
}

func (d *projectResourceMigrationAnalysis) checkStepApprovals(op *operation, steps []agentresources.PlatformPolicyStep) error {
	for _, step := range steps {
		key := fmt.Sprintf("%s/%d", step.ProfileID, step.ProfileRevision)
		if _, checked := d.profiles[key]; checked {
			continue
		}
		var digest string
		err := op.row(`SELECT sha256 FROM gateway_agent_resource_policy_step_profiles
			WHERE profile_id=$1 AND profile_revision=$2 AND (project_id IS NULL OR project_id=$3) AND revoked_at IS NULL`,
			step.ProfileID, step.ProfileRevision, d.projectID).Scan(&digest)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		d.profiles[key] = digest
		if digest == "" {
			d.block(migrationResourceProblem(errProjectResourceRequirements.Code, "/required_steps", 0))
		}
	}
	return nil
}
