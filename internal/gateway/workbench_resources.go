package gateway

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
)

type workbenchResourceMounts struct {
	Harness *workbenchResourceMount  `json:"harness,omitempty"`
	Skills  []workbenchResourceMount `json:"skills,omitempty"`
}

// A common version uses the resource library, including its package assets.
// Inline private content belongs to this Agent or Group and is versioned by
// its publication. Its ID remains stable across revisions.
type workbenchResourceMount struct {
	Ref     *agentresources.Ref         `json:"ref,omitempty"`
	Private *agentresources.ManualSkill `json:"private,omitempty"`
}

func (m workbenchResourceMount) id() string {
	if m.Ref != nil {
		return m.Ref.ResourceID
	}
	return m.Private.ID
}

func (m workbenchResourceMount) validate() error {
	if (m.Ref == nil) == (m.Private == nil) {
		return invalid("A Workbench mount requires exactly one ref or private resource")
	}
	if m.Ref != nil {
		if !validID(m.Ref.ResourceID) || m.Ref.Revision < 1 {
			return invalid("Invalid Workbench resource reference")
		}
		return nil
	}
	return validateManualSkillList("/settings/resources/private", []agentresources.ManualSkill{*m.Private})
}

func (m workbenchResourceMounts) validate() error {
	if m.Harness != nil {
		if err := m.Harness.validate(); err != nil {
			return err
		}
	}
	if len(m.Skills) > 64 {
		return invalid("An Agent or Group supports up to 64 Skill mounts")
	}
	seen := make(map[string]bool, len(m.Skills))
	for _, skill := range m.Skills {
		if err := skill.validate(); err != nil {
			return err
		}
		if seen[skill.id()] {
			return invalid("Duplicate Workbench Skill identifier")
		}
		seen[skill.id()] = true
	}
	return nil
}

func (m workbenchResourceMounts) references() []agentresources.Ref {
	var refs []agentresources.Ref
	if m.Harness != nil && m.Harness.Ref != nil {
		refs = append(refs, *m.Harness.Ref)
	}
	for _, skill := range m.Skills {
		if skill.Ref != nil {
			refs = append(refs, *skill.Ref)
		}
	}
	return refs
}

type workbenchRouteMounts struct {
	agent workbenchResourceMounts
	group workbenchResourceMounts
}

func (m workbenchRouteMounts) references() []agentresources.Ref {
	return append(m.agent.references(), m.group.references()...)
}

func (m workbenchRouteMounts) empty() bool {
	return m.agent.Harness == nil && m.group.Harness == nil && len(m.agent.Skills)+len(m.group.Skills) == 0
}

// Check emergency fences before precedence, so a declared route cannot hide
// a blocked reference behind a higher-priority mount.
func (op *operation) checkWorkbenchResourcePins(scope Scope, refs []agentresources.Ref, admittedAt time.Time, replay bool) error {
	if len(refs) == 0 {
		return nil
	}
	ids, revisions := make([]string, 0, len(refs)), make([]int64, 0, len(refs))
	for _, ref := range refs {
		ids, revisions = append(ids, ref.ResourceID), append(revisions, ref.Revision)
	}
	if admittedAt.IsZero() {
		admittedAt = op.now
	}
	if err := op.checkResourcePolicyEmergency(scope, admittedAt, ids); err != nil {
		return err
	}
	if replay {
		return nil // An accepted task's receipt remains readable after version revocation.
	}
	var revoked bool
	if err := op.row(`SELECT EXISTS (SELECT 1 FROM unnest($1::text[],$2::bigint[]) AS p(resource_id,revision)
		JOIN gateway_agent_resource_revocations r USING(resource_id,revision)
		JOIN gateway_agent_resources owner ON owner.id=p.resource_id
		AND (owner.workspace_id IS NULL OR (owner.workspace_id=$3 AND owner.project_id=$4)))`,
		pq.Array(ids), pq.Array(revisions), scope.WorkspaceID, scope.ProjectID).Scan(&revoked); err != nil {
		return err
	}
	if revoked {
		return errResourceRevoked
	}
	return nil
}

func (op *operation) workbenchConfiguration(p Project, scope Scope, settings *workbenchPublicationSettings, revision int64,
	target WorkbenchTarget, agentID string, admittedAt time.Time) (WorkbenchAttemptConfiguration, error) {
	return op.resolveWorkbenchConfiguration(p, scope, settings, revision, target, agentID, admittedAt, op.requireAgentModel)
}

type agentModelCheck func(string, CompanyAgent) error

func (op *operation) resolveWorkbenchConfiguration(p Project, scope Scope, settings *workbenchPublicationSettings, revision int64,
	target WorkbenchTarget, agentID string, admittedAt time.Time, checkModel agentModelCheck) (WorkbenchAttemptConfiguration, error) {
	if !slices.Contains(settings.members(target), agentID) {
		return WorkbenchAttemptConfiguration{}, errNotFound
	}
	pin := settings.Agents[agentID]
	s, err := op.workbenchPinnedAssignment(scope, agentID, pin)
	if err != nil {
		return WorkbenchAttemptConfiguration{}, err
	}
	if !s.Agent.allowedBy(p.Policy) || !subset(s.Customization.Skills, s.Agent.Skills) {
		return WorkbenchAttemptConfiguration{}, errPolicy
	}
	if err := checkModel(scope.WorkspaceID, s.Agent); err != nil {
		return WorkbenchAttemptConfiguration{}, err
	}
	mounts := workbenchRouteMounts{agent: pin.Resources}
	if target.Type == "group" {
		mounts.group = settings.Groups[target.ID].Resources
	}
	refs := mounts.references()
	if err := op.checkWorkbenchResourcePins(scope, refs, admittedAt, false); err != nil {
		return WorkbenchAttemptConfiguration{}, err
	}
	policy, err := op.loadResourcePolicyResolution(scope, s.Agent)
	if err != nil {
		return WorkbenchAttemptConfiguration{}, err
	}
	var overlay *workbenchRouteMounts
	if !mounts.empty() {
		overlay = &mounts
	}
	resources, err := op.resolveResourceConfigurationWithMounts(p, s, policy, nil, overlay)
	if err != nil {
		return WorkbenchAttemptConfiguration{}, err
	}
	if !admittedAt.IsZero() {
		// A candidate selected on retry may use a different set of pins from
		// the initial Agent, including inherited and policy-added resources.
		if err := op.checkWorkbenchResourcePins(scope, workbenchEffectiveRefs(resources), admittedAt, false); err != nil {
			return WorkbenchAttemptConfiguration{}, err
		}
	}
	snapshot := s.snapshot(p.PolicyVersion)
	snapshot.Resources, snapshot.ResourcePolicy, snapshot.Tools = resources.manifest, resources.policy, resources.tools
	snapshot.WorkbenchResourcePins = refs
	return WorkbenchAttemptConfiguration{PublicationRevision: revision, Target: target, Snapshot: snapshot, scope: scope}, nil
}

// pinWorkbenchAttemptResources adds the candidate's fences to an existing
// task. PW06 calls it under the same lock as resolveWorkbenchAttempt and the
// attempt insert. A retry cannot clear pins recorded by earlier attempts.
func (op *operation) pinWorkbenchAttemptResources(taskID string, config WorkbenchAttemptConfiguration) error {
	var scoped bool
	if err := op.row(`SELECT EXISTS (SELECT 1 FROM gateway_tasks WHERE id=$1 AND project_id=$2 AND workspace_id=$3)`,
		taskID, config.scope.ProjectID, config.scope.WorkspaceID).Scan(&scoped); err != nil {
		return err
	}
	if !scoped {
		return errNotFound
	}
	if err := op.checkTaskResourcePolicyByID(taskID); err != nil {
		return err
	}
	snapshot, err := json.Marshal(config.Snapshot)
	if err != nil {
		return err
	}
	if _, err := op.exec(`INSERT INTO gateway_task_agent_resource_pins (task_id,resource_id,revision)
		SELECT $1,pin.resource_id,pin.revision FROM gateway_task_agent_resource_refs($2::jsonb) pin ON CONFLICT DO NOTHING`,
		taskID, snapshot); err != nil {
		return err
	}
	return op.checkTaskResourcePolicyByID(taskID)
}

func workbenchEffectiveRefs(resources resolvedResourceConfiguration) []agentresources.Ref {
	refs := manifestRefs(resources.manifest)
	if resources.policy != nil {
		for _, decision := range resources.policy.Decisions {
			if decision.Included || decision.HardControls {
				refs = append(refs, agentresources.Ref{ResourceID: decision.ResourceID, Revision: decision.ResourceRevision})
			}
		}
	}
	return refs
}

func (op *operation) workbenchMountEntry(r *manifestResolution, s WorkspaceAgentAssignment,
	mount workbenchResourceMount, kind, owner, field string) (agentresources.Entry, string, error) {
	if mount.Private != nil {
		content := mount.Private
		e := resourceTextEntry(kind, "workbench_"+owner+"_private", "project", content.TextBody, content.RequiredTools)
		e.ManualID = content.ID
		return e, content.Name, nil
	}
	ref := *mount.Ref
	item, suppressed, err := r.policy.inspectReference(ref, field, kind, "")
	if err != nil {
		return agentresources.Entry{}, "", err
	}
	v, err := op.checkedResource(Scope{WorkspaceID: s.WorkspaceID, ProjectID: s.ProjectID}, ref, kind, false)
	if err != nil {
		return agentresources.Entry{}, "", referenceProblem(err, field)
	}
	if suppressed {
		return agentresources.Entry{}, "", nil
	}
	if item.applicable && v.Archive != nil {
		return agentresources.Entry{}, "", referenceProblem(errAgentResourceArchived, field)
	}
	if v.Settings == nil {
		return agentresources.Entry{}, "", referenceProblem(errNotFound, field)
	}
	return agentresources.Entry{
		Kind: kind, Source: "workbench_" + owner + "_shared", Trust: "project", Ref: &ref,
		ContentFormat: v.ContentFormat, TextSizeBytes: v.TextSizeBytes, TextSHA256: v.TextSHA256,
		TextBody: v.Settings.TextBody, RequiredTools: v.Settings.RequiredTools, Package: v.Settings.Package,
	}, v.Name, nil
}

func (op *operation) addWorkbenchMounts(r *manifestResolution, p Project, s WorkspaceAgentAssignment, mounts workbenchRouteMounts) error {
	var agentHarness bool
	skills := make(map[string]bool)
	for _, entry := range r.manifest.Entries {
		if entry.Kind == "harness" && !entry.Required && entry.Source != "assignment_domain_instructions" {
			agentHarness = true
		}
		if entry.Kind == "skill" {
			if entry.Ref != nil {
				skills[entry.Ref.ResourceID] = true
			} else if entry.ManualID != "" {
				skills[entry.ManualID] = true
			}
		}
	}
	// A bare company Harness also counts when no inherited manifest was needed.
	agentHarness = agentHarness || s.Agent.Harness != ""
	add := func(entry agentresources.Entry, name, path string) error {
		if !validResourceTools(p, s.Agent, entry.RequiredTools) {
			return referenceProblem(errPolicy, path)
		}
		if err := r.add(entry, name); err != nil {
			return referenceProblem(err, path)
		}
		return nil
	}
	for _, owner := range []struct {
		name   string
		mounts workbenchResourceMounts
	}{{"agent", mounts.agent}, {"group", mounts.group}} {
		field := "/resources/" + owner.name
		if owner.mounts.Harness != nil {
			entry, name, err := op.workbenchMountEntry(r, s, *owner.mounts.Harness, "harness", owner.name, field+"/harness")
			if err != nil {
				return err
			}
			if entry.Kind != "" && (owner.name == "agent" || !agentHarness) {
				if err := add(entry, name, field+"/harness"); err != nil {
					return err
				}
				agentHarness = true
			}
		}
		for i, skill := range owner.mounts.Skills {
			path := fmt.Sprintf("%s/skills/%d", field, i)
			entry, name, err := op.workbenchMountEntry(r, s, skill, "skill", owner.name, path)
			if err != nil {
				return err
			}
			if entry.Kind == "" || skills[skill.id()] && (owner.name == "group" || entry.Ref == nil) {
				continue
			}
			if err := add(entry, name, path); err != nil {
				return err
			}
			skills[skill.id()] = true
		}
	}
	return nil
}
