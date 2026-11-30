package gateway

import (
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/lib/pq"
)

type AgentPricing struct {
	Kind        string `json:"kind"`
	AmountMinor int64  `json:"amount_minor"`
	Currency    string `json:"currency"`
}

type CompanyAgent struct {
	ID                 string          `json:"id"`
	Revision           int64           `json:"revision,omitempty"`
	LifecycleSupported bool            `json:"lifecycle_supported,omitempty"`
	Lifecycle          *AgentLifecycle `json:"lifecycle,omitempty"`
	companyAgentConfig
}

type companyAgentConfig struct {
	Name          string       `json:"name"`
	Enabled       bool         `json:"enabled"`
	Capability    string       `json:"capability"`
	ModelID       string       `json:"model_id"`
	ModelRoute    string       `json:"model_route"`
	ModelRequests int64        `json:"model_requests"`
	Tools         []string     `json:"tools"`
	Harness       string       `json:"harness"`
	Skills        []string     `json:"skills"`
	Pricing       AgentPricing `json:"pricing"`
}

type CompanyAgentSummary struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type CompanyAgentSnapshot struct {
	AgentID            string       `json:"agent_id"`
	AgentRevision      int64        `json:"agent_revision,omitempty"`
	AssignmentRevision int64        `json:"assignment_revision,omitempty"`
	PolicyVersion      int64        `json:"policy_version,omitempty"`
	Capability         string       `json:"capability"`
	ModelID            string       `json:"model_id"`
	ModelRoute         string       `json:"model_route"`
	ModelRequests      int64        `json:"model_requests"`
	Tools              []string     `json:"tools"`
	Harness            string       `json:"harness"`
	DomainInstructions string       `json:"domain_instructions"`
	Skills             []string     `json:"skills"`
	Pricing            AgentPricing `json:"pricing"`
}

func (g *Gateway) companyAgentRoutes() {
	g.route("GET /v1/admin/company-agents", RolePlatformAdmin, "", listCompanyAgentCatalog)
	g.route("POST /v1/admin/company-agents", RolePlatformAdmin, "company_agent.create", createCompanyAgent)
	g.route("GET /v1/admin/company-agents/{agent_id}", RolePlatformAdmin, "", getCompanyAgent)
	g.route("PATCH /v1/admin/company-agents/{agent_id}", RolePlatformAdmin, "company_agent.update", updateCompanyAgent)
	g.route("DELETE /v1/admin/company-agents/{agent_id}", RolePlatformAdmin, "company_agent.delete", deleteCompanyAgent)
	g.route("GET /v1/admin/projects/{project_id}/workspaces/{workspace_id}/agents", RoleProjectAdmin, "", listWorkspaceAgents)
	g.route("GET /v1/admin/projects/{project_id}/workspaces/{workspace_id}/agents/{agent_id}", RoleProjectAdmin, "", getWorkspaceAgent)
	g.route("PUT /v1/admin/projects/{project_id}/workspaces/{workspace_id}/agents/{agent_id}", RolePlatformAdmin, "workspace_agent.put", putWorkspaceAgent)
	g.route("PATCH /v1/admin/projects/{project_id}/workspaces/{workspace_id}/agents/{agent_id}", RoleProjectAdmin, "workspace_agent.customize", customizeWorkspaceAgent)
	g.route("DELETE /v1/admin/projects/{project_id}/workspaces/{workspace_id}/agents/{agent_id}", RolePlatformAdmin, "workspace_agent.revoke", revokeWorkspaceAgent)
	g.releaseRoutes()
}

var agentCurrency = regexp.MustCompile(`^[A-Z]{3}$`)

const agentInstructionsLimit = 32768

func validAgentInstructions(text string) bool {
	return len(text) <= agentInstructionsLimit && !strings.ContainsRune(text, 0)
}

func (p AgentPricing) valid() bool {
	switch p.Kind {
	case "free":
		return p.AmountMinor == 0 && p.Currency == ""
	case "fixed":
		return p.AmountMinor > 0 && agentCurrency.MatchString(p.Currency)
	default:
		return false
	}
}

func (a *CompanyAgent) normalize() error {
	if !validID(a.ID) || !validLabel(a.Name, 256) || !validID(a.Capability) || !validAgentInstructions(a.Harness) {
		return invalid("Invalid company agent id, name, capability or harness")
	}
	switch a.ModelRoute {
	case routeGateway, routeNodeDirect:
		if !validID(a.ModelID) || a.ModelRequests <= 0 {
			return invalid("Managed agent routes require a model_id and positive model_requests")
		}
	case routeNone, routeExternal:
		if a.ModelID != "" || a.ModelRequests != 0 {
			return invalid("This agent route requires an empty model_id and zero model_requests")
		}
	default:
		return invalid("Invalid company agent model_route")
	}
	if !a.Pricing.valid() {
		return invalid("Invalid company agent pricing")
	}
	var err error
	if a.Tools, err = ids(a.Tools); err != nil {
		return err
	}
	a.Skills, err = ids(a.Skills)
	return err
}

const companyAgentFields = `a.id,a.name,a.enabled,a.capability,a.model_id,a.model_route,a.model_requests,
	a.tools,a.harness,a.skills,a.pricing_kind,a.price_amount_minor,a.price_currency,
	COALESCE((SELECT max(r.revision) FROM gateway_release_revisions r
		WHERE r.project_id='' AND r.workspace_id='' AND r.agent_id=a.id),0)`

func (a *CompanyAgent) scanFields() []any {
	return []any{&a.ID, &a.Name, &a.Enabled, &a.Capability, &a.ModelID, &a.ModelRoute, &a.ModelRequests,
		pq.Array(&a.Tools), &a.Harness, pq.Array(&a.Skills), &a.Pricing.Kind, &a.Pricing.AmountMinor, &a.Pricing.Currency, &a.Revision}
}

func (a CompanyAgent) values() []any {
	return []any{a.ID, a.Name, a.Enabled, a.Capability, a.ModelID, a.ModelRoute, a.ModelRequests,
		pq.Array(a.Tools), a.Harness, pq.Array(a.Skills), a.Pricing.Kind, a.Pricing.AmountMinor, a.Pricing.Currency}
}

func scanCompanyAgent(row scanner) (CompanyAgent, error) {
	var a CompanyAgent
	err := row.Scan(a.scanFields()...)
	return a, missing(err)
}

func (op *operation) companyAgent(id string) (CompanyAgent, error) {
	return scanCompanyAgent(op.row("SELECT "+companyAgentFields+` FROM gateway_company_agents a
		WHERE a.id=$1 AND a.deleted_at IS NULL`, id))
}

func (op *operation) companyAgentPathID() (string, error) {
	id := op.request.PathValue("agent_id")
	if !validID(id) {
		return "", invalid("Invalid agent_id")
	}
	op.event.AgentID = id
	return id, nil
}

func (op *operation) managedCompanyAgent() (CompanyAgent, error) {
	id, err := op.companyAgentPathID()
	if err != nil {
		return CompanyAgent{}, err
	}
	return op.companyAgent(id)
}

func listCompanyAgentCatalog(op *operation) (reply, error) {
	rows, err := op.rows("SELECT " + companyAgentFields + ` FROM gateway_company_agents a
		WHERE a.deleted_at IS NULL ORDER BY a.id`)
	if err != nil {
		return reply{}, err
	}
	agents, err := collect(rows, scanCompanyAgent)
	return respond(http.StatusOK, map[string][]CompanyAgent{"agents": agents}), err
}

func createCompanyAgent(op *operation) (reply, error) {
	var body struct {
		ID string `json:"id"`
		companyAgentConfig
		Enabled *bool `json:"enabled"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.Enabled == nil {
		return reply{}, invalid("enabled is required")
	}
	a := CompanyAgent{ID: body.ID, companyAgentConfig: body.companyAgentConfig}
	a.Enabled = *body.Enabled
	if err := a.normalize(); err != nil {
		return reply{}, err
	}
	op.event.AgentID = a.ID
	if err := op.requireLegacyReleaseWrite(ReleaseTarget{AgentID: a.ID}); err != nil {
		return reply{}, err
	}
	if err := op.insertCompanyAgent(a); err != nil {
		return reply{}, err
	}
	return respond(http.StatusCreated, a), nil
}

func (op *operation) insertCompanyAgent(a CompanyAgent) error {
	result, err := op.exec(`INSERT INTO gateway_company_agents
		(id,name,enabled,capability,model_id,model_route,model_requests,tools,harness,skills,pricing_kind,price_amount_minor,price_currency)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) ON CONFLICT (id) DO NOTHING`, a.values()...)
	if err != nil {
		return err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return errState
	}
	return nil
}

func getCompanyAgent(op *operation) (reply, error) {
	a, err := op.managedCompanyAgent()
	if err != nil {
		return reply{}, err
	}
	a.LifecycleSupported = true
	if op.canReadAgentLifecycle() {
		revision, err := op.latestReleaseRevision(ReleaseTarget{AgentID: a.ID})
		if err != nil {
			return reply{}, err
		}
		_, a.Lifecycle = projectLifecycleSettings(revision.Settings, true)
	}
	return respond(http.StatusOK, a), nil
}

func updateCompanyAgent(op *operation) (reply, error) {
	a, err := op.managedCompanyAgent()
	if err != nil {
		return reply{}, err
	}
	if err := op.requireLegacyReleaseWrite(ReleaseTarget{AgentID: a.ID}); err != nil {
		return reply{}, err
	}
	previousSkills := slices.Clone(a.Skills)
	body := struct {
		companyAgentConfig
		Pricing *AgentPricing `json:"pricing"`
	}{companyAgentConfig: a.companyAgentConfig}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	a.companyAgentConfig = body.companyAgentConfig
	if body.Pricing != nil {
		a.Pricing = *body.Pricing
	}
	if err := a.normalize(); err != nil {
		return reply{}, err
	}
	if err := op.saveCompanyAgent(a, previousSkills); err != nil {
		return reply{}, err
	}
	a.Revision = 0
	return respond(http.StatusOK, a), nil
}

func (op *operation) saveCompanyAgent(a CompanyAgent, previousSkills []string) error {
	if _, err := op.exec(`UPDATE gateway_company_agents SET
		name=$2,enabled=$3,capability=$4,model_id=$5,model_route=$6,model_requests=$7,tools=$8,harness=$9,
		skills=$10,pricing_kind=$11,price_amount_minor=$12,price_currency=$13,deleted_at=NULL WHERE id=$1`, a.values()...); err != nil {
		return err
	}
	if !subset(previousSkills, a.Skills) {
		// Remove revoked selections so approving a skill again does not restore an override.
		_, err := op.exec(`UPDATE gateway_workspace_agents s
			SET skills=ARRAY(SELECT skill FROM unnest(s.skills) AS selected(skill) WHERE skill=ANY($2))
			WHERE s.agent_id=$1 AND NOT (s.skills <@ $2)`, a.ID, pq.Array(a.Skills))
		return err
	}
	return nil
}

func deleteCompanyAgent(op *operation) (reply, error) {
	a, err := op.managedCompanyAgent()
	if err != nil {
		return reply{}, err
	}
	target := ReleaseTarget{AgentID: a.ID}
	if err := op.requireLegacyReleaseWrite(target); err != nil {
		return reply{}, err
	}
	revision, err := op.latestReleaseRevision(target)
	if err != nil {
		return reply{}, err
	}
	_, lifecycle := projectLifecycleSettings(revision.Settings, true)
	if lifecycle != nil && !lifecycle.empty() {
		return reply{}, errReleaseGoverned
	}
	return respond(http.StatusNoContent, nil), op.removeCompanyAgent(a.ID)
}

func (op *operation) removeCompanyAgent(id string) error {
	if _, err := op.exec(`UPDATE gateway_company_agents SET enabled=false,deleted_at=$2 WHERE id=$1`, id, op.now); err != nil {
		return err
	}
	_, err := op.exec(`DELETE FROM gateway_workspace_agents WHERE agent_id=$1`, id)
	return err
}
