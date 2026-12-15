package event

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/testdb"
)

func TestAT10(t *testing.T) {
	ctx := t.Context()
	db, err := sql.Open("postgres", testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`
 INSERT INTO gateway_workspaces(id,name) VALUES ('w','W');
 INSERT INTO gateway_projects(workspace_id,id,name,background,policy,policy_version,limits)
 VALUES ('w','prj_029a4321-0000-4000-a000-000000000001','P','','{}',1,'{}');
 INSERT INTO gateway_policy_versions(workspace_id,project_id,version,limits,policy) VALUES ('w','prj_029a4321-0000-4000-a000-000000000001',1,'{}','{}');
 INSERT INTO gateway_tasks(id,workspace_id,project_id,user_id,key_lineage_id,capability,tools,model_id,
 model_requests,input,background,policy_version,status,idempotency_key,request_hash,created_at,updated_at)
 VALUES ('t','w','prj_029a4321-0000-4000-a000-000000000001','u','l','work','{}','',0,'private input','',1,'queued','key','hash',now(),now())`)
	scope := Scope{WorkspaceID: "w", ProjectID: "prj_029a4321-0000-4000-a000-000000000001", UserID: "u", ConsumerID: "c", PrincipalID: "actor", TaskID: "t"}
	revoked := false
	authorize := func(_ context.Context, a Action, b Subscription, e Event) error {
		if b.ConsumerID != "c" || b.PrincipalID != "actor" || (a == Push && revoked) {
			return ErrNotFound
		}
		return nil
	}
	s := Store{DB: db, Authorize: authorize}
	sub, err := s.Subscribe(ctx, scope, "dest")
	if err != nil {
		t.Fatal(err)
	}
	if again, err := s.Subscribe(ctx, scope, "dest"); err != nil || again != sub {
		t.Fatalf("duplicate: %v %v", again, err)
	}
	other := scope
	other.UserID = "other"
	if _, err := s.ReadAfter(ctx, other, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-user: %v", err)
	}
	other = scope
	other.PrincipalID = "other"
	if _, err := s.Subscribe(ctx, other, "dest"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-principal: %v", err)
	}

	// Force a sequence overflow inside the AFTER trigger, without changing DDL.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`INSERT INTO gateway_task_events(task_id,seq,kind,status,reason_code)
 VALUES ('t',9223372036854775807,'status','queued','')`); err != nil {
		t.Fatal(err)
	}
	_, err = tx.Exec(`UPDATE gateway_tasks SET status='running'`)
	var pg *pq.Error
	if !errors.As(err, &pg) || pg.Code != "22003" {
		t.Fatalf("expected outbox overflow: %v", err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	var status string
	if err = db.QueryRow("SELECT status FROM gateway_tasks").Scan(&status); err != nil || status != "queued" {
		t.Fatalf("rollback: %q %v", status, err)
	}

	cancelled, err := s.Subscribe(ctx, scope, "cancel")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Cancel(ctx, cancelled); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE gateway_tasks SET status='running';
 UPDATE gateway_tasks SET reason_code='progress';
 UPDATE gateway_tasks SET reason_code='progress';
 UPDATE gateway_tasks SET status='waiting_input',reason_code='';
 UPDATE gateway_tasks SET status='running';
 UPDATE gateway_tasks SET status='succeeded',result_ref='private result'`)
	page, err := s.ReadAfter(ctx, scope, 0)
	if err != nil || len(page) != 7 || page[2].ReasonCode != "progress" || page[3].Status != "waiting_input" ||
		page[5].Kind != "artifact" || page[6].Kind != "status" || page[6].Status != "succeeded" {
		t.Fatalf("events: %+v %v", page, err)
	}
	tail, err := s.ReadAfter(ctx, scope, 5)
	if err != nil || len(tail) != 2 || tail[0].ID != page[5].ID {
		t.Fatalf("resume: %v %v", tail, err)
	}
	if _, err = s.Subscribe(ctx, scope, "late"); !errors.Is(err, ErrTerminal) {
		t.Fatalf("late subscription: %v", err)
	}

	// Lose the ack after the receiver commits. Another worker must replay
	// exactly the same identity before advancing to the next event.
	seen := map[string]int{}
	receive := func(_ context.Context, b Subscription, e Event) error {
		if b != sub || e.Seq != int64(len(seen)+1) && seen[e.ID] == 0 || e.ID != page[e.Seq-1].ID {
			t.Fatalf("unordered: %+v %+v", b, e)
		}
		seen[e.ID]++
		return nil
	}
	d, err := s.claim(ctx)
	if err != nil {
		t.Fatal(err)
	}
	receive(ctx, d.sub, d.event)
	worker := Store{DB: db, Authorize: authorize}
	deliver := func(send Sender, want bool) {
		t.Helper()
		if ok, err := worker.DeliverOne(ctx, send); err != nil || ok != want {
			t.Fatalf("delivery %v, want %v: %v", ok, want, err)
		}
	}
	deliver(receive, false)
	exec("UPDATE gateway_task_deliveries SET next_attempt_at=now() WHERE id=$1", d.id)
	deliver(receive, true)
	if seen[d.event.ID] != 2 {
		t.Fatal("lost replay")
	}
	if err = s.finish(ctx, d, "sent", "", 0); !errors.Is(err, ErrLease) {
		t.Fatalf("stale ack: %v", err)
	}
	for range len(page) - 1 {
		deliver(receive, true)
	}
	deliver(receive, false)

	// Use a new nonterminal task to exercise retry exhaustion and revocation.
	exec(`INSERT INTO gateway_tasks(id,workspace_id,project_id,user_id,key_lineage_id,capability,tools,model_id,
 model_requests,input,background,policy_version,status,idempotency_key,request_hash,created_at,updated_at)
 SELECT 'r',workspace_id,project_id,user_id,key_lineage_id,capability,tools,model_id,
 model_requests,input,background,policy_version,'queued','retry',request_hash,now(),now() FROM gateway_tasks WHERE id='t'`)
	scope.TaskID = "r"
	if _, err = s.Subscribe(ctx, scope, "retry"); err != nil {
		t.Fatal(err)
	}
	exec("UPDATE gateway_tasks SET status='running' WHERE id='r'")
	fail := func(_ context.Context, _ Subscription, e Event) error {
		if e.Seq != 1 {
			t.Fatal("overtook retry")
		}
		return errors.New("sensitive remote error")
	}
	for i := range MaxAttempts {
		deliver(fail, true)
		if i < MaxAttempts-1 {
			deliver(fail, false)
			exec("UPDATE gateway_task_deliveries SET next_attempt_at=now() WHERE task_id='r' AND seq=1")
		}
	}
	revoked = true
	deliver(receive, true)
	var dead int
	if err = db.QueryRow(`SELECT count(*) FROM gateway_task_deliveries WHERE state='dead' AND
 ((seq=1 AND reason='exhausted') OR (seq=2 AND reason='denied'))`).Scan(&dead); err != nil || dead != 2 {
		t.Fatalf("dead letters: %d %v", dead, err)
	}
}
