package gateway

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
)

type AgentPricing struct {
	Kind        string `json:"kind"`
	AmountMinor int64  `json:"amount_minor"`
	Currency    string `json:"currency"`
}

type CompanyAgent struct {
	Kind               string          `json:"kind,omitempty"`
	ID                 string          `json:"id"`
	Revision           int64           `json:"revision,omitempty"`
	LifecycleSupported bool            `json:"lifecycle_supported,omitempty"`
	Lifecycle          *AgentLifecycle `json:"lifecycle,omitempty"`
	companyAgentConfig
}

type companyAgentConfig struct {
	Name          string                  `json:"name"`
	Enabled       bool                    `json:"enabled"`
	Capability    string                  `json:"capability"`
	ProviderID    string                  `json:"provider_id"`
	ModelID       string                  `json:"model_id"`
	ModelRoute    string                  `json:"model_route"`
	ModelRequests int64                   `json:"model_requests"`
	Tools         []string                `json:"tools"`
	Harness       string                  `json:"harness"`
	Skills        []string                `json:"skills"`
	Pricing       AgentPricing            `json:"pricing"`
	Resources     *agentresources.Catalog `json:"agent_resources,omitempty"`
}

func (a companyAgentConfig) providerModel() ProviderModelRef {
	return ProviderModelRef{ProviderID: a.ProviderID, ModelID: a.ModelID}
}

type CompanyAgentSummary struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type CompanyAgentSnapshot struct {
	AgentID               string                         `json:"agent_id"`
	AgentRevision         int64                          `json:"agent_revision,omitempty"`
	AssignmentRevision    int64                          `json:"assignment_revision,omitempty"`
	PolicyVersion         int64                          `json:"policy_version,omitempty"`
	Capability            string                         `json:"capability"`
	ProviderID            string                         `json:"provider_id"`
	ModelID               string                         `json:"model_id"`
	ModelRoute            string                         `json:"model_route"`
	ModelRequests         int64                          `json:"model_requests"`
	Tools                 []string                       `json:"tools"`
	Harness               string                         `json:"harness"`
	DomainInstructions    string                         `json:"domain_instructions"`
	Skills                []string                       `json:"skills"`
	Pricing               AgentPricing                   `json:"pricing"`
	Resources             *agentresources.Manifest       `json:"agent_resources,omitempty"`
	ResourcePolicy        *agentresources.PolicySnapshot `json:"agent_resource_policy,omitempty"`
	WorkbenchResourcePins []agentresources.Ref           `json:"workbench_resource_pins,omitempty"`
}

// Raw input distinguishes an omitted extension from JSON null and permits a
// complete replacement without modifying the value retained for validation.
func decodeResourceConfig[T any](raw json.RawMessage, inherited *T, field, nullable string, required ...string) (*T, error) {
	if raw == nil {
		return inherited, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return nil, invalidAgentResourceField(field, "Expected a resource settings object")
	}
	if !utf8.Valid(raw) || !validAgentResourceSurrogates(raw) {
		return nil, invalidAgentResourceField(field, "Expected valid Unicode in resource settings")
	}
	for _, key := range required {
		val, ok := fields[key]
		if !ok || key != nullable && bytes.Equal(val, []byte("null")) {
			return nil, invalidAgentResourceField(field+"/"+key, "Resource setting is required")
		}
	}
	if len(fields) != len(required) {
		return nil, invalidAgentResourceField(field, "Unexpected resource setting")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var config T
	if err := dec.Decode(&config); err != nil {
		return nil, invalidAgentResourceField(field, "Invalid resource settings")
	}
	return &config, nil
}

func decodeCatalogResources(raw json.RawMessage, inherited *agentresources.Catalog, field string) (*agentresources.Catalog, error) {
	c, err := decodeResourceConfig(raw, inherited, field, "", "harness_refs", "allowed_harness_refs",
		"required_skill_refs", "allowed_skill_refs", "default_skill_refs", "manual_skills")
	if err != nil || raw == nil {
		return c, err
	}
	for _, list := range []struct {
		name string
		refs []agentresources.Ref
	}{
		{"harness_refs", c.HarnessRefs}, {"allowed_harness_refs", c.AllowedHarnessRefs}, {"required_skill_refs", c.RequiredSkillRefs},
		{"allowed_skill_refs", c.AllowedSkillRefs}, {"default_skill_refs", c.DefaultSkillRefs},
	} {
		if err := validateResourceRefList(field+"/"+list.name, list.refs); err != nil {
			return nil, err
		}
	}
	return c, validateManualSkillList(field+"/manual_skills", c.ManualSkills)
}

func validateResourceRefList(field string, refs []agentresources.Ref) error {
	if len(refs) > 64 {
		return invalidAgentResourceField(field, "Expected at most 64 resource references")
	}
	for i, ref := range refs {
		if !validID(ref.ResourceID) || ref.Revision <= 0 {
			return invalidAgentResourceField(field+"/"+strconv.Itoa(i), "Expected a valid resource_id and positive revision")
		}
	}
	return nil
}

func validateManualSkillList(field string, skills []agentresources.ManualSkill) error {
	if len(skills) > 64 {
		return invalidAgentResourceField(field, "Expected at most 64 manual skills")
	}
	seen := make(map[string]bool, len(skills))
	for i, skill := range skills {
		path := field + "/" + strconv.Itoa(i)
		if !validID(skill.ID) || seen[skill.ID] {
			return invalidAgentResourceField(path+"/manual_id", "Invalid or repeated manual skill identifier")
		}
		seen[skill.ID] = true
		if !validLabel(skill.Name, 256) {
			return invalidAgentResourceField(path+"/name", "Invalid manual skill name")
		}
		if err := validateAgentResourceText(path+"/text_body", skill.TextBody); err != nil {
			return err
		}
		if skill.RequiredTools == nil || len(skill.RequiredTools) > 64 {
			return invalidAgentResourceField(path+"/required_tools", "Expected an array of at most 64 tool identifiers")
		}
		tools := make(map[string]bool, len(skill.RequiredTools))
		for j, tool := range skill.RequiredTools {
			if !validID(tool) || tools[tool] {
				return invalidAgentResourceField(path+"/required_tools/"+strconv.Itoa(j), "Invalid or repeated tool identifier")
			}
			tools[tool] = true
		}
	}
	return nil
}

// agentResourceColumn carries an absent extension as SQL NULL.
type agentResourceColumn[T any] struct{ target **T }

func (c agentResourceColumn[T]) Scan(src any) error {
	if src == nil {
		*c.target = nil
		return nil
	}
	raw, ok := src.([]byte)
	if !ok {
		return fmt.Errorf("invalid resource settings column type %T", src)
	}
	return json.Unmarshal(raw, c.target)
}

func (c agentResourceColumn[T]) Value() (driver.Value, error) {
	if *c.target == nil {
		return nil, nil
	}
	return json.Marshal(*c.target)
}

func (g *Gateway) companyAgentRoutes() {
	g.route("GET /v1/admin/company-agents", workbenchPlatformPolicyWrite, "", listCompanyAgentCatalog)
	g.route("POST /v1/admin/company-agents", workbenchPlatformPolicyWrite, "company_agent.create", createCompanyAgent)
	g.route("GET /v1/admin/company-agents/{agent_id}", workbenchPlatformPolicyWrite, "", getCompanyAgent)
	g.route("PATCH /v1/admin/company-agents/{agent_id}", workbenchPlatformPolicyWrite, "company_agent.update", updateCompanyAgent)
	g.route("DELETE /v1/admin/company-agents/{agent_id}", workbenchPlatformPolicyWrite, "company_agent.delete", deleteCompanyAgent)
	g.route("GET /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agents", workbenchAgentWrite, "", listWorkspaceAgents)
	g.route("GET /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agents/{agent_id}", workbenchAgentWrite, "", getWorkspaceAgent)
	g.route("PUT /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agents/{agent_id}", workbenchPlatformPolicyWrite, "workspace_agent.put", putWorkspaceAgent)
	g.route("PATCH /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agents/{agent_id}", workbenchAgentWrite, "workspace_agent.customize", customizeWorkspaceAgent)
	g.route("DELETE /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agents/{agent_id}", workbenchPlatformPolicyWrite, "workspace_agent.revoke", revokeWorkspaceAgent)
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
	if !a.providerModel().valid() {
		return invalid("A valid provider_id and model_id are required")
	}
	switch a.ModelRoute {
	case routeGateway, routeNodeDirect:
		if a.ModelRequests <= 0 {
			return invalid("Managed agent routes require positive model_requests")
		}
	case routeExternal:
		if a.ModelRequests != 0 {
			return invalid("External agents require zero model_requests")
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

const companyAgentFields = `a.id,a.name,a.enabled,a.capability,COALESCE(a.provider_id,''),COALESCE(a.model_id,''),COALESCE(a.model_route,''),COALESCE(a.model_requests,0),
	a.tools,COALESCE(a.harness,''),a.skills,a.pricing_kind,a.price_amount_minor,a.price_currency,a.agent_resources,
	COALESCE((SELECT max(r.revision) FROM gateway_release_revisions r
		WHERE r.workspace_id IS NULL AND r.project_id IS NULL AND r.agent_id=a.id),0),a.kind`

func (a *CompanyAgent) scanFields() []any {
	return []any{&a.ID, &a.Name, &a.Enabled, &a.Capability, &a.ProviderID, &a.ModelID, &a.ModelRoute, &a.ModelRequests,
		pq.Array(&a.Tools), &a.Harness, pq.Array(&a.Skills), &a.Pricing.Kind, &a.Pricing.AmountMinor, &a.Pricing.Currency,
		agentResourceColumn[agentresources.Catalog]{&a.Resources}, &a.Revision, &a.Kind}
}

func (a CompanyAgent) values() []any {
	return []any{a.ID, a.Name, a.Enabled, a.Capability, a.ProviderID, a.ModelID, a.ModelRoute, a.ModelRequests,
		pq.Array(a.Tools), a.Harness, pq.Array(a.Skills), a.Pricing.Kind, a.Pricing.AmountMinor, a.Pricing.Currency,
		agentResourceColumn[agentresources.Catalog]{&a.Resources}}
}

func (op *operation) validateCompanyAgentModel(a CompanyAgent) error {
	var exists bool
	err := op.row(`SELECT EXISTS (
		SELECT 1 FROM gateway_provider_models m
		JOIN gateway_providers p ON p.id=m.provider_id
		WHERE m.provider_id=$1 AND m.model_id=$2 AND
			CASE WHEN $3='external' THEN p.kind='mcp_manager' AND m.present ELSE $3=ANY(m.routes) END
	)`, a.ProviderID, a.ModelID, a.ModelRoute).Scan(&exists)
	if err == nil && !exists {
		return invalid("The Provider must declare the model for this route. External agents require an MCP Manager Provider")
	}
	return err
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
	if err := op.authorize(op.gate, Scope{}); err != nil {
		return CompanyAgent{}, err
	}
	id, err := op.companyAgentPathID()
	if err != nil {
		return CompanyAgent{}, err
	}
	return op.companyAgent(id)
}

func listCompanyAgentCatalog(op *operation) (reply, error) {
	if err := op.authorize(op.gate, Scope{}); err != nil {
		return reply{}, err
	}
	rows, err := op.rows("SELECT " + companyAgentFields + ` FROM gateway_company_agents a
		WHERE a.deleted_at IS NULL ORDER BY a.id`)
	if err != nil {
		return reply{}, err
	}
	agents, err := collect(rows, scanCompanyAgent)
	items := make([]any, 0, len(agents))
	for _, a := range agents {
		items = append(items, catalogView(a))
	}
	return respond(http.StatusOK, map[string]any{"agents": items}), err
}

func createCompanyAgent(op *operation) (reply, error) {
	if err := op.authorize(op.gate, Scope{}); err != nil {
		return reply{}, err
	}
	var raw json.RawMessage
	if err := decode(op.request, &raw, false); err != nil {
		return reply{}, err
	}
	var header struct {
		Kind string `json:"kind"`
	}
	if json.Unmarshal(raw, &header) != nil {
		return reply{}, invalid("Invalid kind")
	}
	op.request.Body = io.NopCloser(bytes.NewReader(raw))
	switch header.Kind {
	case "remote":
		return createRemoteAgent(op)
	case "", "managed":
	default:
		return reply{}, invalid("Invalid kind")
	}
	var body struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
		companyAgentConfig
		Enabled   *bool           `json:"enabled"`
		Resources json.RawMessage `json:"agent_resources"`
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
	if err := op.requireDirectReleaseWrite(ReleaseTarget{AgentID: a.ID}); err != nil {
		return reply{}, err
	}
	var err error
	a.Resources, err = decodeCatalogResources(body.Resources, nil, "/agent_resources")
	if err != nil {
		return reply{}, err
	}
	if err := op.validateCatalogResources(nil, &a); err != nil {
		return reply{}, err
	}
	if err := op.insertCompanyAgent(a); err != nil {
		return reply{}, err
	}
	a, err = op.companyAgent(a.ID)
	return respond(http.StatusCreated, a), err
}

func (op *operation) insertCompanyAgent(a CompanyAgent) error {
	if err := op.validateCompanyAgentModel(a); err != nil {
		return err
	}
	result, err := op.exec(`INSERT INTO gateway_company_agents
		(id,name,enabled,capability,provider_id,model_id,model_route,model_requests,tools,harness,skills,pricing_kind,
		 price_amount_minor,price_currency,agent_resources)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15) ON CONFLICT (id) DO NOTHING`, a.values()...)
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
	if a.Kind == "remote" {
		return op.remoteDetail(a, http.StatusOK)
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
	if err := op.requireDirectReleaseWrite(ReleaseTarget{AgentID: a.ID}); err != nil {
		return reply{}, err
	}
	if a.Kind == "remote" {
		return updateRemoteEnabled(op, a)
	}
	before := a
	body := struct {
		companyAgentConfig
		Pricing   *AgentPricing   `json:"pricing"`
		Resources json.RawMessage `json:"agent_resources"`
	}{companyAgentConfig: before.companyAgentConfig}
	body.Tools, body.Skills = slices.Clone(before.Tools), slices.Clone(before.Skills)
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	a.companyAgentConfig = body.companyAgentConfig
	a.Resources, err = decodeCatalogResources(body.Resources, before.Resources, "/agent_resources")
	if err != nil {
		return reply{}, err
	}
	if body.Pricing != nil {
		a.Pricing = *body.Pricing
	}
	if err := a.normalize(); err != nil {
		return reply{}, err
	}
	if err := op.validateCatalogResources(&before, &a); err != nil {
		return reply{}, err
	}
	if err := op.saveCompanyAgent(a, &before); err != nil {
		return reply{}, err
	}
	a.Revision = 0
	return respond(http.StatusOK, a), nil
}

func (op *operation) saveCompanyAgent(a CompanyAgent, before *CompanyAgent) error {
	modelChanged := before == nil || a.providerModel() != before.providerModel()
	if modelChanged || a.ModelRoute != before.ModelRoute {
		if err := op.validateCompanyAgentModel(a); err != nil {
			return err
		}
		rows, err := op.rows(`SELECT DISTINCT workspace_id FROM gateway_project_agents WHERE agent_id=$1`, a.ID)
		if err != nil {
			return err
		}
		workspaces, err := collect(rows, func(row scanner) (string, error) {
			var id string
			err := row.Scan(&id)
			return id, err
		})
		if err != nil {
			return err
		}
		for _, workspaceID := range workspaces {
			if err := op.requireAgentModel(workspaceID, a); err != nil {
				return err
			}
		}
	}
	if _, err := op.exec(`UPDATE gateway_company_agents SET
		name=$2,enabled=$3,capability=$4,provider_id=$5,model_id=$6,model_route=$7,model_requests=$8,tools=$9,harness=$10,
		skills=$11,pricing_kind=$12,price_amount_minor=$13,price_currency=$14,agent_resources=$15,deleted_at=NULL
		WHERE id=$1`, a.values()...); err != nil {
		return err
	}
	if modelChanged || !subset(before.Skills, a.Skills) {
		// Copy the catalog binding and remove revoked skill selections together.
		_, err := op.exec(`UPDATE gateway_project_agents s
			SET provider_id=$2,model_id=$3,skills=CASE WHEN NOT (s.skills <@ $4) THEN
				ARRAY(SELECT skill FROM unnest(s.skills) AS selected(skill) WHERE skill=ANY($4)) ELSE s.skills END
			WHERE s.agent_id=$1 AND ((s.provider_id,s.model_id) IS DISTINCT FROM ($2,$3) OR NOT (s.skills <@ $4))`,
			a.ID, a.ProviderID, a.ModelID, pq.Array(a.Skills))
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
	if err := op.requireDirectReleaseWrite(target); err != nil {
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
	if err := op.validateCatalogResources(&a, nil); err != nil {
		return reply{}, err
	}
	return respond(http.StatusNoContent, nil), op.removeCompanyAgent(a.ID)
}

func (op *operation) removeCompanyAgent(id string) error {
	if _, err := op.exec(`UPDATE gateway_company_agents SET enabled=false,deleted_at=$2 WHERE id=$1`, id, op.now); err != nil {
		return err
	}
	_, err := op.exec(`DELETE FROM gateway_project_agents WHERE agent_id=$1`, id)
	return err
}
