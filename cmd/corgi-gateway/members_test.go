package main

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/config"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/testdb"
)

func TestCreateFirstAdmin(t *testing.T) {
	dsn := testdb.New(t)
	t.Setenv("GATEWAY_DATABASE_URL", dsn)
	t.Setenv("GATEWAY_ADMIN_USER", "root")
	db, err := database.Open(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	create := func(args ...string) error { return createAdmin(t.Context(), args, new(bytes.Buffer)) }
	for _, args := range [][]string{{}, {"--workspace", "a b"}, {"--workspace", "main", "--directory-subject", "cn=x"}} {
		if create(args...) == nil {
			t.Fatalf("accepted %q", args)
		}
	}
	if err = create("--workspace", "main", "--workspace-name", "Main"); err != nil {
		t.Fatal(err)
	}
	if err = create("--user", "second", "--workspace", "main"); err == nil || !strings.Contains(err.Error(), "superadmin") {
		t.Fatalf("a second first administrator: %v", err)
	}
	ids := identity.New(db)
	if members, err := ids.Members(t.Context(), "main"); err != nil || len(members) != 1 || members[0].UserID != "root" || members[0].Role != "superadmin" {
		t.Fatalf("members = %+v, %v", members, err)
	}
	var recorded string
	if err = db.QueryRow(t.Context(), "SELECT actor_kind||' '||action||' '||subject FROM governance_audit_logs").Scan(&recorded); err != nil || recorded != "system createAdmin root" {
		t.Fatalf("audit = %q, %v", recorded, err)
	}

	// The command also restores access after every superadmin was disabled.
	if _, err = db.Exec(t.Context(), "UPDATE identity_admin_users SET enabled=false"); err != nil {
		t.Fatal(err)
	}
	if err = create("--workspace", "main"); err != nil {
		t.Fatal(err)
	}
	if _, _, err = ids.StartSession(t.Context(), "root"); err != nil {
		t.Fatal(err)
	}
}

func TestMemberRules(t *testing.T) {
	g, as := newConsoles(t, map[string]identity.Assignment{
		"root":  {Scope: identity.Scope{WorkspaceID: "w"}, Role: "superadmin"},
		"local": {Scope: identity.Scope{WorkspaceID: "w"}, Role: "workspace admin"},
		"dev":   {Scope: identity.Scope{WorkspaceID: "w"}, Role: "member"},
	})
	projects := []string{}
	for i := range 2 {
		id := fmt.Sprintf("prj_%d1111111-1111-4111-8111-111111111111", i+1)
		projects = append(projects, id)
		if err := g.catalog.CreateProject(t.Context(), catalog.Project{Scope: catalog.Scope{WorkspaceID: "w", ProjectID: id}, Slug: fmt.Sprint("proj-", i), Name: id, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	const users, members = "/v1/admin/users", "/v1/admin/workspaces/w/members"
	root, local, dev := as["root"], as["local"], as["dev"]

	local.call("GET", users, "", 403)
	local.call("POST", users, `{"id":"x","login":"x"}`, 403)
	root.call("POST", users, `{"id":"dev","login":"other"}`, 409)
	root.call("POST", users, `{"id":"x","login":"x","directorySubject":"cn=x"}`, 400) // No directory is configured.
	local.call("PUT", members+"/nobody", `{"role":"member"}`, 404)
	local.call("PUT", members+"/dev", `{"role":"superadmin"}`, 403)
	local.call("PUT", members+"/dev", `{"role":"owner"}`, 400)
	local.call("PUT", members+"/root", `{"role":"member"}`, 403)
	local.call("DELETE", members+"/root", "", 403)
	local.call("PUT", members+"/local", `{"role":"audit"}`, 409)
	root.call("DELETE", members+"/root", "", 409)
	root.call("PATCH", users+"/root", `{"enabled":false}`, 409)
	dev.call("GET", members, "", 403)

	// A member works only in the projects assigned to it.
	list := func(c console) int {
		return len(c.call("GET", "/v1/admin/workspaces/w/projects", "", 200)["projects"].([]any))
	}
	local.call("PUT", members+"/dev", `{"role":"member","projects":[{"projectId":"missing","role":"project admin"}]}`, 400)
	if n := list(dev); n != 0 {
		t.Fatalf("a new member sees %d projects", n)
	}
	got := local.call("PUT", members+"/dev", `{"role":"member","projects":[{"projectId":"`+projects[0]+`","role":"project admin"}]}`, 200)
	if len(got["projects"].([]any)) != 1 || list(dev) != 1 || list(local) != 2 {
		t.Fatalf("member = %+v, sees %d projects", got, list(dev))
	}
	dev.call("GET", "/v1/admin/workspaces/w/projects/"+projects[0], "", 200)
	dev.call("GET", "/v1/admin/workspaces/w/projects/"+projects[1], "", 403)
	if got = local.call("PUT", members+"/dev", `{"role":"audit"}`, 200); len(got["projects"].([]any)) != 1 {
		t.Fatalf("a role change without projects dropped them: %+v", got)
	}

	root.call("PATCH", users+"/dev", `{"enabled":false}`, 200) // Ends the session as well.
	dev.call("GET", "/v1/admin/session", "", 403)
	local.call("DELETE", members+"/dev", "", 204)
	local.call("DELETE", members+"/dev", "", 404)

	// Company accounts usually sign in with an email address.
	root.call("POST", users, `{"id":"mail","login":"mail@example.org"}`, 201)
	if got = local.call("PUT", members+"/mail", `{"role":"member"}`, 200); got["login"] != "mail@example.org" {
		t.Fatalf("member = %+v", got)
	}
	local.call("GET", members, "", 200)
	root.call("GET", users, "", 200)
	local.call("DELETE", members+"/mail", "", 204)

	// With a second superadmin the first one can leave.
	local.call("PUT", members+"/local", `{"role":"superadmin"}`, 409)
	root.call("PUT", members+"/local", `{"role":"superadmin"}`, 200)
	local.call("PUT", members+"/root", `{"role":"audit"}`, 200)
}

func TestHealth(t *testing.T) {
	db, err := database.Open(t.Context(), testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	g := gateway{pool: db, redis: openTestRedis(t)}
	get := func(mode config.Mode, path string) *httptest.ResponseRecorder {
		t.Helper()
		mux, w := http.NewServeMux(), httptest.NewRecorder()
		g.mountHealth(mux)
		if mode == config.Worker { // The only handler of a worker.
			h, err := g.handler(mode)
			if err != nil {
				t.Fatal(err)
			}
			mux = http.NewServeMux()
			mux.Handle("/", h)
		}
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	for _, mode := range []config.Mode{config.All, config.Worker} {
		for _, path := range []string{"/healthz", "/readyz"} {
			if w := get(mode, path); w.Code != 200 || !strings.Contains(w.Body.String(), `"status":"ok"`) {
				t.Fatalf("%s %s = %d %s", mode, path, w.Code, w.Body)
			}
		}
	}
	if w := get(config.Worker, "/v1/.well-known/jwks.json"); w.Code != 404 {
		t.Fatalf("a worker answered %d", w.Code)
	}
	_ = g.redis.Close()
	if w := get(config.All, "/readyz"); w.Code != 503 || strings.TrimSpace(w.Body.String()) != `{"database":"ok","redis":"unavailable","status":"unavailable"}` {
		t.Fatalf("without Redis = %d %s", w.Code, w.Body)
	}
	if w := get(config.All, "/healthz"); w.Code != 200 {
		t.Fatalf("the process is alive but answered %d", w.Code)
	}
}
