package gateway

import "testing"

func (f *sp4Fixture) preview(revision any) sp4Call {
	f.t.Helper()
	var id string
	var rev int
	if err := f.g.db.QueryRow("SELECT id,current_revision FROM gateway_publications WHERE workspace_id='team' AND project_id=$1 AND alias='direct' AND enabled", f.child).Scan(&id, &rev); err != nil {
		f.t.Fatal(err)
	}
	change := crObject{"name": "direct", "publicationId": id, "publicationRevision": rev, "enabled": true}
	body := crObject{"projectId": f.child, "revision": revision, "bindings": []crObject{change}}
	const path = sp4W + "team/subproject-bindings/"
	out := f.call(sp4Call{actor: "source", path: path + "preview", body: body}, 200)
	rows := array(out, "bindings")
	if len(rows) != 1 || len(array(rows[0].(crObject), "missing")) != 0 || regString(out, "previewHash") == "" {
		f.t.Fatal("unusable preview", rows)
	}
	body["previewHash"] = out["previewHash"]
	return sp4Call{actor: "source", path: path + "apply", body: body}
}

func (f *sp4Fixture) checkProjection(w, actor string, current bool) {
	f.t.Helper()
	list := f.call(sp4Call{actor: actor, path: sp4W + w + "/projects"}, 200)
	found := false
	for _, p := range array(list, "projects") {
		if p.(crObject)["id"] == f.child {
			found = true
		}
	}
	if found != current {
		f.t.Fatalf("workspace %s child visible=%t", w, found)
	}
	if !current {
		f.call(sp4Call{actor: actor, path: f.project(w) + "/transfers"}, 404)
	}
}

func TestSP4TransferAC15Epoch(t *testing.T) {
	f := newSP4Fixture(t)
	db := f.g.db
	parent := Scope{WorkspaceID: "team", ProjectID: f.parent}
	peer := invocationKey(t, f.base, parent)
	denied := invocationKey(t, f.base, parent)
	for _, key := range []issuedKey{peer, denied} {
		approveInvocation(t, f.g, key, parent, "direct")
		releaseExec(t, db, `INSERT INTO gateway_subproject_access(source_workspace_id,access_client_id,project_id,independent,can_archive)
 VALUES('team',$1,$2,true,true)`, key.Key.AccessClient, f.child)
		if err := f.g.evaluationTx(t.Context(), func(op *operation) error { return op.ensureSubprojectMapping("team", key.Key.AccessClient, f.child) }); err != nil {
			t.Fatal(err)
		}
	}
	releaseExec(t, db, "UPDATE gateway_subproject_access SET denied=true WHERE project_id=$1 AND access_client_id=$2", f.child, denied.Key.AccessClient)
	releaseExec(t, db, "INSERT INTO gateway_access_clients(workspace_id,id,name,enabled) VALUES('dest',$1,'Other',true)", f.owner.Key.AccessClient)
	releaseExec(t, db, `INSERT INTO gateway_projects(workspace_id,id,slug,name,background,policy,policy_version,limits)
 SELECT 'dest',$1,'sibling','Sibling','','{}',1,limits FROM gateway_projects WHERE workspace_id='team' AND id=$2`, projectD, f.child)
	releaseExec(t, db, `INSERT INTO gateway_access_client_projects(workspace_id,access_client_id,project_id,enabled,actions,targets)
 VALUES('dest',$1,$2,true,'{discover,read,invoke}','{*}')`, f.owner.Key.AccessClient, projectD)
	foreign := f.call(sp4Call{actor: "target", path: sp4W + "dest/api-keys", body: crObject{
		"revision": 0, "name": "other", "environment": "non_prod", "owner": "target", "owningTeam": "dest", "accessClient": f.owner.Key.AccessClient,
		"grants": []keyGrant{{ProjectID: projectD, Enabled: true, Actions: []string{"discover", "read", "invoke"}, Targets: []string{"*"}}}}}, 201)
	foreignToken := regString(foreign, "token")
	pa21Request(t, f.g, foreignToken, "/v1/projects/"+projectD, "", 200)
	limited := unpack[issuedKey](t, f.base.releaseWant(201, "POST", invocationKeys, policyTestAuthor, crObject{
		"revision": invocationRevision(t, f.base), "name": "limited", "environment": "non_prod", "owner": "alice", "owningTeam": "team",
		"accessClient": f.owner.Key.AccessClient, "grants": []keyGrant{{ProjectID: f.parent, Enabled: true, Actions: []string{"read"}, Targets: []string{"direct"}}}}))
	path := "/v1/projects/" + f.child
	detail := "/v1/projects/" + f.parent + "/subprojects/" + f.child
	checkKeys := func() {
		t.Helper()
		pa21Request(t, f.g, foreignToken, path, "", 404)
		pa21Request(t, f.g, f.owner.Token, "/v1/projects/"+projectD, "", 404)
		pa21Request(t, f.g, denied.Token, path, "", 404)
		pa21Request(t, f.g, peer.Token, path, "", 200)
		p := resolvePA12(t, f.g, limited.Token, f.child, path+"/agents/direct/tasks", nil)
		if !p.allows("read", "direct") || p.allows("invoke", "direct") || p.allows("read", "upstream") || p.keyLineageID != limited.Key.LineageID {
			t.Fatal("key ceiling or lineage changed")
		}
	}
	checkKeys()
	applied := f.call(f.preview(1), 200)
	stale := f.preview(applied["revision"])
	before := pa21Request(t, f.g, f.owner.Token, detail, "", 200)
	if before["configured"] != float64(1) || before["permissions"].(crObject)["archive"] != true {
		t.Fatal("missing initial grant or binding")
	}
	revision := before["revision"].(float64)
	// Both moves must leave the parent and its approved requirement intact.
	for _, step := range []struct {
		from, to, actor, key string
		epoch                int
	}{{"team", "dest", "target", "out", 2}, {"dest", "team", "source", "back", 3}} {
		c := f.proposal("dual", step.from, step.to, step.key, true)
		moved := f.call(c, 200)
		if moved["status"] != "accepted" || moved["epoch"] != float64(step.epoch-1) || moved["revision"] != revision {
			t.Fatal("wrong acceptance snapshot", moved)
		}
		f.epoch(step.to, step.epoch)
		f.checkProjection("team", "source", step.to == "team")
		f.checkProjection("dest", "target", step.to == "dest")
		f.count(3, `SELECT count(*) FROM gateway_subproject_access WHERE project_id=$1 AND source_workspace_id='team'
 AND revision=$2 AND NOT can_rename AND NOT can_archive AND derived=(access_client_id=$3)
 AND independent=(access_client_id<>$3) AND denied=(access_client_id=$4)`, f.child, step.epoch, f.owner.Key.AccessClient, denied.Key.AccessClient)
		f.count(step.epoch, `SELECT count(DISTINCT local_access_client_id) FROM gateway_subproject_mappings
 WHERE source_workspace_id='team' AND project_id=$1 AND access_client_id=$2 AND local_access_client_id<>$2`, f.child, f.owner.Key.AccessClient)
		f.count(0, "SELECT count(*) FROM gateway_publications WHERE project_id=$1 AND enabled", f.child)
		f.count(0, "SELECT count(*) FROM gateway_subproject_bindings WHERE project_id=$1 AND epoch>1", f.child)
		f.count(0, "SELECT count(*) FROM gateway_binding_revisions WHERE project_id=$1 AND status='enabled'", f.child)
		checkKeys()
		now := pa21Request(t, f.second, f.owner.Token, detail, "", 200)
		perm := now["permissions"].(crObject)
		if now["revision"].(float64) <= revision || now["status"] != "PENDING_CONFIGURATION" || now["configured"] != float64(0) || now["total"] != float64(1) || perm["rename"] != false || perm["archive"] != false || perm["access"] != true {
			t.Fatal("invalid post-transfer summary", now)
		}
		revision = now["revision"].(float64)
		preview := f.call(sp4Call{actor: step.actor, path: sp4W + step.to + "/subproject-bindings/preview", body: crObject{"projectId": f.child, "revision": revision, "bindings": []any{}}}, 200)
		rows := array(preview, "bindings")
		if len(rows) != 1 || rows[0].(crObject)["bindingId"] != nil || rows[0].(crObject)["enabled"] != false || len(array(preview, "publications")) != 0 {
			t.Fatal("local configuration revived", rows)
		}
		hello := pa21Request(t, f.g, f.owner.Token, crHello, crHandshake(crObject{"ref": f.child, "source": "discover", "manifestVersion": "1.0"}), 200)
		projects := array(hello, "projects")
		if len(projects) != 1 || projects[0].(crObject)["available"] != false || projects[0].(crObject)["accessClient"] != f.owner.Key.AccessClient {
			t.Fatal("original key lost discovery or retained execution")
		}
		request := f.send(before, step.key)
		if f.call(request, 409)["error"].(crObject)["code"] != "agent_not_configured" {
			t.Fatal("stale binding was not rejected as unconfigured")
		}
		f.count(0, "SELECT count(*) FROM gateway_tasks WHERE project_id=$1", f.child)
	}
	if f.call(stale, 409)["error"].(crObject)["code"] != "revision_conflict" {
		t.Fatal("old preview accepted")
	}
	f.count(1, "SELECT count(*) FROM gateway_subprojects WHERE project_id=$1 AND revision=$2 AND NOT activated", f.child, revision)
	releaseExec(t, db, "UPDATE gateway_access_client_projects SET enabled=false WHERE workspace_id='team' AND project_id=$1", f.parent)
	pa21Request(t, f.g, f.owner.Token, path, "", 404)
	pa21Request(t, f.g, peer.Token, path, "", 200)
	pa21Request(t, f.g, denied.Token, path, "", 404)
}

func (f *sp4Fixture) send(snapshot crObject, id string) sp4Call {
	f.t.Helper()
	rows := array(snapshot, "agents")
	if len(rows) != 1 || regString(rows[0].(crObject), "bindingId") == "" {
		f.t.Fatal("missing original binding")
	}
	pin := rows[0].(crObject)
	return sp4Call{actor: "owner", path: "/v1/projects/" + f.child + "/messages:send", body: crObject{
		"name": pin["name"], "bindingId": pin["bindingId"], "bindingRevision": pin["bindingRevision"], "messageId": id, "input": crObject{"text": "check"}}}
}

func TestSP4TransferAC15Subscription(t *testing.T) {
	f := newSP4Fixture(t)
	f.call(f.preview(1), 200)
	registerRunWorker(t, f.base, Scope{WorkspaceID: "team", ProjectID: f.child})
	snapshot := pa21Request(t, f.g, f.owner.Token, "/v1/projects/"+f.parent+"/subprojects/"+f.child, "", 200)
	task := f.call(f.send(snapshot, "original"), 200)
	id := regString(task, "taskId")
	if id == "" {
		t.Fatal("missing task")
	}
	// Bind a real pending task to the original local consumer and publication.
	releaseExec(t, f.g.db, `WITH dest AS (
 INSERT INTO gateway_push_destinations(workspace_id,project_id,consumer_id,publication_id,url,enabled,expires_at)
 SELECT workspace_id,project_id,consumer_id,publication_id,'https://example.invalid/hook',true,now()+interval '1 hour'
 FROM gateway_tasks WHERE id=$1 RETURNING id)
 INSERT INTO gateway_task_subscriptions(task_id,workspace_id,project_id,user_id,consumer_id,principal_id,destination_id)
 SELECT t.id,t.workspace_id,t.project_id,t.user_id,t.consumer_id,t.principal_id,d.id FROM gateway_tasks t CROSS JOIN dest d WHERE t.id=$1`, id)
	const active = "SELECT count(*) FROM gateway_active_push WHERE task_id=$1"
	f.count(1, active, id)
	for _, step := range []struct{ from, to string }{{"team", "dest"}, {"dest", "team"}} {
		path := f.project(step.from) + "/transfers"
		opt := f.call(sp4Call{actor: "dual", path: path}, 200)
		if step.from == "team" && opt["runningTasks"] != float64(1) {
			t.Fatal("expected one running task")
		}
		out := f.call(sp4Call{actor: "dual", path: path, key: step.to, body: crObject{"targetWorkspaceId": step.to, "reason": "subscription", "epoch": opt["epoch"], "revision": opt["revision"], "acceptImmediately": true}}, 200)
		if out["status"] != "accepted" {
			t.Fatal("move failed")
		}
		f.count(0, active, id)
		f.count(1, "SELECT count(*) FROM gateway_task_subscriptions WHERE task_id=$1 AND cancelled_at IS NOT NULL", id)
	}
}
