package main

import (
	"crypto/ed25519"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/events"
	"github.com/whippet/corgi/internal/governance"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/scheduler"
	"github.com/whippet/corgi/internal/testdb"
)

// console calls the management API as one administrator.
type console struct {
	t            *testing.T
	srv          *httptest.Server
	ck           *http.Cookie
	origin, csrf string
}

func (c console) call(method, path, body string, want int) map[string]any {
	c.t.Helper()
	return doAdminJSON(c.t, c.srv, c.origin, c.ck, c.csrf, method, path, body, want)
}

// raw returns a successful answer unparsed. Some lists have no envelope.
func (c console) raw(method, path string) []byte {
	c.t.Helper()
	return sendAdmin(c.t, c.srv, c.origin, c.ck, c.csrf, method, path, "", 200)
}

// newConsoles signs in each administrator with the given role.
func newConsoles(t *testing.T, roles map[string]identity.Assignment) (gateway, map[string]console) {
	t.Helper()
	db, err := database.Open(t.Context(), testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	g := gateway{pool: db, engine: &scheduler.Engine{DB: db, Key: key, KeyID: "k"}, ids: identity.New(db), catalog: catalog.Store{Pool: db}, events: events.Store{Pool: db}, secrets: eventSecrets("12345678901234567890123456789012")}
	for _, id := range []string{"w", "other"} {
		if err := g.ids.PutWorkspace(t.Context(), identity.Workspace{ID: id, Name: id, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	out := map[string]console{}
	for actor, role := range roles {
		if err := g.ids.CreateAdmin(t.Context(), identity.AdminUser{ID: actor, Login: actor, Enabled: true}); err != nil {
			t.Fatal(err)
		}
		if err := g.ids.SetRole(t.Context(), actor, role); err != nil {
			t.Fatal(err)
		}
		srv, ck, csrf := newAdminTestServer(t, g, actor)
		out[actor] = console{t: t, srv: srv, origin: "http://" + srv.Listener.Addr().String(), ck: ck, csrf: csrf}
	}
	return g, out
}

func TestWorkspaceLifecycle(t *testing.T) {
	ctx := t.Context()
	g, as := newConsoles(t, map[string]identity.Assignment{
		"root":  {Scope: identity.Scope{WorkspaceID: "w"}, Role: "superadmin"},
		"local": {Scope: identity.Scope{WorkspaceID: "w"}, Role: "workspace admin"},
	})
	const all, path = "/v1/admin/workspaces", "/v1/admin/workspaces/new"
	as["local"].call("POST", all, `{"id":"new","name":"New"}`, 403)
	if made := as["root"].call("POST", all, `{"id":"new","name":" New "}`, 201); made["name"] != "New" || made["status"] != "active" {
		t.Fatalf("created %+v", made)
	}
	as["root"].call("POST", all, `{"id":"new","name":"Again"}`, 409)
	as["local"].call("GET", path, "", 403)
	as["local"].call("PATCH", path, `{"name":"Mine"}`, 403)
	as["local"].call("PUT", "/v1/admin/workspaces/w/status", `{"status":"archived","reason":"done"}`, 403)
	if got := as["local"].call("PATCH", "/v1/admin/workspaces/w", `{"name":"Renamed"}`, 200); got["name"] != "Renamed" {
		t.Fatalf("renamed %+v", got)
	}
	if got := as["root"].call("PATCH", path, `{}`, 200); got["name"] != "New" {
		t.Fatalf("an empty change renamed the workspace: %+v", got)
	}

	q := catalog.Scope{WorkspaceID: "new", ProjectID: "prj_11111111-1111-4111-8111-111111111111"}
	project := catalog.Project{Scope: q, Slug: "first", Name: "First", Enabled: true}
	if err := g.catalog.CreateProject(ctx, project); err != nil {
		t.Fatal(err)
	}
	as["root"].call("PUT", path+"/status", `{"status":"archived","reason":"done"}`, 409)
	if _, err := g.catalog.ArchiveProject(ctx, q, "done"); err != nil {
		t.Fatal(err)
	}
	as["root"].call("PUT", path+"/status", `{"status":"archived","reason":"done"}`, 200)
	as["root"].call("GET", path+"/projects", "", 403)
	if got := as["root"].call("GET", path, "", 200); got["status"] != "archived" {
		t.Fatalf("archived workspace = %+v", got)
	}
	count := func(query string) int { return len(as["root"].call("GET", all+query, "", 200)["workspaces"].([]any)) }
	if full, menu := count(""), count("?view=menu"); full != 2 || menu != 1 {
		t.Fatalf("full list %d, menu %d", full, menu)
	}
	project.ProjectID, project.Slug = "prj_22222222-2222-4222-8222-222222222222", "late"
	if err := g.catalog.CreateProject(ctx, project); err == nil {
		t.Fatal("created a project in an archived workspace")
	}
	as["root"].call("PUT", path+"/status", `{"status":"active","reason":"needed again"}`, 200)

	logs, err := governance.Store{Pool: g.pool}.AuditLogs(ctx, "new", "", 10)
	if err != nil || len(logs) != 3 || logs[0].Action != "putWorkspaceStatus" || logs[0].Actor != "root" {
		t.Fatalf("audit = %+v, err=%v", logs, err)
	}
}

func TestEventDeliveriesStayInScope(t *testing.T) {
	ctx := t.Context()
	g, as := newConsoles(t, map[string]identity.Assignment{
		"owner":    {Scope: identity.Scope{WorkspaceID: "w"}, Role: "workspace admin"},
		"stranger": {Scope: identity.Scope{WorkspaceID: "other"}, Role: "superadmin"},
	})
	for _, sql := range []string{
		`INSERT INTO catalog_projects(workspace_id,project_id,slug,name) VALUES('w','p1','p1','P1'),('w','p2','p2','P2')`,
		`INSERT INTO events_event_subscriptions(workspace_id,project_id,subscription_id,endpoint,secret_ref) VALUES
 ('w','p1','hook','https://example.org','old'),('w','p1','both','https://example.org','r'),('w','p2','both','https://example.org','r'),('w','p1','a2a:x','https://example.org','r')`,
		`INSERT INTO events_event_outbox(workspace_id,project_id,event_id,event_type,payload,published_at) VALUES('w','p1','evt','key.idle','{}',now())`,
		`INSERT INTO events_event_deliveries(workspace_id,project_id,event_id,subscription_id,delivery_id,attempts,queued_at,next_attempt_at,last_status,last_error) VALUES
 ('w','p1','evt','hook','d1',9,now()-interval '2 days','infinity',503,'HTTP 503'),('w','p1','evt','a2a:x','d2',0,now(),now(),null,null)`,
	} {
		if _, err := g.pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	const hook, resend = "/v1/admin/event-subscriptions/hook", "/v1/admin/event-deliveries/"
	first := func() map[string]any {
		t.Helper()
		list := as["owner"].call("GET", hook+"/deliveries", "", 200)["deliveries"].([]any)
		if len(list) != 1 {
			t.Fatalf("deliveries = %+v", list)
		}
		return list[0].(map[string]any)
	}
	if d := first(); d["status"] != "dead" || d["lastStatus"] != float64(503) || d["nextAttemptAt"] != nil {
		t.Fatalf("delivery = %+v", d)
	}
	if d := as["owner"].call("POST", resend+"d1/redeliver", "", 202); d["status"] != "pending" || d["eventId"] != "evt" || d["nextAttemptAt"] == nil {
		t.Fatalf("redelivery = %+v", d)
	}

	secret := as["owner"].call("POST", hook+"/rotate-secret", "", 200)["secret"].(string)
	sub, err := g.events.Get(ctx, "w", "p1", "hook")
	if err != nil || sub.SecretRef == "old" {
		t.Fatalf("subscription = %+v, err=%v", sub, err)
	}
	if key, err := g.secrets.resolve(ctx, "w", "p1", sub.SecretRef); err != nil || string(key) != secret {
		t.Fatalf("the returned secret does not sign: %v", err)
	}
	var kept bool
	if err := g.pool.QueryRow(ctx, `SELECT previous_secret_ref='old' AND secret_rotated_at IS NOT NULL FROM events_event_subscriptions WHERE subscription_id='hook'`).Scan(&kept); err != nil || !kept {
		t.Fatalf("the replaced key was dropped: %v", err)
	}

	as["owner"].call("POST", "/v1/admin/event-subscriptions/both/rotate-secret", "", 409)
	as["owner"].call("POST", resend+"d2/redeliver", "", 404)
	as["stranger"].call("GET", hook+"/deliveries", "", 404)
	as["stranger"].call("POST", hook+"/rotate-secret", "", 404)
	as["stranger"].call("POST", resend+"d1/redeliver", "", 404)
	if _, err := g.pool.Exec(ctx, "UPDATE events_event_subscriptions SET enabled=false"); err != nil {
		t.Fatal(err)
	}
	as["owner"].call("POST", resend+"d1/redeliver", "", 409)
}
