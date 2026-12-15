package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProjectSetupRequest(t *testing.T) {
	const valid = `{"expected_revision":0,"template_key":"chat","template_version":1,"models":[{"provider_id":"provider-a","model_id":"model-a"}],"agents":[{"agent_id":"writer","revision":0}],"resources":[{"resource_id":"summary","revision":1}]}`
	parse := func(body string) error {
		r := httptest.NewRequest("PUT", "/", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		var req setupRequest
		if err := decode(r, &req, false); err != nil {
			return err
		}
		return req.validate()
	}
	for _, key := range []string{"chat", "document", "code", "automation", "blank"} {
		if err := parse(strings.Replace(valid, "chat", key, 1)); err != nil {
			t.Fatal(key, err)
		}
	}
	for _, change := range [][2]string{
		{`"expected_revision":0,`, ""}, {`"expected_revision":0`, `"expected_revision":-1`},
		{`"chat"`, `"custom"`}, {`"template_version":1`, `"template_version":0`},
		{`"revision":1`, `"revision":0`}, {`,"revision":0`, ""},
		{`"agents":[`, `"agents":[{"agent_id":"writer","revision":2},`},
		{`"models":[`, `"models":[{"provider_id":"provider-a","model_id":"model-a"},`},
		{`"resources":[`, `"resources":[{"resource_id":"summary","revision":3},`},
		{`[{"provider_id":"provider-a","model_id":"model-a"}]`, `null`}, {`"provider_id":`, `"credential":"secret","provider_id":`},
		{`"agents":`, `"updated_by":"other","agents":`},
	} {
		if parse(strings.Replace(valid, change[0], change[1], 1)) == nil {
			t.Errorf("accepted %v", change)
		}
	}
}

func TestProjectSetupRestrictedReader(t *testing.T) {
	scope := Scope{WorkspaceID: "alpha", ProjectID: fixtureQA}
	var op operation
	op.actor.Assignments = []RoleAssignment{{Role: workbenchBusinessManager, Scope: Scope{WorkspaceID: "alpha"}}}
	plan := setupPlan{
		TemplateKey: "chat", TemplateVersion: 1,
		Models:    []ProviderModelRef{{ProviderID: "provider-a", ModelID: "model-a"}},
		Agents:    []setupAgent{{AgentID: "writer", Revision: new(int64)}},
		Resources: []AgentResourceReference{},
	}
	partial, err := op.filterSetup(scope, &plan)
	if err != nil || !partial || plan.TemplateKey != "chat" || len(plan.Models) != 0 || len(plan.Agents) != 0 || plan.Models == nil || plan.Agents == nil {
		t.Fatalf("restricted view: %+v, partial=%v, err=%v", plan, partial, err)
	}
}

func TestPostgresProjectSetup(t *testing.T) {
	f := postgresFixture(t)
	f.project("alpha", basicPolicy(), basicPolicy(), fixtureQA)
	f.project("beta", basicPolicy(), basicPolicy(), fixtureQA)
	f.seedGovernanceAgent(f.app.db, "alpha")
	_, skill := publishTestAgentResource(f, alphaAgentResourcesPath, "skill", "Summarize in three fields.")
	_, foreign := publishTestAgentResource(f, betaAgentResourcesPath, "skill", "Other workspace.")
	const path = "/admin/workspaces/alpha/projects/" + fixtureQA + "/setup"
	admin := f.workspaceAdmin("alpha")
	reader := testAdminPrefix + workbenchBusinessManager + "|alpha"
	read := func(token string) projectSetup {
		return unpack[projectSetup](t, f.want(200, "GET", path, token, "", nil))
	}
	if got := read(admin); got.Revision != 0 || got.Partial || got.Models == nil || got.Resources == nil || got.Agents == nil {
		t.Fatalf("initial: %+v", got)
	}
	body := map[string]any{
		"expected_revision": 0, "template_key": "document", "template_version": 1,
		"models":    []ProviderModelRef{{ProviderID: testProvider, ModelID: testModel}},
		"agents":    []any{map[string]any{"agent_id": testAgent, "revision": 1}},
		"resources": []any{foreign},
	}
	f.want(404, "GET", path, f.workspaceAdmin("beta"), "", nil)
	f.want(404, "PUT", path, f.workspaceAdmin("beta"), "", body)
	f.want(403, "PUT", path, reader, "", body)
	f.want(404, "PUT", path, admin, "", body)
	body["resources"] = []any{skill}
	body["expected_revision"] = 1
	checkFault(t, f.want(409, "PUT", path, admin, "", body), "version_conflict")
	body["expected_revision"] = 0
	f.want(200, "PUT", path, admin, "", body)
	checkFault(t, f.want(409, "PUT", path, admin, "", body), "version_conflict")
	if got := read(admin); got.Revision != 1 || got.Partial || got.UpdatedBy != "test-workspace-admin-alpha" || len(got.Models) != 1 || len(got.Agents) != 1 || len(got.Resources) != 1 {
		t.Fatalf("resume: %+v", got)
	}
	if got := read(reader); !got.Partial || len(got.Models) != 0 || len(got.Agents) != 0 || len(got.Resources) != 1 {
		t.Fatalf("restricted: %+v", got)
	}
	if got := unpack[projectSetup](t, f.want(200, "GET", "/admin/workspaces/beta/projects/"+fixtureQA+"/setup", testAdmin, "", nil)); got.Revision != 0 {
		t.Fatalf("cross-workspace: %+v", got)
	}
	f.want(200, "PUT", "/admin/workspaces/alpha/provider-grants/"+testProvider, testAdmin, "", map[string]bool{"enabled": false})
	if got := read(admin); !got.Partial || len(got.Models) != 0 || got.Revision != 1 {
		t.Fatalf("revoked: %+v", got)
	}
	body["expected_revision"] = 1
	f.want(404, "PUT", path, admin, "", body)
	body["models"] = []any{}
	body["template_version"] = 2
	f.want(200, "PUT", path, admin, "", body)
	checkFault(t, f.want(409, "PUT", path, admin, "", body), "version_conflict")
	if got := read(admin); got.Partial || got.Revision != 2 || got.TemplateVersion != 2 || len(got.Models) != 0 {
		t.Fatalf("replaced: %+v", got)
	}
}
