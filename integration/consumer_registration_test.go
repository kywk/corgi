package integration

import (
	"encoding/json"
	"os"
	"testing"
)

func TestRegistrationAccessClient(t *testing.T) {
	h := openHarness(t, governanceTestConfig(t), "")
	const ws = "registration"
	h.createWorkspace(t, ws)
	p := h.createProject(t, ws, "reports", "pool", []string{"model"}, nil)
	const client = "ac_reports"
	const path = "/v1/admin/workspaces/" + ws + "/access-clients/" + client
	sample, err := os.ReadFile("../examples/embedded/access-client.json")
	if err != nil {
		t.Fatal(err)
	}
	var input object
	if err := json.Unmarshal(sample, &input); err != nil {
		t.Fatal(err)
	}
	grant := input["grants"].([]any)[0].(map[string]any)
	grant["projectId"] = p.id
	input["revision"] = h.admin.revision(t, ws)
	h.admin.want(t, 200, "PUT", path, input)
	h.admin.want(t, 409, "PUT", path, input)
	type issued struct {
		Token string
		Key   struct{ AccessClient, LineageID, ID string }
	}
	issue := func(name string, actions, targets []string, status int) issued {
		body := h.admin.keyBody(t, name, p)
		body["accessClient"] = client
		body["grants"] = []object{{"projectId": p.id, "enabled": true, "actions": actions, "targets": targets}}
		return readJSON[issued](t, h.admin.want(t, status, "POST", workspaceKeys(ws), body))
	}
	issue("excess", []string{"cancel"}, []string{"notes-summary"}, 403)
	issue("all", []string{"invoke"}, []string{"*"}, 403)
	ci := issue("ci", []string{"requestAgent", "registerSkill"}, []string{}, 201)
	service := issue("service", []string{"invoke"}, []string{"notes-summary"}, 201)
	if ci.Key.LineageID == service.Key.LineageID || ci.Key.AccessClient != client || service.Key.AccessClient != client {
		t.Fatal("expected one client with distinct credential lineages")
	}
	rotated := readJSON[issued](t, h.admin.want(t, 201, "POST", workspaceKeys(ws)+"/"+service.Key.LineageID+"/rotate", object{"revision": h.admin.revision(t, ws), "overlapDays": 1}))
	if rotated.Key.AccessClient != client || rotated.Key.LineageID != service.Key.LineageID || rotated.Key.ID == service.Key.ID {
		t.Fatal("rotation did not preserve identity and lineage")
	}
	projectPath := "/v1/projects/" + p.id
	h.serviceKey(ci.Token).want(t, 200, "GET", projectPath, nil)
	h.serviceKey(rotated.Token).want(t, 200, "GET", projectPath, nil)
	// A reduction at the Client ceiling takes effect on existing credentials.
	grant["actions"] = []string{"requestAgent", "registerSkill"}
	grant["targets"] = []string{}
	input["revision"] = h.admin.revision(t, ws)
	h.admin.want(t, 200, "PUT", path, input)
	h.serviceKey(ci.Token).want(t, 200, "GET", projectPath, nil)
	h.serviceKey(rotated.Token).want(t, 403, "GET", projectPath, nil)
}
