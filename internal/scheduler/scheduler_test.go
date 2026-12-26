package scheduler

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/testdb"
)

type fakeTx struct {
	pgx.Tx
	t        *testing.T
	updated  bool
	notified bool
	locked   bool
}

func (f *fakeTx) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if sql == observeSQL {
		return pgconn.NewCommandTag("INSERT 0 1"), nil
	}
	if strings.Contains(sql, "INSERT INTO events_event_outbox") {
		if !f.updated || f.notified || args[0] != "w" || args[1] != "p" || args[3] != "task.updated" || !strings.Contains(args[4].(string), `"taskId":"next"`) {
			f.t.Fatal(sql, args)
		}
		f.notified = true
		return pgconn.NewCommandTag("INSERT 0 1"), nil
	}
	if !strings.Contains(sql, "version=$4") || args[3] != int64(1) || args[4] != "working" {
		f.t.Fatal(sql, args)
	}
	if f.updated {
		return pgconn.NewCommandTag("UPDATE 0"), nil
	}
	f.updated = true
	return pgconn.NewCommandTag("UPDATE 1"), nil
}

func TestTransitions(t *testing.T) {
	for _, pair := range [][2]Status{{Submitted, Working}, {Submitted, Rejected}, {Working, InputRequired}, {InputRequired, Submitted}, {Working, Completed}, {Working, Failed}, {Working, Submitted}, {Submitted, Canceled}, {Working, Canceled}, {InputRequired, Canceled}} {
		if !allowed(pair[0], pair[1]) {
			t.Fatal(pair)
		}
	}
	for _, from := range []Status{Canceled, Completed, Rejected, Failed} {
		for _, to := range []Status{Submitted, Working, InputRequired, Completed, Failed, Canceled, Rejected} {
			if allowed(from, to) {
				t.Fatal(from, to)
			}
		}
	}
	task := Task{Status: Submitted, Version: 1}
	tx := &fakeTx{t: t, updated: true}
	if err := advance(t.Context(), tx, &task, 1, Working); err != ErrConflict || task.Version != 1 || task.Status != Submitted {
		t.Fatal(task, err)
	}
	if err := advance(t.Context(), tx, &task, 0, Working); err != ErrConflict {
		t.Fatal(err)
	}
	if err := advance(t.Context(), tx, &task, 1, Completed); err != ErrTransition {
		t.Fatal(err)
	}
}

type scanFunc func(...any) error

func (fn scanFunc) Scan(dst ...any) error { return fn(dst...) }

func (f *fakeTx) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	return scanFunc(func(dst ...any) error {
		switch {
		case strings.Contains(sql, "FROM scheduler_tasks t"):
			for _, fragment := range []string{"FOR UPDATE OF t SKIP LOCKED", "t.status='submitted'"} {
				if !strings.Contains(sql, fragment) {
					f.t.Fatalf("missing %s", fragment)
				}
			}
			if f.locked {
				return pgx.ErrNoRows
			}
			*dst[0].(*string) = "w"
			*dst[1].(*string) = "p"
			*dst[2].(*string) = "next"
			*dst[8].(*int64) = 1
			*dst[9].(*Status) = Submitted
			*dst[11].(*string) = "parent-1"
		case strings.Contains(sql, "FROM scheduler_task_messages"):
			if !strings.Contains(sql, "role='user'") || !strings.Contains(sql, "ORDER BY created_at DESC") || args[0] != "w" || args[1] != "p" || args[2] != "next" {
				f.t.Fatal(sql, args)
			}
			*dst[0].(*json.RawMessage) = json.RawMessage(`{"text":"latest"}`)
		case strings.Contains(sql, "INSERT INTO scheduler_task_attempts"):
			if !f.updated || args[2] != "next" || args[3] == "" || args[4] != "agent" || args[5] != (180*time.Second).Microseconds() {
				f.t.Fatal(args...)
			}
			*dst[0].(*time.Time) = time.Now().Add(180 * time.Second)
		default:
			f.t.Fatal(sql)
		}
		return nil
	})
}

func TestStartAttemptSkipLocked(t *testing.T) {
	e := Engine{TaskTimeout: time.Hour}
	k := TaskKey{"w", "p", "next"}
	var a Attempt
	tx := &fakeTx{t: t, locked: true}
	if err := e.startAttempt(t.Context(), tx, k, "p", "agent", 180*time.Second, &a); err != pgx.ErrNoRows || tx.updated {
		t.Fatal(err)
	}
	tx.locked = false
	if err := e.startAttempt(t.Context(), tx, k, "p", "agent", 180*time.Second, &a); err != nil || string(a.Input) != `{"text":"latest"}` || !tx.notified || a.Version != 2 || a.Status != Working || a.AttemptID == "" || a.AgentID != "agent" || a.ParentTaskID != "parent-1" || a.LeaseExpiresAt.IsZero() {
		t.Fatal(a, err)
	}
}

func TestReceipt(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	e := Engine{Key: key, KeyID: "key"}
	output := []byte(`[{"text":"done"}]`)
	a := Attempt{AttemptID: "attempt", AgentID: "agent"}
	a.TaskID = "task"
	r, err := e.sign(a, output, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"agentId":"agent"`) {
		t.Fatalf("expected agentId=agent in JSON, got %s", b)
	}
	var got Receipt
	if err = json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if err = got.Verify(pub, "key", output); err != nil {
		t.Fatal(err)
	}
	if got.Verify(pub, "key", nil) == nil || got.Verify(pub, "other", output) == nil {
		t.Fatal("accepted different output or key ID")
	}
	got.AgentID = "other"
	if got.Verify(pub, "key", output) == nil {
		t.Fatal("accepted modified node")
	}
}

func TestReaperBatch(t *testing.T) {
	for n, want := range map[int]int{-1: 100, 0: 100, 1: 1, 50: 50, 100: 100, 101: 100} {
		if got := batchSize(n); got != want {
			t.Fatal(n, got)
		}
	}
}

func TestCredentialHelpers(t *testing.T) {
	if _, err := resolveExpiry(time.Now().Add(-time.Minute)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for past expiry, got %v", err)
	}
	if validAgentScope(AgentKey{WorkspaceID: "w", ProjectID: "p"}) {
		t.Fatal("accepted empty AgentID")
	}
	if hashAgentToken("a") == hashAgentToken("b") {
		t.Fatal("hash collision")
	}
}

func newTestEngine(t *testing.T) *Engine {
	t.Helper()
	ctx := t.Context()
	db, err := database.Open(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)

	ids := identity.New(db)
	if err := ids.PutWorkspace(ctx, identity.Workspace{ID: "w", Name: "W", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := ids.PutClient(ctx, identity.AccessClient{WorkspaceID: "w", ClientID: "cli", Name: "C", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	cat := catalog.Store{Pool: db}
	q := catalog.Scope{WorkspaceID: "w", ProjectID: "p"}
	if err := cat.CreateProject(ctx, catalog.Project{Scope: q, Slug: "proj", Name: "Project", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := ids.ReplaceGrants(ctx, identity.ClientRef{WorkspaceID: "w", ClientID: "cli"}, []string{"p"}); err != nil {
		t.Fatal(err)
	}
	if err := cat.CreateUpstreamAgent(ctx, catalog.UpstreamAgent{
		Agent: catalog.Agent{Scope: q, AgentID: "agt", Name: "Worker"}, Alias: "demo", ConnectionMode: "outbound", Role: "manager",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `UPDATE catalog_published_targets SET enabled=true WHERE workspace_id='w' AND project_id='p' AND alias='demo'`); err != nil {
		t.Fatal(err)
	}

	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &Engine{DB: db, Key: key, KeyID: "k1", TaskTimeout: time.Hour}
}

func TestCredentialsParentLineageAndReaper(t *testing.T) {
	ctx := t.Context()
	engine := newTestEngine(t)
	db := engine.DB
	ak := AgentKey{WorkspaceID: "w", ProjectID: "p", AgentID: "agt"}

	// Issue -> Authenticate -> List -> Rotate -> Revoke
	cred1, tok1, err := engine.IssueAgentCredential(ctx, ak, "cred-1", time.Now().Add(time.Hour))
	if err != nil || !strings.HasPrefix(tok1, agentTokenPrefix) || cred1.CredentialID != "cred-1" {
		t.Fatalf("IssueAgentCredential: %+v tok=%q err=%v", cred1, tok1, err)
	}
	authed, err := engine.AuthenticateAgent(ctx, tok1)
	if err != nil || authed.Role != "manager" || authed.AgentID != "agt" {
		t.Fatalf("AuthenticateAgent: %+v err=%v", authed, err)
	}
	cred2, tok2, err := engine.RotateAgentCredential(ctx, ak, "cred-1", "cred-2", time.Now().Add(2*time.Hour))
	if err != nil || !strings.HasPrefix(tok2, agentTokenPrefix) || cred2.CredentialID != "cred-2" {
		t.Fatalf("RotateAgentCredential: %+v err=%v", cred2, err)
	}
	if _, err := engine.AuthenticateAgent(ctx, tok1); !errors.Is(err, identity.ErrDenied) {
		t.Fatalf("expected rotated token denied, got %v", err)
	}
	if _, err := engine.AuthenticateAgent(ctx, tok2); err != nil {
		t.Fatalf("new rotated token failed: %v", err)
	}
	creds, err := engine.ListAgentCredentials(ctx, ak)
	if err != nil || len(creds) != 2 || creds[0].CredentialID != "cred-2" || creds[1].RevokedAt == nil {
		t.Fatalf("ListAgentCredentials: %+v err=%v", creds, err)
	}
	if err := engine.RevokeAgentCredential(ctx, ak, "cred-2"); err != nil {
		t.Fatal(err)
	}
	if err := engine.RevokeAgentCredential(ctx, ak, "cred-2"); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict on double revoke, got %v", err)
	}
	if _, err := engine.AuthenticateAgent(ctx, tok2); !errors.Is(err, identity.ErrDenied) {
		t.Fatalf("expected revoked token denied, got %v", err)
	}

	// ParentTaskID + PauseForInput + Supplement + Finish + Reaper OnReap
	parent, err := engine.Submit(ctx, Task{
		TaskKey: TaskKey{WorkspaceID: "w", ProjectID: "p"}, ClientID: "cli", ContextID: "ctx", Alias: "demo", Revision: 1,
	}, []byte(`{"q":"root"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	child, err := engine.Submit(ctx, Task{
		TaskKey: TaskKey{WorkspaceID: "w", ProjectID: "p"}, ParentTaskID: parent.TaskID, ClientID: "cli", ContextID: "ctx", Alias: "demo", Revision: 1,
	}, []byte(`{"q":"child"}`), nil)
	if err != nil || child.ParentTaskID != parent.TaskID {
		t.Fatalf("Submit child: %+v err=%v", child, err)
	}
	att, err := engine.StartAttempt(ctx, child.TaskKey, "p", "agt", 10*time.Second)
	if err != nil || att.ParentTaskID != parent.TaskID {
		t.Fatalf("StartAttempt child: %+v err=%v", att, err)
	}
	paused, err := engine.PauseForInput(ctx, AgentKey{WorkspaceID: "w", ProjectID: "p", AgentID: "agt"}, att.AttemptID, att.Version, []byte(`{"need":"more"}`))
	if err != nil || paused.Status != InputRequired {
		t.Fatalf("PauseForInput: %+v err=%v", paused, err)
	}
	resumed, err := engine.Supplement(ctx, paused, []byte(`{"more":"info"}`))
	if err != nil || resumed.Status != Submitted {
		t.Fatalf("Supplement: %+v err=%v", resumed, err)
	}
	att2, err := engine.StartAttempt(ctx, child.TaskKey, "p", "agt", 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	// Expire lease in DB and run reaper with OnReap hook.
	if _, err := db.Exec(ctx, `UPDATE scheduler_task_attempts SET lease_expires_at=now()-interval '5 seconds' WHERE attempt_id=$1`, att2.AttemptID); err != nil {
		t.Fatal(err)
	}
	var reaped []ReapedTask
	reaper := ExpiryReaper{
		Engine:   engine,
		Interval: time.Second,
		OnReap:   func(_ context.Context, rt ReapedTask) { reaped = append(reaped, rt) },
	}
	n, err := reaper.RunBatch(ctx)
	if err != nil || n != 1 || len(reaped) != 1 || reaped[0].TaskID != child.TaskID || reaped[0].AgentID != "agt" || reaped[0].AttemptID != att2.AttemptID || reaped[0].Status != Submitted {
		t.Fatalf("RunBatch: n=%d reaped=%+v err=%v", n, reaped, err)
	}
}

func TestMonitoringDeadlineAndAtomicRetry(t *testing.T) {
	ctx := t.Context()
	e := newTestEngine(t)
	submit := func(id string) Task {
		task, err := e.Submit(ctx, Task{TaskKey: TaskKey{"w", "p", id}, ClientID: "cli", ContextID: "ctx", Alias: "demo", Revision: 1}, []byte(`{}`), nil)
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	start := func(id string) Attempt {
		task := submit(id)
		a, err := e.StartAttempt(ctx, task.TaskKey, "p", "agt", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	exec := func(sql string) {
		if _, err := e.DB.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	submit("queued")
	start("running")
	paused := start("paused")
	if _, _, err := e.Finish(ctx, paused, InputRequired, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE scheduler_tasks SET created_at=now()-interval '2 hours'`)
	if n, err := (ExpiryReaper{Engine: e}).RunBatch(ctx); err != nil || n != 3 {
		t.Fatal(n, err)
	}

	a := start("failed")
	exec(`ALTER TABLE monitoring_events ADD CONSTRAINT block_terminal CHECK (event_kind<>'terminal') NOT VALID`)
	if _, _, err := e.Finish(ctx, a, Failed, []byte(`{}`)); err == nil {
		t.Fatal("committed without event")
	}
	exec(`ALTER TABLE monitoring_events DROP CONSTRAINT block_terminal`)
	if _, _, err := e.Finish(ctx, a, Failed, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	if err := e.FailDispatch(ctx, start("transport")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Cancel(ctx, start("cancel").Task); err != nil {
		t.Fatal(err)
	}
	var got string
	err := e.DB.QueryRow(ctx, `SELECT string_agg(task_id||'='||attribution,',' ORDER BY task_id)
 FROM monitoring_events WHERE event_kind='terminal' AND started_at IS NULL AND
 ((task_id IN ('queued','paused') AND attempt_id IS NULL) OR
 (agent_version=1 AND agent_id='agt' AND finished_at>=dispatched_at))`).Scan(&got)
	if err != nil || got != "cancel=canceled,failed=agent_failure,paused=waiting,queued=queue_timeout,running=execution_timeout,transport=gateway" {
		t.Fatal(got, err)
	}
}
