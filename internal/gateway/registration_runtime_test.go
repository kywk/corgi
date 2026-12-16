package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCR50ReviewRuntime(t *testing.T) {
	f := newReviewFixture(t, true)
	// The registration fixture publishes the directory directly. Supply its
	// equivalent Workbench revision for execution and a positive model budget.
	c := aliasTestContract()
	pin := workbenchAgentPin{CompanyRevision: 1, AssignmentRevision: 1, Contract: &c}
	settings := workbenchPublicationSettings{
		DirectAgentIDs: []string{"first", "second"}, Agents: map[string]workbenchAgentPin{"first": pin, "second": pin},
		Groups:  map[string]workbenchGroup{"team": {WorkbenchGroupRoute: WorkbenchGroupRoute{"ordered", []string{"first", "second"}}}},
		Aliases: []publicationBinding{{WorkbenchTarget{"agent", "first"}, "x", "x", c}, {WorkbenchTarget{"agent", "second"}, "y", "y", c}, {WorkbenchTarget{"group", "team"}, "g", "g", c}},
	}
	releaseExec(t, f.g.db, `INSERT INTO gateway_release_revisions(workspace_id,project_id,agent_id,revision,published_at,change_reason_code,settings)
 VALUES('one',$1,$2,1,now(),'publish',$3)`, projectA, workbenchPublicationSubject, reviewJSON(settings))
	releaseExec(t, f.g.db, `UPDATE gateway_projects SET policy=policy||'{"model_request_budget":10,"max_concurrency":1}'::jsonb WHERE id=$1`, projectA)
	releaseExec(t, f.g.db, "INSERT INTO gateway_policy_versions SELECT workspace_id,id,policy_version,limits,policy FROM gateway_projects WHERE id=$1", projectA)
	items, _ := f.prepare()
	for _, raw := range items {
		if item := raw.(crObject); item["candidateId"] == "group:team" {
			item["dispatchPolicy"] = "allow-queue"
		}
	}
	f.call("reviewer", f.path+"/decisions", f.batch("approve", items), 200)
	var id, hash string
	if err := f.g.db.QueryRow("SELECT binding_id,manifest_hash FROM gateway_binding_revisions CROSS JOIN gateway_client_manifests WHERE status='enabled'").Scan(&id, &hash); err != nil {
		t.Fatal(err)
	}
	body := crObject{"name": "read", "bindingId": id, "bindingRevision": 1, "manifestHash": hash, "messageId": "hello", "input": crObject{"text": "hello"}}
	read := func(path string) crObject {
		t.Helper()
		req := httptest.NewRequest("GET", path, nil)
		req.AddCookie(&http.Cookie{Name: adminCookie, Value: f.sessions["manager"]})
		w := httptest.NewRecorder()
		f.g.mux.ServeHTTP(w, req)
		var result crObject
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatalf("review status %d", w.Code)
		}
		if page := array(result, "registrations"); len(page) > 0 {
			result = page[0].(crObject)
		}
		for _, raw := range array(result, "items") {
			i := raw.(crObject)
			if i["bindingId"] == id {
				runtime, _ := i["runtime"].(crObject)
				return runtime
			}
			if i["runtime"] != nil {
				t.Fatal("unexpected resource observation")
			}
		}
		t.Fatal("missing binding")
		return nil
	}
	queue := crAdmin + "/registrations?status=enabled"
	first := read(queue)
	if first["enabled"] != true || first["online"] != "unknown" || first["available"] != true || first["ready"] != false || len(first) != 5 {
		t.Fatal(first)
	}
	if _, err := time.Parse(time.RFC3339, regString(first, "observedAt")); err != nil {
		t.Fatal(err)
	}
	task := pa21Request(t, f.g, f.key, "/v1/projects/"+projectA+"/messages:send", crWire(body), 200)
	var sent time.Time
	if err := f.g.db.QueryRow("SELECT created_at FROM gateway_tasks WHERE id=$1", task["taskId"]).Scan(&sent); err != nil {
		t.Fatal(err)
	}
	now := sent.Add(time.Second)
	f.g.clock = func() time.Time { return now }
	releaseExec(t, f.g.db, `INSERT INTO gateway_client_instances(workspace_id,project_id,access_client_id,instance_id,manifest_hash,last_seen)
 SELECT 'one',$1,$2,gen_random_uuid(),CASE WHEN n=3 THEN NULL ELSE $3 END,
 $4::timestamptz - CASE WHEN n=4 THEN interval '60 seconds' ELSE interval '0 seconds' END FROM generate_series(1,4) n`, projectA, f.client, hash, now)
	for _, path := range []string{queue, f.path} {
		r := read(path)
		if r["instanceCount"] != float64(2) || r["lastSubmittedAt"] != sent.UTC().Format(time.RFC3339Nano) || r["available"] != false {
			t.Fatal(r)
		}
	}
	releaseExec(t, f.g.db, "UPDATE gateway_consumers SET actions='{read}' WHERE access_client_id=$1", f.client)
	if r := read(queue); r["instanceCount"] != float64(2) || r["reason"] == "permission_denied" {
		t.Fatal(r)
	}
	now = now.Add(instanceOnlineWindow)
	if r := read(f.path); r["instanceCount"] != nil || r["lastSubmittedAt"] == nil {
		t.Fatal(r)
	}
	releaseExec(t, f.g.db, "UPDATE gateway_access_client_projects SET targets='{x}' WHERE access_client_id=$1", f.client)
	if r := read(queue); r["reason"] != "permission_denied" || r["online"] != "unknown" || r["available"] != false || r["lastSubmittedAt"] != nil {
		t.Fatal(r)
	}
	releaseExec(t, f.g.db, "INSERT INTO gateway_admin_grant_revocations(actor_id,permission,workspace_id,project_id) VALUES('manager','instance.read','one',$1)", projectA)
	for _, path := range []string{queue, f.path} {
		if read(path) != nil {
			t.Fatal("runtime exposed after revocation")
		}
	}
	f.call("reviewer", strings.Replace(f.path, projectA, projectB, 1), nil, 404)
}

func TestCR50VersionEvidence(t *testing.T) {
	r := reviewRuntime{bindings: map[reviewPin]consumerBinding{
		{"bind_a", 1}: {name: "read", hash: "same"},
		{"bind_a", 2}: {name: "read", hash: "same"},
	}}
	d := crObject{"name": "read", "requirementHash": "same"}
	if _, ok := r.instancePin(d, nil); ok {
		t.Fatal("ambiguous revision")
	}
	d["bindingId"], d["bindingRevision"] = "bind_a", 2
	if pin, ok := r.instancePin(d, nil); !ok || pin.Revision != 2 {
		t.Fatal(pin)
	}
	d["bindingRevision"] = 3
	if _, ok := r.instancePin(d, nil); ok {
		t.Fatal("unmatched pin")
	}
}
