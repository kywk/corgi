package gateway

import "testing"

func TestSP31Auth(t *testing.T) {
	f, g, parent, child := invocationFixture(t)
	owner := invocationKey(t, f, parent)
	peer := invocationKey(t, f, parent)
	approveInvocation(t, g, owner, parent, "direct")
	approveInvocation(t, g, owner, parent, "upstream")
	approveInvocation(t, g, peer, parent, "direct")
	approveInvocation(t, g, peer, parent, "mixed")
	limited := unpack[issuedKey](t, f.releaseWant(201, "POST", invocationKeys, policyTestAuthor, crObject{
		"revision": invocationRevision(t, f), "name": "limited", "environment": "non_prod", "owner": "alice", "owningTeam": "team",
		"accessClient": owner.Key.AccessClient, "grants": []keyGrant{{ProjectID: parent.ProjectID, Enabled: true, Actions: []string{"read"}, Targets: []string{"direct"}}}}))
	releaseExec(t, g.db, "UPDATE gateway_projects SET status='suspended' WHERE id=$1", child.ProjectID)
	releaseExec(t, g.db, `INSERT INTO gateway_subprojects(workspace_id,project_id,parent_workspace_id,parent_project_id,external_id,creator_access_client_id)
 VALUES ('team',$1,'team',$2,'case',$3)`, child.ProjectID, parent.ProjectID, owner.Key.AccessClient)
	mapClient := func(client string) {
		t.Helper()
		if err := g.evaluationTx(t.Context(), func(op *operation) error {
			return op.ensureSubprojectMapping(parent.WorkspaceID, client, child.ProjectID)
		}); err != nil {
			t.Fatal(err)
		}
	}
	mapClient(owner.Key.AccessClient)
	path := "/v1/projects/" + child.ProjectID
	protocolPath := path + "/agents/direct/tasks"
	resolve := func(key issuedKey, route string, want error) principal {
		t.Helper()
		return resolvePA12(t, g, key.Token, child.ProjectID, route, want)
	}
	pa21Request(t, g, peer.Token, path, "", 404)
	pa21Request(t, g, owner.Token, path, "", 200)
	original := resolve(owner, protocolPath, nil)
	releaseExec(t, g.db, `INSERT INTO gateway_subproject_access(source_workspace_id,access_client_id,project_id,independent)
 VALUES ('team',$1,$2,true)`, peer.Key.AccessClient, child.ProjectID)
	resolve(peer, path, errProjectInaccessible)
	mapClient(peer.Key.AccessClient)
	mapClient(peer.Key.AccessClient)
	other := resolve(peer, protocolPath, nil)
	if original.consumerID == other.consumerID || original.localAccessClientID == other.localAccessClientID {
		t.Fatal("shared local identity")
	}
	discover := crObject{"ref": child.ProjectID, "source": "discover", "manifestVersion": "1.0"}
	selector := crObject{"subproject": crObject{"parent": parent.ProjectID, "externalProjectId": "case"}, "source": "discover", "manifestVersion": "1.0"}
	hello := func(key issuedKey) crObject {
		t.Helper()
		return pa21Request(t, g, key.Token, crHello, crHandshake(discover, selector), 200)
	}
	for _, key := range []issuedKey{owner, peer} {
		result := hello(key)
		if len(array(result, "projects")) != 2 {
			t.Fatal(result["errors"])
		}
		for _, row := range array(result, "projects") {
			agents := array(row.(crObject), "agents")
			if key.Key.LineageID == owner.Key.LineageID && len(agents) != 2 ||
				key.Key.LineageID == peer.Key.LineageID && (len(agents) != 1 || agents[0].(crObject)["name"] != "direct" || agents[0].(crObject)["bindingId"] != nil) {
				t.Fatal("unexpected requirement visibility", agents)
			}
		}
	}
	// Real client replacement clears the parent ceiling, leaving the lineage intact.
	f.releaseWant(200, "PUT", "/admin/workspaces/team/access-clients/"+owner.Key.AccessClient, policyTestAuthor, crObject{"name": "owner", "revision": invocationRevision(t, f), "enabled": true, "grants": []keyGrant{}})
	resolve(owner, path, errProjectInaccessible)
	f.releaseWant(404, "POST", invocationKeys+"/"+owner.Key.LineageID+"/rotate", policyTestAuthor, crObject{"revision": invocationRevision(t, f)})
	releaseExec(t, g.db, "UPDATE gateway_subproject_access SET independent=true,revision=revision+1 WHERE project_id=$1", child.ProjectID)
	pa21Request(t, g, owner.Token, path, "", 200)
	result := hello(owner)
	if len(array(result, "projects")) != 1 || array(result, "projects")[0].(crObject)["index"] != float64(0) || len(array(result, "errors")) != 1 {
		t.Fatal("parent selector bypassed revocation", result["errors"])
	}
	rotated := unpack[issuedKey](t, f.releaseWant(201, "POST", invocationKeys+"/"+owner.Key.LineageID+"/rotate", policyTestAuthor, crObject{"revision": invocationRevision(t, f)}))
	if p := resolve(rotated, path, nil); p.principalID != original.principalID {
		t.Fatal("rotation lost principal")
	}
	p := resolve(limited, protocolPath, nil)
	if p.principalID == original.principalID || !p.allows("read", "direct") || p.allows("read", "upstream") || p.allows("invoke", "direct") {
		t.Fatal("lineage ceilings combined")
	}
	f.releaseWant(200, "PATCH", invocationKeys+"/"+limited.Key.LineageID, policyTestAuthor, crObject{"revision": invocationRevision(t, f), "grants": []keyGrant{}})
	resolve(limited, path, errProjectInaccessible)
	deny := func(value bool) {
		t.Helper()
		releaseExec(t, g.db, "UPDATE gateway_subproject_access SET denied=$1,revision=revision+1 WHERE project_id=$2 AND access_client_id=$3", value, child.ProjectID, owner.Key.AccessClient)
	}
	deny(true)
	for _, route := range []string{path, path + "/availability", path + "/messages:send", path + "/messages:stream", protocolPath, path + "/mcp", "/artifacts/download"} {
		resolve(rotated, route, errProjectInaccessible)
	}
	if len(array(hello(owner), "projects")) != 0 {
		t.Fatal("denied handshake")
	}
	resolve(peer, path, nil)
	deny(false)
	releaseExec(t, g.db, "UPDATE gateway_subprojects SET archived_at=now() WHERE project_id=$1", child.ProjectID)
	for _, scope := range []Scope{child, parent} {
		if err := g.evaluationTx(t.Context(), func(op *operation) error {
			project, err := op.project(scope.WorkspaceID, scope.ProjectID)
			if err != nil {
				return err
			}
			if err := op.changeProjectStatus(&project, projectArchived, "closed"); err != nil {
				return err
			}
			pubs, err := op.reviewedPublications(child, "direct", true)
			if err != nil {
				return err
			}
			if len(pubs) != 1 {
				t.Fatal("historical contract unavailable")
			}
			live, err := op.effectivePublications(child, "direct")
			if len(live) != 0 {
				t.Fatal("archived child advertised")
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		for _, route := range []string{path, path + "/availability", path + "/messages:send", path + "/messages:stream"} {
			resolve(rotated, route, errProjectInaccessible)
		}
		for _, route := range []string{protocolPath, path + "/mcp", "/artifacts/download"} {
			p := resolve(rotated, route, nil)
			if p.principalID != original.principalID || len(p.consumerActions) != 1 || !p.allows("read", "direct") {
				t.Fatal("archive must preserve read only")
			}
		}
	}
	deny(true)
	resolve(rotated, protocolPath, errProjectInaccessible)
}
