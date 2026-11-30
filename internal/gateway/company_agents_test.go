package gateway

import (
	"context"
	"net/http/httptest"
	"slices"
	"testing"
)

const companyAgentCatalogPath = "/admin/company-agents"

func testCompanyAgent() CompanyAgent {
	return CompanyAgent{ID: "reviewer", companyAgentConfig: companyAgentConfig{
		Name: "Reviewer", Enabled: true, Capability: "work", ModelID: "assist", ModelRoute: routeNodeDirect,
		ModelRequests: 2, Tools: []string{"records.read"}, Harness: "Use the platform workflow.",
		Skills: []string{"review", "summarize"}, Pricing: AgentPricing{Kind: "fixed", AmountMinor: 125, Currency: "TWD"},
	}}
}

func TestCompanyAgentConfigValidation(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*CompanyAgent)
	}{
		{"unknown route", func(a *CompanyAgent) { a.ModelRoute = "other" }},
		{"missing managed model", func(a *CompanyAgent) { a.ModelID = "" }},
		{"missing managed model allowance", func(a *CompanyAgent) { a.ModelRequests = 0 }},
		{"external with managed model", func(a *CompanyAgent) { a.ModelRoute = routeExternal }},
		{"fractional currency code", func(a *CompanyAgent) { a.Pricing.Currency = "TWD.1" }},
		{"fixed without charge", func(a *CompanyAgent) { a.Pricing.AmountMinor = 0 }},
		{"free with charge", func(a *CompanyAgent) { a.Pricing.Kind = "free" }},
		{"invalid skill", func(a *CompanyAgent) { a.Skills = []string{""} }},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := testCompanyAgent()
			test.change(&a)
			if err := a.normalize(); err == nil {
				t.Fatal("accepted invalid catalog configuration")
			}
		})
	}
	for _, route := range []string{routeGateway, routeNodeDirect, routeNone, routeExternal} {
		t.Run(route, func(t *testing.T) {
			a := testCompanyAgent()
			a.ModelRoute = route
			if route == routeNone || route == routeExternal {
				a.ModelID, a.ModelRequests = "", 0
				a.Pricing = AgentPricing{Kind: "free"}
			}
			if err := a.normalize(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPostgresCompanyAgentManagement(t *testing.T) {
	f := postgresFixture(t)
	policy := basicPolicy("qa")
	f.project("alpha", policy, policy)
	f.project("beta", policy, policy)
	projectAdmin := f.key("alpha", RoleProjectAdmin).Token
	otherAdmin := f.key("beta", RoleProjectAdmin).Token
	consumer := f.key("alpha", RoleProject, "qa").Token
	a := testCompanyAgent()
	agentPath := companyAgentCatalogPath + "/" + a.ID
	const collection = "/admin/projects/alpha/workspaces/qa/agents"
	assignmentPath := collection + "/" + a.ID
	delegate := map[string]bool{"allow_project_customization": true}
	customize := map[string]any{"domain_instructions": "Use the project vocabulary.", "skills": []string{"review"}}

	for _, attempt := range []struct {
		method, path string
		body         any
	}{
		{"GET", companyAgentCatalogPath, nil},
		{"POST", companyAgentCatalogPath, a},
		{"PATCH", agentPath, map[string]bool{"enabled": false}},
		{"DELETE", agentPath, nil},
		{"PUT", assignmentPath, delegate},
		{"DELETE", assignmentPath, nil},
		{"GET", "/admin/projects/alpha/models", nil},
		{"PUT", "/admin/projects/alpha/models/assist", map[string]any{"name": "Override", "enabled": true}},
	} {
		checkFault(t, f.want(403, attempt.method, attempt.path, projectAdmin, "", attempt.body), "forbidden")
	}
	checkFault(t, f.want(403, "GET", collection, consumer, "alice", nil), "forbidden")
	checkFault(t, f.want(404, "GET", collection, otherAdmin, "", nil), "not_found")
	created := unpack[CompanyAgent](t, f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", a))
	if created.ID != a.ID || !created.Enabled || created.Pricing != a.Pricing || !slices.Equal(created.Skills, a.Skills) {
		t.Fatalf("unexpected catalog entry: %+v", created)
	}
	checkFault(t, f.want(409, "POST", companyAgentCatalogPath, testAdmin, "", a), "invalid_state")
	checkFault(t, f.want(400, "PATCH", agentPath, testAdmin, "", map[string]string{"id": "renamed"}), "invalid_request")
	checkFault(t, f.want(400, "PUT", assignmentPath, testAdmin, "", map[string]bool{}), "invalid_request")
	f.want(200, "PUT", assignmentPath, testAdmin, "", map[string]bool{"allow_project_customization": false})
	checkFault(t, f.want(403, "PATCH", assignmentPath, projectAdmin, "", customize), "forbidden")
	f.want(200, "PUT", assignmentPath, testAdmin, "", delegate)
	checkFault(t, f.want(403, "PATCH", assignmentPath, consumer, "alice", customize), "forbidden")
	checkFault(t, f.want(404, "PATCH", assignmentPath, otherAdmin, "", customize), "not_found")
	for _, field := range []string{"allow_project_customization", "harness", "tools", "model_id", "model_route", "pricing", "node_id", "credential"} {
		checkFault(t, f.want(400, "PATCH", assignmentPath, projectAdmin, "", map[string]any{field: nil}), "invalid_request")
	}
	checkFault(t, f.want(403, "PATCH", assignmentPath, projectAdmin, "", map[string][]string{"skills": {"unapproved"}}), "policy_denied")
	updated := unpack[WorkspaceAgentAssignment](t, f.want(200, "PATCH", assignmentPath, projectAdmin, "", customize))
	if updated.Customization.DomainInstructions != customize["domain_instructions"] ||
		!slices.Equal(updated.Customization.Skills, []string{"review"}) || updated.Agent.Harness != a.Harness ||
		updated.Agent.Pricing != a.Pricing || updated.Agent.ModelID != a.ModelID {
		t.Fatalf("unexpected delegated configuration: %+v", updated)
	}

	f.want(200, "PATCH", agentPath, testAdmin, "", map[string]any{"skills": []string{"summarize"}})
	f.want(200, "PATCH", agentPath, testAdmin, "", map[string]any{"skills": a.Skills})
	item := unpack[WorkspaceAgentAssignment](t, f.want(200, "GET", assignmentPath, projectAdmin, "", nil))
	if item.Customization.Skills == nil || len(item.Customization.Skills) != 0 {
		t.Fatalf("revoked skill selection was restored or inherited: %+v", item.Customization)
	}
	f.want(200, "PATCH", assignmentPath, projectAdmin, "", customize)
	f.want(200, "PUT", assignmentPath, testAdmin, "", map[string]bool{"allow_project_customization": false})
	item = unpack[WorkspaceAgentAssignment](t, f.want(200, "PUT", assignmentPath, testAdmin, "", delegate))
	if item.Customization.Skills != nil || item.Customization.DomainInstructions != "" {
		t.Fatalf("revoking delegation did not reset customization: %+v", item.Customization)
	}
	f.want(200, "PATCH", agentPath, testAdmin, "", map[string]bool{"enabled": false})
	assignments := unpack[map[string][]WorkspaceAgentAssignment](t, f.want(200, "GET", collection, projectAdmin, "", nil))["assignments"]
	if len(assignments) != 1 || assignments[0].Agent.Enabled {
		t.Fatalf("disabled assignment not visible in management: %+v", assignments)
	}
	f.want(204, "DELETE", assignmentPath, testAdmin, "", nil)
	checkFault(t, f.want(404, "GET", assignmentPath, projectAdmin, "", nil), "not_found")
	f.want(200, "PUT", assignmentPath, testAdmin, "", delegate)
	f.want(204, "DELETE", agentPath, testAdmin, "", nil)
	checkFault(t, f.want(404, "GET", agentPath, testAdmin, "", nil), "not_found")
	checkFault(t, f.want(404, "GET", assignmentPath, projectAdmin, "", nil), "not_found")
	checkFault(t, f.want(409, "POST", companyAgentCatalogPath, testAdmin, "", a), "invalid_state")
}

func TestPostgresCompanyAgentResolution(t *testing.T) {
	f := postgresFixture(t)
	policy := basicPolicy("qa", "ops")
	policy.ModelRequestBudget = 10
	f.project("alpha", policy, policy)
	key := f.key("alpha", RoleProject, "qa", "ops").Token
	admin := f.key("alpha", RoleProjectAdmin).Token
	a := testCompanyAgent()
	const collection = "/admin/projects/alpha/workspaces/qa/agents"
	assignmentPath := collection + "/" + a.ID
	agentPath := companyAgentCatalogPath + "/" + a.ID
	f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", a)
	f.want(200, "PUT", assignmentPath, testAdmin, "", map[string]bool{"allow_project_customization": true})

	g, err := Open(context.Background(), f.config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Close() })
	call := func(workspace string, handle func(*operation, Project) (reply, error)) (reply, error) {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("X-Gateway-User-ID", "alice")
		return g.execute(r, RoleProject, "", func(op *operation) (reply, error) {
			p, err := op.workspace(workspace, false)
			if err != nil {
				return reply{}, err
			}
			return handle(op, p)
		})
	}
	resolve := func(workspace string, want error) CompanyAgentSnapshot {
		t.Helper()
		out, err := call(workspace, func(op *operation, p Project) (reply, error) {
			snapshot, err := op.resolveCompanyAgent(p, workspace, a.ID)
			return respond(200, snapshot), err
		})
		if err != want {
			t.Fatalf("resolve in %s: got %v, want %v", workspace, err, want)
		}
		if err != nil {
			return CompanyAgentSnapshot{}
		}
		return out.body.(CompanyAgentSnapshot)
	}
	discover := func(want []CompanyAgentSummary) {
		t.Helper()
		out, err := call("qa", func(op *operation, p Project) (reply, error) {
			agents, err := op.listCompanyAgents(p, "qa")
			return respond(200, agents), err
		})
		if err != nil || !slices.Equal(out.body.([]CompanyAgentSummary), want) {
			t.Fatalf("unexpected discovery: %+v (%v)", out.body, err)
		}
	}
	resolve("ops", errNotFound)
	resolve("qa", errPolicy)
	discover(nil)
	f.want(200, "PUT", "/admin/projects/alpha/models/assist", testAdmin, "", map[string]any{
		"name": "Assist", "enabled": true, "routes": []string{routeNodeDirect},
	})
	discover([]CompanyAgentSummary{{ID: a.ID, Name: a.Name}})
	defaultSnapshot := resolve("qa", nil)
	if defaultSnapshot.AgentID != a.ID || defaultSnapshot.Harness != a.Harness || !slices.Equal(defaultSnapshot.Skills, a.Skills) {
		t.Fatalf("wrong platform defaults: %+v", defaultSnapshot)
	}
	f.want(200, "PATCH", assignmentPath, admin, "", map[string]any{"domain_instructions": "Project terms", "skills": []string{}})
	snapshot := resolve("qa", nil)
	if snapshot.DomainInstructions != "Project terms" || snapshot.Skills == nil || len(snapshot.Skills) != 0 ||
		snapshot.ModelID != a.ModelID || snapshot.ModelRoute != a.ModelRoute || snapshot.ModelRequests != a.ModelRequests ||
		!slices.Equal(snapshot.Tools, a.Tools) || snapshot.Pricing != a.Pricing {
		t.Fatalf("wrong resolved configuration: %+v", snapshot)
	}
	f.want(200, "PATCH", assignmentPath, admin, "", map[string]any{"skills": nil})
	if inherited := resolve("qa", nil); !slices.Equal(inherited.Skills, a.Skills) || inherited.DomainInstructions != "Project terms" {
		t.Fatalf("skills reset affected other settings: %+v", inherited)
	}

	f.want(200, "PATCH", agentPath, testAdmin, "", map[string]string{"model_route": routeGateway})
	resolve("qa", errPolicy)
	discover(nil)
	f.want(200, "PATCH", agentPath, testAdmin, "", map[string]any{"model_route": routeNodeDirect, "enabled": false})
	resolve("qa", errNotFound)
	discover(nil)
	f.want(200, "PATCH", agentPath, testAdmin, "", map[string]bool{"enabled": true})
	policy.Tools = nil
	f.want(200, "PUT", "/admin/projects/alpha/policy", admin, "", map[string]any{"expected_version": 1, "policy": policy})
	resolve("qa", errPolicy)
	f.want(204, "DELETE", assignmentPath, testAdmin, "", nil)
	resolve("qa", errNotFound)
}
