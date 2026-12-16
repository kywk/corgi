package gateway

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestCR11SharedClient(t *testing.T) {
	g := keyFixture(t)
	g.protocolRoutes()
	first := keyCall(t, g, "alice", "POST", keyPath, strings.Replace(keyIssueBody, `"name"`, `"rateLimitRps":1,"name"`, 1), 201)
	path, token := keyPath+"/"+first["key"].(map[string]any)["lineageId"].(string), first["token"].(string)
	a := resolvePA12(t, g, token, "alpha", "/", nil)
	id := a.accessClientID
	if !clientReferencePattern.MatchString(id) || keyCall(t, g, "alice", "GET", path, "", 200)["accessClient"] != id {
		t.Fatal("missing Client")
	}
	body := strings.Replace(keyIssueBody, `"revision":0`, `"revision":1,"rateLimitRps":1,"accessClient":"`+id+`"`, 1)
	for _, bad := range []string{`null`, `""`, `"other"`, `"` + id + `","accessClient":"ac_other"`} {
		keyCall(t, g, "alice", "POST", keyPath, strings.Replace(body, `"`+id+`"`, bad, 1), 400)
	}
	keyCall(t, g, "alice", "PATCH", path, `{"revision":1,"accessClient":"ac_other"}`, 409)
	keyCall(t, g, "alice", "PATCH", path, `{"revision":1,"grants":[`+strings.Replace(grantA, "invoke", "read", 1)+`]}`, 403)
	keyCall(t, g, "alice", "POST", keyPath, strings.Replace(body, `"x"`, `"*"`, 1), 403)
	keyCall(t, g, "alice", "POST", keyPath, strings.Replace(body, "invoke", "requestAgent", 1), 403)
	foreign := strings.Replace(body, grantA+","+grantB, strings.Replace(grantA, projectA, projectD, 1), 1)
	keyCall(t, g, "root", "POST", strings.Replace(keyPath, "one", "two", 1), strings.Replace(foreign, `"revision":1`, `"revision":0`, 1), 404)
	releaseExec(t, g.db, `INSERT INTO gateway_admin_actors(id,issuer,subject) VALUES('restricted','fixture','restricted')`)
	releaseExec(t, g.db, `INSERT INTO gateway_admin_grant_revocations(actor_id,permission,workspace_id,project_id) VALUES('restricted',$1,'one',$2)`, workbenchKeyIssue, projectB)
	keyCall(t, g, "restricted", "POST", keyPath, strings.Replace(body, ","+grantB, "", 1), 404)
	other := keyCall(t, g, "alice", "POST", keyPath, body, 201)
	b := resolvePA12(t, g, other["token"].(string), "alpha", "/", nil)
	if b.accessClientID != id || b.consumerID == a.consumerID || b.principalID == a.principalID || b.keyLineageID == a.keyLineageID {
		t.Fatal("independent credentials shared ownership")
	}
	// Even when the Client is shared, accounting and traffic remain per lineage.
	alert := "/v1/admin/workspaces/one/projects/" + projectA + "/api-keys/" + a.keyLineageID + "/cost-alerts/TWD"
	keyCall(t, g, "alice", "PUT", alert, `{"period":"month","warning_micros":"50"}`, 200)
	var count int
	if err := g.db.QueryRow(`SELECT count(*) FROM gateway_key_cost_alerts WHERE workspace_id='one' AND lineage_id=$1`, b.keyLineageID).Scan(&count); err != nil || count != 0 {
		t.Fatal("inherited cost alert", err)
	}
	now := time.Now()
	g.clock = func() time.Time { return now }
	for _, credential := range []string{token, other["token"].(string)} {
		pa21Request(t, g, credential, "/v1/projects", "", 200)
		pa21Request(t, g, credential, "/v1/projects", "", 429)
	}
	now = now.Add(time.Second)
	releaseExec(t, g.db, `UPDATE gateway_access_client_projects SET enabled=false WHERE project_id=$1`, projectA)
	resolvePA12(t, g, token, "alpha", "/", errProjectInaccessible)
	resolvePA12(t, g, token, "beta", "/", nil)
	if len(pa21Request(t, g, token, "/v1/projects", "", 200)["items"].([]any)) != 1 {
		t.Fatal("disabled project visible")
	}
	keyCall(t, g, "alice", "POST", path+"/rotate", `{"revision":2}`, 404)
	releaseExec(t, g.db, `UPDATE gateway_access_clients SET enabled=false`)
	resolvePA12(t, g, token, "", "/v1/handshake", errUnauthenticated)
	resolvePA12(t, g, other["token"].(string), "beta", "/", errUnauthenticated)
}

func TestCR11Availability(t *testing.T) {
	g, key, limited := pa21Fixture(t)
	a := resolvePA12(t, g, key, "alpha", "/", nil)
	b := resolvePA12(t, g, limited, "alpha", "/", nil)
	if a.accessClientID == b.accessClientID {
		t.Fatal("implicit Client reused")
	}
	releaseExec(t, g.db, `UPDATE gateway_access_client_projects SET actions='{invoke}',targets='{x}' WHERE access_client_id=$1 AND project_id=$2`, a.accessClientID, projectA)
	v := pa21Request(t, g, key, "/v1/handshake", crHelloRefs("alpha"), 200)
	proj := v["projects"].([]any)[0].(map[string]any)
	if proj["accessClient"] != a.accessClientID || fmt.Sprint(proj["permissions"].(map[string]any)["actions"]) != "[invoke]" {
		t.Fatal("excess handshake permissions")
	}
	heartbeatCall(t, g, key, pa21Alpha, "", "", 403)
	grant := resolvePA12(t, g, key, "alpha", "/", nil)
	if !grant.allows("invoke", "x") || grant.allows("invoke", "y") {
		t.Fatal("incorrect effective targets")
	}
	releaseExec(t, g.db, `UPDATE gateway_access_client_projects SET targets='{}' WHERE access_client_id=$1 AND project_id=$2`, a.accessClientID, projectA)
	resolvePA12(t, g, key, "alpha", "/", errForbidden)
	if len(pa21Request(t, g, key, "/v1/handshake", crHelloRefs("alpha"), 200)["projects"].([]any)) != 0 {
		t.Fatal("empty intersection visible")
	}
}

func TestCR11RegistrationNamespace(t *testing.T) {
	g := keyFixture(t)
	g.protocolRoutes()
	grant := strings.Replace(grantA, `"invoke"],"targets":["x"]`, `"requestAgent","registerSkill"],"targets":[]`, 1)
	body := strings.Replace(keyIssueBody, grantA+","+grantB, grant+","+strings.Replace(grant, projectA, projectB, 1), 1)
	keyCall(t, g, "alice", "POST", keyPath, strings.Replace(body, "requestAgent", "invoke", 1), 400)
	v := keyCall(t, g, "alice", "POST", keyPath, body, 201)
	token := v["token"].(string)
	a := resolvePA12(t, g, token, "alpha", "/", nil)
	if !a.hasConsumerAction("requestAgent") || a.allows("invoke", "x") || len(a.consumerTargets) != 0 {
		t.Fatal("registration grant")
	}
	if len(pa21Request(t, g, token, "/v1/handshake", crHelloRefs("alpha"), 200)["projects"].([]any)) != 1 {
		t.Fatal("empty project rejected")
	}
	heartbeatCall(t, g, token, pa21Alpha, "", "", 403)
	releaseExec(t, g.db, `INSERT INTO gateway_registration_namespaces(workspace_id,project_id,name) VALUES('one',$1,'erp'),('one',$1,'erp.team')`, projectA)
	releaseExec(t, g.db, `INSERT INTO gateway_namespace_grants(workspace_id,project_id,namespace,access_client_id,can_manage,can_submit,can_reference)
 VALUES('one',$1,'erp',$2,true,false,false),('one',$1,'erp.team',$2,false,true,true)`, projectA, a.accessClientID)
	other := keyCall(t, g, "alice", "POST", keyPath, strings.Replace(body, `"revision":0`, `"revision":1`, 1), 201)
	for _, tc := range []struct {
		token, project, name, action string
		perm                         namespacePermission
		want                         error
	}{
		{token, "alpha", "erp", "registerSkill", namespaceManage, nil},
		{token, "alpha", "erp", "registerSkill", namespaceSubmit, errNotFound},
		{token, "alpha", "erp.team", "registerSkill", namespaceManage, errNotFound},
		{token, "alpha", "erp.team", "registerSkill", namespaceSubmit, nil},
		{token, "alpha", "erp.team", "requestAgent", namespaceReference, nil},
		{token, "alpha", "erp.team", "registerHarness", namespaceSubmit, errForbidden},
		{token, "beta", "erp.team", "registerSkill", namespaceSubmit, errNotFound},
		{other["token"].(string), "alpha", "erp.team", "registerSkill", namespaceReference, errNotFound},
	} {
		p := resolvePA12(t, g, tc.token, tc.project, "/", nil)
		tx, now, err := g.transaction(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		op := operation{actor: p, ctx: t.Context(), tx: tx, now: now, gateway: g}
		err = op.authorizeNamespace(tc.name, tc.action, tc.perm)
		tx.Rollback()
		if err != tc.want {
			t.Fatalf("%s %s %s: %v", tc.project, tc.name, tc.perm, err)
		}
	}
}
