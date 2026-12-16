package gateway

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const sp4W = "/v1/admin/workspaces/"

type sp4Fixture struct {
	t             *testing.T
	g, second     *Gateway
	sessions      map[string]string
	parent, child string
	owner         issuedKey
	base          fixture
}

// Keep role resolution in the Gateway. In particular, revoking a role must
// affect an already issued session and a request filed on another instance.
func newSP4Fixture(t *testing.T) *sp4Fixture {
	base, g, p, c := invocationFixture(t)
	owner := invocationKey(t, base, p)
	approveInvocation(t, g, owner, p, "direct")
	db := g.db
	releaseExec(t, db, "INSERT INTO gateway_workspaces(id,name) VALUES ('dest','Destination')")
	releaseExec(t, db, "UPDATE gateway_projects SET status='suspended' WHERE workspace_id='team' AND id=$1", c.ProjectID)
	releaseExec(t, db, `INSERT INTO gateway_subprojects(workspace_id,project_id,parent_workspace_id,parent_project_id,external_id,creator_access_client_id)
 VALUES ('team',$1,'team',$2,'case',$3)`, c.ProjectID, p.ProjectID, owner.Key.AccessClient)
	releaseExec(t, db, "UPDATE gateway_subproject_access SET can_rename=true,can_archive=true WHERE project_id=$1", c.ProjectID)
	if err := g.evaluationTx(t.Context(), func(op *operation) error {
		return op.ensureSubprojectMapping("team", owner.Key.AccessClient, c.ProjectID)
	}); err != nil {
		t.Fatal(err)
	}
	open := func() *Gateway {
		app := openEnterprise(t, base.config, AdminConfig{AgentResourcePolicyHostApprovals: base.withResourceHosts(routeNodeDirect, []Scope{c}, "worker").resourceHosts})
		app.ldap = &ldapLogin{issuer: "fixture", configID: "sp4"}
		return app
	}
	f := &sp4Fixture{t: t, g: open(), second: open(), sessions: map[string]string{}, parent: p.ProjectID, child: c.ProjectID, owner: owner, base: base}
	for id, workspaces := range map[string][]string{"source": {"team"}, "target": {"dest"}, "dual": {"team", "dest"}, "reader": {"team", "dest"}} {
		f.sessions[id] = rand.Text()
		releaseExec(t, db, "INSERT INTO gateway_admin_actors(id,issuer,subject) VALUES($1,'fixture',$1)", id)
		releaseExec(t, db, `INSERT INTO gateway_sessions(token_hash,expires_at,source,actor_id,ldap_config_id)
 VALUES($1,now()+interval '1 hour','ldap',$2,'sp4')`, tokenHash(f.sessions[id]), id)
		role := workbenchWorkspaceAdmin
		if id == "reader" {
			role = workbenchWorkspaceManager
		}
		for _, w := range workspaces {
			releaseExec(t, db, "INSERT INTO gateway_role_assignments(id,role,actor_id,workspace_id) VALUES($1,$2,$3,$4)", id+"-"+w, role, id, w)
		}
	}
	return f
}

type sp4Call struct {
	actor, path, key string
	body             crObject
}

func (f *sp4Fixture) run(g *Gateway, c sp4Call) *httptest.ResponseRecorder {
	method, body := "GET", ""
	if c.body != nil {
		method, body = "POST", crWire(c.body)
	}
	r := httptest.NewRequestWithContext(f.t.Context(), method, c.path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if c.key != "" {
		r.Header.Set("Idempotency-Key", c.key)
	}
	if c.actor == "owner" {
		r.Header.Set("Authorization", "Bearer "+f.owner.Token)
	} else {
		r.AddCookie(&http.Cookie{Name: adminCookie, Value: f.sessions[c.actor]})
	}
	w := httptest.NewRecorder()
	g.Handler().ServeHTTP(w, r)
	return w
}

func sp4Check(t *testing.T, w *httptest.ResponseRecorder, want ...int) crObject {
	t.Helper()
	var out crObject
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || !slices.Contains(want, w.Code) {
		t.Fatalf("HTTP %d want %v, error=%v decode=%v", w.Code, want, out["error"], err)
	}
	if w.Code == 404 && out["error"].(crObject)["code"] != "project_inaccessible" {
		t.Fatal("unmasked scope error", out["error"])
	}
	return out
}

func (f *sp4Fixture) call(c sp4Call, want ...int) crObject {
	f.t.Helper()
	return sp4Check(f.t, f.run(f.g, c), want...)
}

func (f *sp4Fixture) count(want int, q string, args ...any) {
	f.t.Helper()
	var n int
	if err := f.g.db.QueryRow(q, args...).Scan(&n); err != nil || n != want {
		f.t.Fatalf("%s: count=%d want=%d err=%v", q, n, want, err)
	}
}

func (f *sp4Fixture) project(w string) string { return sp4W + w + "/projects/" + f.child }

func (f *sp4Fixture) proposal(actor, from, to, key string, immediate bool) sp4Call {
	f.t.Helper()
	path := f.project(from) + "/transfers"
	v := f.call(sp4Call{actor: actor, path: path}, 200)
	if len(v) != 6 || !slices.Contains(array(v, "targets"), any(to)) || array(v, "canAcceptImmediately") == nil ||
		slices.Contains(array(v, "canAcceptImmediately"), any(to)) != (actor == "dual") || v["requirements"] != float64(1) || v["runningTasks"] != float64(0) {
		f.t.Fatal("invalid transfer options", v)
	}
	return sp4Call{actor, path, key, crObject{"targetWorkspaceId": to, "reason": "request-" + key, "epoch": v["epoch"], "revision": v["revision"], "acceptImmediately": immediate}}
}

func (f *sp4Fixture) pending(key string) crObject {
	f.t.Helper()
	c := f.proposal("source", "team", "dest", key, false)
	v := f.call(c, 200)
	if len(v) != 11 || regString(v, "transferId") == "" || v["status"] != "pending" || v["sourceWorkspaceId"] != "team" || v["targetWorkspaceId"] != "dest" || v["projectId"] != f.child ||
		v["reason"] != c.body["reason"] || v["decisionReason"] != "" || v["epoch"] != float64(1) || v["revision"] != c.body["revision"] || v["requirements"] != float64(1) || v["runningTasks"] != float64(0) {
		f.t.Fatal("invalid transfer", v)
	}
	if replay := sp4Check(f.t, f.run(f.second, c), 200); !reflect.DeepEqual(replay, v) {
		f.t.Fatal("proposal replay changed")
	}
	f.listed("target", "dest", v)
	return v
}

func (f *sp4Fixture) listed(actor, w string, v crObject) {
	f.t.Helper()
	out := f.call(sp4Call{actor: actor, path: sp4W + w + "/transfers"}, 200)
	n := 0
	for _, r := range array(out, "transfers") {
		if r.(crObject)["transferId"] == v["transferId"] {
			if !reflect.DeepEqual(r, v) {
				f.t.Fatal("transfer projection changed", r)
			}
			n++
		}
	}
	if len(out) != 1 || n != 1 {
		f.t.Fatalf("transfer listed %d times", n)
	}
}

func sp4Decision(v crObject, action string) sp4Call {
	actor, w := "target", v["targetWorkspaceId"].(string)
	if action == "cancel" {
		actor, w = "source", v["sourceWorkspaceId"].(string)
	}
	return sp4Call{actor: actor, path: sp4W + w + "/transfers/" + regString(v, "transferId") + "/" + action, body: crObject{"epoch": v["epoch"], "revision": v["revision"], "reason": action + "-review"}}
}

func (f *sp4Fixture) decide(v crObject, action, status string) crObject {
	f.t.Helper()
	c := sp4Decision(v, action)
	out := f.call(c, 200)
	expected := without(v, "status", "decisionReason")
	expected["status"], expected["decisionReason"] = status, c.body["reason"]
	if !reflect.DeepEqual(out, expected) || !reflect.DeepEqual(out, sp4Check(f.t, f.run(f.second, c), 200)) {
		f.t.Fatal("decision or replay changed transfer", out)
	}
	return out
}

func (f *sp4Fixture) epoch(w string, n int) {
	f.t.Helper()
	f.count(1, `SELECT count(*) FROM gateway_subprojects WHERE project_id=$1 AND workspace_id=$2 AND epoch=$3 AND parent_workspace_id='team' AND parent_project_id=$4 AND creator_access_client_id=$5`, f.child, w, n, f.parent, f.owner.Key.AccessClient)
	f.count(n, "SELECT count(*) FROM gateway_subproject_epochs WHERE project_id=$1", f.child)
	f.count(n, `SELECT count(*) FROM gateway_subproject_epochs WHERE project_id=$1 AND (ended_at IS NULL)=(epoch=$2) AND workspace_id=CASE WHEN epoch=2 THEN 'dest' ELSE 'team' END`, f.child, n)
}
