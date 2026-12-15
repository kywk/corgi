package gateway

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func pa21Request(t *testing.T, g *Gateway, key, path, body string, want int) map[string]any {
	t.Helper()
	method := "GET"
	if body != "" {
		method = "POST"
	}
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+key)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	g.mux.ServeHTTP(w, r)
	if w.Code != want || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("%s got %d want %d, cache %q", path, w.Code, want, w.Header().Get("Cache-Control"))
	}
	var v map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestPA21Handshake(t *testing.T) {
	g := keyFixture(t)
	g.protocolRoutes()
	_, key := issuePA12(t, g)
	releaseExec(t, g.db, `UPDATE gateway_consumers SET actions='{invoke}' WHERE project_id=$1`, projectB)
	releaseExec(t, g.db, `UPDATE gateway_access_client_projects SET actions='{invoke}' WHERE project_id=$1`, projectB)
	const path = "/v1/handshake"
	for _, body := range []string{`{"projects":["alpha"]}`, `{"projects":[]}`, `{"projects":[null]}`, `{"projects":["bad name"]}`, `{"projects":["alpha"],"workspace":"two"}`} {
		pa21Request(t, g, key, path, body, 400)
	}
	pa21Request(t, g, "invalid", path, `{"projects":["alpha"]}`, 401)
	v := pa21Request(t, g, key, path, crHelloRefs("alpha", "missing", projectB, projectD), 200)
	projects, failures := v["projects"].([]any), v["errors"].([]any)
	if len(projects) != 2 || len(failures) != 2 || v["workspace"].(map[string]any)["id"] != "one" || v["apiKey"].(map[string]any)["name"] != "demo" {
		t.Fatal("wrong handshake scope")
	}
	for i, id := range []string{projectA, projectB} {
		p := projects[i].(map[string]any)
		e := failures[i].(map[string]any)
		permissions := p["permissions"].(map[string]any)
		if p["id"] != id || p["index"] != float64(i*2) || permissions["access"] != true ||
			permissions["createSubproject"] != false || fmt.Sprint(permissions["actions"]) != []string{"[invoke]", "[invoke]"}[i] ||
			e["traceId"] == nil || e["index"] != float64(i*2+1) || e["code"] != "project_inaccessible" {
			t.Fatal("wrong grant or error")
		}
	}
	if len(pa21Request(t, g, key, "/v1/projects", "", 200)["items"].([]any)) != 2 {
		t.Fatal("list")
	}
	if p := pa21Request(t, g, key, "/v1/projects/alpha", "", 200); len(p) != 4 || p["id"] != projectA {
		t.Fatal(p)
	}
	pa21Request(t, g, key, "/v1/projects/"+projectD+"/availability", "", 404)
}

func pa21Fixture(t *testing.T) (*Gateway, string, string) {
	t.Helper()
	g := keyFixture(t)
	g.publicBase = "https://gateway.example.invalid/prefix"
	g.protocolRoutes()
	const admin = "/v1/admin/workspaces/{workspace_id}/projects/{project_id}"
	for _, suffix := range []string{"/availability", "/publications/{alias}/availability"} {
		g.route("PUT "+admin+suffix, workbenchPublish, "publication.availability.update", projectAvailability)
	}
	_, limited := issuePA12(t, g)
	body := strings.Replace(keyIssueBody, `"revision":0`, `"revision":1`, 1)
	body = strings.Replace(body, grantA+","+grantB, `{"projectId":"`+projectA+`","enabled":true,"actions":["discover","invoke","resume"],"targets":["*"]},{"projectId":"`+projectB+`","enabled":true,"actions":["discover","invoke"],"targets":["x"]}`, 1)
	key := keyCall(t, g, "alice", "POST", keyPath, body, 201)["token"].(string)
	seedReleaseFixtureModel(t, g.db, "one")
	releaseExec(t, g.db, `INSERT INTO gateway_company_agents(id,name,enabled,capability,provider_id,model_id,model_route,model_requests,tools,harness,skills,pricing_kind,price_amount_minor,price_currency)
 SELECT id,id,true,'work','release-provider','assist','node_direct',1,'{}','','{}','free',0,'' FROM (VALUES ('first'),('second')) v(id);
 INSERT INTO gateway_agent_grants VALUES ('one','first',true,1,'approved'),('one','second',true,1,'approved');
 INSERT INTO gateway_project_agents(workspace_id,project_id,agent_id,provider_id,model_id,company_revision,allow_project_customization)
 SELECT p.workspace_id,p.id,c.id,c.provider_id,c.model_id,1,false FROM gateway_company_agents c CROSS JOIN gateway_projects p WHERE p.workspace_id='one'`)
	c := aliasTestContract()
	pin := workbenchAgentPin{CompanyRevision: 1, AssignmentRevision: 1, Contract: &c}
	settings := workbenchPublicationSettings{
		DirectAgentIDs: []string{"first", "second"},
		Agents:         map[string]workbenchAgentPin{"first": pin, "second": pin},
		Groups:         map[string]workbenchGroup{"team": {WorkbenchGroupRoute: WorkbenchGroupRoute{"ordered", []string{"first", "second"}}}},
		Aliases:        []publicationBinding{{WorkbenchTarget{"agent", "first"}, "x", "x", c}, {WorkbenchTarget{"agent", "second"}, "y", "y", c}, {WorkbenchTarget{"group", "team"}, "g", "g", c}},
	}
	tx, now, err := g.transaction(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	op := operation{ctx: t.Context(), tx: tx, now: now, gateway: g}
	for _, id := range []string{projectA, projectB} {
		v := ReleaseRevision{Target: ReleaseTarget{Scope: Scope{WorkspaceID: "one", ProjectID: id}}, Revision: 1, PublishedAt: now}
		if err := op.publishAliases(v, &settings); err != nil {
			t.Fatal(err)
		}
	}
	if err := op.commit(); err != nil {
		t.Fatal(err)
	}
	return g, key, limited
}

const pa21Alpha = "/v1/projects/alpha/availability"

func pa21Switch(t *testing.T, g *Gateway, key, alias string, on bool) {
	t.Helper()
	v := pa21Request(t, g, key, pa21Alpha, "", 200)
	path := "/v1/admin/workspaces/one/projects/" + projectA
	if alias != "" {
		path += "/publications/" + alias
	}
	keyCall(t, g, "root", "PUT", path+"/availability", fmt.Sprintf(`{"enabled":%t,"revision":%.0f}`, on, v["revision"]), 200)
}

func pa21Check(t *testing.T, g *Gateway, key string, active bool, reasons map[string]any) {
	t.Helper()
	v := pa21Request(t, g, key, pa21Alpha, "", 200)
	p := v["project"].(map[string]any)
	targets := v["targets"].([]any)
	if p["enabled"] != active || p["available"] != active || len(targets) != len(reasons) || v["projectId"] != projectA {
		t.Fatal(v)
	}
	for _, item := range targets {
		target := item.(map[string]any)
		alias := target["alias"].(string)
		reason, ok := reasons[alias]
		if !ok || len(target) != 5 || target["reason"] != reason ||
			target["available"] != (reason == nil) || (target["kind"] == "group") != (alias == "g") ||
			(active && target["enabled"] != (reason != "target_disabled")) {
			t.Fatal(v)
		}
		delete(reasons, alias)
	}
	if len(reasons) > 0 || active && p["reason"] != nil || !active && p["reason"] != "project_suspended" {
		t.Fatal(v)
	}
	b := pa21Request(t, g, key, "/v1/projects/beta/availability", "", 200)["targets"].([]any)
	if len(b) != 1 || b[0].(map[string]any)["available"] != true || b[0].(map[string]any)["alias"] != "x" {
		t.Fatal(b)
	}
}

func TestPA21Visibility(t *testing.T) {
	g, key, limited := pa21Fixture(t)
	if len(pa21Request(t, g, limited, pa21Alpha, "", 200)["targets"].([]any)) != 0 {
		t.Fatal("enumerated")
	}
	if len(pa21Request(t, g, limited, pa21Alpha+"?alias=x", "", 200)["targets"].([]any)) != 1 {
		t.Fatal("missing known alias")
	}
	for _, alias := range []string{"y", "unknown"} {
		e := pa21Request(t, g, limited, pa21Alpha+"?alias="+alias, "", 404)
		if e["error"].(map[string]any)["code"] != "target_inaccessible" {
			t.Fatal(e)
		}
	}
	pa21Request(t, g, limited, pa21Alpha+"?alias=x&alias=y", "", 400)
	const path = "/v1/projects/alpha/agents"
	if len(pa21Request(t, g, limited, path, "", 200)["items"].([]any)) != 0 {
		t.Fatal("directory leak")
	}
	items := pa21Request(t, g, key, path, "", 200)["items"].([]any)
	if len(items) != 3 || items[0].(map[string]any)["card_url"] != g.publicBase+"/v1/projects/"+projectA+"/agents/g/.well-known/agent-card.json" {
		t.Fatal(items)
	}
}

func TestPA21ProjectSwitch(t *testing.T) {
	g, key, _ := pa21Fixture(t)
	pa21Switch(t, g, key, "x", false)
	pa21Check(t, g, key, true, map[string]any{"x": "target_disabled", "y": nil, "g": nil})
	pa21Switch(t, g, key, "", false)
	pa21Check(t, g, key, false, map[string]any{"x": "project_suspended", "y": "project_suspended", "g": "project_suspended"})
	if len(pa21Request(t, g, key, "/v1/handshake", crHelloRefs("alpha"), 200)["projects"].([]any)) != 1 {
		t.Fatal("suspended handshake")
	}
	pa21Switch(t, g, key, "", true)
	pa21Check(t, g, key, true, map[string]any{"x": "target_disabled", "y": nil, "g": nil})
}

func TestPA21GroupSwitch(t *testing.T) {
	g, key, _ := pa21Fixture(t)
	pa21Switch(t, g, key, "g", false)
	pa21Check(t, g, key, true, map[string]any{"g": "target_disabled", "x": nil, "y": nil})
	pa21Switch(t, g, key, "g", true)
	pa21Switch(t, g, key, "x", false)
	pa21Switch(t, g, key, "y", false)
	pa21Check(t, g, key, true, map[string]any{"g": "no_eligible_member", "x": "target_disabled", "y": "target_disabled"})
	pa21Switch(t, g, key, "x", true)
	pa21Check(t, g, key, true, map[string]any{"g": nil, "x": nil, "y": "target_disabled"})
}

func TestPA21Admission(t *testing.T) {
	g, key, limited := pa21Fixture(t)
	check := func(token, alias, action, want string) {
		t.Helper()
		r := httptest.NewRequest("POST", "/v1/projects/alpha/agents/"+alias+"/a2a", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		r.SetPathValue("project", "alpha")
		_, err := g.execute(r, gateConsumer, "", func(op *operation) (reply, error) {
			return reply{}, op.checkPublishedAvailability(alias, action)
		})
		if want == "" && err == nil {
			return
		}
		fault, ok := err.(*apiError)
		if !ok || fault.Code != want || (fault.status == 404) != (want == "target_inaccessible") {
			t.Fatalf("%s %s got %v want %s", alias, action, err, want)
		}
	}
	check(limited, "x", "invoke", "")
	check(limited, "x", "resume", "action_denied")
	check(limited, "x", "", "")
	check(limited, "y", "", "target_inaccessible")
	check(key, "unknown", "invoke", "target_inaccessible")
	check(key, "x", "resume", "")
	pa21Switch(t, g, key, "x", false)
	check(key, "x", "resume", "target_disabled")
	check(limited, "x", "resume", "action_denied")
	check(limited, "x", "", "target_disabled")
	pa21Switch(t, g, key, "y", false)
	check(key, "g", "invoke", "no_eligible_member")
	if len(pa21Request(t, g, key, "/v1/projects/alpha/agents", "", 200)["items"].([]any)) != 0 {
		t.Fatal("disabled targets in directory")
	}
	pa21Switch(t, g, key, "", false)
	check(limited, "x", "resume", "project_suspended")
	check(limited, "y", "invoke", "target_inaccessible")
}

func TestPA21ProjectCursor(t *testing.T) {
	g := keyFixture(t)
	g.protocolRoutes()
	block, err := aes.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	g.cipher, err = cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	path, key := issuePA12(t, g)
	other := keyCall(t, g, "alice", "POST", keyPath, strings.Replace(keyIssueBody, `"revision":0`, `"revision":1`, 1), 201)["token"].(string)
	releaseExec(t, g.db, `WITH extra AS (
 INSERT INTO gateway_projects(workspace_id,id,name,background,policy,policy_version,limits)
 SELECT 'one','prj_00000000-0000-4000-8000-'||lpad(i::text,12,'0'),'extra '||i,'','{}',1,'{"max_concurrency":5}' FROM generate_series(10,58) i RETURNING id), grants AS (
 INSERT INTO gateway_access_client_projects(workspace_id,access_client_id,project_id,enabled,actions,targets)
 SELECT 'one',l.access_client_id,e.id,true,'{invoke}','{x}' FROM extra e JOIN gateway_key_lineages l ON l.workspace_id='one' AND l.lineage_id=$1
 RETURNING project_id AS id,access_client_id)
 INSERT INTO gateway_consumers(id,workspace_id,project_id,enabled,actions,targets,lineage_id,access_client_id)
 SELECT 'consumer-'||id,'one',id,true,'{invoke}','{x}',$1,access_client_id FROM grants`, strings.TrimPrefix(path, keyPath+"/"))
	const list = "/v1/projects"
	first := pa21Request(t, g, key, list, "", 200)
	if len(first["items"].([]any)) != 50 {
		t.Fatal("first page")
	}
	next := list + "?cursor=" + first["next_cursor"].(string)
	pa21Request(t, g, other, next, "", 400)
	last := pa21Request(t, g, key, next, "", 200)
	if len(last["items"].([]any)) != 1 || last["next_cursor"] != nil {
		t.Fatal("last page")
	}
	keyCall(t, g, "alice", "PATCH", path, `{"revision":2,"grants":[`+grantB+`]}`, 200)
	pa21Request(t, g, key, next, "", 400)
	pa21Request(t, g, key, pa21Alpha, "", 404)
	if len(pa21Request(t, g, key, list, "", 200)["items"].([]any)) != 1 {
		t.Fatal("revoked grant visible")
	}
}

func TestPA21DiscoverOnly(t *testing.T) {
	g, key, _ := pa21Fixture(t)
	releaseExec(t, g.db, `UPDATE gateway_publications SET enabled=false WHERE project_id=$1 AND alias='x'`, projectA)
	pa21Check(t, g, key, true, map[string]any{"x": "unpublished", "y": nil, "g": nil})
	body := strings.Replace(keyIssueBody, `"revision":0`, `"revision":4`, 1)
	body = strings.Replace(body, `["invoke"]`, `["discover"]`, 1)
	discover := keyCall(t, g, "alice", "POST", keyPath, body, 201)["token"].(string)
	rows := pa21Request(t, g, discover, pa21Alpha, "", 200)["targets"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["reason"] != "action_denied" {
		t.Fatal(rows)
	}
}
