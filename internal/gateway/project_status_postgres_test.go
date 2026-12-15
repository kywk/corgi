package gateway

import "testing"

func TestPostgresProjectGovernanceScope(t *testing.T) {
	f := postgresFixture(t)
	limits := basicPolicy()
	f.project("alpha", limits, limits)
	f.project("beta", limits, limits)
	create := func(w, name string) string {
		base := "/admin/workspaces/" + w + "/projects"
		p := unpack[Project](t, f.want(201, "POST", base, testAdminPrefix+workbenchSuperadmin+"|", "", map[string]any{"name": name, "policy": limits, "limits": limits}))
		return base + "/" + p.ID
	}
	alpha, beta, ops := create("alpha", "qa"), create("beta", "qa"), create("alpha", "ops")
	admin := testAdminPrefix + workbenchSuperadmin + "|"
	scoped := f.workspaceAdmin("alpha")

	policy := limits
	policy.MaxConcurrency = 0
	input := map[string]any{"expected_version": 1, "policy": policy}
	checkFault(t, f.want(404, "PUT", beta+"/policy", scoped, "", input), "not_found")
	f.want(200, "PUT", alpha+"/policy", scoped, "", input)
	for _, path := range []string{beta, ops} {
		p := unpack[Project](t, f.want(200, "GET", path, admin, "", nil))
		if p.PolicyVersion != 1 || p.Policy.MaxConcurrency != limits.MaxConcurrency {
			t.Fatalf("updating policy changed the Project at %s", path)
		}
	}

	release := map[string]bool{"enabled": true}
	checkFault(t, f.want(403, "PUT", alpha+"/release-governance", scoped, "", release), "forbidden")
	f.want(200, "PUT", alpha+"/release-governance", admin, "", release)
	for _, path := range []string{alpha, beta, ops} {
		got := unpack[releaseGovernance](t, f.want(200, "GET", path+"/release-governance", admin, "", nil))
		if got.GlobalEnabled || got.ProjectEnabled != (path == alpha) || got.Enabled != got.ProjectEnabled {
			t.Fatalf("unexpected release governance at %s: %+v", path, got)
		}
	}
}

func TestPostgresPA13Availability(t *testing.T) {
	team := Scope{WorkspaceID: "team"}
	f := newPostgresFixture(t).withReleaseAdmin(releaseTestAdmin(map[string][]RoleAssignment{
		policyTestAuthor: superadmin, "admin": {{Role: workbenchWorkspaceAdmin, Scope: team}},
		"manager": {{Role: workbenchWorkspaceManager, Scope: team}},
		"outside": {{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "other"}}},
	}))
	f.project("team", basicPolicy(), basicPolicy())
	a, b := pa13Project(t, f, "team", "alpha"), pa13Project(t, f, "team", "bravo")
	base := "/admin/workspaces/team/projects/" + a
	path := base + "/availability"
	type state struct {
		Enabled   bool
		Revision  int64
		ProjectID string
	}
	before := unpack[state](t, f.releaseWant(200, "GET", path, "admin", nil))
	if !before.Enabled || before.ProjectID != a {
		t.Fatal(before)
	}
	change := map[string]any{"enabled": false, "revision": before.Revision}
	f.releaseWant(403, "PUT", path, "manager", change)
	f.releaseWant(404, "PUT", path, "outside", change)
	f.want(403, "PUT", path, testAdmin, "", change)
	f.releaseWant(400, "PUT", path, "admin", map[string]any{"revision": before.Revision})
	f.releaseWant(400, "PUT", path, "admin", map[string]bool{"enabled": false})
	f.releaseWant(400, "PUT", base+"/status", "admin", map[string]string{"status": "suspended", "reason": "pause"})
	after := unpack[state](t, f.releaseWant(200, "PUT", path, "admin", change))
	if after.Enabled || after.Revision != before.Revision+1 {
		t.Fatal(after)
	}
	checkFault(t, f.releaseWant(409, "PUT", path, policyTestAuthor, map[string]any{"enabled": true, "revision": before.Revision}), "version_conflict")
	change["revision"] = after.Revision
	if got := unpack[state](t, f.releaseWant(200, "PUT", path, "admin", change)); got != after {
		t.Fatal(got)
	}
	db := f.releaseDB()
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM gateway_audit WHERE actor_id='admin' AND project_id=$1 AND outcome='ok' AND action='project.availability.update' AND previous_revision=$2 AND revision=$3 AND reason LIKE '%active%suspended%'`, a, before.Revision, after.Revision).Scan(&count); err != nil || count != 1 {
		t.Fatalf("audit count %d: %v", count, err)
	}
	releaseExec(t, db, `INSERT INTO gateway_access_clients(workspace_id,id,enabled,name) VALUES ('team','ac_shared',true,'shared')`)
	releaseExec(t, db, `INSERT INTO gateway_access_client_projects(workspace_id,access_client_id,project_id,enabled) VALUES ('team','ac_shared',$1,true),('team','ac_shared',$2,true)`, a, b)
	releaseExec(t, db, `INSERT INTO gateway_key_lineages(access_client_id,workspace_id,lineage_id,name,environment,owner_actor_id,owning_team) VALUES('ac_shared','team','shared','shared','non_prod','owner','team')`)
	releaseExec(t, db, `INSERT INTO gateway_consumers(access_client_id,workspace_id,project_id,id,lineage_id,enabled,create_subproject) VALUES('ac_shared','team',$1,'first','shared',true,true),('ac_shared','team',$2,'second','shared',true,true)`, a, b)
	releaseExec(t, db, `INSERT INTO gateway_keys(id,workspace_id,lineage_id,token_hash,token_mask,expires_at) VALUES('current','team','shared',gen_random_uuid()::text::bytea,'masked',now()+interval '1 day')`)
	archive := map[string]string{"status": "archived", "reason": "closed"}
	f.releaseWant(200, "PUT", base+"/status", "admin", archive)
	if err := db.QueryRow(`SELECT count(*) FROM gateway_consumers c JOIN gateway_keys k USING(workspace_id,lineage_id) JOIN gateway_key_lineages l USING(workspace_id,lineage_id) WHERE k.revoked_at IS NULL AND l.revoked_at IS NULL AND c.enabled=(project_id=$1) AND c.create_subproject=c.enabled`, b).Scan(&count); err != nil || count != 2 {
		t.Fatalf("archive lost isolation %d: %v", count, err)
	}
	f.releaseWant(409, "PUT", path, "admin", map[string]any{"enabled": true, "revision": after.Revision + 1})
	f.releaseWant(409, "PUT", base+"/status", "admin", archive)
}
