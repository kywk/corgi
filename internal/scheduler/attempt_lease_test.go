package scheduler

import (
	"errors"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/platform/crypto"
)

func TestAttemptRenewValidation(t *testing.T) {
	e := Engine{TaskTimeout: time.Hour}
	for _, d := range []time.Duration{time.Second - 1, 600*time.Second + 1} {
		_, err := e.RenewAttempt(t.Context(), AttemptRenewal{Agent: AgentKey{WorkspaceID: "w", ProjectID: "p", AgentID: "agt"}, AttemptID: "id", Version: 2, Lease: d})
		if !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	}
}

func TestAttemptLeaseFence(t *testing.T) {
	ctx := t.Context()
	e := newTestEngine(t)
	task, err := e.Submit(ctx, Task{TaskKey: TaskKey{WorkspaceID: "w", ProjectID: "p"}, ClientID: "cli", ContextID: "ctx", Alias: "demo", Revision: 1}, []byte(`{}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	start := func() Attempt {
		a, err := e.StartAttempt(ctx, task.TaskKey, "p", "agt", 30*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := start()
	r := AttemptRenewal{Agent: AgentKey{WorkspaceID: "w", ProjectID: "p", AgentID: "agt"}, AttemptID: a.AttemptID, Version: a.Version, Lease: time.Minute}
	until, err := e.RenewAttempt(ctx, r)
	if err != nil || !until.After(a.LeaseExpiresAt) {
		t.Fatal(until, err)
	}
	stale := r
	stale.Version--
	checkAttemptFence(t, e, stale)
	wrong := r
	wrong.Agent.ProjectID = "other"
	checkAttemptFence(t, e, wrong)
	if _, err = e.DB.Exec(ctx, `UPDATE scheduler_task_attempts SET lease_expires_at=clock_timestamp() WHERE attempt_id=$1`, a.AttemptID); err != nil {
		t.Fatal(err)
	}
	checkAttemptFence(t, e, r)
	if n, err := (ExpiryReaper{Engine: e}).RunBatch(ctx); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	next := start()
	checkAttemptFence(t, e, r)
	r.Version = next.Version
	checkAttemptFence(t, e, r)
	checkAttemptRollback(t, e, next)
	var history string
	err = e.DB.QueryRow(ctx, `SELECT string_agg(event_kind||'='||attribution,',' ORDER BY source_seq)
 FROM monitoring_events WHERE task_id=$1 AND finished_at IS NOT NULL AND
 ((attempt_id=$2 AND reason='lease_expired') OR (attempt_id=$3 AND status='completed'))`, task.TaskID, a.AttemptID, next.AttemptID).Scan(&history)
	if err != nil || history != "retry=unknown,terminal=success" {
		t.Fatal(history, err)
	}
}

func checkAttemptRollback(t *testing.T, e *Engine, a Attempt) {
	t.Helper()
	ctx := t.Context()
	counts := func() [3]int {
		var n [3]int
		err := e.DB.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM events_event_outbox WHERE payload->'subject'->>'taskId'=$1),
 (SELECT count(*) FROM scheduler_task_artifacts WHERE task_id=$1),
 (SELECT count(*) FROM scheduler_execution_receipts WHERE task_id=$1)`, a.TaskID).Scan(&n[0], &n[1], &n[2])
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := counts()
	broken := *e
	broken.KeyID = ""
	if _, receipt, err := broken.Finish(ctx, a, Completed, []byte(`{}`)); !errors.Is(err, crypto.ErrInvalidJWS) || receipt != nil {
		t.Fatal(err)
	}
	if after := counts(); after != before {
		t.Fatalf("failed finish leaked writes: %v -> %v", before, after)
	}
	if _, receipt, err := e.Finish(ctx, a, Completed, []byte(`{}`)); err != nil || receipt == nil {
		t.Fatal(err)
	}
	if got := counts(); got != [3]int{before[0] + 1, 1, 1} {
		t.Fatalf("expected one completion event, artifact and receipt, got %v -> %v", before, got)
	}
}

func checkAttemptFence(t *testing.T, e *Engine, r AttemptRenewal) {
	t.Helper()
	if until, err := e.RenewAttempt(t.Context(), r); !errors.Is(err, ErrConflict) || !until.IsZero() {
		t.Fatal(until, err)
	}
	if _, receipt, err := e.FinishAttempt(t.Context(), r.Agent, r.AttemptID, r.Version, Completed, []byte(`{}`)); !errors.Is(err, ErrConflict) || receipt != nil {
		t.Fatal(err)
	}
}
