package gateway

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/whippet/corgi/internal/agentresources"
)

const companyAgentCatalogPath = "/admin/company-agents"

func testCompanyAgent() CompanyAgent {
	return CompanyAgent{ID: "reviewer", companyAgentConfig: companyAgentConfig{
		Name: "Reviewer", Enabled: true, Capability: "work", ProviderID: releaseFixtureProvider, ModelID: "assist", ModelRoute: routeNodeDirect,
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
		{"no-model route", func(a *CompanyAgent) { a.ModelRoute = routeNone }},
		{"missing provider", func(a *CompanyAgent) { a.ProviderID = "" }},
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
	for _, route := range []string{routeGateway, routeNodeDirect, routeExternal} {
		t.Run(route, func(t *testing.T) {
			a := testCompanyAgent()
			a.ModelRoute = route
			if route == routeExternal {
				a.ModelRequests = 0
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
	policy := basicPolicy()
	f.project("alpha", policy, policy, fixtureQA, fixtureOps)
	f.project("beta", policy, policy, fixtureQA)
	db := f.releaseDB()
	seedReleaseFixtureModel(t, db, "alpha")
	projectAdmin := f.workspaceAdmin("alpha")
	otherAdmin := f.workspaceAdmin("beta")
	a := testCompanyAgent()
	external := releaseFixtureAgent("external-fixture")
	external.ModelRoute, external.ModelRequests = routeExternal, 0
	external.ModelID = "missing-model"
	checkFault(t, f.want(400, "POST", companyAgentCatalogPath, testAdmin, "", external), "invalid_request")
	external.ModelID = a.ModelID
	f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", external)
	agentPath := companyAgentCatalogPath + "/" + a.ID
	const collection = "/admin/workspaces/alpha/projects/" + fixtureQA + "/agents"
	assignmentPath := collection + "/" + a.ID
	delegate := map[string]any{"allow_project_customization": true,
		"agent_resource_delegation": agentresources.Delegation{WriteDomainInstructions: true}}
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
	} {
		checkFault(t, f.want(403, attempt.method, attempt.path, projectAdmin, "", attempt.body), "forbidden")
	}
	checkFault(t, f.want(404, "GET", collection, otherAdmin, "", nil), "not_found")
	observer := testAdminPrefix + workbenchBusinessManager + "|alpha"
	checkFault(t, f.want(403, "GET", collection, observer, "", nil), "forbidden")
	created := unpack[CompanyAgent](t, f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", a))
	if created.ID != a.ID || !created.Enabled || created.Pricing != a.Pricing || !slices.Equal(created.Skills, a.Skills) {
		t.Fatalf("unexpected catalog entry: %+v", created)
	}
	checkFault(t, f.want(409, "POST", companyAgentCatalogPath, testAdmin, "", a), "invalid_state")
	checkFault(t, f.want(400, "PATCH", agentPath, testAdmin, "", map[string]string{"id": "renamed"}), "invalid_request")
	checkFault(t, f.want(400, "PUT", assignmentPath, testAdmin, "", map[string]bool{}), "invalid_request")
	f.want(200, "PUT", assignmentPath, testAdmin, "", map[string]bool{"allow_project_customization": false})
	checkFault(t, f.want(403, "PATCH", assignmentPath, projectAdmin, "", customize), "forbidden")
	f.want(200, "PUT", assignmentPath, testAdmin, "", map[string]bool{"allow_project_customization": true})
	checkFault(t, f.want(403, "PATCH", assignmentPath, projectAdmin, "", customize), "policy_denied")
	f.want(200, "PUT", assignmentPath, testAdmin, "", delegate)
	checkFault(t, f.want(404, "GET", "/admin/workspaces/alpha/projects/"+fixtureOps+"/agents/"+a.ID, projectAdmin, "", nil), "not_found")
	checkFault(t, f.want(404, "PATCH", assignmentPath, otherAdmin, "", customize), "not_found")
	for _, field := range []string{"allow_project_customization", "harness", "tools", "model_id", "model_route", "pricing", "node_id", "credential"} {
		checkFault(t, f.want(400, "PATCH", assignmentPath, projectAdmin, "", map[string]any{field: nil}), "invalid_request")
	}
	checkFault(t, f.want(403, "PATCH", assignmentPath, projectAdmin, "", map[string][]string{"skills": {"unapproved"}}), "policy_denied")
	updated := unpack[WorkspaceAgentAssignment](t, f.want(200, "PATCH", assignmentPath, projectAdmin, "", customize))
	if updated.Customization.DomainInstructions != customize["domain_instructions"] ||
		!slices.Equal(updated.Customization.Skills, []string{"review"}) || updated.Agent.Harness != a.Harness ||
		updated.Agent.Pricing != a.Pricing || updated.ProviderModelRef != a.providerModel() ||
		updated.Agent.providerModel() != a.providerModel() {
		t.Fatalf("unexpected delegated configuration: %+v", updated)
	}
	preview := map[string]int64{"agent_revision": updated.Agent.Revision, "assignment_revision": updated.Revision}
	f.want(200, "POST", assignmentPath+"/agent-resources/preview", projectAdmin, "", preview)
	checkFault(t, f.want(404, "POST", "/admin/workspaces/alpha/projects/"+fixtureOps+"/agents/"+a.ID+"/agent-resources/preview",
		projectAdmin, "", preview), "not_found")

	f.want(200, "PATCH", agentPath, testAdmin, "", map[string]any{"skills": []string{"summarize"}})
	f.want(200, "PATCH", agentPath, testAdmin, "", map[string]any{"skills": a.Skills})
	item := unpack[WorkspaceAgentAssignment](t, f.want(200, "GET", assignmentPath, projectAdmin, "", nil))
	if item.Customization.Skills == nil || len(item.Customization.Skills) != 0 {
		t.Fatalf("revoked skill selection was restored or inherited: %+v", item.Customization)
	}
	f.want(200, "PATCH", assignmentPath, projectAdmin, "", customize)
	f.want(200, "PUT", assignmentPath, testAdmin, "", map[string]any{"allow_project_customization": false,
		"agent_resource_delegation": agentresources.Delegation{}})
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
	policy := basicPolicy()
	policy.ModelRequestBudget = 10
	f.project("alpha", policy, policy, fixtureQA, fixtureOps)
	admin := f.workspaceAdmin("alpha")
	a := testCompanyAgent()
	db := f.releaseDB()
	seedReleaseFixtureModel(t, db, "alpha")
	secondary := ProviderModelRef{ProviderID: "other-manager", ModelID: a.ModelID}
	seedReleaseProvider(t, db, secondary, providerManager, "", nil, "alpha")
	const collection = "/admin/workspaces/alpha/projects/" + fixtureQA + "/agents"
	assignmentPath := collection + "/" + a.ID
	agentPath := companyAgentCatalogPath + "/" + a.ID
	f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", a)
	f.want(200, "PUT", assignmentPath, testAdmin, "", map[string]any{"allow_project_customization": true,
		"agent_resource_delegation": agentresources.Delegation{WriteDomainInstructions: true}})

	g := &Gateway{db: db}
	call := func(projectID string, handle func(*operation, Project) (reply, error)) (reply, error) {
		var out reply
		err := g.evaluationTx(context.Background(), func(op *operation) error {
			p, err := op.project("alpha", projectID)
			if err != nil {
				return err
			}
			out, err = handle(op, p)
			return err
		})
		return out, err
	}
	resolve := func(projectID string, want error) CompanyAgentSnapshot {
		t.Helper()
		out, err := call(projectID, func(op *operation, p Project) (reply, error) {
			snapshot, err := op.resolveCompanyAgent(p, p.WorkspaceID, a.ID)
			return respond(200, snapshot), err
		})
		if err != want {
			t.Fatalf("resolve in %s: got %v, want %v", projectID, err, want)
		}
		if err != nil {
			return CompanyAgentSnapshot{}
		}
		return out.body.(CompanyAgentSnapshot)
	}
	discover := func(want []CompanyAgentSummary) {
		t.Helper()
		out, err := call(fixtureQA, func(op *operation, p Project) (reply, error) {
			agents, err := op.listCompanyAgents(p, p.WorkspaceID)
			return respond(200, agents), err
		})
		if err != nil || !slices.Equal(out.body.([]CompanyAgentSummary), want) {
			t.Fatalf("unexpected discovery: %+v (%v)", out.body, err)
		}
	}
	resolve(fixtureOps, errNotFound)
	releaseExec(t, db, "UPDATE gateway_agent_grants SET enabled=false WHERE workspace_id='alpha' AND agent_id=$1", a.ID)
	resolve(fixtureQA, errNotFound)
	discover(nil)
	f.want(403, "PUT", assignmentPath, testAdmin, "", map[string]any{"allow_project_customization": true})
	releaseExec(t, db, "UPDATE gateway_agent_grants SET enabled=true WHERE workspace_id='alpha' AND agent_id=$1", a.ID)
	releaseExec(t, db, "UPDATE gateway_provider_grants SET enabled=false WHERE workspace_id='alpha' AND provider_id=$1",
		a.ProviderID)
	resolve(fixtureQA, errPolicy)
	discover(nil)
	releaseExec(t, db, "UPDATE gateway_provider_grants SET enabled=true WHERE workspace_id='alpha' AND provider_id=$1",
		a.ProviderID)
	discover([]CompanyAgentSummary{{ID: a.ID, Name: a.Name}})
	defaultSnapshot := resolve(fixtureQA, nil)
	if defaultSnapshot.AgentID != a.ID || defaultSnapshot.ProviderID != a.ProviderID || defaultSnapshot.Harness != a.Harness ||
		!slices.Equal(defaultSnapshot.Skills, a.Skills) {
		t.Fatalf("wrong platform defaults: %+v", defaultSnapshot)
	}
	f.want(200, "PATCH", assignmentPath, admin, "", map[string]any{"domain_instructions": "Project terms", "skills": []string{}})
	snapshot := resolve(fixtureQA, nil)
	if snapshot.DomainInstructions != "Project terms" || snapshot.Skills == nil || len(snapshot.Skills) != 0 ||
		snapshot.ModelID != a.ModelID || snapshot.ModelRoute != a.ModelRoute || snapshot.ModelRequests != a.ModelRequests ||
		!slices.Equal(snapshot.Tools, a.Tools) || snapshot.Pricing != a.Pricing {
		t.Fatalf("wrong resolved configuration: %+v", snapshot)
	}
	f.want(200, "PATCH", assignmentPath, admin, "", map[string]any{"skills": nil})
	if inherited := resolve(fixtureQA, nil); !slices.Equal(inherited.Skills, a.Skills) || inherited.DomainInstructions != "Project terms" {
		t.Fatalf("skills reset affected other settings: %+v", inherited)
	}
	pin := workbenchAgentPin{CompanyRevision: snapshot.AgentRevision, AssignmentRevision: snapshot.AssignmentRevision}
	resolvePin := func() (reply, error) {
		return call(fixtureQA, func(op *operation, p Project) (reply, error) {
			assignment, err := op.workbenchPinnedAssignment(Scope{WorkspaceID: p.WorkspaceID, ProjectID: p.ID}, a.ID, pin)
			return respond(200, assignment), err
		})
	}
	if _, err := resolvePin(); err != nil {
		t.Fatalf("pinned assignment with delegated instructions: %v", err)
	}
	f.want(200, "PUT", assignmentPath, testAdmin, "", map[string]any{"allow_project_customization": true,
		"agent_resource_delegation": agentresources.Delegation{}})
	if revoked := resolve(fixtureQA, nil); revoked.DomainInstructions != "" {
		t.Fatalf("revoked domain instructions reached the snapshot: %+v", revoked)
	}
	_, err := resolvePin()
	var fault *apiError
	if !errors.As(err, &fault) || fault.Code != errPolicy.Code {
		t.Fatalf("pinned assignment bypassed the revoked delegation: %v", err)
	}

	checkFault(t, f.want(400, "PATCH", agentPath, testAdmin, "", map[string]string{"model_route": routeGateway}), "invalid_request")
	f.want(200, "PATCH", agentPath, testAdmin, "", map[string]any{"model_route": routeNodeDirect, "enabled": false})
	resolve(fixtureQA, errNotFound)
	discover(nil)
	f.want(200, "PATCH", agentPath, testAdmin, "", map[string]bool{"enabled": true})
	f.want(200, "PATCH", agentPath, testAdmin, "", map[string]string{"provider_id": secondary.ProviderID})
	updated := resolve(fixtureQA, nil)
	if updated.ProviderID != secondary.ProviderID || updated.AssignmentRevision <= snapshot.AssignmentRevision {
		t.Fatalf("changing provider did not version the assignment or update the next snapshot: %+v", updated)
	}
	policy.Tools = nil
	f.want(200, "PUT", "/admin/workspaces/alpha/projects/"+fixtureQA+"/policy", admin, "", map[string]any{"expected_version": 1, "policy": policy})
	resolve(fixtureQA, errPolicy)
	f.want(204, "DELETE", assignmentPath, testAdmin, "", nil)
	resolve(fixtureQA, errNotFound)
}
