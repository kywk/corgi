package gateway

import (
	"encoding/json"
	"time"
)

type Policy struct {
	Capabilities       []string `json:"capabilities"`
	Tools              []string `json:"tools"`
	ResourcePools      []string `json:"resource_pools"`
	ModelIDs           []string `json:"model_ids"`
	MaxConcurrency     int      `json:"max_concurrency"`
	ModelRequestBudget int64    `json:"model_request_budget"`
	RateLimitRPS       *int64   `json:"rate_limit_rps,omitempty"`
}

type Project struct {
	Slug                  *string   `json:"slug"`
	Revision              int64     `json:"revision"`
	WorkspaceID           string    `json:"workspace_id"`
	ID                    string    `json:"id"`
	Name                  string    `json:"name"`
	Background            string    `json:"background"`
	PolicyVersion         int64     `json:"policy_version"`
	Limits                Policy    `json:"limits"`
	Policy                Policy    `json:"policy"`
	ModelRequestsUsed     int64     `json:"model_requests_used"`
	ModelRequestsReserved int64     `json:"model_requests_reserved"`
	CreatedAt             time.Time `json:"created_at"`
	projectStatusFields
}

type Workspace struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	Name      string `json:"name"`
	Enabled   bool   `json:"enabled"`
}

func (g *Gateway) projectRoutes() {
	g.scopeRoutes()
	const project = "/v1/admin/workspaces/{workspace_id}/projects/{project_id}"
	g.route("GET "+project+"/availability", availabilityRead, "", projectAvailability)
	g.route("PUT "+project+"/availability", workbenchProjectWrite, "project.availability.update", projectAvailability)
	g.route("PUT "+project+"/status", workbenchProjectWrite, "project.status.update", setProjectStatus)
	g.route("PUT "+project+"/policy", workbenchProjectWrite, "policy.update", updatePolicy)
	g.route("GET "+project+"/consumers", workbenchKeyIssue, "", getConsumers)
	g.route("GET "+project+"/consumers/{consumer_id}", workbenchKeyIssue, "", getConsumers)
	g.route("PUT "+project+"/consumers/{consumer_id}", workbenchKeyIssue, "consumer.update", putConsumer)
	g.workspaceKeyRoutes()
	g.accessClientRoutes()
	g.route("GET /v1/admin/audit", workbenchAuditRead, "", listAudit)
	g.governanceSettingsRoutes()
}

func normalizePolicy(p *Policy) error {
	if p.MaxConcurrency < 0 || p.ModelRequestBudget < 0 || projectRateLimit(*p) < 0 {
		return invalid("Policy quotas must be non-negative")
	}
	for _, values := range []*[]string{&p.Capabilities, &p.Tools, &p.ResourcePools, &p.ModelIDs} {
		normalized, err := ids(*values)
		if err != nil {
			return err
		}
		*values = normalized
	}
	return nil
}

func (p Policy) within(ceiling Policy) bool {
	return subset(p.Capabilities, ceiling.Capabilities) &&
		subset(p.Tools, ceiling.Tools) && subset(p.ResourcePools, ceiling.ResourcePools) &&
		subset(p.ModelIDs, ceiling.ModelIDs) && p.MaxConcurrency <= ceiling.MaxConcurrency &&
		p.ModelRequestBudget <= ceiling.ModelRequestBudget
}

func updatePolicy(op *operation) (reply, error) {
	p, err := op.pathProject(workbenchProjectWrite)
	if err != nil {
		return reply{}, err
	}
	if err := op.checkProjectManagement(p); err != nil {
		return reply{}, err
	}
	var body struct {
		ExpectedVersion int64   `json:"expected_version"`
		Policy          *Policy `json:"policy"`
		Limits          *Policy `json:"limits"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.ExpectedVersion <= 0 || body.Policy == nil {
		return reply{}, invalid("expected_version and policy are required")
	}
	if body.Policy.RateLimitRPS != nil {
		return reply{}, invalid("rate_limit_rps belongs to Project limits")
	}
	if body.ExpectedVersion != p.PolicyVersion {
		return reply{}, errVersion
	}
	if body.Limits != nil {
		if err := op.authorizeScope(workbenchPlatformPolicyWrite, p.WorkspaceID, p.ID); err != nil {
			return reply{}, err
		}
		if body.Limits.RateLimitRPS == nil {
			body.Limits.RateLimitRPS = p.Limits.RateLimitRPS
		}
		p.Limits = *body.Limits
	}
	p.Policy = *body.Policy
	if err := normalizePolicy(&p.Policy); err != nil {
		return reply{}, err
	}
	if err := normalizePolicy(&p.Limits); err != nil {
		return reply{}, err
	}
	if !p.Policy.within(p.Limits) {
		return reply{}, errPolicy
	}
	p.PolicyVersion++
	limits, _ := json.Marshal(p.Limits)
	policy, _ := json.Marshal(p.Policy)
	if _, err := op.exec(`UPDATE gateway_projects SET policy_version=$3,limits=$4,policy=$5,rps_limit=$6 WHERE workspace_id=$1 AND id=$2`,
		p.WorkspaceID, p.ID, p.PolicyVersion, limits, policy, projectRateLimit(p.Limits)); err != nil {
		return reply{}, err
	}
	op.event.PolicyVersion = p.PolicyVersion
	if err := op.recordPolicy(p); err != nil {
		return reply{}, err
	}
	return respond(200, p), op.expire()
}

// workspace verifies the caller's Workspace and loads the Project fixed by its identity.
func (op *operation) workspace(id string, _ bool) (Project, error) {
	if op.actor.WorkspaceID != id {
		return Project{}, errNotFound
	}
	p, err := op.project(op.actor.WorkspaceID, op.actor.ProjectID)
	if err != nil {
		return p, err
	}
	op.event.WorkspaceID, op.event.ProjectID, op.event.PolicyVersion = p.WorkspaceID, p.ID, p.PolicyVersion
	return p, nil
}

func nilID(id string) any {
	if id == "" {
		return nil
	}
	return id
}
