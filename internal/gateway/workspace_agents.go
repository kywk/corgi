package gateway

import (
	"encoding/json"
	"net/http"
	"slices"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
)

type AgentCustomization struct {
	DomainInstructions string                        `json:"domain_instructions"`
	Skills             []string                      `json:"skills"`
	Resources          *agentresources.Customization `json:"agent_resources,omitempty"`
}

type WorkspaceAgentAssignment struct {
	RemoteRevision int64 `json:"remote_revision,omitempty"`
	grantEnabled   bool
	ProjectID      string `json:"project_id"`
	WorkspaceID    string `json:"workspace_id"`
	AgentID        string `json:"agent_id"`
	ProviderModelRef
	Revision                  int64                      `json:"revision"`
	AllowProjectCustomization bool                       `json:"allow_project_customization"`
	Customization             AgentCustomization         `json:"customization"`
	Agent                     CompanyAgent               `json:"agent"`
	ResourceDelegation        *agentresources.Delegation `json:"agent_resource_delegation,omitempty"`
}

const workspaceAgentSelect = `SELECT grant_row.enabled,s.project_id,s.workspace_id,s.agent_id,COALESCE(s.provider_id,''),COALESCE(s.model_id,''),COALESCE(s.remote_revision,0),s.allow_project_customization,
	s.domain_instructions,s.skills,s.agent_resources,s.agent_resource_delegation,
	COALESCE((SELECT max(r.revision) FROM gateway_release_revisions r
		WHERE r.workspace_id=s.workspace_id AND r.project_id=s.project_id AND r.agent_id=s.agent_id),0),` + companyAgentFields + `
	FROM gateway_project_agents s JOIN gateway_company_agents a ON a.id=s.agent_id
	JOIN gateway_agent_grants grant_row ON grant_row.workspace_id=s.workspace_id AND grant_row.agent_id=s.agent_id
	WHERE s.project_id=$1 AND s.workspace_id=$2 AND a.deleted_at IS NULL`

func scanWorkspaceAgent(row scanner) (WorkspaceAgentAssignment, error) {
	var s WorkspaceAgentAssignment
	dest := []any{&s.grantEnabled, &s.ProjectID, &s.WorkspaceID, &s.AgentID, &s.ProviderID, &s.ModelID, &s.RemoteRevision, &s.AllowProjectCustomization,
		&s.Customization.DomainInstructions, pq.Array(&s.Customization.Skills),
		agentResourceColumn[agentresources.Customization]{&s.Customization.Resources},
		agentResourceColumn[agentresources.Delegation]{&s.ResourceDelegation}, &s.Revision}
	err := row.Scan(append(dest, s.Agent.scanFields()...)...)
	return s, missing(err)
}

func (op *operation) workspaceAgent(projectID, workspaceID, agentID string) (WorkspaceAgentAssignment, error) {
	return scanWorkspaceAgent(op.row(workspaceAgentSelect+" AND s.agent_id=$3", projectID, workspaceID, agentID))
}

func (op *operation) workspaceAgents(projectID, workspaceID string) ([]WorkspaceAgentAssignment, error) {
	rows, err := op.rows(workspaceAgentSelect+" ORDER BY s.agent_id", projectID, workspaceID)
	if err != nil {
		return nil, err
	}
	return collect(rows, scanWorkspaceAgent)
}

func (op *operation) managedAgentProject() (Project, error) {
	p, err := op.pathProject(string(op.gate))
	if err != nil {
		return p, err
	}
	return p, op.checkProjectManagement(p)
}

func (op *operation) managedWorkspaceAgent() (WorkspaceAgentAssignment, error) {
	p, err := op.managedAgentProject()
	if err != nil {
		return WorkspaceAgentAssignment{}, err
	}
	id, err := op.companyAgentPathID()
	if err != nil {
		return WorkspaceAgentAssignment{}, err
	}
	return op.workspaceAgent(p.ID, p.WorkspaceID, id)
}

func listWorkspaceAgents(op *operation) (reply, error) {
	p, err := op.managedAgentProject()
	if err != nil {
		return reply{}, err
	}
	assignments, err := op.workspaceAgents(p.ID, p.WorkspaceID)
	items := make([]any, 0, len(assignments))
	for _, s := range assignments {
		items = append(items, assignmentView(s))
	}
	return respond(http.StatusOK, map[string]any{"assignments": items}), err
}

func getWorkspaceAgent(op *operation) (reply, error) {
	s, err := op.managedWorkspaceAgent()
	return respond(http.StatusOK, assignmentView(s)), err
}

func decodeAssignmentResources(raw json.RawMessage, inherited *agentresources.Customization, field string) (*agentresources.Customization, error) {
	c, err := decodeResourceConfig(raw, inherited, field, "platform_skill_refs", "harness_refs", "manual_harness",
		"platform_skill_refs", "project_skill_refs", "manual_skills")
	if err != nil || raw == nil {
		return c, err
	}
	for _, list := range []struct {
		name string
		refs []agentresources.Ref
	}{
		{"harness_refs", c.HarnessRefs}, {"platform_skill_refs", c.PlatformSkillRefs}, {"project_skill_refs", c.ProjectSkillRefs},
	} {
		if err := validateResourceRefList(field+"/"+list.name, list.refs); err != nil {
			return nil, err
		}
	}
	if c.ManualHarness != "" {
		if err := validateAgentResourceText(field+"/manual_harness", c.ManualHarness); err != nil {
			return nil, err
		}
	}
	return c, validateManualSkillList(field+"/manual_skills", c.ManualSkills)
}

func decodeResourceDelegation(raw json.RawMessage, inherited *agentresources.Delegation, field string) (*agentresources.Delegation, error) {
	return decodeResourceConfig(raw, inherited, field, "", "harness_supplement", "select_approved_skills",
		"use_project_skills", "write_domain_instructions", "write_manual_skills")
}

func resourceDelegationValue(delegation *agentresources.Delegation) agentresources.Delegation {
	if delegation == nil {
		return agentresources.Delegation{}
	}
	return *delegation
}

func (s *WorkspaceAgentAssignment) allowsDomainInstructions() bool {
	return s.AllowProjectCustomization && resourceDelegationValue(s.ResourceDelegation).WriteDomainInstructions
}

func (s *WorkspaceAgentAssignment) clearRevokedCustomization(previous *agentresources.Delegation) {
	if !s.AllowProjectCustomization {
		s.Customization = AgentCustomization{}
		if s.ResourceDelegation != nil {
			s.ResourceDelegation = &agentresources.Delegation{}
		}
		return
	}
	if previous == nil {
		return
	}
	next := resourceDelegationValue(s.ResourceDelegation)
	if previous.WriteDomainInstructions && !next.WriteDomainInstructions {
		s.Customization.DomainInstructions = ""
	}
	if s.Customization.Resources == nil {
		return
	}
	resources := *s.Customization.Resources
	if previous.HarnessSupplement && !next.HarnessSupplement {
		resources.HarnessRefs = []agentresources.Ref{}
		resources.ManualHarness = ""
	}
	if previous.SelectApprovedSkills && !next.SelectApprovedSkills {
		resources.PlatformSkillRefs = nil
	}
	if previous.UseProjectSkills && !next.UseProjectSkills {
		resources.ProjectSkillRefs = []agentresources.Ref{}
	}
	if previous.WriteManualSkills && !next.WriteManualSkills {
		resources.ManualSkills = []agentresources.ManualSkill{}
	}
	s.Customization.Resources = &resources
}

func putWorkspaceAgent(op *operation) (reply, error) {
	p, err := op.managedAgentProject()
	if err != nil {
		return reply{}, err
	}
	a, err := op.managedCompanyAgent()
	if err != nil {
		return reply{}, err
	}
	if err := op.requireDirectReleaseWrite(ReleaseTarget{Scope: Scope{WorkspaceID: p.WorkspaceID, ProjectID: p.ID}, AgentID: a.ID}); err != nil {
		return reply{}, err
	}
	if a.Kind == "remote" {
		return putRemoteAssignment(op, p, a)
	}
	var body struct {
		AllowProjectCustomization *bool           `json:"allow_project_customization"`
		ResourceDelegation        json.RawMessage `json:"agent_resource_delegation"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.AllowProjectCustomization == nil {
		return reply{}, invalid("allow_project_customization is required")
	}
	previous, err := op.workspaceAgent(p.ID, p.WorkspaceID, a.ID)
	var before *WorkspaceAgentAssignment
	s := WorkspaceAgentAssignment{ProjectID: p.ID, WorkspaceID: p.WorkspaceID, AgentID: a.ID, ProviderModelRef: a.providerModel(), Agent: a}
	switch err {
	case nil:
		before, s = &previous, previous
	case errNotFound:
	default:
		return reply{}, err
	}
	s.AllowProjectCustomization = *body.AllowProjectCustomization
	if !s.AllowProjectCustomization && body.ResourceDelegation == nil &&
		(s.Customization.Resources != nil || resourceDelegationValue(s.ResourceDelegation) != (agentresources.Delegation{})) {
		return reply{}, &apiError{http.StatusConflict, "version_conflict", "Provide agent_resource_delegation to revoke resource customization"}
	}
	s.ResourceDelegation, err = decodeResourceDelegation(body.ResourceDelegation, previous.ResourceDelegation, "/agent_resource_delegation")
	if err != nil {
		return reply{}, err
	}
	s.clearRevokedCustomization(previous.ResourceDelegation)
	if err := op.validateAssignmentResources(before, &s); err != nil {
		return reply{}, err
	}
	if err := op.saveWorkspaceAgent(s); err != nil {
		return reply{}, err
	}
	s, err = op.workspaceAgent(p.ID, p.WorkspaceID, a.ID)
	return respond(http.StatusOK, s), err
}

func customizeWorkspaceAgent(op *operation) (reply, error) {
	s, err := op.managedWorkspaceAgent()
	if err != nil {
		return reply{}, err
	}
	if !s.AllowProjectCustomization {
		return reply{}, errForbidden
	}
	if err := op.requireDirectReleaseWrite(s.releaseTarget()); err != nil {
		return reply{}, err
	}
	before := s
	var body struct {
		DomainInstructions *string         `json:"domain_instructions"`
		Skills             json.RawMessage `json:"skills"`
		Resources          json.RawMessage `json:"agent_resources"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.DomainInstructions != nil {
		if !s.allowsDomainInstructions() {
			return reply{}, referenceProblem(errPolicy, "/domain_instructions")
		}
		s.Customization.DomainInstructions = *body.DomainInstructions
	}
	if body.Skills != nil {
		var selected []string
		if err := json.Unmarshal(body.Skills, &selected); err != nil {
			return reply{}, invalid("Invalid skill selection")
		}
		s.Customization.Skills = selected
	}
	s.Customization.Resources, err = decodeAssignmentResources(body.Resources, before.Customization.Resources, "/agent_resources")
	if err != nil {
		return reply{}, err
	}
	if err := s.Customization.normalize(); err != nil {
		return reply{}, err
	}
	if !subset(s.Customization.Skills, s.Agent.Skills) {
		return reply{}, errPolicy
	}
	if err := op.validateAssignmentResources(&before, &s); err != nil {
		return reply{}, err
	}
	if err := op.saveWorkspaceAgent(s); err != nil {
		return reply{}, err
	}
	s, err = op.workspaceAgent(s.ProjectID, s.WorkspaceID, s.AgentID)
	return respond(http.StatusOK, s), err
}

func (op *operation) saveWorkspaceAgent(s WorkspaceAgentAssignment) error {
	if err := op.requireAgentModel(s.WorkspaceID, s.Agent); err != nil {
		return err
	}
	// Managed assignments derive their initial grant from the authorized
	// provider. Never override a workspace's explicit suspension.
	if _, err := op.exec(`INSERT INTO gateway_agent_grants (workspace_id,agent_id,enabled,revision,reason)
		VALUES ($1,$2,true,1,'managed_provider') ON CONFLICT DO NOTHING`, s.WorkspaceID, s.AgentID); err != nil {
		return err
	}
	var enabled bool
	if err := op.row(`SELECT enabled FROM gateway_agent_grants WHERE workspace_id=$1 AND agent_id=$2 FOR SHARE`,
		s.WorkspaceID, s.AgentID).Scan(&enabled); err != nil {
		return err
	}
	if !enabled {
		return errPolicy
	}
	_, err := op.exec(`INSERT INTO gateway_project_agents
		(workspace_id,project_id,agent_id,provider_id,model_id,allow_project_customization,domain_instructions,
		 skills,agent_resources,agent_resource_delegation,company_revision)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) ON CONFLICT (workspace_id,project_id,agent_id) DO UPDATE SET
		provider_id=excluded.provider_id,model_id=excluded.model_id,company_revision=excluded.company_revision,
		allow_project_customization=excluded.allow_project_customization,domain_instructions=excluded.domain_instructions,
		skills=excluded.skills,agent_resources=excluded.agent_resources,agent_resource_delegation=excluded.agent_resource_delegation`,
		s.WorkspaceID, s.ProjectID, s.AgentID, s.ProviderID, s.ModelID,
		s.AllowProjectCustomization, s.Customization.DomainInstructions, pq.Array(s.Customization.Skills),
		agentResourceColumn[agentresources.Customization]{&s.Customization.Resources},
		agentResourceColumn[agentresources.Delegation]{&s.ResourceDelegation}, s.Agent.Revision)
	return err
}

func (c *AgentCustomization) normalize() error {
	if !validAgentInstructions(c.DomainInstructions) {
		return invalid("Invalid domain_instructions")
	}
	if c.Skills == nil {
		return nil
	}
	var err error
	c.Skills, err = ids(c.Skills)
	return err
}

func (s WorkspaceAgentAssignment) releaseTarget() ReleaseTarget {
	return ReleaseTarget{Scope: Scope{WorkspaceID: s.WorkspaceID, ProjectID: s.ProjectID}, AgentID: s.AgentID}
}

func revokeWorkspaceAgent(op *operation) (reply, error) {
	s, err := op.managedWorkspaceAgent()
	if err != nil {
		return reply{}, err
	}
	target := s.releaseTarget()
	if err := op.requireDirectReleaseWrite(target); err != nil {
		return reply{}, err
	}
	if err := op.validateAssignmentResources(&s, nil); err != nil {
		return reply{}, err
	}
	return respond(http.StatusNoContent, nil), op.removeWorkspaceAgent(target)
}

func (op *operation) removeWorkspaceAgent(target ReleaseTarget) error {
	_, err := op.exec(`DELETE FROM gateway_project_agents WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3`,
		target.WorkspaceID, target.ProjectID, target.AgentID)
	return err
}

func (a CompanyAgent) allowedBy(policy Policy) bool {
	return slices.Contains(policy.Capabilities, a.Capability) && subset(a.Tools, policy.Tools) &&
		slices.Contains(policy.ModelIDs, a.ModelID)
}

func (a CompanyAgent) modelReady(model schedulingModel) bool {
	return model.readyOn(a.ModelRoute)
}

func (op *operation) requireAgentModel(workspaceID string, agent CompanyAgent) error {
	_, err := op.readyProviderModel(workspaceID, agent.providerModel(), agent.ModelRoute)
	return err
}

func (op *operation) projectSchedulingModels(p Project) (map[ProviderModelRef]schedulingModel, error) {
	models := make(map[ProviderModelRef]schedulingModel)
	if len(p.Policy.ModelIDs) == 0 {
		return models, nil
	}
	available, err := op.selectableProviderModels(p.WorkspaceID, p.Policy.ModelIDs)
	if err != nil {
		return nil, err
	}
	for _, model := range available {
		models[model.ref()] = model
	}
	return models, nil
}

// authorizedCompanyAgent keeps the current scope and Agent policy checks on
// both first submissions and idempotent replays.
func (op *operation) authorizedCompanyAgent(p Project, workspaceID, agentID string) (WorkspaceAgentAssignment, error) {
	if workspaceID != p.WorkspaceID {
		return WorkspaceAgentAssignment{}, errNotFound
	}
	if !validID(agentID) {
		return WorkspaceAgentAssignment{}, invalid("Invalid agent_id")
	}
	s, err := op.workspaceAgent(p.ID, workspaceID, agentID)
	if err != nil {
		return WorkspaceAgentAssignment{}, err
	}
	a := s.Agent
	if !s.grantEnabled || !a.Enabled {
		return WorkspaceAgentAssignment{}, errNotFound
	}
	if !a.allowedBy(p.Policy) {
		return WorkspaceAgentAssignment{}, errPolicy
	}
	if err := op.requireAgentModel(p.WorkspaceID, a); err != nil {
		return WorkspaceAgentAssignment{}, err
	}
	return s, nil
}

func (op *operation) snapshotCompanyAgent(p Project, s WorkspaceAgentAssignment) (CompanyAgentSnapshot, error) {
	return op.snapshotCompanyAgentUnderParent(p, s, nil)
}

func (op *operation) snapshotCompanyAgentUnderParent(p Project, s WorkspaceAgentAssignment, parent *CompanyAgentSnapshot) (CompanyAgentSnapshot, error) {
	policy, err := op.loadResourcePolicyResolution(s.releaseTarget().Scope, s.Agent)
	if err != nil {
		return CompanyAgentSnapshot{}, err
	}
	resolved, err := op.resolveResourceConfiguration(p, s, policy, parent)
	if err != nil {
		return CompanyAgentSnapshot{}, err
	}
	snapshot := s.snapshot(p.PolicyVersion)
	snapshot.Resources, snapshot.ResourcePolicy, snapshot.Tools = resolved.manifest, resolved.policy, resolved.tools
	return snapshot, nil
}

func (op *operation) resolveCompanyAgent(p Project, workspaceID, agentID string) (CompanyAgentSnapshot, error) {
	s, err := op.authorizedCompanyAgent(p, workspaceID, agentID)
	if err != nil {
		return CompanyAgentSnapshot{}, err
	}
	return op.snapshotCompanyAgent(p, s)
}

func (s WorkspaceAgentAssignment) snapshot(policyVersion int64) CompanyAgentSnapshot {
	a := s.Agent
	snapshot := CompanyAgentSnapshot{
		AgentID: a.ID, Capability: a.Capability, ProviderID: a.ProviderID, ModelID: a.ModelID, ModelRoute: a.ModelRoute,
		AgentRevision: a.Revision, AssignmentRevision: s.Revision, PolicyVersion: policyVersion,
		ModelRequests: a.ModelRequests, Tools: a.Tools, Harness: a.Harness, Skills: a.Skills, Pricing: a.Pricing,
	}
	if s.allowsDomainInstructions() {
		snapshot.DomainInstructions = s.Customization.DomainInstructions
	}
	if s.AllowProjectCustomization && s.Customization.Skills != nil {
		snapshot.Skills = s.Customization.Skills
	}
	return snapshot
}

// listCompanyAgents uses the project and workspace authorized by op.workspace.
func (op *operation) listCompanyAgents(p Project, workspaceID string) ([]CompanyAgentSummary, error) {
	if workspaceID != p.WorkspaceID {
		return nil, errNotFound
	}
	assignments, err := op.workspaceAgents(p.ID, workspaceID)
	if err != nil {
		return nil, err
	}
	agents := []CompanyAgentSummary{}
	if len(assignments) == 0 {
		return agents, nil
	}
	models, err := op.projectSchedulingModels(p)
	if err != nil {
		return nil, err
	}
	for _, s := range assignments {
		a := s.Agent
		if s.grantEnabled && a.Enabled && a.allowedBy(p.Policy) && a.modelReady(models[s.ProviderModelRef]) {
			agents = append(agents, CompanyAgentSummary{ID: a.ID, Name: a.Name})
		}
	}
	return agents, nil
}
