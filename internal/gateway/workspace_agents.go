package gateway

import (
	"encoding/json"
	"net/http"
	"slices"

	"github.com/lib/pq"
)

type AgentCustomization struct {
	DomainInstructions string   `json:"domain_instructions"`
	Skills             []string `json:"skills"`
}

type WorkspaceAgentAssignment struct {
	ProjectID                 string             `json:"project_id"`
	WorkspaceID               string             `json:"workspace_id"`
	AgentID                   string             `json:"agent_id"`
	AllowProjectCustomization bool               `json:"allow_project_customization"`
	Customization             AgentCustomization `json:"customization"`
	Agent                     CompanyAgent       `json:"agent"`
}

const workspaceAgentSelect = `SELECT s.project_id,s.workspace_id,s.agent_id,s.allow_project_customization,
	s.domain_instructions,s.skills,` + companyAgentFields + `
	FROM gateway_workspace_agents s JOIN gateway_company_agents a ON a.id=s.agent_id
	WHERE s.project_id=$1 AND s.workspace_id=$2 AND a.deleted_at IS NULL`

func scanWorkspaceAgent(row scanner) (WorkspaceAgentAssignment, error) {
	var s WorkspaceAgentAssignment
	dest := []any{&s.ProjectID, &s.WorkspaceID, &s.AgentID, &s.AllowProjectCustomization,
		&s.Customization.DomainInstructions, pq.Array(&s.Customization.Skills)}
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

func (op *operation) managedAgentWorkspace() (Workspace, error) {
	p, err := op.managedProject()
	if err != nil {
		return Workspace{}, err
	}
	id := op.request.PathValue("workspace_id")
	if !validID(id) {
		return Workspace{}, invalid("Invalid workspace_id")
	}
	w, err := scanWorkspace(op.row(`SELECT id,project_id,name,enabled FROM gateway_workspaces
		WHERE project_id=$1 AND id=$2`, p.ID, id))
	if err == nil {
		op.event.WorkspaceID = w.ID
	}
	return w, err
}

func (op *operation) managedWorkspaceAgent() (WorkspaceAgentAssignment, error) {
	w, err := op.managedAgentWorkspace()
	if err != nil {
		return WorkspaceAgentAssignment{}, err
	}
	id, err := op.companyAgentPathID()
	if err != nil {
		return WorkspaceAgentAssignment{}, err
	}
	return op.workspaceAgent(w.ProjectID, w.ID, id)
}

func listWorkspaceAgents(op *operation) (reply, error) {
	w, err := op.managedAgentWorkspace()
	if err != nil {
		return reply{}, err
	}
	assignments, err := op.workspaceAgents(w.ProjectID, w.ID)
	return respond(http.StatusOK, map[string][]WorkspaceAgentAssignment{"assignments": assignments}), err
}

func getWorkspaceAgent(op *operation) (reply, error) {
	s, err := op.managedWorkspaceAgent()
	return respond(http.StatusOK, s), err
}

func putWorkspaceAgent(op *operation) (reply, error) {
	w, err := op.managedAgentWorkspace()
	if err != nil {
		return reply{}, err
	}
	a, err := op.managedCompanyAgent()
	if err != nil {
		return reply{}, err
	}
	var body struct {
		AllowProjectCustomization *bool `json:"allow_project_customization"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.AllowProjectCustomization == nil {
		return reply{}, invalid("allow_project_customization is required")
	}
	if _, err := op.exec(`INSERT INTO gateway_workspace_agents AS s
		(project_id,workspace_id,agent_id,allow_project_customization) VALUES ($1,$2,$3,$4)
		ON CONFLICT (project_id,workspace_id,agent_id) DO UPDATE SET
		allow_project_customization=excluded.allow_project_customization,
		domain_instructions=CASE WHEN excluded.allow_project_customization THEN s.domain_instructions ELSE '' END,
		skills=CASE WHEN excluded.allow_project_customization THEN s.skills END`,
		w.ProjectID, w.ID, a.ID, *body.AllowProjectCustomization); err != nil {
		return reply{}, err
	}
	s, err := op.workspaceAgent(w.ProjectID, w.ID, a.ID)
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
	var body struct {
		DomainInstructions *string         `json:"domain_instructions"`
		Skills             json.RawMessage `json:"skills"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.DomainInstructions != nil {
		if !validAgentInstructions(*body.DomainInstructions) {
			return reply{}, invalid("Invalid domain_instructions")
		}
		s.Customization.DomainInstructions = *body.DomainInstructions
	}
	if body.Skills != nil {
		var selected []string
		if err := json.Unmarshal(body.Skills, &selected); err != nil {
			return reply{}, invalid("Invalid skill selection")
		}
		if selected != nil {
			selected, err = ids(selected)
			if err != nil {
				return reply{}, err
			}
			if !subset(selected, s.Agent.Skills) {
				return reply{}, errPolicy
			}
		}
		s.Customization.Skills = selected
	}
	_, err = op.exec(`UPDATE gateway_workspace_agents SET domain_instructions=$4,skills=$5
		WHERE project_id=$1 AND workspace_id=$2 AND agent_id=$3`, s.ProjectID, s.WorkspaceID, s.AgentID,
		s.Customization.DomainInstructions, pq.Array(s.Customization.Skills))
	return respond(http.StatusOK, s), err
}

func revokeWorkspaceAgent(op *operation) (reply, error) {
	s, err := op.managedWorkspaceAgent()
	if err != nil {
		return reply{}, err
	}
	_, err = op.exec(`DELETE FROM gateway_workspace_agents WHERE project_id=$1 AND workspace_id=$2 AND agent_id=$3`,
		s.ProjectID, s.WorkspaceID, s.AgentID)
	return respond(http.StatusNoContent, nil), err
}

func (a CompanyAgent) allowedBy(policy Policy) bool {
	return slices.Contains(policy.Capabilities, a.Capability) && subset(a.Tools, policy.Tools) &&
		(a.ModelID == "" || slices.Contains(policy.ModelIDs, a.ModelID))
}

func (a CompanyAgent) modelReady(models map[string]schedulingModel) bool {
	return a.ModelID == "" || models[a.ModelID].readyOn(a.ModelRoute)
}

// resolveCompanyAgent uses the project and workspace authorized by op.workspace.
func (op *operation) resolveCompanyAgent(p Project, workspaceID, agentID string) (CompanyAgentSnapshot, error) {
	if !validID(agentID) {
		return CompanyAgentSnapshot{}, invalid("Invalid agent_id")
	}
	s, err := op.workspaceAgent(p.ID, workspaceID, agentID)
	if err != nil {
		return CompanyAgentSnapshot{}, err
	}
	a := s.Agent
	if !a.Enabled {
		return CompanyAgentSnapshot{}, errNotFound
	}
	if !a.allowedBy(p.Policy) {
		return CompanyAgentSnapshot{}, errPolicy
	}
	if a.ModelID != "" {
		models, err := op.schedulingModels(p)
		if err != nil {
			return CompanyAgentSnapshot{}, err
		}
		if !a.modelReady(models) {
			return CompanyAgentSnapshot{}, errPolicy
		}
	}
	snapshot := CompanyAgentSnapshot{
		AgentID: a.ID, Capability: a.Capability, ModelID: a.ModelID, ModelRoute: a.ModelRoute,
		ModelRequests: a.ModelRequests, Tools: a.Tools, Harness: a.Harness, Skills: a.Skills, Pricing: a.Pricing,
	}
	if s.AllowProjectCustomization {
		snapshot.DomainInstructions = s.Customization.DomainInstructions
		if s.Customization.Skills != nil {
			snapshot.Skills = s.Customization.Skills
		}
	}
	return snapshot, nil
}

// listCompanyAgents uses the project and workspace authorized by op.workspace.
func (op *operation) listCompanyAgents(p Project, workspaceID string) ([]CompanyAgentSummary, error) {
	assignments, err := op.workspaceAgents(p.ID, workspaceID)
	if err != nil {
		return nil, err
	}
	agents := []CompanyAgentSummary{}
	if len(assignments) == 0 {
		return agents, nil
	}
	models, err := op.schedulingModels(p)
	if err != nil {
		return nil, err
	}
	for _, s := range assignments {
		a := s.Agent
		if a.Enabled && a.allowedBy(p.Policy) && a.modelReady(models) {
			agents = append(agents, CompanyAgentSummary{ID: a.ID, Name: a.Name})
		}
	}
	return agents, nil
}
