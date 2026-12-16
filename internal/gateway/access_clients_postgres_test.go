package gateway

import (
	"strings"
	"testing"
)

func TestAccessClientManagement(t *testing.T) {
	g := keyFixture(t)
	g.accessClientRoutes()
	const list = "/v1/admin/workspaces/one/access-clients"
	const client = list + "/ac_erp"
	const body = `{"name":"ERP","enabled":true,"revision":0,"grants":[` + grantA + "," + grantB + `]}`
	keyCall(t, g, "manager", "PUT", client, body, 403)
	keyCall(t, g, "alice", "PUT", strings.Replace(client, "/one/", "/two/", 1), body, 404)
	keyCall(t, g, "alice", "PUT", list+"/erp", body, 400)
	keyCall(t, g, "alice", "PUT", client, strings.Replace(body, projectB, projectD, 1), 404)
	keyCall(t, g, "alice", "PUT", client, strings.Replace(body, projectB, projectA, 1), 400)
	got := keyCall(t, g, "alice", "PUT", client, body, 200)
	if got["accessClient"] != "ac_erp" || got["revision"] != float64(1) {
		t.Fatalf("create: %v", got)
	}
	keyCall(t, g, "alice", "PUT", client, body, 409)
	page := keyCall(t, g, "alice", "GET", list, "", 200)
	items := page["items"].([]any)
	if len(items) != 1 || len(items[0].(map[string]any)["grants"].([]any)) != 2 {
		t.Fatalf("list: %v", page)
	}
	keyCall(t, g, "alice", "PUT", client, `{"name":"ERP","enabled":false,"revision":1,"grants":[]}`, 200)
	var total, active int
	err := g.db.QueryRow(`SELECT count(*),count(*) FILTER(WHERE enabled OR cardinality(actions)>0 OR cardinality(targets)>0)
 FROM gateway_access_client_projects WHERE workspace_id='one' AND access_client_id='ac_erp'`).Scan(&total, &active)
	if err != nil || total != 2 || active != 0 {
		t.Fatalf("replacement: %d/%d %v", active, total, err)
	}
}

func TestSP12ClientCreationRevocation(t *testing.T) {
	const client = "/v1/admin/workspaces/one/access-clients/ac_erp"
	const grant = `{"projectId":"` + projectA + `","enabled":true,"actions":["discover"],"targets":["*"]}`
	for name, replacement := range map[string]string{
		"omitted":          `"enabled":true,"grants":[]`,
		"disabled":         `"enabled":true,"grants":[` + strings.Replace(grant, "true", "false", 1) + `]`,
		"client disabled":  `"enabled":false,"grants":[` + grant + `]`,
		"discover removed": `"enabled":true,"grants":[` + grantA + `]`,
		"retained":         `"enabled":true,"grants":[` + grant + `]`,
	} {
		t.Run(name, func(t *testing.T) {
			g := keyFixture(t)
			g.accessClientRoutes()
			const initial = `{"name":"ERP","revision":0,"enabled":true,"grants":[` + grant + `]}`
			keyCall(t, g, "alice", "PUT", client, initial, 200)
			const where = ` WHERE workspace_id='one' AND access_client_id='ac_erp' AND project_id=$1`
			if _, err := g.db.Exec(`UPDATE gateway_access_client_projects SET create_subproject=true`+where, projectA); err != nil {
				t.Fatal(err)
			}
			keyCall(t, g, "alice", "PUT", client, `{"name":"ERP","revision":1,`+replacement+`}`, 200)
			keyCall(t, g, "alice", "PUT", client, strings.Replace(initial, `"revision":0`, `"revision":2`, 1), 200)
			var revision int
			wantRevision := 2
			if name == "retained" {
				wantRevision = 1
			}
			if err := g.db.QueryRow("SELECT subproject_policy_revision FROM gateway_projects WHERE workspace_id='one' AND id=$1", projectA).Scan(&revision); err != nil || revision != wantRevision {
				t.Fatalf("policy revision = %d, want %d, err = %v", revision, wantRevision, err)
			}
			var create bool
			if err := g.db.QueryRow(`SELECT create_subproject FROM gateway_access_client_projects`+where, projectA).Scan(&create); err != nil || create != (name == "retained") {
				t.Fatalf("create_subproject after replacement and regrant = %v, err = %v", create, err)
			}
		})
	}
}

func TestSP12OrdinaryProjectGuards(t *testing.T) {
	g := keyFixture(t)
	g.accessClientRoutes()
	g.scopeRoutes()
	const root = "/v1/admin/workspaces/one"
	const projects = root + "/projects"
	const child = projects + "/" + projectB
	const route = "/v1/admin/workspaces/{workspace_id}/projects/{project_id}"
	g.route("PUT "+route+"/availability", workbenchProjectWrite, "project.availability.update", projectAvailability)
	g.route("PUT "+route+"/status", workbenchProjectWrite, "project.status.update", setProjectStatus)
	g.route("PUT "+route+"/policy", workbenchProjectWrite, "policy.update", updatePolicy)
	_, err := g.db.Exec(`INSERT INTO gateway_access_clients(workspace_id,id,name,enabled) VALUES ('one','ac_erp','ERP',true);
	INSERT INTO gateway_access_client_projects(workspace_id,access_client_id,project_id,enabled,actions,targets)
	VALUES ('one','ac_erp','` + projectA + `',true,'{discover}','{*}');
	UPDATE gateway_projects SET status='suspended' WHERE workspace_id='one' AND id='` + projectB + `';
	INSERT INTO gateway_subprojects(workspace_id,project_id,parent_workspace_id,parent_project_id,external_id,creator_access_client_id)
	VALUES ('one','` + projectB + `','one','` + projectA + `','child','ac_erp')`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ method, path, body string }{
		{"POST", keyPath, keyIssueBody},
		{"PUT", root + "/access-clients/ac_other", `{"name":"Other","enabled":true,"revision":0,"grants":[` + grantA + "," + grantB + `]}`},
		{"PATCH", child, `{"name":"renamed"}`},
		{"PUT", child + "/availability", `{"enabled":true,"revision":0}`},
		{"PUT", child + "/status", `{"status":"archived","reason":"test"}`},
		{"PUT", projects + "/" + projectA + "/status", `{"status":"archived","reason":"test"}`},
		{"PUT", child + "/setup", `{}`},
		{"PUT", child + "/consumers/service", `{"enabled":true,"actions":["invoke"],"targets":["*"]}`},
	} {
		got := keyCall(t, g, "alice", tc.method, tc.path, tc.body, 409)
		if got["error"].(map[string]any)["code"] != "invalid_state" {
			t.Fatalf("%s: %v", tc.path, got)
		}
	}
	// Local limits may be set before approval without activating the child.
	keyCall(t, g, "alice", "PUT", child+"/policy", `{"expected_version":1,"policy":{}}`, 200)
	page := keyCall(t, g, "alice", "GET", projects, "", 200)
	items := page["projects"].([]any)
	if len(items) != 2 || items[1].(map[string]any)["status"] != projectSuspended {
		t.Fatalf("management list: %v", page)
	}
}

func TestSP12StaleDirectGrant(t *testing.T) {
	g := keyFixture(t)
	g.protocolRoutes()
	// Simulate stale direct grants by issuing the Key before marking B a child.
	body := strings.ReplaceAll(keyIssueBody, `"read"`, `"discover","requestAgent","invoke"`)
	key := keyCall(t, g, "alice", "POST", keyPath, body, 201)["token"].(string)
	releaseExec(t, g.db, `UPDATE gateway_projects SET status='suspended' WHERE workspace_id='one' AND id=$1`, projectB)
	releaseExec(t, g.db, `INSERT INTO gateway_subprojects(workspace_id,project_id,parent_workspace_id,parent_project_id,external_id,creator_access_client_id)
	SELECT workspace_id,$1,workspace_id,project_id,'child',access_client_id FROM gateway_access_client_projects
	WHERE workspace_id='one' AND project_id=$2`, projectB, projectA)
	hello := pa21Request(t, g, key, crHello, crHelloRefs(projectB, "beta"), 200)
	if len(array(hello, "projects")) != 0 || len(array(hello, "errors")) != 2 {
		t.Fatalf("child handshake: %v", hello)
	}
	for _, failure := range array(hello, "errors") {
		if failure.(crObject)["code"] != "project_inaccessible" {
			t.Fatalf("unexpected handshake error: %v", failure)
		}
	}
	if items := pa21Request(t, g, key, "/v1/projects", "", 200)["items"].([]any); len(items) != 1 || items[0].(crObject)["id"] != projectA {
		t.Fatalf("consumer projects: %v", items)
	}
	for _, path := range []string{projectB, projectB + "/availability", projectB + "/registrations", projectB + "/messages:send", projectB + "/messages:stream"} {
		body := ""
		if strings.Contains(path, "/messages:") {
			body = `{"name":"y","bindingId":"stale","bindingRevision":1,"messageId":"one","input":{"text":"hello"}}`
		} else if strings.HasSuffix(path, "/registrations") {
			body = crWire(crDeclaration(projectB, []any{}, []any{}))
		}
		got := pa21Request(t, g, key, "/v1/projects/"+path, body, 404)
		if got["error"].(crObject)["code"] != "project_inaccessible" {
			t.Fatalf("%s: %v", path, got)
		}
	}
	var tasks, reserved int
	if err := g.db.QueryRow(`SELECT (SELECT count(*) FROM gateway_tasks WHERE workspace_id='one' AND project_id=$1),
		model_reserved FROM gateway_projects WHERE workspace_id='one' AND id=$1`, projectB).Scan(&tasks, &reserved); err != nil || tasks != 0 || reserved != 0 {
		t.Fatalf("tasks=%d reserved=%d err=%v", tasks, reserved, err)
	}
}
