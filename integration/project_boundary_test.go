package integration

import (
	"encoding/json"
	"os"
	"testing"
)

// AC01 exercises the existing public routes even before a child can be created.
func TestAC01ProjectBoundary(t *testing.T) {
	load := func(file string, dest any) {
		t.Helper()
		raw, err := os.ReadFile("testdata/subproject/" + file)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, dest); err != nil {
			t.Fatal(err)
		}
	}
	var sample struct{ Request object }
	load("handshake.json", &sample)
	var cases struct {
		Wire map[string]struct{ Body object }
	}
	load("cases.json", &cases)
	h := bootstrapHarness(t, governanceTestConfig(t), workspace)
	defer h.stop()
	h.createWorkspace(t, otherWorkspace)
	a := h.createProject(t, workspace, "accounting", "default", []string{modelID}, nil)
	b := h.createProject(t, otherWorkspace, "accounting", "default", []string{modelID}, nil)
	path := "/v1/admin/workspaces/" + workspace + "/projects"
	injections := map[string]object{
		"parentProjectId":   cases.Wire["ordinaryParentProjectId"].Body,
		"bindings":          cases.Wire["ordinaryBindings"].Body,
		"enabled":           cases.Wire["ordinaryEnabled"].Body,
		"parent_project_id": {"name": "Injected", "parent_project_id": b.id},
		"externalProjectId": {"name": "Injected", "externalProjectId": "WS-001"},
		"workspaceId":       {"name": "Injected", "workspaceId": otherWorkspace},
		"createSubproject":  {"name": "Injected", "createSubproject": true},
	}
	for field, body := range injections {
		t.Run(field, func(t *testing.T) {
			if body[field] == nil {
				t.Fatal("missing injection vector")
			}
			body["slug"] = "injected"
			wantError(t, h.admin, 400, "invalid_request", "POST", path, body)
		})
	}
	// A rejected request must not have reserved the slug.
	hidden := h.createProject(t, workspace, "injected", "default", []string{modelID}, nil)
	caller := h.admin
	caller.token = h.admin.issueKey(t, "boundary", a).Token
	result := readJSON[struct {
		Projects []object
		Errors   []object
	}](t, caller.want(t, 200, "POST", "/v1/handshake", sample.Request))
	if len(result.Projects) != 1 || len(result.Errors) != 0 {
		t.Fatal("expected exactly one visible project")
	}
	p := result.Projects[0]
	parent, present := p["parentProjectId"]
	permissions, _ := p["permissions"].(map[string]any)
	if p["id"] != a.id || !present || parent != nil || permissions["createSubproject"] != false {
		t.Fatalf("unexpected project scope: %v", p)
	}
	for _, ref := range []string{b.id, hidden.id, "unlisted"} {
		wantError(t, caller, 404, "project_inaccessible", "GET", "/v1/projects/"+ref+"/availability", nil)
	}
}
