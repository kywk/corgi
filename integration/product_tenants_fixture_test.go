package integration

import (
	_ "embed"
	"encoding/json"
	"slices"
	"testing"

	"github.com/whippet/corgi"
)

//go:embed testdata/product-tenants.json
var productTenantsJSON []byte

type ptFixture struct {
	Workspace     string            `json:"workspace_id"`
	Ungranted     string            `json:"ungranted_workspace_id"`
	User          string            `json:"user_id"`
	Tool          string            `json:"tool_id"`
	BaselineSkill string            `json:"baseline_skill_id"`
	Skills        map[string]string `json:"skills"`
	SharedSample  string            `json:"shared_sample_id"`
	Samples       map[string]struct {
		Projects []string `json:"allowed_projects"`
		Text     string   `json:"text"`
	} `json:"samples"`
	Upgrade struct {
		Project string `json:"project_id"`
		Skill   string `json:"skill_id"`
	} `json:"upgrade"`
	Tenants []ptTenantConfig `json:"tenants"`

	preLineageKeys bool
}

type ptTenantConfig struct {
	Product     string `json:"product"`
	Project     string `json:"project_id"`
	Agent       string `json:"agent_id"`
	AgentName   string `json:"agent_name"`
	Capability  string `json:"capability"`
	Model       string `json:"model_id"`
	ModelBudget int64  `json:"model_request_budget"`
	Pool        string `json:"pool_id"`
	Private     string `json:"private_sample_id"`
}

func loadPTFixture(t *testing.T) ptFixture {
	t.Helper()
	var f ptFixture
	if err := json.Unmarshal(productTenantsJSON, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

// The fixture retrieval backend accepts scope from the consumed grant and
// looks up the exact Skill ID delivered in the assignment.
func (f ptFixture) retrieve(grant gateway.ToolGrant, skillID, sampleID string) (string, bool) {
	sample := f.Samples[sampleID]
	format := f.Skills[skillID]
	if format == "" || sample.Text == "" || grant.WorkspaceID != f.Workspace || grant.UserID != f.User ||
		grant.ToolID != f.Tool || !slices.Contains(sample.Projects, grant.ProjectID) {
		return "", false
	}
	return format + ": " + sample.Text, true
}

func TestPTFixture(t *testing.T) {
	f := loadPTFixture(t)
	remaining := map[string]bool{"Bloodhound": true, "Charlotte": true, "LADDI": true}
	expect(t, "tenant count", len(f.Tenants), len(remaining))
	if f.Workspace == "" || f.Ungranted == "" || f.Workspace == f.Ungranted || f.User == "" || f.Tool == "" {
		t.Fatal("acceptance needs a user, a read tool and two distinct workspaces")
	}
	if f.Skills[f.BaselineSkill] == "" || f.Skills[f.Upgrade.Skill] == "" || f.Skills[f.BaselineSkill] == f.Skills[f.Upgrade.Skill] {
		t.Fatal("baseline and upgrade must resolve to distinct immutable Skill versions")
	}
	projects := make(map[string]bool)
	agents := make(map[string]bool)
	models := make(map[string]bool)
	pools := make(map[string]bool)
	for _, tenant := range f.Tenants {
		if !remaining[tenant.Product] || tenant.Project == "" || projects[tenant.Project] || tenant.Agent == "" || agents[tenant.Agent] {
			t.Fatalf("duplicate or missing tenant, Project or Agent for %s", tenant.Product)
		}
		delete(remaining, tenant.Product)
		projects[tenant.Project], agents[tenant.Agent] = true, true
		if tenant.AgentName == "" || tenant.Capability == "" || tenant.Model == "" || tenant.Pool == "" || tenant.ModelBudget < 1 {
			t.Fatalf("incomplete policy or model configuration for %s", tenant.Product)
		}
		if models[tenant.Model] || pools[tenant.Pool] {
			t.Fatalf("duplicate model or resource pool for %s", tenant.Product)
		}
		models[tenant.Model], pools[tenant.Pool] = true, true
		grant := gateway.ToolGrant{ProjectID: tenant.Project, WorkspaceID: f.Workspace, UserID: f.User, ToolID: f.Tool}
		_, allowed := f.retrieve(grant, f.BaselineSkill, f.SharedSample)
		expect(t, tenant.Product+" shared sample", allowed, true)
		for _, sampleOwner := range f.Tenants {
			_, allowed := f.retrieve(grant, f.BaselineSkill, sampleOwner.Private)
			expect(t, tenant.Product+" private sample "+sampleOwner.Product, allowed, tenant.Product == sampleOwner.Product)
		}
		grant.ToolID = "pt.samples.write"
		_, allowed = f.retrieve(grant, f.BaselineSkill, f.SharedSample)
		expect(t, tenant.Product+" unapproved operation", allowed, false)
	}
	expect(t, "upgrade Project is provisioned", projects[f.Upgrade.Project], true)
}

type ptTenant struct {
	ptTenantConfig
	consumer api
	worker   api
	keyID    string
	lineage  string
}

func (p ptTenant) projectPath() string { return "/v1/admin/projects/" + p.Project }
func (p ptTenant) workerID() string    { return p.Project + "-worker" }
func (p ptTenant) nodePath() string    { return "/v1/nodes/" + p.workerID() }
func (p ptTenant) assignmentPath(workspaceID string) string {
	return p.projectPath() + "/workspaces/" + workspaceID + "/agents/" + p.Agent
}

func (p *ptTenant) issueKey(t *testing.T, admin api, f ptFixture) {
	t.Helper()
	issued := readJSON[struct {
		Key   gateway.ProjectKey `json:"key"`
		Token string             `json:"token"`
	}](t, admin.want(t, 201, "POST", p.projectPath()+"/keys", object{
		"name": "pt-fixture-consumer", "workspace_ids": []string{f.Workspace},
	}))
	wantLineage := issued.Key.ID
	if f.preLineageKeys {
		wantLineage = ""
	}
	if issued.Token == "" || issued.Key.ID == "" || issued.Key.LineageID != wantLineage ||
		issued.Key.ProjectID != p.Project || issued.Key.Purpose != "consumer" ||
		!slices.Equal(issued.Key.WorkspaceIDs, []string{f.Workspace}) {
		t.Fatal("issued consumer key has the wrong Project or Workspace scope")
	}
	p.consumer, p.keyID = api{client: admin.client, base: admin.base, token: issued.Token, user: f.User}, issued.Key.ID
	p.lineage = issued.Key.LineageID
}

func (p ptTenant) rotateKey(t *testing.T, admin api) ptTenant {
	t.Helper()
	admin.want(t, 200, "PATCH", p.projectPath()+"/keys/"+p.keyID, object{
		"environment": "prod", "owner_actor_id": "oidc:fixture-operator",
		"owning_team": p.Project, "description": "Consumer lineage acceptance",
	})
	rotated := readJSON[struct {
		Key   gateway.ProjectKey `json:"key"`
		Token string             `json:"token"`
	}](t, admin.want(t, 201, "POST", p.projectPath()+"/keys/"+p.keyID+"/rotate", nil))
	if rotated.Key.ID == p.keyID || rotated.Key.LineageID != p.lineage || rotated.Token == "" {
		t.Fatal("rotation did not issue a successor in the original lineage")
	}
	p.consumer.token, p.keyID = rotated.Token, rotated.Key.ID
	return p
}

func (f ptFixture) provision(t *testing.T, h harness, config ptTenantConfig, pricing gateway.AgentPricing) ptTenant {
	t.Helper()
	p := ptTenant{ptTenantConfig: config}
	policy := gateway.Policy{
		WorkspaceIDs: []string{f.Workspace, f.Ungranted}, Capabilities: []string{p.Capability}, Tools: []string{f.Tool},
		ResourcePools: []string{p.Pool}, ModelIDs: []string{p.Model}, MaxConcurrency: 1, ModelRequestBudget: p.ModelBudget,
	}
	h.admin.want(t, 201, "POST", "/v1/admin/projects", object{
		"id": p.Project, "name": p.Product + " (synthetic)", "policy": policy, "limits": policy,
	})
	for _, ws := range policy.WorkspaceIDs {
		h.admin.want(t, 200, "PUT", p.projectPath()+"/workspaces/"+ws, object{"name": ws, "enabled": true})
	}
	h.admin.want(t, 200, "PUT", "/v1/admin/resource-pools/"+p.Pool, object{"capacity": 1})
	h.admin.want(t, 200, "PUT", p.projectPath()+"/models/"+p.Model, object{
		"name": p.Model, "enabled": true, "routes": []string{"node_direct"},
	})
	skills := []string{f.BaselineSkill}
	if p.Project == f.Upgrade.Project {
		skills = append(skills, f.Upgrade.Skill)
	}
	h.admin.want(t, 201, "POST", companyAgentsPath, object{
		"id": p.Agent, "name": p.AgentName, "enabled": true, "capability": p.Capability, "model_id": p.Model,
		"model_route": "node_direct", "model_requests": 1, "tools": []string{f.Tool}, "skills": skills,
		"harness": "Read synthetic evidence using the assigned Skill.", "pricing": pricing,
	})
	assignmentPath := p.assignmentPath(f.Workspace)
	h.admin.want(t, 200, "PUT", assignmentPath, object{"allow_project_customization": true})
	h.admin.want(t, 200, "PATCH", assignmentPath, object{"skills": []string{f.BaselineSkill}})
	p.issueKey(t, h.admin, f)
	p.worker = api{client: h.admin.client, base: h.admin.base,
		token: h.issueNode(t, p.workerID(), p.Pool, "managed", "node_direct", []string{p.Project}, nil)}
	return p
}
