package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/whippet/corgi/internal/catalog"
	cp "github.com/whippet/corgi/internal/controlplane"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/testdb"
)

const accessProject = "prj_11111111-1111-1111-1111-111111111111"
const accessGrants = `[{"projectId":"` + accessProject + `","actions":["read"],"targets":[],"enabled":true,"createSubproject":false}]`

type accessFixture struct {
	t            *testing.T
	db           *pgxpool.Pool
	ids          *identity.Store
	handler      http.Handler
	cookie, csrf string
}

func newAccessFixture(t *testing.T) accessFixture {
	ctx := t.Context()
	db, err := database.Open(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	ids := identity.New(db)
	for _, err := range []error{
		ids.PutWorkspace(ctx, identity.Workspace{ID: "w", Name: "W", Enabled: true}),
		ids.CreateAdmin(ctx, identity.AdminUser{ID: "alice", Login: "alice", Enabled: true}, ""),
		ids.SetRole(ctx, "alice", identity.Assignment{Scope: identity.Scope{WorkspaceID: "w"}, Role: "workspace admin"}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	err = (catalog.Store{Pool: db}).CreateProject(ctx, catalog.Project{
		Scope: catalog.Scope{WorkspaceID: "w", ProjectID: accessProject}, Slug: "project", Name: "Project", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	sess, cookie, err := ids.StartSession(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	handler := cp.New(cp.Config{Admin: cp.Admin{
		Sessions: identity.Admin{Store: ids, Origin: "http://localhost"},
		Authorize: func(ctx context.Context, c cp.Command) error {
			return ids.RequireRole(ctx, c.Actor, identity.Scope{WorkspaceID: c.Path["workspaceId"]}, "workspace admin")
		},
		Operations: gateway{ids: ids}.accessAdminOperations(),
	}})
	return accessFixture{t, db, ids, handler, cookie, sess.CSRF}
}

func (f accessFixture) call(method, path, body string, status int) map[string]any {
	f.t.Helper()
	r := httptest.NewRequest(method, "http://localhost/v1/admin/workspaces/"+path, strings.NewReader(body))
	r.AddCookie(&http.Cookie{Name: identity.SessionCookie, Value: f.cookie})
	r.Header.Set("Origin", "http://localhost")
	r.Header.Set("X-CSRF-Token", f.csrf)
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != status {
		f.t.Fatalf("%s %s got %d want %d", method, path, w.Code, status)
	}
	var out map[string]any
	if status != 204 && json.Unmarshal(w.Body.Bytes(), &out) != nil {
		f.t.Fatal("invalid response")
	}
	return out
}

func (f accessFixture) auth(token string, want bool) {
	f.t.Helper()
	_, err := f.ids.AuthenticateKey(f.t.Context(), identity.Scope{WorkspaceID: "w", ProjectID: accessProject}, token)
	if (err == nil) != want {
		f.t.Fatalf("want authenticated %v, got %v", want, err)
	}
}

func TestAdminAccessHTTP(t *testing.T) {
	f := newAccessFixture(t)
	clients, keys := "w/access-clients", "w/api-keys"
	f.call("GET", "other/api-keys", "", 403)
	f.call("GET", clients, "", 200)
	put := `{"name":"service","enabled":true,"revision":0,"grants":` + accessGrants + `}`
	f.call("PUT", clients+"/ac_service", put, 200)
	f.call("PUT", clients+"/ac_service", put, 409)
	f.call("GET", clients, "", 200)
	f.call("GET", keys, "", 200)
	issue := `{"accessClient":"ac_service","name":"key","owner":"bob","owningTeam":"team","environment":"non_prod","revision":0,"grants":` + accessGrants + `}`
	result := f.call("POST", keys, issue, 201)
	token := result["token"].(string)
	f.auth(token, true)
	line := keys + "/" + result["key"].(map[string]any)["lineageId"].(string)
	f.call("GET", keys, "", 200)
	if f.call("GET", line, "", 200)["lastUsedAt"] == nil {
		t.Fatal("missing last use")
	}
	f.call("PATCH", line, `{"name":"edited","revision":1}`, 200)
	f.call("POST", line+"/suspend", `{"reason":"idle","revision":2}`, 200)
	f.auth(token, false)
	f.call("POST", line+"/resume", `{"reason":"ok","revision":3}`, 200)
	f.auth(token, true)
	if f.call("POST", line+"/claim", `{"revision":4}`, 200)["owner"] != "alice" {
		t.Fatal("claim")
	}
	rotated := f.call("POST", line+"/rotate", `{"revision":5}`, 201)["token"].(string)
	f.auth(token, false)
	f.auth(rotated, true)
	f.call("POST", line+"/revoke", `{"revision":6}`, 200)
	f.auth(rotated, false)
	issued := f.call("POST", keys, strings.Replace(issue, "revision\":0", "revision\":7", 1), 201)
	f.call("POST", clients+"/ac_service/revoke-all", `{"reason":"offboard"}`, 204)
	f.auth(issued["token"].(string), false)
}

func TestAdminAccessOverlap(t *testing.T) {
	f := newAccessFixture(t)
	issue := `{"name":"key","owner":"bob","owningTeam":"team","environment":"non_prod","revision":0,"grants":` + accessGrants + `}`
	result := f.call("POST", "w/api-keys", issue, 201)
	token := result["token"].(string)
	line := "w/api-keys/" + result["key"].(map[string]any)["lineageId"].(string)
	rotated := f.call("POST", line+"/rotate", `{"overlapDays":1,"revision":1}`, 201)["token"].(string)
	f.auth(token, true)
	f.auth(rotated, true)
	f.call("PATCH", line, `{"revision":2,"grants":[]}`, 200)
	f.auth(token, false)
	f.auth(rotated, false)
}
