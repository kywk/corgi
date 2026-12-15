package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"
)

// These tests call the scope handlers directly with a chosen set of Workbench
// assignments. Going through HTTP also runs the request-wide policy sweep,
// which belongs to the Key and task tickets.

var superadmin = []RoleAssignment{{ID: "root", Role: workbenchSuperadmin}}

type scopeCall struct {
	g           *Gateway
	assignments []RoleAssignment
}

func (c scopeCall) do(t *testing.T, handle endpoint, method, target string, body any, values ...string) (reply, error) {
	t.Helper()
	ctx := context.Background()
	tx, now, err := c.g.transaction(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	raw, _ := json.Marshal(body)
	r := httptest.NewRequest(method, target, bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	for i := 0; i < len(values); i += 2 {
		r.SetPathValue(values[i], values[i+1])
	}
	op := &operation{ctx: ctx, tx: tx, now: now, request: r, gateway: c.g, event: AuditEvent{At: now}}
	op.actor.Assignments = c.assignments
	op.actor.Actor = Actor{Kind: "human", ID: "tester"}
	out, err := handle(op)
	if err != nil {
		return out, err
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return out, nil
}

func (c scopeCall) ok(t *testing.T, status int, handle endpoint, method, target string, body any, values ...string) reply {
	t.Helper()
	out, err := c.do(t, handle, method, target, body, values...)
	if err != nil || out.status != status {
		t.Fatalf("%s %s: status %d, error %v; want %d", method, target, out.status, err, status)
	}
	return out
}

func (c scopeCall) fails(t *testing.T, want *apiError, handle endpoint, method, target string, body any, values ...string) {
	t.Helper()
	if _, err := c.do(t, handle, method, target, body, values...); err != want {
		t.Fatalf("%s %s: error %v; want %v", method, target, err, want)
	}
}

func openScopeGateway(t *testing.T) *Gateway {
	t.Helper()
	f := newPostgresFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	g, err := Open(ctx, f.config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Close() })
	return g
}

func TestPostgresWorkspaceProjectCRUD(t *testing.T) {
	root := scopeCall{openScopeGateway(t), superadmin}
	root.ok(t, 201, createWorkspace, "POST", "/", map[string]any{"id": "ws-a", "name": "Alpha"})
	root.ok(t, 201, createWorkspace, "POST", "/", map[string]any{"id": "ws-b", "name": "Beta"})
	root.fails(t, errState, createWorkspace, "POST", "/", map[string]any{"id": "ws-a", "name": "Again"})
	if _, err := root.do(t, createWorkspace, "POST", "/", map[string]any{"id": "", "name": "x"}); err == nil {
		t.Fatal("empty Workspace ID accepted")
	}

	list := root.ok(t, 200, listWorkspaces, "GET", "/v1/admin/workspaces", nil).body.(map[string][]WorkspaceRecord)["workspaces"]
	if len(list) != 2 || list[0].ID != "ws-a" || list[0].Status != workspaceActive || list[0].CreatedAt.IsZero() {
		t.Fatalf("unexpected Workspace list: %+v", list)
	}
	menu := root.ok(t, 200, listWorkspaces, "GET", "/v1/admin/workspaces?view=menu", nil).body.(map[string][]workspaceMenu)["workspaces"]
	if len(menu) != 2 || menu[1].Name != "Beta" {
		t.Fatalf("unexpected Workspace menu: %+v", menu)
	}
	renamed := root.ok(t, 200, updateWorkspace, "PATCH", "/", map[string]any{"name": "Renamed"}, "workspace_id", "ws-a").body.(WorkspaceRecord)
	if renamed.Name != "Renamed" {
		t.Fatal("Workspace name was not updated")
	}
	root.fails(t, errNotFound, getWorkspace, "GET", "/", nil, "workspace_id", "missing")

	policy := basicPolicy()
	created := root.ok(t, 201, createProject, "POST", "/", map[string]any{
		"slug": "pr-one", "name": "One", "background": "ctx", "policy": policy, "limits": policy,
	}, "workspace_id", "ws-a").body.(Project)
	if created.WorkspaceID != "ws-a" || created.ID == "" || created.Slug == nil || *created.Slug != "pr-one" || created.PolicyVersion != 1 || created.Status != projectActive || created.CreatedAt.IsZero() {
		t.Fatalf("unexpected Project: %+v", created)
	}
	root.fails(t, errState, createProject, "POST", "/", map[string]any{"slug": "pr-one", "name": "Dup"}, "workspace_id", "ws-a")
	// The same Slug is allowed in another Workspace.
	root.ok(t, 201, createProject, "POST", "/", map[string]any{"slug": "pr-one", "name": "Other One"}, "workspace_id", "ws-b")
	b := root.ok(t, 201, createProject, "POST", "/", map[string]any{"name": "B"}, "workspace_id", "ws-b").body.(Project)
	root.fails(t, errNotFound, createProject, "POST", "/", map[string]any{"name": "x"}, "workspace_id", "missing")
	over := policy
	over.MaxConcurrency++
	root.fails(t, errPolicy, createProject, "POST", "/", map[string]any{"name": "Over", "policy": over, "limits": policy}, "workspace_id", "ws-a")

	projects := root.ok(t, 200, listProjects, "GET", "/", nil, "workspace_id", "ws-a").body.(map[string][]Project)["projects"]
	if len(projects) != 1 || projects[0].ID != created.ID {
		t.Fatalf("Workspace listing includes another scope: %+v", projects)
	}
	pm := root.ok(t, 200, listProjects, "GET", "/?view=menu", nil, "workspace_id", "ws-a").body.(map[string][]projectMenu)["projects"]
	if len(pm) != 1 || pm[0].WorkspaceID != "ws-a" {
		t.Fatalf("unexpected Project menu: %+v", pm)
	}
	patched := root.ok(t, 200, updateProject, "PATCH", "/", map[string]any{"name": "Uno"}, "workspace_id", "ws-a", "project_id", created.ID).body.(Project)
	if patched.Name != "Uno" || patched.Background != "ctx" {
		t.Fatalf("PATCH changed the wrong fields: %+v", patched)
	}
	// A Project is addressable only through its own Workspace.
	root.fails(t, errNotFound, getProject, "GET", "/", nil, "workspace_id", "ws-a", "project_id", b.ID)
	root.fails(t, errNotFound, getProject, "GET", "/", nil, "workspace_id", "ws-b", "project_id", "pr-missing")

	// A Workspace holding live Projects cannot be archived; a reason is required.
	archive := map[string]any{"status": workspaceArchived, "reason": "Closed"}
	root.fails(t, errState, setWorkspaceStatus, "PUT", "/", archive, "workspace_id", "ws-a")
	if _, err := root.do(t, setWorkspaceStatus, "PUT", "/", map[string]any{"status": workspaceArchived}, "workspace_id", "ws-a"); err == nil {
		t.Fatal("status change without a reason accepted")
	}
	// Only the state matters for Workspace archival.
	if _, err := root.g.db.Exec(`UPDATE gateway_projects SET status='archived' WHERE workspace_id='ws-a'`); err != nil {
		t.Fatal(err)
	}
	if got := root.ok(t, 200, setWorkspaceStatus, "PUT", "/", archive, "workspace_id", "ws-a").body.(WorkspaceRecord); got.Status != workspaceArchived {
		t.Fatal("Workspace was not archived")
	}
	root.fails(t, errState, createProject, "POST", "/", map[string]any{"name": "Late"}, "workspace_id", "ws-a")
	root.fails(t, errState, updateWorkspace, "PATCH", "/", map[string]any{"name": "Nope"}, "workspace_id", "ws-a")
	if got := root.ok(t, 200, setWorkspaceStatus, "PUT", "/", map[string]any{"status": workspaceActive, "reason": "Reopened"}, "workspace_id", "ws-a").body.(WorkspaceRecord); got.Status != workspaceActive {
		t.Fatal("Workspace was not restored")
	}
}

func TestPostgresScopeBoundaries(t *testing.T) {
	g := openScopeGateway(t)
	root := scopeCall{g, superadmin}
	for _, w := range []string{"ws-a", "ws-b"} {
		root.ok(t, 201, createWorkspace, "POST", "/", map[string]string{"id": w, "name": w})
	}
	create := func(w, slug string) string {
		return root.ok(t, 201, createProject, "POST", "/", map[string]string{"slug": slug, "name": slug}, "workspace_id", w).body.(Project).ID
	}
	first, second := create("ws-a", "one"), create("ws-a", "two")
	other, onlyB := create("ws-b", "one"), create("ws-b", "only-b")
	wsAdmin := scopeCall{g, []RoleAssignment{{ID: "a", Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "ws-a"}}}}
	manager := scopeCall{g, []RoleAssignment{{ID: "m", Role: workbenchWorkspaceManager, Scope: Scope{WorkspaceID: "ws-a"}}}}
	nobody := scopeCall{g, nil}

	// Own Project is readable.
	p := wsAdmin.ok(t, 200, getProject, "GET", "/", nil, "workspace_id", "ws-a", "project_id", first).body.(Project)
	if p.WorkspaceID != "ws-a" || p.ID != first {
		t.Fatalf("unexpected Project: %+v", p)
	}
	wsAdmin.ok(t, 200, getProject, "GET", "/", nil, "workspace_id", "ws-a", "project_id", second)
	// Another Workspace: same Slug, a Project only it has, the Workspace itself and its listing.
	wsAdmin.fails(t, errNotFound, getProject, "GET", "/", nil, "workspace_id", "ws-b", "project_id", other)
	wsAdmin.fails(t, errNotFound, getProject, "GET", "/", nil, "workspace_id", "ws-b", "project_id", onlyB)
	wsAdmin.fails(t, errNotFound, listProjects, "GET", "/", nil, "workspace_id", "ws-b")
	wsAdmin.fails(t, errNotFound, getWorkspace, "GET", "/", nil, "workspace_id", "ws-b")
	wsAdmin.fails(t, errNotFound, updateProject, "PATCH", "/", map[string]any{"name": "x"}, "workspace_id", "ws-b", "project_id", other)
	wsAdmin.fails(t, errNotFound, createProject, "POST", "/", map[string]any{"name": "x"}, "workspace_id", "ws-b")
	// Same Workspace, a Project that lives in the other one.
	wsAdmin.fails(t, errNotFound, getProject, "GET", "/", nil, "workspace_id", "ws-a", "project_id", onlyB)
	// Writes and workspace-wide actions need the right role.
	manager.fails(t, errForbidden, createProject, "POST", "/", map[string]any{"name": "x"}, "workspace_id", "ws-a")
	manager.fails(t, errForbidden, getProject, "GET", "/", nil, "workspace_id", "ws-a", "project_id", first)
	wsAdmin.fails(t, errForbidden, createWorkspace, "POST", "/", map[string]any{"id": "ws-new", "name": "x"})
	wsAdmin.fails(t, errForbidden, setWorkspaceStatus, "PUT", "/", map[string]any{"status": "archived", "reason": "x"}, "workspace_id", "ws-a")
	nobody.fails(t, errForbidden, getWorkspace, "GET", "/", nil, "workspace_id", "ws-a")
	nobody.fails(t, errForbidden, getProject, "GET", "/", nil, "workspace_id", "ws-a", "project_id", first)

	list := wsAdmin.ok(t, 200, listWorkspaces, "GET", "/v1/admin/workspaces", nil).body.(map[string][]WorkspaceRecord)["workspaces"]
	if len(list) != 1 || list[0].ID != "ws-a" {
		t.Fatalf("Workspace list leaks another scope: %+v", list)
	}
	projects := wsAdmin.ok(t, 200, listProjects, "GET", "/", nil, "workspace_id", "ws-a").body.(map[string][]Project)["projects"]
	if len(projects) != 2 {
		t.Fatalf("Project list has %d entries", len(projects))
	}
}
