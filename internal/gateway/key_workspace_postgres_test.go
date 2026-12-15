package gateway

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/testdb"
)

const keyPath = "/v1/admin/workspaces/one/api-keys"
const projectA = "prj_00000000-0000-4000-8000-000000000001"
const projectB = "prj_00000000-0000-4000-8000-000000000002"
const projectD = "prj_00000000-0000-4000-8000-000000000004"
const grantA = `{"projectId":"` + projectA + `","enabled":true,"actions":["invoke"],"targets":["x"]}`
const grantB = `{"projectId":"` + projectB + `","enabled":true,"actions":["read"],"targets":["y"]}`
const keyIssueBody = `{"revision":0,"name":"demo","environment":"non_prod","owner":"alice","owningTeam":"team","grants":[` + grantA + "," + grantB + `]}`

func keyFixture(t *testing.T) *Gateway {
	t.Helper()
	db, err := sql.Open("postgres", testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	_, err = db.Exec(`INSERT INTO gateway_workspaces(id,name) VALUES ('one','One'),('two','Two');
 INSERT INTO gateway_projects(workspace_id,id,slug,name,background,policy,policy_version,limits)
 SELECT w,p,s,s,'','{}',1,'{"max_concurrency":5}' FROM (VALUES ('one','` + projectA + `','alpha'),('one','` + projectB + `','beta'),('two','` + projectD + `','alpha')) v(w,p,s)`)
	if err != nil {
		t.Fatal(err)
	}
	g := &Gateway{db: db, mux: http.NewServeMux(), keyRateLimits: newKeyRateLimiter(), adminIdentity: func(r *http.Request) (AdminIdentity, error) {
		id := r.Header.Get("X-Actor")
		if id == "" {
			id = r.Header.Get("X-Fixture-Actor")
		}
		if id == "" {
			return AdminIdentity{}, nil
		}
		a := RoleAssignment{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "one"}}
		if id == "manager" {
			a.Role = workbenchWorkspaceManager
		}
		if id == "auditor" {
			a = RoleAssignment{Role: workbenchAudit, Scope: Scope{WorkspaceID: "two"}, Permissions: []string{PermissionKeyLeakReport}}
		}
		if id == "root" || id == "platform" {
			a = bootstrapAssignment()
		}
		return AdminIdentity{Actor: Actor{Kind: "human", ID: id}, Assignments: []RoleAssignment{a}}, nil
	}}
	g.workspaceKeyRoutes()
	g.route("PUT /v1/admin/workspaces/{workspace_id}/projects/{project_id}/consumers/{consumer_id}", workbenchKeyIssue, "consumer.update", putConsumer)
	g.keyHandoverRoutes()
	g.costRoutes()
	g.governanceSettingsRoutes()
	return g
}

func keyCall(t *testing.T, g *Gateway, id, method, path, body string, want int) map[string]any {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("X-Actor", id)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	g.mux.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s got %d want %d", method, path, w.Code, want)
	}
	var v map[string]any
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
	}
	return v
}

func TestPA12Workspace(t *testing.T) {
	g := keyFixture(t)
	v := keyCall(t, g, "alice", "POST", keyPath, keyIssueBody, 201)
	if !strings.HasPrefix(v["token"].(string), "corgi_test_") {
		t.Fatal("bad prefix")
	}
}

func TestPA12Format(t *testing.T) {
	if _, err := new(operation).resolveConsumer(""); err != errUnauthenticated {
		t.Fatal("missing request accepted")
	}
	body := strings.Repeat("A", 43)
	suffix := body + "_" + projectKeyChecksum(body)
	if validProjectKeyV2("gw_project_"+suffix) || !validProjectKeyV2("corgi_live_"+suffix) || !validProjectKeyV2("corgi_test_"+suffix) {
		t.Fatal("wrong credential format")
	}
}

func resolvePA12(t *testing.T, g *Gateway, token, project, path string, want error) principal {
	t.Helper()
	tx, now, err := g.transaction(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	r := httptest.NewRequest("GET", path, nil)
	r.SetPathValue("project", project)
	op := operation{ctx: t.Context(), tx: tx, now: now, request: r, gateway: g}
	p, err := op.resolveConsumer(token)
	if err != want {
		t.Fatalf("scope %q got %v want %v", project, err, want)
	}
	if err == nil {
		if err := op.commit(); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func issuePA12(t *testing.T, g *Gateway) (string, string) {
	t.Helper()
	v := keyCall(t, g, "alice", "POST", keyPath, keyIssueBody, 201)
	return keyPath + "/" + v["key"].(map[string]any)["lineageId"].(string), v["token"].(string)
}

func TestPA12Scope(t *testing.T) {
	g := keyFixture(t)
	keyCall(t, g, "manager", "POST", keyPath, keyIssueBody, 403)
	keyCall(t, g, "alice", "POST", strings.Replace(keyPath, "one", "two", 1), keyIssueBody, 404)
	keyCall(t, g, "alice", "POST", keyPath, strings.Replace(keyIssueBody, projectB, projectD, 1), 404)
	keyCall(t, g, "alice", "POST", keyPath, strings.Replace(keyIssueBody, projectB, projectA, 1), 400)
	path, token := issuePA12(t, g)
	for _, url := range []string{"/v1/handshake", "/v1/projects"} {
		p := resolvePA12(t, g, token, "", url, nil)
		if p.Actor.Kind != "consumer" || p.WorkspaceID != "one" || p.ProjectID != "" || p.keyID == "" || p.keyLineageID == "" || p.UserID != "" {
			t.Fatal("incorrect key scope")
		}
	}
	resolvePA12(t, g, token, "", "/v1/agents", errProjectInaccessible)
	a := resolvePA12(t, g, token, "alpha", "/", nil)
	b := resolvePA12(t, g, token, projectB, "/", nil)
	if a.ProjectID != projectA || a.principalID == b.principalID || a.consumerID == b.consumerID || a.consumerID == a.keyLineageID || !a.allows("invoke", "x") || a.allows("read", "y") || !b.allows("read", "y") || b.allows("invoke", "x") {
		t.Fatal("incorrect project grant")
	}
	keyCall(t, g, "alice", "PUT", "/v1/admin/workspaces/one/projects/"+projectA+"/consumers/"+a.consumerID, grantWithoutProject(), 404)
	for _, bad := range []string{projectD, "unknown"} {
		resolvePA12(t, g, token, bad, "/", errProjectInaccessible)
	}
	keyCall(t, g, "alice", "PATCH", path, `{"revision":1,"grants":[`+grantA+","+strings.Replace(grantB, projectB, projectD, 1)+`]}`, 404)
	keyCall(t, g, "alice", "PATCH", path, `{"revision":1,"grants":null}`, 400)
	keyCall(t, g, "alice", "PATCH", path, `{"revision":1,"name":"demo"}`, 200)
	keyCall(t, g, "alice", "PATCH", path, `{"revision":1,"grants":[`+grantB+`]}`, 200)
	keyCall(t, g, "bob", "PATCH", path, `{"revision":1,"name":"lost"}`, 409)
	resolvePA12(t, g, token, projectA, "/", errProjectInaccessible)
	if resolvePA12(t, g, token, "beta", "/", nil).principalID != b.principalID {
		t.Fatal("sibling principal changed")
	}
	keyCall(t, g, "bob", "PATCH", path, `{"revision":2,"grants":[`+grantA+`]}`, 200)
	if resolvePA12(t, g, token, projectA, "/", nil).principalID != a.principalID {
		t.Fatal("principal changed after re-grant")
	}
	resolvePA12(t, g, token, "beta", "/", errProjectInaccessible)
	for _, url := range []string{path, keyPath} {
		v := keyCall(t, g, "alice", "GET", url, "", 200)
		raw, _ := json.Marshal(v)
		if strings.Contains(string(raw), token) || !strings.Contains(string(raw), "maskedKey") {
			t.Fatal("missing mask or token disclosed")
		}
		if url == keyPath && len(v["items"].([]any)) != 1 {
			t.Fatal("wrong list")
		}
	}
}

func grantWithoutProject() string { return `{"enabled":true,"actions":["read"],"targets":["*"]}` }

func TestPA12ConcurrentRevision(t *testing.T) {
	g := keyFixture(t)
	path, _ := issuePA12(t, g)
	peer := &Gateway{db: g.db, mux: http.NewServeMux(), adminIdentity: g.adminIdentity}
	peer.workspaceKeyRoutes()
	start := make(chan struct{})
	done := make(chan int, 2)
	for id, instance := range map[string]*Gateway{"alice": g, "bob": peer} {
		go func() {
			r := httptest.NewRequest("PATCH", path, strings.NewReader(`{"revision":1,"name":"`+id+`"}`))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-Actor", id)
			w := httptest.NewRecorder()
			<-start
			instance.ServeHTTP(w, r)
			done <- w.Code
		}()
	}
	close(start)
	a, b := <-done, <-done
	if min(a, b) != 200 || max(a, b) != 409 {
		t.Fatal(a, b)
	}
	k := keyCall(t, g, "bob", "GET", path, "", 200)
	if k["revision"] != float64(2) || len(k["grants"].([]any)) != 2 {
		t.Fatal("stale change or lost grants")
	}
}

func TestPA12RevokeAllAndProjectStatus(t *testing.T) {
	g := keyFixture(t)
	path, token := issuePA12(t, g)
	if _, err := g.db.Exec("UPDATE gateway_projects SET status='suspended' WHERE id=$1", projectA); err != nil {
		t.Fatal(err)
	}
	resolvePA12(t, g, token, "alpha", "/", nil)
	if _, err := g.db.Exec("UPDATE gateway_projects SET status='archived' WHERE id=$1", projectA); err != nil {
		t.Fatal(err)
	}
	resolvePA12(t, g, token, "alpha", "/", errProjectInaccessible)
	resolvePA12(t, g, token, "beta", "/", nil)
	keyCall(t, g, "alice", "PATCH", path, `{"revision":1,"grants":[{"projectId":"`+projectB+`","enabled":false,"createSubproject":true}]}`, 200)
	resolvePA12(t, g, token, "beta", "/", errProjectInaccessible)
	resolvePA12(t, g, token, "", "/v1/projects", nil)
	var count int
	if err := g.db.QueryRow("SELECT count(*) FROM gateway_consumers WHERE enabled OR create_subproject").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}

func TestPA12Validation(t *testing.T) {
	g := keyFixture(t)
	for _, bad := range []string{
		strings.Replace(keyIssueBody, `"revision":0,`, "", 1),
		strings.Replace(keyIssueBody, `"owningTeam":"team",`, "", 1),
		strings.Replace(keyIssueBody, `"owner":"alice",`, "", 1),
		strings.Replace(keyIssueBody, `"invoke"`, `"admin"`, 1),
		strings.Replace(keyIssueBody, `"x"`, `"*","x"`, 1),
		strings.Replace(keyIssueBody, `"name"`, `"expiresAt":"2999-01-01T00:00:00Z","name"`, 1),
		strings.Replace(keyIssueBody, grantA+","+grantB, "", 1),
	} {
		keyCall(t, g, "alice", "POST", keyPath, bad, 400)
	}
	path, token := issuePA12(t, g)
	keyCall(t, g, "alice", "POST", path+"/rotate", `{"revision":1,"expiresAt":"2999-01-01T00:00:00Z"}`, 400)
	keyCall(t, g, "alice", "PATCH", path, `{"revision":1,"description":"updated","owner":"bob"}`, 200)
	keyCall(t, g, "alice", "POST", path+"/rotate", `{"revision":2}`, 201)
	resolvePA12(t, g, token, "alpha", "/", nil)
}
