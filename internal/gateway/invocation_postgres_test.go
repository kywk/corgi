package gateway

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestPostgresInvocation(t *testing.T) {
	f := newPostgresFixture(t).withReleaseAdmin(releaseTestAdmin(map[string][]RoleAssignment{
		policyTestAuthor: {{Role: workbenchSuperadmin}}, policyTestReviewer: {{Role: workbenchSuperadmin}},
	}))
	s := Scope{WorkspaceID: "team", ProjectID: "work"}
	policy := basicPolicy()
	policy.ModelRequestBudget = 8
	f.project(s.WorkspaceID, policy, policy, s.ProjectID)
	db := f.releaseDB()
	seedReleaseFixtureModel(t, db, s.WorkspaceID)
	f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", releaseFixtureAgent("local"))
	c := aliasTestContract()
	c.Capabilities["multi_turn"], c.Capabilities["input_required"] = true, true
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
	settings := workbenchPublicationSettings{
		DirectAgentIDs: []string{"local", "remote"},
		Groups:         map[string]workbenchGroup{"local": {WorkbenchGroupRoute: WorkbenchGroupRoute{"ordered", []string{"remote", "local"}}}},
		Agents:         map[string]workbenchAgentPin{"local": {CompanyRevision: 1, AssignmentRevision: 1, Contract: &c}, "remote": {RemoteRevision: 1, AssignmentRevision: 1, Contract: &c}},
		Aliases: []publicationBinding{
			{WorkbenchTarget{"agent", "local"}, "direct", "direct", c},
			{WorkbenchTarget{"agent", "remote"}, "upstream", "upstream", c},
			{WorkbenchTarget{"group", "local"}, "mixed", "mixed", c}},
	}
	path := pw07PublicationPath(s)
	draft := func(base int64) ReleaseDraft {
		return unpack[ReleaseDraft](t, f.releaseWant(201, "POST", path+"/drafts", policyTestAuthor, releaseBody(base, "publish", settings)))
	}
	pw07Publish(t, f, draft(0), path, policyTestAuthor, policyTestReviewer)

	key := seedConsumerKey(t, db, s, "")
	other := seedConsumerKey(t, db, s, "")
	ctx := t.Context()
	app := &Gateway{db: db}
	run := func(g *Gateway, token string, m invocationMessage) (string, error) {
		var id string
		err := g.evaluationTx(ctx, func(op *operation) error {
			actor, err := op.resolveConsumer(token)
			if err != nil {
				return err
			}
			op.actor = actor
			if m.Action == "cancel" {
				return op.cancelPublished(m.Alias, m.TaskID)
			}
			id, err = op.invokePublished(m)
			return err
		})
		return id, err
	}
	expect := func(token string, m invocationMessage, want error) string {
		t.Helper()
		id, err := run(app, token, m)
		if !errors.Is(err, want) {
			t.Fatalf("%s %s: got %v, want %v", m.Action, m.MessageID, err, want)
		}
		return id
	}
	send := invocationMessage{Alias: "mixed", MessageID: "one", Action: "send", Input: json.RawMessage(`{"text":"hello","n":1}`)}
	type result struct {
		id  string
		err error
	}
	results := make(chan result, 2)
	for _, g := range []*Gateway{app, {db: f.releaseDB()}} {
		go func() { id, err := run(g, key.Token, send); results <- result{id, err} }()
	}
	first, second := <-results, <-results
	if first.err != nil || second.err != nil || first.id == "" || first.id != second.id {
		t.Fatalf("concurrent sends: %+v %+v", first, second)
	}
	id := first.id
	var contextID string
	if err := db.QueryRow(`SELECT a2a_context_id FROM gateway_tasks WHERE id=$1 AND agent_id='remote'
 AND model_id IS NULL AND status='queued' AND NOT EXISTS(SELECT FROM gateway_attempts WHERE task_id=$1)
 AND (SELECT count(*) FROM gateway_tasks WHERE consumer_id=$2)=1`, id, key.Key.ID).Scan(&contextID); err != nil {
		t.Fatal(err)
	}
	retry := send
	retry.Input = json.RawMessage(`{"n":1, "text":"hello"}`)
	if expect(key.Token, retry, nil) != id {
		t.Fatal("canonical replay changed task")
	}
	retry.Input = json.RawMessage(`{"text":"changed"}`)
	expect(key.Token, retry, errConflict)
	resume := invocationMessage{Alias: "mixed", TaskID: id, ContextID: contextID, MessageID: "two", Action: "input", Input: json.RawMessage(`{"answer":42}`)}
	releaseExec(t, db, `UPDATE gateway_tasks SET status='waiting_auth' WHERE id=$1`, id)
	expect(key.Token, resume, errState)
	resume.Action = "auth"
	expect(other.Token, resume, errNotFound)
	releaseExec(t, db, `UPDATE gateway_consumers SET actions='{invoke,cancel}' WHERE id=$1`, key.Key.ID)
	expect(key.Token, resume, errForbidden)
	releaseExec(t, db, `UPDATE gateway_consumers SET actions='{invoke,resume,cancel}' WHERE id=$1`, key.Key.ID)
	if expect(key.Token, resume, nil) != id {
		t.Fatal("authorization changed task")
	}
	releaseExec(t, db, `UPDATE gateway_tasks SET status='waiting_input' WHERE id=$1`, id)
	resume.Action, resume.MessageID = "input", "three"
	releaseExec(t, db, `UPDATE gateway_agent_grants SET enabled=false WHERE agent_id='remote'`)
	expect(key.Token, resume, errNotFound)
	releaseExec(t, db, `UPDATE gateway_agent_grants SET enabled=true WHERE agent_id='remote'`)
	if expect(key.Token, resume, nil) != id || expect(key.Token, resume, nil) != id {
		t.Fatal("continuation changed task")
	}
	var seq int
	if err := db.QueryRow(`SELECT max(seq) FROM gateway_messages JOIN gateway_tasks t ON t.id=task_id
 WHERE t.id=$1 AND t.agent_id='remote' AND t.status='queued'`, id).Scan(&seq); err != nil || seq != 3 {
		t.Fatalf("message sequence %d: %v", seq, err)
	}
	cancel := invocationMessage{Alias: "mixed", TaskID: id, Action: "cancel"}
	releaseExec(t, db, `UPDATE gateway_tasks SET status='running' WHERE id=$1`, id)
	expect(other.Token, cancel, errNotFound)
	expect(key.Token, cancel, nil)
	var pending bool
	if err := db.QueryRow(`SELECT status='running' AND cancel_requested_at IS NOT NULL FROM gateway_tasks WHERE id=$1`, id).Scan(&pending); err != nil || !pending {
		t.Fatalf("pending cancel %v: %v", pending, err)
	}
	releaseExec(t, db, `UPDATE gateway_tasks SET status='succeeded' WHERE id=$1`, id)
	resume.MessageID = "four"
	expect(key.Token, resume, errState)
	send.ContextID, send.MessageID = contextID, "followup"
	expect(other.Token, send, errNotFound)
	for _, status := range []string{"failed", "rejected"} {
		send.MessageID = "followup-" + status
		next := expect(key.Token, send, nil)
		if next == id {
			t.Fatal("terminal task reopened")
		}
		releaseExec(t, db, `UPDATE gateway_tasks SET status=$2 WHERE id=$1`, next, status)
		resume.TaskID = next
		expect(key.Token, resume, errState)
	}
	send.Alias = "direct"
	local := expect(key.Token, send, nil)
	var bound bool
	if err := db.QueryRow(`SELECT t.agent_id='local' AND t.model_id=b.model_id AND t.a2a_context_id=$2
 FROM gateway_tasks t JOIN gateway_task_model_bindings b ON t.id=b.task_id WHERE t.id=$1`, local, contextID).Scan(&bound); err != nil || !bound {
		t.Fatalf("managed binding %v: %v", bound, err)
	}
	cancel.Alias, cancel.TaskID = "direct", local
	expect(key.Token, cancel, nil)
	resume.Alias, resume.TaskID = "direct", local
	expect(key.Token, resume, errState)
	var status string
	if err := db.QueryRow(`SELECT status FROM gateway_tasks WHERE id=$1`, local).Scan(&status); err != nil || status != "cancelled" {
		t.Fatalf("queued cancellation %q: %v", status, err)
	}
}
