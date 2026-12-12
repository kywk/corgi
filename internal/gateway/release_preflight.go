package gateway

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
)

type ReleaseChange struct {
	Field  string          `json:"field"`
	Before json.RawMessage `json:"before"`
	After  json.RawMessage `json:"after"`
}

type ReleasePreflight struct {
	PreflightID        string                      `json:"preflight_id"`
	DraftID            string                      `json:"draft_id"`
	DraftVersion       int64                       `json:"draft_version"`
	BaseRevision       int64                       `json:"base_revision"`
	AuthorID           string                      `json:"author_id,omitempty"`
	ChangeReasonCode   string                      `json:"change_reason_code"`
	At                 time.Time                   `json:"at"`
	AffectedWorkspaces []Scope                     `json:"affected_workspaces"`
	Changes            []ReleaseChange             `json:"changes"`
	ApprovalRequired   bool                        `json:"approval_required"`
	Blocked            bool                        `json:"blocked"`
	WorkspaceChecks    []releaseWorkspaceCheck     `json:"workspace_checks"`
	TargetChecks       []workbenchPublicationCheck `json:"target_checks,omitempty"`
}

type releaseWorkspaceCheck struct {
	Scope
	Before releaseAvailability `json:"before"`
	After  releaseAvailability `json:"after"`
}

type releaseAvailability struct {
	ReasonCode   string        `json:"reason_code"`
	ProviderID   string        `json:"provider_id,omitempty"`
	ModelID      string        `json:"model_id,omitempty"`
	ModelRoute   string        `json:"model_route,omitempty"`
	ModelVersion int64         `json:"model_version,omitempty"`
	Tools        []string      `json:"tools,omitempty"`
	Pricing      *AgentPricing `json:"pricing,omitempty"`
}

func (p *ReleasePreflight) projectHistory(full, lifecycle bool, scope Scope, linked bool) {
	if !full {
		p.Changes = slices.DeleteFunc(p.Changes, func(change ReleaseChange) bool {
			if lifecycleField(change.Field) {
				return !lifecycle
			}
			switch change.Field {
			case "enabled", "capability", "provider_id", "model_id", "model_route", "model_requests", "tools", "skills",
				"pricing.kind", "pricing.amount_minor", "pricing.currency", "allow_project_customization", "customization.skills":
				return false
			default:
				return true
			}
		})
	}
	if linked {
		p.AffectedWorkspaces = slices.DeleteFunc(p.AffectedWorkspaces, func(s Scope) bool { return s != scope })
		p.WorkspaceChecks = slices.DeleteFunc(p.WorkspaceChecks, func(c releaseWorkspaceCheck) bool { return c.Scope != scope })
	}
}

type releaseAssignmentSettings struct {
	ProviderModelRef
	CompanyRevision           int64                      `json:"company_revision,omitempty"`
	AllowProjectCustomization bool                       `json:"allow_project_customization"`
	Customization             AgentCustomization         `json:"customization"`
	ResourceDelegation        *agentresources.Delegation `json:"agent_resource_delegation,omitempty"`
}

type releaseSettings struct {
	agent             *CompanyAgent
	assignment        *WorkspaceAgentAssignment
	publication       *workbenchPublicationSettings
	lifecycle         AgentLifecycle
	lifecycleProvided bool
}

func decodeReleaseSettings(target ReleaseTarget, raw json.RawMessage) (releaseSettings, error) {
	return decodeReleaseCandidate(target, raw, releaseSettings{})
}

func decodeReleaseCandidate(target ReleaseTarget, raw json.RawMessage, inherited releaseSettings) (releaseSettings, error) {
	var settings releaseSettings
	if target.AgentID == workbenchPublicationSubject && raw != nil {
		publication, err := decodeWorkbenchPublication(raw)
		settings.publication = publication
		return settings, err
	}
	if raw == nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return settings, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if target.ProjectID == "" {
		var body struct {
			companyAgentConfig
			Enabled   *bool           `json:"enabled"`
			Lifecycle json.RawMessage `json:"lifecycle"`
			Resources json.RawMessage `json:"agent_resources"`
		}
		if decoder.Decode(&body) != nil || body.Enabled == nil {
			return settings, invalid("Invalid company agent settings or missing enabled")
		}
		a := CompanyAgent{ID: target.AgentID, companyAgentConfig: body.companyAgentConfig}
		a.Enabled = *body.Enabled
		if err := a.normalize(); err != nil {
			return settings, err
		}
		var resources *agentresources.Catalog
		if inherited.agent != nil {
			resources = inherited.agent.Resources
		}
		var err error
		a.Resources, err = decodeCatalogResources(body.Resources, resources, "/settings/agent_resources")
		if err != nil {
			return settings, err
		}
		lifecycle, err := decodeAgentLifecycle(body.Lifecycle, inherited.lifecycle)
		if err != nil {
			return settings, err
		}
		settings.agent = &a
		settings.lifecycle, settings.lifecycleProvided = lifecycle, body.Lifecycle != nil
		return settings, nil
	}
	var body struct {
		ProviderModelRef
		CompanyRevision           int64           `json:"company_revision"`
		AllowProjectCustomization *bool           `json:"allow_project_customization"`
		ResourceDelegation        json.RawMessage `json:"agent_resource_delegation"`
		Customization             struct {
			AgentCustomization
			Resources json.RawMessage `json:"agent_resources"`
		} `json:"customization"`
	}
	if decoder.Decode(&body) != nil || body.AllowProjectCustomization == nil || body.CompanyRevision < 0 {
		return settings, invalid("Invalid assignment settings or missing allow_project_customization")
	}
	if body.ProviderModelRef != (ProviderModelRef{}) && !body.ProviderModelRef.valid() {
		return settings, invalid("Provide a valid provider_id and model_id together")
	}
	if err := body.Customization.normalize(); err != nil {
		return settings, err
	}
	if !*body.AllowProjectCustomization && !inherited.delegated() &&
		(body.Customization.DomainInstructions != "" || body.Customization.Skills != nil) {
		return settings, invalid("Customization requires allow_project_customization")
	}
	var priorResources *agentresources.Customization
	var priorDelegation *agentresources.Delegation
	if inherited.assignment != nil {
		priorResources = inherited.assignment.Customization.Resources
		priorDelegation = inherited.assignment.ResourceDelegation
	}
	a := &WorkspaceAgentAssignment{
		ProjectID: target.ProjectID, WorkspaceID: target.WorkspaceID, AgentID: target.AgentID,
		ProviderModelRef: body.ProviderModelRef, AllowProjectCustomization: *body.AllowProjectCustomization,
		Customization: body.Customization.AgentCustomization,
	}
	var err error
	a.ResourceDelegation, err = decodeResourceDelegation(body.ResourceDelegation, priorDelegation, "/settings/agent_resource_delegation")
	if err != nil {
		return settings, err
	}
	a.Customization.Resources, err = decodeAssignmentResources(body.Customization.Resources, priorResources, "/settings/customization/agent_resources")
	if err != nil {
		return settings, err
	}
	a.clearRevokedCustomization(priorDelegation)
	settings.assignment = a
	return settings, nil
}

func (s releaseSettings) json() json.RawMessage {
	// Both settings types contain only JSON-native values.
	switch {
	case s.publication != nil:
		raw, _ := json.Marshal(s.publication)
		return raw
	case s.agent != nil:
		body := struct {
			companyAgentConfig
			Lifecycle *AgentLifecycle `json:"lifecycle,omitempty"`
		}{companyAgentConfig: s.agent.companyAgentConfig}
		if !s.lifecycle.empty() {
			body.Lifecycle = &s.lifecycle
		}
		raw, _ := json.Marshal(body)
		return raw
	case s.assignment != nil:
		a := s.assignment
		raw, _ := json.Marshal(releaseAssignmentSettings{
			CompanyRevision:  a.Agent.Revision,
			ProviderModelRef: a.ProviderModelRef, AllowProjectCustomization: a.AllowProjectCustomization,
			Customization: a.Customization, ResourceDelegation: a.ResourceDelegation,
		})
		return raw
	default:
		return nil
	}
}

func (s releaseSettings) deleted() bool {
	return s.agent == nil && s.assignment == nil && s.publication == nil
}

func (s releaseSettings) delegated() bool {
	return s.assignment != nil && s.assignment.AllowProjectCustomization
}

func (s releaseSettings) effectiveSkills(agent *CompanyAgent) []string {
	if s.delegated() && s.assignment.Customization.Skills != nil {
		return s.assignment.Customization.Skills
	}
	return agent.Skills
}

func releaseFields(raw json.RawMessage) map[string]json.RawMessage {
	fields := map[string]json.RawMessage{}
	_ = json.Unmarshal(raw, &fields)
	for _, parent := range []string{"pricing", "customization", "lifecycle", "agent_resources", "agent_resource_delegation", "customization.agent_resources"} {
		if value, ok := fields[parent]; ok {
			var nested map[string]json.RawMessage
			_ = json.Unmarshal(value, &nested)
			delete(fields, parent)
			for name, data := range nested {
				fields[parent+"."+name] = data
			}
		}
	}
	return fields
}

func releaseChanges(before, after json.RawMessage) []ReleaseChange {
	first, second := releaseFields(before), releaseFields(after)
	keys := make([]string, 0, len(first)+len(second))
	for field := range first {
		keys = append(keys, field)
	}
	for field := range second {
		keys = append(keys, field)
	}
	slices.Sort(keys)
	changes := []ReleaseChange{}
	for _, field := range slices.Compact(keys) {
		a, b := first[field], second[field]
		if a == nil {
			a = json.RawMessage("null")
		}
		if b == nil {
			b = json.RawMessage("null")
		}
		if !bytes.Equal(a, b) {
			changes = append(changes, ReleaseChange{field, a, b})
		}
	}
	return changes
}

func catalogApprovalRequired(before, after *CompanyAgent) bool {
	if after == nil {
		return false
	}
	if before == nil {
		return after.Enabled || after.Pricing.Kind == "fixed" || catalogResourceApprovalRequired(nil, after.Resources)
	}
	return after.Pricing != before.Pricing || after.Enabled && !before.Enabled ||
		after.Capability != before.Capability || after.providerModel() != before.providerModel() || after.ModelRoute != before.ModelRoute ||
		after.ModelRequests > before.ModelRequests || !subset(after.Tools, before.Tools) || !subset(after.Skills, before.Skills) ||
		catalogResourceApprovalRequired(before.Resources, after.Resources)
}

func catalogResourceRefLists(c *agentresources.Catalog) [5][]agentresources.Ref {
	if c == nil {
		return [5][]agentresources.Ref{}
	}
	return [5][]agentresources.Ref{c.HarnessRefs, c.AllowedHarnessRefs, c.RequiredSkillRefs, c.AllowedSkillRefs, c.DefaultSkillRefs}
}

func addsResourceRefs(before, after []agentresources.Ref) bool {
	return slices.ContainsFunc(after, func(ref agentresources.Ref) bool { return !slices.Contains(before, ref) })
}

func addsManualSkills(before, after []agentresources.ManualSkill) bool {
	return slices.ContainsFunc(after, func(skill agentresources.ManualSkill) bool {
		return !slices.ContainsFunc(before, func(old agentresources.ManualSkill) bool { return old.ID == skill.ID })
	})
}

func catalogResourceApprovalRequired(before, after *agentresources.Catalog) bool {
	if after == nil {
		return false
	}
	oldLists := catalogResourceRefLists(before)
	for i, refs := range catalogResourceRefLists(after) {
		if addsResourceRefs(oldLists[i], refs) {
			return true
		}
	}
	var oldManualSkills []agentresources.ManualSkill
	if before != nil {
		oldManualSkills = before.ManualSkills
	}
	return addsManualSkills(oldManualSkills, after.ManualSkills)
}

func effectiveReleasePlatformSkillRefs(c *agentresources.Catalog, custom agentresources.Customization) []agentresources.Ref {
	if custom.PlatformSkillRefs != nil {
		return custom.PlatformSkillRefs
	}
	if c != nil {
		return c.DefaultSkillRefs
	}
	return nil
}

func assignmentResourceApprovalRequired(before, after *WorkspaceAgentAssignment) bool {
	old := resourceDelegationValue(before.ResourceDelegation)
	next := resourceDelegationValue(after.ResourceDelegation)
	if !old.HarnessSupplement && next.HarnessSupplement || !old.SelectApprovedSkills && next.SelectApprovedSkills ||
		!old.UseProjectSkills && next.UseProjectSkills || !old.WriteDomainInstructions && next.WriteDomainInstructions ||
		!old.WriteManualSkills && next.WriteManualSkills {
		return true
	}
	var oldCustomization, newCustomization agentresources.Customization
	if before.Customization.Resources != nil {
		oldCustomization = *before.Customization.Resources
	}
	if after.Customization.Resources != nil {
		newCustomization = *after.Customization.Resources
	}
	oldPlatformSkills := effectiveReleasePlatformSkillRefs(before.Agent.Resources, oldCustomization)
	newPlatformSkills := effectiveReleasePlatformSkillRefs(after.Agent.Resources, newCustomization)
	return addsResourceRefs(oldCustomization.HarnessRefs, newCustomization.HarnessRefs) ||
		addsResourceRefs(oldCustomization.ProjectSkillRefs, newCustomization.ProjectSkillRefs) ||
		addsResourceRefs(oldPlatformSkills, newPlatformSkills) ||
		addsManualSkills(oldCustomization.ManualSkills, newCustomization.ManualSkills)
}

func inheritedReleaseResourceRefs(s *WorkspaceAgentAssignment) json.RawMessage {
	if s == nil || s.Agent.Resources == nil {
		return nil
	}
	c := s.Agent.Resources
	refs := map[string][]agentresources.Ref{}
	if len(c.HarnessRefs) != 0 {
		refs["harness_refs"] = c.HarnessRefs
	}
	if len(c.RequiredSkillRefs) != 0 {
		refs["required_skill_refs"] = c.RequiredSkillRefs
	}
	if custom := s.Customization.Resources; len(c.DefaultSkillRefs) != 0 && (custom == nil || custom.PlatformSkillRefs == nil) {
		refs["default_skill_refs"] = c.DefaultSkillRefs
	}
	raw, _ := json.Marshal(map[string]any{"agent_resources": refs})
	return raw
}

type releaseWorkspaceDependency struct {
	Scope
	WorkspaceVersion    int64
	AssignmentRevision  int64
	PolicyVersion       int64
	GovernanceVersion   int64
	BeforeModelVersion  int64
	AfterModelVersion   int64
	Enabled             bool
	assignmentResources *agentresources.Customization
}

type releaseDependencies struct {
	CatalogRevision, GlobalGovernanceVersion int64
	Workspaces                               []releaseWorkspaceDependency
	Resources                                []releaseResourceDependency `json:",omitempty"`
}

type releaseResourceDependency struct {
	Scope
	agentresources.Ref
	Archived   bool
	Revoked    bool
	TextSHA256 string
}

func (op *operation) releaseResourceDependencies(before, after releaseSettings, catalog *CompanyAgent, workspaces []releaseWorkspaceDependency) ([]releaseResourceDependency, error) {
	var workspaceIDs, projects, ids []string
	var revisions []int64
	add := func(scope Scope, refs []agentresources.Ref) {
		for _, ref := range refs {
			workspaceIDs = append(workspaceIDs, scope.WorkspaceID)
			projects = append(projects, scope.ProjectID)
			ids = append(ids, ref.ResourceID)
			revisions = append(revisions, ref.Revision)
		}
	}
	addCatalog := func(agent *CompanyAgent) {
		if agent == nil {
			return
		}
		for _, refs := range catalogResourceRefLists(agent.Resources) {
			add(Scope{}, refs)
		}
	}
	addCustomization := func(scope Scope, custom *agentresources.Customization) {
		if custom != nil {
			add(scope, custom.HarnessRefs)
			add(Scope{}, custom.PlatformSkillRefs)
			add(scope, custom.ProjectSkillRefs)
		}
	}
	addCatalog(before.agent)
	addCatalog(after.agent)
	addCatalog(catalog)
	for _, assignment := range []*WorkspaceAgentAssignment{before.assignment, after.assignment} {
		if assignment != nil {
			addCustomization(assignment.releaseTarget().Scope, assignment.Customization.Resources)
		}
	}
	if before.agent != nil || after.agent != nil {
		for _, w := range workspaces {
			addCustomization(w.Scope, w.assignmentResources)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}

	// Version text is immutable, while archive and revocation can change without
	// creating a configuration revision. Read those dependencies in one query.
	rows, err := op.rows(`SELECT wanted.workspace_id,wanted.project_id,v.resource_id,v.revision,
		r.archive IS NOT NULL,x.resource_id IS NOT NULL,v.text_sha256
		FROM (SELECT DISTINCT * FROM unnest($1::text[],$2::text[],$3::text[],$4::bigint[])
			AS k(workspace_id,project_id,resource_id,revision)) wanted
		JOIN gateway_agent_resource_versions v USING (resource_id,revision)
		JOIN gateway_agent_resources r ON r.id=v.resource_id
			AND (r.workspace_id IS NULL OR (r.workspace_id=wanted.workspace_id AND r.project_id=wanted.project_id))
		LEFT JOIN gateway_agent_resource_revocations x ON x.resource_id=v.resource_id AND x.revision=v.revision
		ORDER BY wanted.workspace_id,wanted.project_id,v.resource_id,v.revision`,
		pq.Array(workspaceIDs), pq.Array(projects), pq.Array(ids), pq.Array(revisions))
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (releaseResourceDependency, error) {
		var dep releaseResourceDependency
		err := row.Scan(&dep.WorkspaceID, &dep.ProjectID, &dep.ResourceID, &dep.Revision, &dep.Archived, &dep.Revoked, &dep.TextSHA256)
		return dep, err
	})
}

func (op *operation) releaseWorkspaces(target ReleaseTarget) ([]releaseWorkspaceDependency, error) {
	query := `SELECT p.id,p.workspace_id,p.status='active' AND w.status='active',p.release_version,p.policy_version,COALESCE(g.version,0),
			COALESCE((SELECT max(revision) FROM gateway_release_revisions r
				WHERE r.workspace_id=p.workspace_id AND r.project_id=p.id AND r.agent_id=$1),0),s.agent_resources
		FROM gateway_projects p JOIN gateway_workspaces w ON w.id=p.workspace_id
		LEFT JOIN gateway_release_governance g ON g.workspace_id=p.workspace_id AND g.project_id=p.id`
	args := []any{target.AgentID}
	if target.ProjectID == "" {
		query += ` JOIN gateway_project_agents s ON s.workspace_id=p.workspace_id AND s.project_id=p.id AND s.agent_id=$1`
	} else {
		query += ` LEFT JOIN gateway_project_agents s ON s.workspace_id=p.workspace_id AND s.project_id=p.id AND s.agent_id=$1
			WHERE p.workspace_id=$2 AND p.id=$3`
		args = append(args, target.WorkspaceID, target.ProjectID)
	}
	rows, err := op.rows(query+" ORDER BY p.workspace_id,p.id", args...)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (releaseWorkspaceDependency, error) {
		var w releaseWorkspaceDependency
		err := row.Scan(&w.ProjectID, &w.WorkspaceID, &w.Enabled, &w.WorkspaceVersion, &w.PolicyVersion,
			&w.GovernanceVersion, &w.AssignmentRevision, agentResourceColumn[agentresources.Customization]{&w.assignmentResources})
		return w, err
	})
}

func releaseWorkspaceAvailability(w releaseWorkspaceDependency, p Project, agent *CompanyAgent, model schedulingModel) releaseAvailability {
	if agent == nil {
		return releaseAvailability{ReasonCode: "removed"}
	}
	out := releaseAvailability{
		ReasonCode: "ready", ProviderID: agent.ProviderID, ModelID: agent.ModelID, ModelRoute: agent.ModelRoute,
		ModelVersion: model.version, Tools: agent.Tools, Pricing: &agent.Pricing,
	}
	switch {
	case !agent.Enabled:
		out.ReasonCode = "agent_disabled"
	case !w.Enabled:
		out.ReasonCode = "workspace_disabled"
	case !agent.allowedBy(p.Policy):
		out.ReasonCode = "policy_denied"
	case !agent.modelReady(model):
		out.ReasonCode = "model_not_ready"
	}
	return out
}

func (op *operation) computeReleasePreflight(d ReleaseDraft, before, after releaseSettings) (ReleasePreflight, []byte, error) {
	if d.Target.AgentID == workbenchPublicationSubject {
		return op.computeWorkbenchPublicationPreflight(d, before, after)
	}
	out := ReleasePreflight{
		DraftID: d.DraftID, DraftVersion: d.DraftVersion, BaseRevision: d.BaseRevision, AuthorID: d.AuthorID,
		ChangeReasonCode: d.ChangeReasonCode, At: op.now, AffectedWorkspaces: []Scope{}, WorkspaceChecks: []releaseWorkspaceCheck{},
		Changes: releaseChanges(before.json(), after.json()),
	}
	oldAgent, newAgent := before.agent, after.agent
	var catalog *CompanyAgent
	var deps releaseDependencies
	if d.Target.ProjectID == "" {
		out.ApprovalRequired = catalogApprovalRequired(oldAgent, newAgent)
		if newAgent != nil && (oldAgent == nil || newAgent.providerModel() != oldAgent.providerModel() || newAgent.ModelRoute != oldAgent.ModelRoute) {
			if err := op.validateCompanyAgentModel(*newAgent); err != nil {
				return out, nil, err
			}
		}
	} else {
		a, err := op.companyAgent(d.Target.AgentID)
		if err != nil {
			return out, nil, err
		}
		catalog = &a
		deps.CatalogRevision = a.Revision
		if !before.deleted() {
			oldAgent = &a
			before.assignment.Agent = a
		}
		if !after.deleted() {
			if after.assignment.ProviderModelRef != a.providerModel() {
				return out, nil, errReleaseDependencies
			}
			newAgent = &a
			after.assignment.Agent = a
			out.ApprovalRequired = before.deleted() || !before.delegated() && after.delegated() ||
				!subset(after.effectiveSkills(&a), before.effectiveSkills(&a)) ||
				assignmentResourceApprovalRequired(before.assignment, after.assignment)
			if !subset(after.assignment.Customization.Skills, a.Skills) {
				out.Blocked = true
			}
		}
		if oldAgent != newAgent {
			changes := releaseChanges(releaseSettings{agent: oldAgent}.json(), releaseSettings{agent: newAgent}.json())
			for _, change := range changes {
				if change.Field == "model_route" || change.Field == "provider_id" || change.Field == "model_id" || change.Field == "tools" ||
					strings.HasPrefix(change.Field, "pricing.") {
					out.Changes = append(out.Changes, change)
				}
			}
		}
		out.Changes = append(out.Changes, releaseChanges(inheritedReleaseResourceRefs(before.assignment), inheritedReleaseResourceRefs(after.assignment))...)
	}
	if err := op.row(`SELECT COALESCE((SELECT version FROM gateway_release_governance WHERE workspace_id IS NULL AND project_id IS NULL),0)`).
		Scan(&deps.GlobalGovernanceVersion); err != nil {
		return out, nil, err
	}
	workspaces, err := op.releaseWorkspaces(d.Target)
	if err != nil {
		return out, nil, err
	}
	var p Project
	var models map[ProviderModelRef]schedulingModel
	for i := range workspaces {
		w := &workspaces[i]
		if p.ID != w.ProjectID || p.WorkspaceID != w.WorkspaceID {
			p, err = op.project(w.WorkspaceID, w.ProjectID)
			if err != nil {
				return out, nil, err
			}
			models, err = op.projectSchedulingModels(p)
			if err != nil {
				return out, nil, err
			}
		}
		var beforeModel, afterModel schedulingModel
		if oldAgent != nil {
			beforeModel = models[oldAgent.providerModel()]
		}
		if newAgent != nil {
			afterModel = models[newAgent.providerModel()]
		}
		w.BeforeModelVersion, w.AfterModelVersion = beforeModel.version, afterModel.version
		check := releaseWorkspaceCheck{
			Scope: w.Scope, Before: releaseWorkspaceAvailability(*w, p, oldAgent, beforeModel),
			After: releaseWorkspaceAvailability(*w, p, newAgent, afterModel),
		}
		if check.After.ReasonCode == "policy_denied" || check.After.ReasonCode == "model_not_ready" {
			out.Blocked = true
		}
		if d.Target.ProjectID != "" && newAgent != nil && !subset(after.assignment.Customization.Skills, newAgent.Skills) {
			check.After.ReasonCode = "skill_not_allowed"
		}
		out.AffectedWorkspaces = append(out.AffectedWorkspaces, w.Scope)
		out.WorkspaceChecks = append(out.WorkspaceChecks, check)
	}
	deps.Workspaces = workspaces
	deps.Resources, err = op.releaseResourceDependencies(before, after, catalog, workspaces)
	if err != nil {
		return out, nil, err
	}
	hash := jsonHash(deps)
	if d.Target.ProjectID == "" {
		err = op.validateCatalogResources(before.agent, after.agent)
	} else {
		err = op.validateAssignmentResources(before.assignment, after.assignment)
	}
	return out, hash, err
}
