package gateway

import (
	"database/sql"
	"encoding/json"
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
 INSERT INTO gateway_agent_grants VALUES ('team','local',true,1,'approved'),('team','remote',true,1,'approved');
 INSERT INTO gateway_project_agents(workspace_id,project_id,agent_id,kind,allow_project_customization,remote_revision)
 VALUES ('team','work','remote','remote',false,1);
 INSERT INTO gateway_project_agents(workspace_id,project_id,agent_id,provider_id,model_id,company_revision,allow_project_customization)
 SELECT 'team','work',id,provider_id,model_id,1,false FROM gateway_company_agents WHERE id='local'`)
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
	}))
	s := Scope{WorkspaceID: "team", ProjectID: "work"}
	f.project(s.WorkspaceID, basicPolicy(), basicPolicy(), s.ProjectID, "sibling")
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
		entries, err := op.effectivePublications(Scope{WorkspaceID: s.WorkspaceID, ProjectID: "sibling"}, "mixed")
		if len(entries) != 0 {
			t.Error("alias escaped its project")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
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
	check("direct upstream ")
	releaseExec(t, db, `UPDATE gateway_agent_grants SET enabled=false,revision=2 WHERE agent_id='remote'`)
	check("direct ")
}
