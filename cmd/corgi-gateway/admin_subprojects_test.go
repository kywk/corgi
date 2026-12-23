package main

import (
	"context"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/whippet/corgi/internal/catalog"
	cp "github.com/whippet/corgi/internal/controlplane"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/testdb"
)

const parentID = "prj_00000000-0000-4000-8000-000000000001"
const childID = "prj_00000000-0000-4000-8000-000000000002"

func adminPageFixture(t *testing.T) gateway {
	ctx := t.Context()
	db, err := database.Open(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	ids, cat := identity.New(db), catalog.Store{Pool: db}
	q := catalog.Scope{WorkspaceID: "w", ProjectID: parentID}
	for _, err := range []error{
		ids.PutWorkspace(ctx, identity.Workspace{ID: "w", Name: "Workspace", Enabled: true}),
		ids.CreateAdmin(ctx, identity.AdminUser{ID: "admin", Login: "admin", Enabled: true}),
		ids.SetRole(ctx, "admin", identity.Assignment{Scope: identity.Scope{WorkspaceID: "w"}, Role: "workspace admin"}),
		cat.CreateProject(ctx, catalog.Project{Scope: q, Slug: "parent", Name: "Parent", Enabled: true}),
		cat.CreateSubproject(ctx, q, childID, "case", "child", "Child"),
		ids.PutClient(ctx, identity.AccessClient{WorkspaceID: "w", ClientID: "ac_demo", Name: "Demo", Enabled: true}),
		ids.ReplaceGrants(ctx, identity.ClientRef{WorkspaceID: "w", ClientID: "ac_demo"}, []string{parentID}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return gateway{pool: db, ids: ids, catalog: cat}
}

func pageRequest(t *testing.T, g gateway) func(string, string, string, int) map[string]any {
	ops := g.subprojectAdminOperations()
	maps.Copy(ops, g.resourceAdminOperations())
	srv := httptest.NewUnstartedServer(nil)
	origin := "http://" + srv.Listener.Addr().String()
	admin := cp.Admin{Sessions: identity.Admin{Store: g.ids, Origin: origin}, Operations: ops, Authorize: func(_ context.Context, c cp.Command) error {
		if c.Actor != "admin" || c.Path["workspaceId"] != "w" {
			return identity.ErrDenied
		}
		return nil
	}}
	srv.Config.Handler = checked(t, cp.New(cp.Config{Admin: admin}))
	srv.Start()
	t.Cleanup(srv.Close)
	session, token, err := g.ids.StartSession(t.Context(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	ck := &http.Cookie{Name: identity.SessionCookie, Value: token}
	return func(method, path, body string, want int) map[string]any {
		t.Helper()
		return doAdminJSON(t, srv, origin, ck, session.CSRF, method, "/v1/admin/workspaces/w/projects/"+path, body, want)
	}
}

func TestAdminChildContract(t *testing.T) {
	call := pageRequest(t, adminPageFixture(t))
	call("PATCH", parentID+"/subproject-policy", `{"revision":1,"limit":2,"accessClient":"ac_demo","createSubproject":true}`, 200)
	o := call("GET", parentID+"/subprojects", "", 200)
	if o["limit"] != float64(2) || len(o["subprojects"].([]any)) != 1 {
		t.Fatal(o)
	}
	path := childID + "/subproject-access"
	g := call("POST", path, `{"sourceWorkspaceId":"w","accessClient":"ac_demo","revision":1,"independent":true,"denied":false,"rename":true,"archive":true,"reason":"grant"}`, 201)
	call("GET", path, "", 200)
	call("PATCH", path+"/"+g["grantId"].(string), `{"revision":1,"independent":false,"denied":true,"rename":false,"archive":false,"reason":"stop"}`, 200)
	call("PATCH", childID+"/subproject", `{"name":"New","revision":2}`, 200)
	call("POST", childID+"/subproject/archive", `{"reason":"retire","revision":3}`, 200)
}
