package gateway

import (
	"database/sql"
	"encoding/json"
	"reflect"
	"slices"
	"testing"
)

func aliasTestContract() PublicationContract {
	return PublicationContract{
		ID: "work", Version: 1, Input: json.RawMessage(`{"type":"object","required":["text"]}`), Output: json.RawMessage(`{"type":"object","required":["result"]}`),
		Semantics:    map[string]json.RawMessage{"capability": json.RawMessage(`"work"`)},
		Capabilities: map[string]bool{"streaming": false, "multi_turn": false, "input_required": false, "cancel": true},
		SideEffects:  "none", Idempotency: "required", Timeout: 30, Retention: map[string]json.RawMessage{"mode": json.RawMessage(`"metadata_only"`)},
	}
}

func TestPublicationAliasCompatibility(t *testing.T) {
	offer, want := aliasTestContract(), aliasTestContract()
	offer.Input = json.RawMessage(`{"required":["text"], "type":"object"}`)
	offer.Capabilities["streaming"] = true
	if !offer.valid() || !offer.supports(want) {
		t.Fatal("valid subset rejected")
	}
	for _, change := range []func(*PublicationContract){
		func(c *PublicationContract) { c.Version++ },
		func(c *PublicationContract) { c.Output = json.RawMessage(`{"type":"object"}`) },
		func(c *PublicationContract) { c.Semantics["capability"] = json.RawMessage(`"other"`) },
		func(c *PublicationContract) { c.SideEffects = "write" },
		func(c *PublicationContract) { c.Idempotency = "none" },
		func(c *PublicationContract) { c.Timeout++ },
		func(c *PublicationContract) { c.Retention["mode"] = json.RawMessage(`"persistent"`) },
	} {
		mismatch := aliasTestContract()
		change(&mismatch)
		if offer.supports(mismatch) {
			t.Errorf("accepted incompatible contract %s", mismatch.json())
		}
	}
	for feature := range want.Capabilities {
		member := aliasTestContract()
		member.Capabilities[feature] = false
		promise := aliasTestContract()
		promise.Capabilities[feature] = true
		if member.supports(promise) {
			t.Errorf("overpromised %s", feature)
		}
	}
}

func aliasFixture(t *testing.T, f fixture, db *sql.DB, c PublicationContract) workbenchPublicationSettings {
	t.Helper()
	seedReleaseFixtureModel(t, db, "team")
	f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", releaseFixtureAgent("local"))

	releaseExec(t, db, `INSERT INTO gateway_company_agents(id,name,enabled,capability,pricing_kind,price_amount_minor,price_currency,kind)
 VALUES ('remote','Remote',true,'work','free',0,'','remote');
 INSERT INTO gateway_remote_agents(agent_id,card_url,connection_mode,timeout_seconds,cost_policy_id)
 VALUES ('remote','https://example.invalid/card','direct',60,'fixed');
 INSERT INTO gateway_remote_revisions(agent_id,revision,card_url,connection_mode,timeout_seconds,cost_policy_id,endpoint,protocol_version,capabilities,digest)
 VALUES ('remote',1,'https://example.invalid/card','direct',60,'fixed','https://example.invalid/http','1.0','{"streaming":false}','digest')`)
	releaseExec(t, db, `INSERT INTO gateway_remote_approvals(agent_id,revision,approved_by,review)
 VALUES ('remote',1,'reviewer',jsonb_build_object('contract',$1::jsonb))`, string(c.json()))
	releaseExec(t, db, `UPDATE gateway_remote_agents SET approved_revision=1 WHERE agent_id='remote';
 INSERT INTO gateway_agent_grants VALUES ('team','local',true,1,'approved'),('team','remote',true,1,'approved')`)
	releaseExec(t, db, `
 INSERT INTO gateway_project_agents(workspace_id,project_id,agent_id,kind,allow_project_customization,remote_revision)
 SELECT workspace_id,id,'remote','remote',false,1 FROM gateway_projects WHERE workspace_id='team' AND slug='work';
 INSERT INTO gateway_project_agents(workspace_id,project_id,agent_id,provider_id,model_id,company_revision,allow_project_customization)
 SELECT p.workspace_id,p.id,c.id,c.provider_id,c.model_id,1,false FROM gateway_company_agents c CROSS JOIN gateway_projects p WHERE c.id='local' AND p.workspace_id='team' AND p.slug='work'`)
	return workbenchPublicationSettings{
		DirectAgentIDs: []string{"local", "remote"},
		Groups:         map[string]workbenchGroup{"local": {WorkbenchGroupRoute: WorkbenchGroupRoute{"ordered", []string{"remote", "local"}}}},
		Agents:         map[string]workbenchAgentPin{"local": {CompanyRevision: 1, AssignmentRevision: 1, Contract: &c}, "remote": {RemoteRevision: 1, AssignmentRevision: 1, Contract: &c}},
		Aliases: []publicationBinding{
			{WorkbenchTarget{"agent", "local"}, "direct", "direct", c},
			{WorkbenchTarget{"agent", "remote"}, "upstream", "upstream", c},
			{WorkbenchTarget{"group", "local"}, "mixed", "mixed", c}},
	}
}

func TestPostgresPublicationAliases(t *testing.T) {
	f := newPostgresFixture(t).withReleaseAdmin(releaseTestAdmin(map[string][]RoleAssignment{
		policyTestAuthor: {{Role: workbenchSuperadmin}}, policyTestReviewer: {{Role: workbenchSuperadmin}},
		"manager": {{Role: workbenchWorkspaceManager, Scope: Scope{WorkspaceID: "team"}}},
		"reader":  {{Role: workbenchBusinessManager, Scope: Scope{WorkspaceID: "team"}}},
	}))
	f.project("team", basicPolicy(), basicPolicy())
	s := Scope{WorkspaceID: "team", ProjectID: pa13Project(t, f, "team", "work")}
	sibling := Scope{WorkspaceID: "team", ProjectID: pa13Project(t, f, "team", "sibling")}
	db := f.releaseDB()
	c := aliasTestContract()
	settings := aliasFixture(t, f, db, c)
	path := pw07PublicationPath(s)
	draft := func(base int64) ReleaseDraft {
		return unpack[ReleaseDraft](t, f.releaseWant(201, "POST", path+"/drafts", policyTestAuthor, releaseBody(base, "publish", settings)))
	}
	pw07Publish(t, f, draft(0), path, policyTestAuthor, policyTestReviewer)
	check := func(aliases string) {
		t.Helper()
		result := unpack[struct {
			Publications []EffectivePublication `json:"publications"`
		}](t, f.releaseWant(200, "GET", path, policyTestAuthor, nil))
		var got string
		for _, entry := range result.Publications {
			got += entry.Alias + " "
		}
		if got != aliases {
			t.Fatalf("effective aliases %q, want %q", got, aliases)
		}
	}
	check("direct mixed upstream ")
	var order string
	if err := db.QueryRow(`SELECT string_agg(kind,',' ORDER BY position) FROM gateway_publication_members WHERE publication_id='group:local'`).Scan(&order); err != nil || order != "remote,managed" {
		t.Fatalf("members %q: %v", order, err)
	}
	app := &Gateway{db: db}
	if err := app.evaluationTx(t.Context(), func(op *operation) error {
		entries, err := op.effectivePublications(sibling, "mixed")
		if len(entries) != 0 {
			t.Error("alias escaped its project")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	releaseExec(t, db, `INSERT INTO gateway_project_agents(workspace_id,project_id,agent_id,kind,provider_id,model_id,company_revision,remote_revision,allow_project_customization)
 SELECT workspace_id,$1,agent_id,kind,provider_id,model_id,company_revision,remote_revision,allow_project_customization FROM gateway_project_agents WHERE workspace_id=$2 AND project_id=$3`, sibling.ProjectID, s.WorkspaceID, s.ProjectID)
	second := pw07PublicationPath(sibling)
	otherDraft := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", second+"/drafts", policyTestAuthor, releaseBody(0, "publish", settings)))
	pw07Publish(t, f, otherDraft, second, policyTestAuthor, policyTestReviewer)
	testPublicationSwitches(t, f, s, sibling)
	settings.Aliases[2].Alias = "direct"
	f.releaseWant(400, "POST", path+"/drafts", policyTestAuthor, releaseBody(1, "duplicate", settings))
	settings.Aliases[2].Alias = "mixed"
	settings.Aliases[0].Alias = "renamed"
	d := draft(1)
	pre := unpack[ReleasePreflight](t, f.releaseWant(200, "POST", path+"/drafts/"+d.DraftID+"/preflight", policyTestAuthor, releaseExpected(d.DraftVersion)))
	if !pre.Blocked || pre.TargetChecks[0].ReasonCode != "publication_binding_conflict" {
		t.Fatalf("alias rebound: %+v", pre)
	}
	settings.Aliases[0].Alias = "direct"
	group := settings.Groups["local"]
	group.Disabled = true
	settings.Groups["local"] = group
	pw07Publish(t, f, draft(1), path, policyTestAuthor, policyTestReviewer)
	// Re-enable the operational switches before querying the effective directory.
	if unpack[availabilityState](t, f.releaseWant(200, "GET", releaseProjectPath(s)+"/publications/direct/availability", "manager", nil)).Enabled {
		t.Fatal("republish reset the switch")
	}
	for _, alias := range []string{"direct", "upstream"} {
		target := releaseProjectPath(s) + "/publications/" + alias + "/availability"
		state := unpack[availabilityState](t, f.releaseWant(200, "GET", target, "manager", nil))
		f.releaseWant(200, "PUT", target, "manager", map[string]any{"enabled": true, "revision": state.Revision})
	}
	check("direct upstream ")
	releaseExec(t, db, `UPDATE gateway_agent_grants SET enabled=false,revision=2 WHERE agent_id='remote'`)
	check("direct ")
}

func testPublicationSwitches(t *testing.T, f fixture, s, other Scope) {
	t.Helper()
	base := releaseProjectPath(s)
	agent := base + "/publications/direct/availability"
	group := base + "/publications/mixed/availability"
	project := base + "/availability"
	get := func(path string) availabilityState {
		return unpack[availabilityState](t, f.releaseWant(200, "GET", path, "manager", nil))
	}
	put := func(path, actor string, enabled bool) {
		t.Helper()
		old := get(path)
		input := map[string]any{"revision": old.Revision, "enabled": enabled}
		f.releaseWant(403, "PUT", path, "reader", input)
		got := unpack[availabilityState](t, f.releaseWant(200, "PUT", path, actor, input))
		if got.Enabled != enabled || got.Revision != old.Revision+1 || !reflect.DeepEqual(got, get(path)) {
			t.Fatalf("switch %s: %+v -> %+v", path, old, got)
		}
	}
	f.releaseWant(404, "GET", base+"/publications/missing/availability", "manager", nil)
	if get(agent).Kind != "agent" || get(group).Kind != "group" || get(agent).TargetID != "local" || get(group).TargetID != "local" {
		t.Fatal("alias resolution failed")
	}
	if !slices.Equal(get(project).AffectedAliases, []string{"direct", "mixed", "upstream"}) || !slices.Equal(get(agent).AffectedAliases, []string{"direct", "mixed"}) || !slices.Equal(get(group).AffectedAliases, []string{"mixed"}) {
		t.Fatal("unexpected affected aliases")
	}
	put(agent, "manager", false)
	var count int
	if err := f.releaseDB().QueryRow(`SELECT count(*) FROM gateway_audit WHERE workspace_id=$1 AND project_id=$2 AND actor_id='manager' AND resource_id='agent:local' AND action='publication.availability.update' AND outcome='ok' AND reason LIKE '%true%false%' AND revision=previous_revision+1`, s.WorkspaceID, s.ProjectID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("target audit %d: %v", count, err)
	}
	if !get(group).Enabled || !get(releaseProjectPath(other)+"/publications/direct/availability").Enabled {
		t.Fatal("agent switch escaped scope")
	}
	put(group, "manager", false)
	put(base+"/publications/upstream/availability", "manager", false)
	if !get(project).Enabled {
		t.Fatal("all targets disabled changed project")
	}
	put(project, policyTestAuthor, false)
	put(project, policyTestAuthor, true)
	if get(agent).Enabled || get(group).Enabled {
		t.Fatal("resume overwrote target state")
	}
	put(group, "manager", true)
	if get(agent).Enabled {
		t.Fatal("group changed agent")
	}
}
