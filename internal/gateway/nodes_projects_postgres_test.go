package gateway

import (
	"slices"
	"testing"
)

func nodeAdminBody(id, route string, projects []NodeProject) map[string]any {
	body := map[string]any{"id": id, "name": id, "kind": "worker", "pool_id": "shared", "capacity": 1, "projects": projects}
	switch route {
	case routeNodeDirect:
		body["mode"], body["model_route"] = "managed", route
	case routeExternal:
		body["mode"], body["model_route"] = "self_managed", route
	default:
		body["mode"] = "managed"
	}
	return body
}

func TestPostgresNodeProjectsAndReadiness(t *testing.T) {
	f := postgresFixture(t)
	f.base = f.start()
	f.project("ws1", basicPolicy(), basicPolicy(), fixtureP1, fixtureP2)
	p1, p2 := NodeProject{"ws1", fixtureP1}, NodeProject{"ws1", fixtureP2}

	// Projects are workspace-qualified and must exist; duplicates are rejected.
	checkFault(t, f.want(404, "POST", "/admin/nodes", testAdmin, "", nodeAdminBody("ghost", "", []NodeProject{{"ws1", fixtureMissing}})), "not_found")
	checkFault(t, f.want(400, "POST", "/admin/nodes", testAdmin, "", nodeAdminBody("dup", "", []NodeProject{p1, p1})), "invalid_request")
	checkFault(t, f.want(400, "POST", "/admin/nodes", testAdmin, "", nodeAdminBody("flat", "", []NodeProject{{"", fixtureP1}})), "invalid_request")

	issued := unpack[struct {
		Node  Node   `json:"node"`
		Token string `json:"token"`
	}](t, f.want(201, "POST", "/admin/nodes", testAdmin, "", nodeAdminBody("direct", routeNodeDirect, []NodeProject{p2, p1})))
	if !slices.Equal(issued.Node.Projects, []NodeProject{p1, p2}) || issued.Node.ReadyModels == nil || len(*issued.Node.ReadyModels) != 0 {
		t.Fatalf("issued node: %+v", issued.Node)
	}
	const path = "/nodes/direct"
	token := issued.Token
	f.want(200, "POST", path+"/register", token, "", map[string]any{"kind": "worker", "model_route": routeNodeDirect, "capabilities": []string{"work"}})

	// The HTTP heartbeat no longer exists; readiness travels through the session.
	f.want(404, "POST", path+"/heartbeat", token, "", map[string]any{})
	checkFault(t, f.beatWant(400, path, token, map[string]any{
		"ready_models": []map[string]any{{"workspace_id": "ws1", "project_id": fixtureOther, "model_ids": []string{"assist"}}},
	}), "invalid_request")
	checkFault(t, f.beatWant(400, path, token, map[string]any{
		"ready_models": []map[string]any{{"workspace_id": "other", "project_id": fixtureP1, "model_ids": []string{"assist"}}},
	}), "invalid_request")
	f.beat(path, token, map[string]any{
		"ready_models": []map[string]any{
			{"workspace_id": "ws1", "project_id": fixtureP1, "model_ids": []string{"assist"}},
			{"workspace_id": "ws1", "project_id": fixtureP2, "model_ids": []string{"other"}},
		},
	})
	readyOf := func(project string) []string {
		t.Helper()
		for _, n := range unpack[map[string][]Node](t, f.want(200, "GET", "/admin/nodes", testAdmin, "", nil))["nodes"] {
			if n.ID == "direct" {
				return n.reportedModels("ws1", project)
			}
		}
		t.Fatal("node missing")
		return nil
	}
	if !slices.Equal(readyOf(fixtureP1), []string{"assist"}) || !slices.Equal(readyOf(fixtureP2), []string{"other"}) {
		t.Fatal("readiness is not kept per workspace and project")
	}

	// Removing a project from the node drops its readiness.
	update := nodeAdminBody("direct", routeNodeDirect, []NodeProject{p1})
	n := unpack[Node](t, f.want(200, "PUT", "/admin/nodes/direct", testAdmin, "", update))
	if !slices.Equal(n.Projects, []NodeProject{p1}) || len(readyOf(fixtureP2)) != 0 || len(readyOf(fixtureP1)) != 1 {
		t.Fatalf("project update: %+v", n)
	}
	// Omitting projects keeps the authorization.
	delete(update, "projects")
	if n = unpack[Node](t, f.want(200, "PUT", "/admin/nodes/direct", testAdmin, "", update)); len(n.Projects) != 1 {
		t.Fatalf("omitted projects changed the node: %+v", n)
	}

	// An external node serves exactly one project.
	checkFault(t, f.want(400, "POST", "/admin/nodes", testAdmin, "", nodeAdminBody("ext", routeExternal, []NodeProject{p1, p2})), "invalid_request")
	f.want(201, "POST", "/admin/nodes", testAdmin, "", nodeAdminBody("ext", routeExternal, []NodeProject{p1}))

	// Only the v2 resource manifest is accepted.
	v1 := map[string]any{"manifest_versions": []int{1}, "content_formats": []string{"text/plain"}, "max_resolved_text_bytes": 1024}
	managed := unpack[struct{ Token string }](t, f.want(201, "POST", "/admin/nodes", testAdmin, "", nodeAdminBody("managed", "", []NodeProject{p1}))).Token
	checkFault(t, f.want(400, "POST", "/nodes/managed/register", managed, "", map[string]any{
		"capabilities": []string{"work"}, "agent_resource_capabilities": v1,
	}), "invalid_request")
}
