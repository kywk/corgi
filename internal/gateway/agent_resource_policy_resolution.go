package gateway

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
)

var (
	errResourcePolicyResolutionEmergency = &apiError{409, "resource_policy_emergency_disabled", "An applicable Agent resource is emergency disabled"}
	errResourcePolicyResolutionConflict  = &apiError{409, "resource_policy_requirements_conflict", "Agent resource policy requirements cannot be satisfied"}
	errResourcePolicyResolutionRuntime   = &apiError{409, "resource_policy_runtime_unavailable", "The execution path cannot satisfy the Agent resource policy"}
)

type resolutionPolicyRule struct {
	id, kind, source, selection string
	revision, selectionVersion  int64
	legacy, applicable          bool
	disabledAt                  []int64
	rule                        agentresources.PlatformPolicyRule
}

type resourcePolicyResolution struct {
	enforced         bool
	migrationVersion int64
	rules            map[string]resolutionPolicyRule
	applicable       []resolutionPolicyRule
	emergencyFence   bool
}

func (op *operation) resourcePolicySchemaAvailable() (bool, error) {
	var available bool
	err := op.row(`SELECT to_regclass('gateway_agent_resource_policy_project_modes') IS NOT NULL`).Scan(&available)
	return available, err
}

// Policy and block reads share the caller's Gateway transaction and advisory
// lock with policy publication, Project selections and task insertion.
func (op *operation) loadResourcePolicyResolution(projectID string, agent CompanyAgent) (*resourcePolicyResolution, error) {
	if projectID == "" {
		return nil, nil
	}
	available, err := op.resourcePolicySchemaAvailable()
	if err != nil || !available {
		return nil, err
	}
	var mode string
	var policy resourcePolicyResolution
	err = op.row(`SELECT COALESCE(m.mode,'legacy'),COALESCE(m.version,0)
		FROM (SELECT $1::text AS id) p LEFT JOIN gateway_agent_resource_policy_project_modes m ON m.project_id=p.id`, projectID).
		Scan(&mode, &policy.migrationVersion)
	if err != nil {
		return nil, err
	}
	policy.enforced = mode == "enforced"
	rows, err := op.rows(`SELECT r.id,r.kind,COALESCE(c.revision,0),COALESCE(c.legacy_resource,false),
		COALESCE(s.selection,'inherit'),COALESCE(s.selection_version,0),
		ARRAY(SELECT DISTINCT COALESCE(e.policy_revision,0)
			FROM gateway_agent_resource_policy_emergency_blocks b
			JOIN gateway_agent_resource_policy_emergencies e ON e.id=b.operation_id AND e.resource_id=b.resource_id
			WHERE b.resource_id=r.id AND (b.project_id IS NULL OR b.project_id=$1)
			AND b.restored_by_revision IS NULL)
		FROM gateway_agent_resources r
		LEFT JOIN gateway_agent_resource_policy_current c ON c.resource_id=r.id
		LEFT JOIN gateway_agent_resource_policy_selections s ON s.resource_id=r.id AND s.project_id=$1
		WHERE r.project_id IS NULL ORDER BY r.id COLLATE "C"`, projectID)
	if err != nil {
		return nil, err
	}
	platform, err := collect(rows, func(row scanner) (resolutionPolicyRule, error) {
		var item resolutionPolicyRule
		err := row.Scan(&item.id, &item.kind, &item.revision, &item.legacy,
			&item.selection, &item.selectionVersion, pq.Array(&item.disabledAt))
		return item, err
	})
	if err != nil {
		return nil, err
	}
	policy.rules = make(map[string]resolutionPolicyRule, len(platform))
	for _, item := range platform {
		if policy.enforced {
			fenced, err := op.loadApplicableResourcePolicy(projectID, agent, &item)
			if err != nil {
				return nil, err
			}
			policy.emergencyFence = policy.emergencyFence || fenced
			if item.applicable && !item.disabled() {
				policy.applicable = append(policy.applicable, item)
			}
		}
		policy.rules[item.id] = item
	}
	slices.SortFunc(policy.applicable, compareResolutionPolicyRules)
	return &policy, nil
}

func (op *operation) loadApplicableResourcePolicy(projectID string, agent CompanyAgent, item *resolutionPolicyRule) (bool, error) {
	if item.revision != 0 {
		published, err := op.loadAgentResourcePolicyRevision(item.id, item.revision)
		if err != nil {
			return false, err
		}
		item.rule = published.RuleForProject(projectID)
		item.applicable = policyRuleApplies(item.rule, agent)
		item.source = "baseline"
		for _, override := range published.Settings.ProjectOverrides {
			if override.ProjectID == projectID {
				item.source = "project_override"
				break
			}
		}
	}
	if !item.disabled() {
		return false, nil
	}
	if item.applicable && policyRuleProtects(item.rule) {
		return true, nil
	}
	for _, revision := range item.disabledAt {
		if revision == 0 || revision == item.revision {
			continue
		}
		frozen, err := op.loadAgentResourcePolicyRevision(item.id, revision)
		if err != nil {
			return false, err
		}
		rule := frozen.RuleForProject(projectID)
		if policyRuleApplies(rule, agent) && policyRuleProtects(rule) {
			return true, nil
		}
	}
	return false, nil
}

func policyRuleApplies(rule agentresources.PlatformPolicyRule, agent CompanyAgent) bool {
	switch rule.State {
	case agentresources.PlatformPolicyRequired, agentresources.PlatformPolicyDefaultOn, agentresources.PlatformPolicyOptional:
		return rule.Matches(agent.ID, agent.Capability)
	default:
		return false
	}
}

func policyRuleHasControls(rule agentresources.PlatformPolicyRule) bool {
	return rule.ToolAllowlist != nil || len(rule.RequiredHostCapabilities)+len(rule.RequiredSteps) != 0
}

func policyRuleProtects(rule agentresources.PlatformPolicyRule) bool {
	return rule.State == agentresources.PlatformPolicyRequired || policyRuleHasControls(rule)
}

func compareResolutionPolicyRules(a, b resolutionPolicyRule) int {
	if order := cmp.Compare(a.rule.Order, b.rule.Order); order != 0 {
		return order
	}
	return cmp.Compare(a.id, b.id)
}

func (r resolutionPolicyRule) disabled() bool { return len(r.disabledAt) != 0 }

func (r resolutionPolicyRule) automatic() bool {
	return r.applicable && !r.disabled() &&
		(r.rule.State == agentresources.PlatformPolicyRequired ||
			r.selection == "on" || r.selection != "off" && r.rule.State == agentresources.PlatformPolicyDefaultOn)
}

func (r resolutionPolicyRule) declined() bool {
	return r.selection == "off" && r.rule.State != agentresources.PlatformPolicyRequired
}

func (r resolutionPolicyRule) decision(included bool) agentresources.PolicyDecision {
	selection, reason := r.selection, "delegated_optional"
	switch {
	case r.rule.State == agentresources.PlatformPolicyRequired:
		selection, reason = "inherit", "required"
	case r.declined():
		reason = "project_off"
	case r.selection == "on":
		reason = "project_on"
	case r.rule.State == agentresources.PlatformPolicyDefaultOn:
		reason = "default_on"
	}
	return agentresources.PolicyDecision{
		ResourceID: r.id, ResourceRevision: r.rule.ResourceRevision, PolicyRevision: r.revision, PolicySource: r.source,
		State: r.rule.State, Selection: selection, SelectionVersion: r.selectionVersion, ReasonCode: reason,
		Included: included, HardControls: policyRuleHasControls(r.rule),
	}
}

func (p *resourcePolicyResolution) managed() bool { return p != nil && p.enforced }

type resourcePolicyVersionConflict struct {
	error
	resourceRevision int64
}

func (e *resourcePolicyVersionConflict) Unwrap() error { return e.error }

// inspectReference gates a platform reference before its version or body is
// read. A declined reference retained in a saved configuration is suppressed.
func (p *resourcePolicyResolution) inspectReference(ref agentresources.Ref, field, kind, owner string) (resolutionPolicyRule, bool, error) {
	if p == nil {
		return resolutionPolicyRule{}, false, nil
	}
	r, platform := p.rules[ref.ResourceID]
	if !platform {
		return r, false, nil
	}
	if owner == "project" || r.kind != kind || p.enforced && !r.applicable || !p.enforced && !r.legacy {
		return r, false, referenceProblem(errNotFound, field)
	}
	if r.disabled() {
		return r, false, referenceProblem(errResourcePolicyResolutionEmergency, field)
	}
	if !p.enforced {
		return resolutionPolicyRule{}, false, nil
	}
	if r.declined() {
		return r, true, nil
	}
	if ref.Revision != r.rule.ResourceRevision {
		conflict := *errResourceReferenceConflict
		conflict.Message = fmt.Sprintf("The platform policy pins resource revision %d", r.rule.ResourceRevision)
		return r, false, &resourcePolicyVersionConflict{
			error: referenceProblem(&conflict, field), resourceRevision: r.rule.ResourceRevision,
		}
	}
	return r, false, nil
}

func (p *resourcePolicyResolution) visibleOption(ref agentresources.Ref) bool {
	if p == nil {
		return true
	}
	r, found := p.rules[ref.ResourceID]
	if !found || r.disabled() {
		return false
	}
	if !p.enforced {
		return r.legacy
	}
	return r.applicable && !r.declined() && r.rule.ResourceRevision == ref.Revision
}

func (op *operation) pinResourcePolicyStep(projectID string, rule resolutionPolicyRule, step agentresources.PlatformPolicyStep) (agentresources.PolicyStep, error) {
	digest, err := op.resourcePolicyProfileDigest(projectID, step)
	if err != nil {
		return agentresources.PolicyStep{}, err
	}
	return agentresources.PolicyStep{ResourceID: rule.id, PolicyRevision: rule.revision, PlatformPolicyStep: step, ProfileSHA256: digest}, nil
}

func (op *operation) resourcePolicyProfileDigest(projectID string, step agentresources.PlatformPolicyStep) (string, error) {
	if step.StepType != "redact_literals" || step.ContractRevision != 1 {
		return "", errResourcePolicyResolutionRuntime
	}
	var digest string
	err := op.row(`SELECT sha256 FROM gateway_agent_resource_policy_step_profiles
		WHERE profile_id=$1 AND profile_revision=$2 AND (project_id IS NULL OR project_id=$3) AND revoked_at IS NULL`,
		step.ProfileID, step.ProfileRevision, projectID).Scan(&digest)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errResourcePolicyResolutionRuntime
	}
	return digest, err
}

type resolvedResourceConfiguration struct {
	manifest *agentresources.Manifest
	policy   *agentresources.PolicySnapshot
	tools    []string
}

type resourcePolicyControls struct {
	tools, hostCapabilities []string
	required                []resolutionPolicyRule
	steps                   []agentresources.PolicyStep
	parent                  *agentresources.PolicySnapshot
}

func (op *operation) resourcePolicyControls(p Project, agent CompanyAgent, policy *resourcePolicyResolution, parent *CompanyAgentSnapshot) (resourcePolicyControls, error) {
	controls := resourcePolicyControls{
		tools: intersectResourcePolicyTools(agent.Tools, p.Policy.Tools),
		steps: []agentresources.PolicyStep{}, hostCapabilities: []string{},
	}
	required := make(map[string]resolutionPolicyRule)
	if parent != nil {
		controls.parent = parent.ResourcePolicy
		controls.tools = intersectResourcePolicyTools(controls.tools, parent.Tools)
		if err := controls.inherit(policy); err != nil {
			return controls, err
		}
		for _, step := range controls.steps {
			digest, err := op.resourcePolicyProfileDigest(p.ID, step.PlatformPolicyStep)
			if err != nil {
				return controls, referenceProblem(err, "/resolution/required_steps")
			}
			if digest != step.ProfileSHA256 {
				return controls, referenceProblem(errResourcePolicyResolutionConflict, "/resolution/required_steps")
			}
		}
		for _, item := range controls.required {
			required[item.id] = item
		}
	}
	toolRestriction := slices.Contains(controls.hostCapabilities, agentresources.GatewayToolsOnly)
	for _, item := range policy.applicable {
		rule := item.rule
		if rule.State == agentresources.PlatformPolicyRequired {
			required[item.id] = item
		}
		if rule.ToolAllowlist != nil {
			toolRestriction = true
			controls.tools = intersectResourcePolicyTools(controls.tools, *rule.ToolAllowlist)
		}
		controls.hostCapabilities = append(controls.hostCapabilities, rule.RequiredHostCapabilities...)
		for _, step := range rule.RequiredSteps {
			pinned, err := op.pinResourcePolicyStep(p.ID, item, step)
			if err != nil {
				return controls, referenceProblem(err, "/resolution/required_steps")
			}
			if err := controls.addStep(pinned); err != nil {
				return controls, err
			}
		}
	}
	controls.required = make([]resolutionPolicyRule, 0, len(required))
	for _, item := range required {
		controls.required = append(controls.required, item)
	}
	slices.SortFunc(controls.required, compareResolutionPolicyRules)
	if toolRestriction {
		controls.hostCapabilities = append(controls.hostCapabilities, agentresources.GatewayToolsOnly)
	}
	if len(controls.steps) != 0 {
		controls.hostCapabilities = append(controls.hostCapabilities, agentresources.GatewayVerifiedFinish)
	}
	if len(controls.required)+len(controls.hostCapabilities) != 0 {
		controls.hostCapabilities = append(controls.hostCapabilities, agentresources.LayeredLoad)
	}
	slices.Sort(controls.hostCapabilities)
	controls.hostCapabilities = slices.Compact(controls.hostCapabilities)
	return controls, nil
}

func intersectResourcePolicyTools(tools, allowed []string) []string {
	intersection := make([]string, 0, len(tools))
	for _, tool := range tools {
		if slices.Contains(allowed, tool) {
			intersection = append(intersection, tool)
		}
	}
	slices.Sort(intersection)
	return slices.Compact(intersection)
}

func (c *resourcePolicyControls) inherit(policy *resourcePolicyResolution) error {
	if c.parent == nil {
		return nil
	}
	c.hostCapabilities = append(c.hostCapabilities, c.parent.Resolution.RequiredHostCapabilities...)
	for _, step := range c.parent.Resolution.RequiredSteps {
		if err := c.addStep(step); err != nil {
			return err
		}
	}
	for _, layer := range c.parent.Resolution.InstructionLayers {
		if layer.Layer != agentresources.PlatformRequired {
			continue
		}
		for _, entry := range layer.Entries {
			const field = "/resolution/instruction_layers/0"
			if entry.Ref == nil {
				return referenceProblem(errResourcePolicyResolutionConflict, field)
			}
			item, skipped, err := policy.inspectReference(*entry.Ref, field, entry.Kind, "platform")
			if err != nil {
				return err
			}
			if skipped || !item.applicable {
				return referenceProblem(errResourcePolicyResolutionConflict, field)
			}
			// Preserve the source of the inherited requirement. Eligibility and
			// order come from the rule that applies to the child.
			item.revision, item.source = entry.PolicyRevision, entry.PolicySource
			c.required = append(c.required, item)
		}
	}
	return nil
}

func (c *resourcePolicyControls) addStep(step agentresources.PolicyStep) error {
	const field = "/resolution/required_steps"
	for _, prior := range c.steps {
		if prior.ResourceID == step.ResourceID && prior.PolicyRevision == step.PolicyRevision && prior.StepID == step.StepID {
			if prior != step {
				return referenceProblem(errResourcePolicyResolutionConflict, field)
			}
			return nil
		}
	}
	if len(c.steps) == 64 {
		return referenceProblem(errResourcePolicyResolutionConflict, field)
	}
	c.steps = append(c.steps, step)
	return nil
}

func (op *operation) resolveResourceConfiguration(p Project, s WorkspaceAgentAssignment, policy *resourcePolicyResolution,
	parent *CompanyAgentSnapshot, legacyPreview bool) (resolvedResourceConfiguration, error) {
	out := resolvedResourceConfiguration{tools: s.Agent.Tools}
	var controls resourcePolicyControls
	if policy.managed() {
		if policy.emergencyFence {
			return out, referenceProblem(errResourcePolicyResolutionEmergency, "/resolution")
		}
		if err := validateAssignmentResourceDelegation(&s); err != nil {
			return out, err
		}
		var err error
		controls, err = op.resourcePolicyControls(p, s.Agent, policy, parent)
		if err != nil {
			return out, err
		}
		out.tools, s.Agent.Tools = controls.tools, controls.tools
	} else if parent != nil && parent.ResourcePolicy != nil {
		return out, errResourcePolicyResolutionRuntime
	}

	var names map[int]string
	if policy.managed() || legacyPreview || needsResourceManifest(s) {
		resources, err := op.resourceManifest(p, s, policy, controls.required)
		if err != nil {
			return out, err
		}
		out.manifest, names = &resources.manifest, resources.names
	}
	if policy.managed() {
		var err error
		out.policy, err = policy.snapshot(p, s, out.manifest, names, controls)
		if err == nil && !legacyPreview && !out.policy.RequiresV2() && !hasResourceManifestEntries(out.manifest.Entries) {
			out.manifest = nil
		}
		return out, err
	}
	return out, nil
}

func (p *resourcePolicyResolution) snapshot(project Project, s WorkspaceAgentAssignment, manifest *agentresources.Manifest,
	names map[int]string, controls resourcePolicyControls) (*agentresources.PolicySnapshot, error) {
	resolution := agentresources.PolicyResolution{
		ManifestVersion: agentresources.Version, ResolverVersion: agentresources.PolicyVersion,
		AgentRevision: s.Agent.Revision, AssignmentRevision: s.Revision,
		InstructionLayers: []agentresources.InstructionLayer{
			{Layer: agentresources.PlatformRequired, Entries: []agentresources.PolicyEntry{}},
			{Layer: agentresources.StandardInstructions, Entries: []agentresources.PolicyEntry{}},
		},
		ToolAllowlist: controls.tools, RequiredHostCapabilities: controls.hostCapabilities, RequiredSteps: controls.steps,
		ResultMode: agentresources.HostReference,
	}
	if len(controls.hostCapabilities) != 0 {
		resolution.ManifestVersion = agentresources.PolicyVersion
	}
	if len(controls.steps) != 0 {
		resolution.ResultMode = agentresources.GatewayVerified
	}
	included := make(map[string]bool)
	if manifest != nil {
		resolution.ResolvedTextSizeBytes = manifest.ResolvedTextSizeBytes
		resolution.AttachmentsSizeBytes = manifest.AttachmentsSizeBytes
		for i, entry := range manifest.Metadata().Entries {
			layer := 1
			entry.Required = i < len(controls.required)
			resolved := agentresources.PolicyEntry{Entry: entry, Name: names[i]}
			if entry.Ref != nil {
				item := p.rules[entry.Ref.ResourceID]
				if entry.Required {
					layer, item = 0, controls.required[i]
				}
				resolved.PolicyRevision, resolved.PolicySource = item.revision, item.source
				included[entry.Ref.ResourceID] = true
			}
			resolution.InstructionLayers[layer].Entries = append(resolution.InstructionLayers[layer].Entries, resolved)
		}
	}
	out := &agentresources.PolicySnapshot{
		PolicyFormatVersion: agentresources.PolicyVersion, ProjectID: project.ID, WorkspaceID: s.WorkspaceID,
		AgentID: s.Agent.ID, Capability: s.Agent.Capability, MigrationVersion: p.migrationVersion,
		Decisions: []agentresources.PolicyDecision{}, Resolution: resolution,
	}
	for _, item := range p.applicable {
		selected := included[item.id]
		if selected || policyRuleHasControls(item.rule) {
			out.Decisions = append(out.Decisions, item.decision(selected))
		}
	}
	if parent := controls.parent; parent != nil {
		out.ParentPolicySnapshotDigest = parent.PolicySnapshotDigest
		for _, decision := range parent.Decisions {
			if !decision.HardControls && decision.State != agentresources.PlatformPolicyRequired {
				continue
			}
			if !slices.ContainsFunc(out.Decisions, func(current agentresources.PolicyDecision) bool {
				return current.ResourceID == decision.ResourceID && current.PolicyRevision == decision.PolicyRevision
			}) {
				out.Decisions = append(out.Decisions, decision)
			}
		}
	}
	slices.SortFunc(out.Decisions, func(a, b agentresources.PolicyDecision) int {
		if byID := cmp.Compare(a.ResourceID, b.ResourceID); byID != 0 {
			return byID
		}
		return cmp.Compare(a.PolicyRevision, b.PolicyRevision)
	})
	var err error
	out.PolicySnapshotDigest, err = out.Hash()
	return out, err
}

// Existing workflow pins remain fenced after a block is cleared. The old
// parent or summary cannot be used to create work derived from a revoked task.
func (op *operation) checkWorkflowResourceFences(task taskState) error {
	snapshot := task.AgentSnapshot
	if snapshot == nil {
		return nil
	}
	pins := make(map[agentresources.Ref]struct{})
	if snapshot.Resources != nil {
		for _, entry := range snapshot.Resources.Entries {
			if entry.Ref != nil {
				pins[*entry.Ref] = struct{}{}
			}
		}
	}
	if snapshot.ResourcePolicy != nil {
		for _, decision := range snapshot.ResourcePolicy.Decisions {
			if decision.Included || decision.HardControls {
				ref := agentresources.Ref{ResourceID: decision.ResourceID, Revision: decision.ResourceRevision}
				pins[ref] = struct{}{}
			}
		}
	}
	if len(pins) == 0 {
		return nil
	}
	ids, revisions := make([]string, 0, len(pins)), make([]int64, 0, len(pins))
	for ref := range pins {
		ids, revisions = append(ids, ref.ResourceID), append(revisions, ref.Revision)
	}
	var revoked bool
	err := op.row(`SELECT EXISTS (SELECT 1 FROM unnest($1::text[],$2::bigint[]) AS p(resource_id,revision)
		JOIN gateway_agent_resource_revocations r USING (resource_id,revision))`, pq.Array(ids), pq.Array(revisions)).
		Scan(&revoked)
	if err != nil {
		return err
	}
	if revoked {
		return errResourceRevoked
	}
	return op.checkResourcePolicyEmergency(task.ProjectID, task.CreatedAt, ids)
}

func (op *operation) checkResourcePolicyEmergency(projectID string, pinnedAt time.Time, resourceIDs []string) error {
	available, err := op.resourcePolicySchemaAvailable()
	if err != nil || !available {
		return err
	}
	var blocked bool
	err = op.row(`SELECT EXISTS (
		SELECT 1 FROM gateway_agent_resource_policy_emergency_blocks b
		JOIN gateway_agent_resource_policy_emergencies e ON e.id=b.operation_id AND e.resource_id=b.resource_id
		WHERE b.resource_id=ANY($1::text[]) AND (b.project_id IS NULL OR b.project_id=$2)
			AND (b.restored_by_revision IS NULL OR e.created_at >= $3)
	)`, pq.Array(resourceIDs), projectID, pinnedAt).Scan(&blocked)
	if err != nil {
		return err
	}
	if blocked {
		return errResourcePolicyResolutionEmergency
	}
	return nil
}
