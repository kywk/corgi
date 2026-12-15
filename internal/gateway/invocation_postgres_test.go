package gateway

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"
)

func TestPostgresInvocation(t *testing.T) {
	f := newPostgresFixture(t).withReleaseAdmin(releaseTestAdmin(map[string][]RoleAssignment{
		policyTestAuthor: {{Role: workbenchSuperadmin}}, policyTestReviewer: {{Role: workbenchSuperadmin}},
	}))
	f.project("team", basicPolicy(), basicPolicy())
	s := invocationProject(t, f, "work")
	db := f.releaseDB()
	c := aliasTestContract()
	c.Capabilities["multi_turn"], c.Capabilities["input_required"] = true, true
	settings := aliasFixture(t, f, db, c)
	path := pw07PublicationPath(s)
	draft := func(base int64) ReleaseDraft {
		return unpack[ReleaseDraft](t, f.releaseWant(201, "POST", path+"/drafts", policyTestAuthor, releaseBody(base, "publish", settings)))
	}
	pw07Publish(t, f, draft(0), path, policyTestAuthor, policyTestReviewer)

	key := invocationKey(t, f, s)
	approveInvocation(t, f.app, key, s, "mixed")
	approveInvocation(t, f.app, key, s, "direct")
	other := invocationKey(t, f, s)
	approveInvocation(t, f.app, other, s, "mixed")
	ctx := t.Context()
	app := &Gateway{db: db}
	run := func(g *Gateway, token string, m invocationMessage) (string, error) {
		var id string
		err := g.evaluationTx(ctx, func(op *operation) error {
			op.request = httptest.NewRequest("POST", "/", nil)
			op.request.SetPathValue("project", s.ProjectID)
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
 AND (SELECT count(*) FROM gateway_tasks WHERE key_id=$2)=1`, id, key.Key.ID).Scan(&contextID); err != nil {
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
	releaseExec(t, db, `UPDATE gateway_consumers SET actions='{invoke,cancel}' WHERE lineage_id=$1`, key.Key.LineageID)
	if _, err := run(app, key.Token, resume); err == nil || err.Error() != "action_denied" {
		t.Fatalf("resume permission: %v", err)
	}
	releaseExec(t, db, `UPDATE gateway_consumers SET actions='{invoke,resume,cancel}' WHERE lineage_id=$1`, key.Key.LineageID)
	releaseExec(t, db, "UPDATE gateway_binding_revisions SET is_default=false WHERE publication_id='group:local'")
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
	releaseExec(t, db, "UPDATE gateway_binding_revisions SET is_default=true WHERE publication_id='group:local'")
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
	expect(key.Token, send, errConflict)
	send.MessageID = "new"
	expect(key.Token, send, errBindingRevision)
	send.ContextID = ""
	local := expect(key.Token, send, nil)
	var bound bool
	if err := db.QueryRow(`SELECT t.agent_id='local' AND t.model_id=b.model_id AND t.a2a_context_id<>$2
 FROM gateway_tasks t JOIN gateway_task_model_bindings b ON t.id=b.task_id WHERE t.id=$1`, local, contextID).Scan(&bound); err != nil || !bound {
		t.Fatalf("managed binding %v: %v", bound, err)
	}
	cancel.Alias, cancel.TaskID = "direct", local
	expect(key.Token, cancel, nil)
	resume.Alias, resume.TaskID, resume.MessageID = "direct", local, "cancelled"
	if err := db.QueryRow("SELECT a2a_context_id FROM gateway_tasks WHERE id=$1", local).Scan(&resume.ContextID); err != nil {
		t.Fatal(err)
	}
	expect(key.Token, resume, errState)
	var status string
	if err := db.QueryRow(`SELECT status FROM gateway_tasks WHERE id=$1`, local).Scan(&status); err != nil || status != "cancelled" {
		t.Fatalf("queued cancellation %q: %v", status, err)
	}
}
