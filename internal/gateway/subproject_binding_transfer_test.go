package gateway

import "testing"

// Seed ownership intervals independently of the transfer HTTP handlers.
// Keep the old pins intact to exercise epoch isolation even on return.
func TestSpBindingTransfer(t *testing.T) {
	f, g, parent, child := invocationFixture(t)
	owner, peer := invocationKey(t, f, parent), invocationKey(t, f, parent)
	approveInvocation(t, g, owner, parent, "direct")
	approveInvocation(t, g, peer, parent, "direct")
	approveInvocation(t, g, peer, parent, "mixed")
	id := child.ProjectID
	f.project("target", basicPolicy(), basicPolicy(), id)
	releaseExec(t, g.db, `INSERT INTO gateway_provider_grants(workspace_id,provider_id,enabled) VALUES ('target',$1,true)`, releaseFixtureProvider)
	releaseExec(t, g.db, `INSERT INTO gateway_agent_grants VALUES ('target','local',true,1,'approved')`)
	releaseExec(t, g.db, `INSERT INTO gateway_project_agents(workspace_id,project_id,agent_id,provider_id,model_id,company_revision,allow_project_customization)
 SELECT 'target',$1,id,provider_id,model_id,1,false FROM gateway_company_agents WHERE id='local'`, id)
	c := aliasTestContract()
	settings := workbenchPublicationSettings{
		DirectAgentIDs: []string{"local"},
		Agents:         map[string]workbenchAgentPin{"local": {CompanyRevision: 1, AssignmentRevision: 1, Contract: &c}},
		Groups:         map[string]workbenchGroup{},
		Aliases:        []publicationBinding{{WorkbenchTarget{"agent", "local"}, "direct", "direct", c}},
	}
	path := pw07PublicationPath(Scope{WorkspaceID: "target", ProjectID: id})
	draft := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", path+"/drafts", policyTestAuthor, releaseBody(0, "publish", settings)))
	pw07Publish(t, f, draft, path, policyTestAuthor, policyTestReviewer)
	releaseExec(t, g.db, "UPDATE gateway_projects SET status='suspended' WHERE id=$1", id)
	releaseExec(t, g.db, `INSERT INTO gateway_subprojects(workspace_id,project_id,parent_workspace_id,parent_project_id,external_id,creator_access_client_id)
 VALUES ('team',$1,'team',$2,'case',$3)`, id, parent.ProjectID, owner.Key.AccessClient)
	releaseExec(t, g.db, `INSERT INTO gateway_subproject_access(source_workspace_id,access_client_id,project_id,independent)
 VALUES ('team',$1,$2,true)`, peer.Key.AccessClient, id)
	releaseExec(t, g.db, `INSERT INTO gateway_access_clients(workspace_id,id,name,enabled) VALUES ('target',$1,'unrelated',true)`, owner.Key.AccessClient)
	admin := f.withReleaseAdmin(releaseTestAdmin(map[string][]RoleAssignment{"operator": {
		{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "team"}},
		{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "target"}},
	}}))
	call := func(w, action string, body crObject, status int) crObject {
		t.Helper()
		return unpack[crObject](t, admin.releaseWant(status, "POST", "/admin/workspaces/"+w+"/subproject-bindings/"+action, "operator", body))
	}
	seedEpoch := func(w string, epoch int) {
		t.Helper()
		if err := g.evaluationTx(t.Context(), func(op *operation) error {
			if epoch > 1 {
				for _, stmt := range []struct {
					sql  string
					args []any
				}{
					{`UPDATE gateway_projects SET status='suspended' WHERE id=$1`, []any{id}},
					{`UPDATE gateway_subprojects SET workspace_id=$2,epoch=epoch+1,revision=revision+1,activated=false WHERE project_id=$1`, []any{id, w}},
					{`UPDATE gateway_subproject_epochs SET ended_at=now() WHERE project_id=$1 AND ended_at IS NULL`, []any{id}},
					{`INSERT INTO gateway_subproject_epochs(project_id,epoch,workspace_id,started_at,actor_id)
 SELECT project_id,epoch,workspace_id,now(),'operator' FROM gateway_subprojects WHERE project_id=$1`, []any{id}},
				} {
					if _, err := op.exec(stmt.sql, stmt.args...); err != nil {
						return err
					}
				}
			}
			for _, key := range []issuedKey{owner, peer} {
				_, err := op.exec(`WITH local AS (
 INSERT INTO gateway_access_clients(workspace_id,id,name,enabled,subproject_local)
 VALUES($1,'ac_local_'||gen_random_uuid(),'local',true,true) RETURNING workspace_id,id),
 grant_row AS (INSERT INTO gateway_access_client_projects(workspace_id,access_client_id,project_id,enabled,actions,targets)
 SELECT workspace_id,id,$2,true,'{discover,invoke}','{*}' FROM local RETURNING *),
 consumer AS (INSERT INTO gateway_consumers(workspace_id,access_client_id,project_id,id,enabled,actions,targets)
 SELECT workspace_id,access_client_id,project_id,'consumer-'||gen_random_uuid(),true,actions,targets FROM grant_row RETURNING *)
 INSERT INTO gateway_subproject_mappings(source_workspace_id,access_client_id,project_id,epoch,workspace_id,local_access_client_id,consumer_id)
 SELECT 'team',$3,project_id,$4,workspace_id,access_client_id,id FROM consumer`, w, id, key.Key.AccessClient, epoch)
				if err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	change := spBindingChange{"direct", "agent:local", 1, true}
	request := func(rev int) crObject {
		return crObject{"revision": rev, "projectId": id, "bindings": []spBindingChange{change}}
	}
	seedEpoch("team", 1)
	first := request(1)
	first["previewHash"] = call("team", "preview", first, 200)["previewHash"]
	call("team", "apply", first, 200)
	seedEpoch("target", 2)
	call("team", "preview", request(3), 404)
	row := request(3)
	row["activate"] = true
	row["accessClient"] = peer.Key.AccessClient
	batch := crObject{"items": []crObject{row}}
	preview := call("target", "preview", batch, 200)
	result := func(out crObject) crObject {
		t.Helper()
		r := array(out, "results")[0].(crObject)
		if r["error"] != nil {
			t.Fatal(r["error"])
		}
		return r["result"].(crObject)
	}
	view := result(preview)
	if rows := array(view, "bindings"); len(rows) != 1 || rows[0].(crObject)["bindingId"] != nil || len(array(view, "publications")) != 1 {
		t.Fatal(view)
	}
	row["previewHash"] = view["previewHash"]
	batch["batchId"] = preview["batchId"]
	if result(call("target", "apply", batch, 200))["activated"] != true {
		t.Fatal("activation failed")
	}
	if err := g.evaluationTx(t.Context(), func(op *operation) error {
		items, err := op.subprojectBindings("target", id, peer.Key.AccessClient, []string{"direct"})
		if err == nil && (len(items) != 1 || !items[0].Enabled || items[0].Name != "direct") {
			t.Error("missing local pin")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	own := request(4)
	ownView := call("target", "preview", own, 200)
	if rows := array(ownView, "bindings"); len(rows) != 1 || rows[0].(crObject)["bindingId"] != nil {
		t.Fatal("independent pin leaked to creator")
	}
	own["previewHash"] = ownView["previewHash"]
	call("target", "apply", own, 200)
	releaseExec(t, g.db, "UPDATE gateway_subproject_access SET denied=true WHERE access_client_id=$1", owner.Key.AccessClient)
	call("target", "preview", request(5), 404)
	releaseExec(t, g.db, "UPDATE gateway_subproject_access SET denied=false WHERE access_client_id=$1", owner.Key.AccessClient)
	seedEpoch("team", 3)
	call("target", "preview", request(6), 404)
	call("team", "apply", first, 409)
	if rows := array(call("team", "preview", request(6), 200), "bindings"); len(rows) != 1 || rows[0].(crObject)["bindingId"] != nil {
		t.Fatal("old pin revived")
	}
}
