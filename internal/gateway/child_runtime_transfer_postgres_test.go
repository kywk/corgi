package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSP4ConsumerIdentity(t *testing.T) {
	g := keyFixture(t)
	g.protocolRoutes()
	g.subprojectRoutes()
	g.scopeRoutes()
	const parent = "/v1/projects/alpha/subprojects"
	body := strings.Replace(keyIssueBody, `"invoke"`, `"discover","invoke"`, 1)
	token := keyCall(t, g, "alice", "POST", keyPath, body, 201)["token"].(string)
	source := resolvePA12(t, g, token, "alpha", "/", nil)
	releaseExec(t, g.db, `UPDATE gateway_access_client_projects SET create_subproject=true WHERE project_id=$1 AND access_client_id=$2`, projectA, source.accessClientID)
	create := func(want int) crObject {
		t.Helper()
		r := httptest.NewRequest("POST", parent, strings.NewReader(`{"externalProjectId":"case","name":"Original"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Idempotency-Key", "original")
		w := httptest.NewRecorder()
		g.mux.ServeHTTP(w, r)
		var result crObject
		if w.Code != want || json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatalf("create got %d want %d", w.Code, want)
		}
		return result
	}
	child := create(201)["id"].(string)
	path := "/v1/projects/" + child
	// The destination has an unrelated client with exactly the same identifier.
	releaseExec(t, g.db, `INSERT INTO gateway_access_clients(workspace_id,id,name,enabled) VALUES('two',$1,'demo',true)`, source.accessClientID)
	releaseExec(t, g.db, `INSERT INTO gateway_access_client_projects(workspace_id,access_client_id,project_id,enabled,actions,targets)
 VALUES('two',$1,$2,true,'{discover,invoke}','{x}')`, source.accessClientID, projectD)
	targetBody := strings.NewReplacer(projectA, projectD, ","+grantB, "", `"revision":0`, `"revision":0,"accessClient":"`+source.accessClientID+`"`).Replace(body)
	targetToken := keyCall(t, g, "root", "POST", "/v1/admin/workspaces/two/api-keys", targetBody, 201)["token"].(string)
	pa21Request(t, g, token, "/v1/projects/"+projectD, "", 404)

	// Model the committed ownership intervals independently of the transfer API.
	releaseExec(t, g.db, `INSERT INTO gateway_projects(workspace_id,id,name,background,policy,policy_version,limits,status)
 SELECT 'two',id,'Destination',background,policy,policy_version,limits,'suspended'
 FROM gateway_projects WHERE workspace_id='one' AND id=$1`, child)
	move := func(target string) {
		t.Helper()
		if err := g.evaluationTx(t.Context(), func(op *operation) error {
			if _, err := op.exec(`UPDATE gateway_subprojects s SET workspace_id=$2,epoch=epoch+1,revision=revision+1,
 availability_offset=availability_offset+1+(SELECT sum(availability_revision) FROM gateway_workspaces WHERE id IN (s.workspace_id,s.parent_workspace_id))
 WHERE project_id=$1`, child, target); err != nil {
				return err
			}
			if _, err := op.exec(`UPDATE gateway_subproject_epochs SET ended_at=now() WHERE project_id=$1 AND ended_at IS NULL`, child); err != nil {
				return err
			}
			_, err := op.exec(`INSERT INTO gateway_subproject_epochs(project_id,epoch,workspace_id,started_at,actor_id)
 SELECT project_id,epoch,workspace_id,now(),'reviewer' FROM gateway_subprojects WHERE project_id=$1`, child)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		// No fallback to the previous epoch, even on return to the same workspace.
		pa21Request(t, g, token, path, "", 404)
		create(404)
		if err := g.evaluationTx(t.Context(), func(op *operation) error { return op.ensureSubprojectMapping("one", source.accessClientID, child) }); err != nil {
			t.Fatal(err)
		}
	}
	var last heartbeatResponse
	seen := map[string]bool{}
	for i, workspace := range []string{"one", "two", "one"} {
		if i > 0 {
			move(workspace)
		}
		pa21Request(t, g, targetToken, path, "", 404)
		a := resolvePA12(t, g, token, child, path, nil)
		if a.WorkspaceID != workspace || a.sourceWorkspaceID != "one" ||
			a.keyLineageID != source.keyLineageID || a.sourceConsumerID != source.consumerID ||
			a.subprojectEpoch != int64(i+1) || !a.allows("invoke", "x") || a.allows("invoke", "y") {
			t.Fatal("incorrect source or execution identity")
		}
		for _, id := range []string{a.principalID, a.consumerID, a.executionClient()} {
			if id == "" || seen[id] {
				t.Fatal("reused execution identity")
			}
			seen[id] = true
		}
		name := "Original"
		if workspace == "two" {
			name = "Destination"
		}
		list := array(pa21Request(t, g, token, parent+"?externalProjectId=case", "", 200), "subprojects")
		batch := array(pa21Request(t, g, token, parent+"/status-query", `{"externalProjectIds":["case"]}`, 200), "results")
		if len(list) != 1 || len(batch) != 1 || batch[0].(crObject)["subproject"] == nil {
			t.Fatal("missing child in list or status query")
		}
		for _, item := range []crObject{
			create(200), list[0].(crObject), batch[0].(crObject)["subproject"].(crObject),
			pa21Request(t, g, token, parent+"/"+child, "", 200),
			pa21Request(t, g, token, path, "", 200),
		} {
			if item["id"] != child || item["name"] != name {
				t.Fatal("stale projection")
			}
		}
		next := heartbeatCall(t, g, token, path+"/availability", "", last.tag, 200)
		if last.tag != "" && reviewNumber(next.data, "revision") <= reviewNumber(last.data, "revision") {
			t.Fatal("non-increasing heartbeat revision")
		}
		heartbeatCall(t, g, token, path+"/availability", "", next.tag, 304)
		last = next
		hello := pa21Request(t, g, token, crHello, crHandshake(
			crObject{"ref": child, "source": "discover", "manifestVersion": "1.0"},
			crObject{"subproject": crObject{"parent": "alpha", "externalProjectId": "case"}, "source": "discover", "manifestVersion": "1.0"}), 200)
		rows := array(hello, "projects")
		if len(rows) != 2 || hello["workspace"].(crObject)["id"] != "one" {
			t.Fatal("lost source handshake")
		}
		for _, row := range rows {
			item := row.(crObject)
			if item["revision"] != float64(reviewNumber(next.data, "revision")) || item["accessClient"] != source.accessClientID || item["name"] != name {
				t.Fatal("handshake differs from heartbeat")
			}
		}
		if workspace == "two" {
			for _, w := range []string{"one", "two"} {
				releaseExec(t, g.db, "UPDATE gateway_workspaces SET availability_revision=availability_revision+1 WHERE id=$1", w)
				updated := heartbeatCall(t, g, token, path+"/availability", "", last.tag, 200)
				if reviewNumber(updated.data, "revision") != reviewNumber(last.data, "revision")+1 {
					t.Fatal("missed workspace revision", w)
				}
				last = updated
			}
			releaseExec(t, g.db, `UPDATE gateway_access_client_projects SET enabled=false WHERE workspace_id='one' AND access_client_id=$1 AND project_id=$2`, source.accessClientID, projectA)
			pa21Request(t, g, token, path, "", 404)
			releaseExec(t, g.db, `UPDATE gateway_subproject_access SET independent=true,revision=revision+1 WHERE project_id=$1`, child)
			pa21Request(t, g, token, path, "", 200)
			var revision int64
			if err := g.db.QueryRow("SELECT availability_revision FROM gateway_workspaces WHERE id='one'").Scan(&revision); err != nil {
				t.Fatal(err)
			}
			rotated := keyCall(t, g, "alice", "POST", keyPath+"/"+source.keyLineageID+"/rotate", crWire(crObject{"revision": revision}), 201)["token"].(string)
			if p := resolvePA12(t, g, rotated, child, path, nil); p.principalID != a.principalID || p.keyLineageID != a.keyLineageID {
				t.Fatal("independent rotation lost source lineage")
			}
			releaseExec(t, g.db, `UPDATE gateway_subproject_access SET denied=true,revision=revision+1 WHERE project_id=$1`, child)
			pa21Request(t, g, token, path, "", 404)
			releaseExec(t, g.db, `UPDATE gateway_access_client_projects SET enabled=true WHERE workspace_id='one' AND access_client_id=$1 AND project_id=$2`, source.accessClientID, projectA)
			create(404)
			releaseExec(t, g.db, `UPDATE gateway_subproject_access SET denied=false,revision=revision+1 WHERE project_id=$1`, child)
		}
		if i > 0 {
			old := "/v1/admin/workspaces/" + []string{"one", "two"}[i-1] + "/projects"
			keyCall(t, g, "root", "GET", old+"/"+child, "", 404)
			for _, row := range array(keyCall(t, g, "root", "GET", old, "", 200), "projects") {
				if row.(crObject)["id"] == child {
					t.Fatal("listed old projection")
				}
			}
		}
	}
}
