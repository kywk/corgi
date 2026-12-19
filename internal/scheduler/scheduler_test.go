package scheduler

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type fakeTx struct {
	pgx.Tx
	t        *testing.T
	updated  bool
	notified bool
	locked   bool
}

func (f *fakeTx) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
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
		case strings.Contains(sql, "FOR NO KEY UPDATE SKIP LOCKED"):
			*dst[0].(*string) = "node"
		case strings.Contains(sql, "FROM scheduler_tasks t"):
			for _, fragment := range []string{"LIMIT 1 FOR UPDATE OF t SKIP LOCKED", "scheduler_node_projects", "scheduler_task_requirements", "scheduler_node_capabilities", "c.capability=q.capability AND c.value=q.value", "n.capacity >", "t.status='submitted'"} {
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
		case strings.Contains(sql, "FROM scheduler_task_messages"):
			if !strings.Contains(sql, "role='user'") || !strings.Contains(sql, "ORDER BY created_at DESC") || args[0] != "w" || args[1] != "p" || args[2] != "next" {
				f.t.Fatal(sql, args)
			}
			*dst[0].(*json.RawMessage) = json.RawMessage(`{"text":"latest"}`)
		case strings.Contains(sql, "INSERT INTO scheduler_task_attempts"):
			if !f.updated || args[2] != "next" || args[3] == "" || args[4] != "node" || args[5] != (180*time.Second).Microseconds() {
				f.t.Fatal(args...)
			}
			*dst[0].(*time.Time) = time.Now().Add(180 * time.Second)
		default:
			f.t.Fatal(sql)
		}
		return nil
	})
}

func TestClaimSkipLocked(t *testing.T) {
	e := Engine{TaskTimeout: time.Hour}
	n := NodeKey{"w", "node"}
	var a Attempt
	tx := &fakeTx{t: t, locked: true}
	if err := e.claim(t.Context(), tx, n, 180*time.Second, &a); err != pgx.ErrNoRows || tx.updated {
		t.Fatal(err)
	}
	tx.locked = false
	if err := e.claim(t.Context(), tx, n, 180*time.Second, &a); err != nil || string(a.Input) != `{"text":"latest"}` || !tx.notified || a.Version != 2 || a.Status != Working || a.AttemptID == "" || a.LeaseExpiresAt.IsZero() {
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
	a := Attempt{AttemptID: "attempt", NodeID: "node"}
	a.TaskID = "task"
	r, err := e.sign(a, output, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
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
	got.NodeID = "other"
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
	for _, fragment := range []string{"LIMIT $2 FOR UPDATE OF t SKIP LOCKED", "a.lease_expires_at<=now()", "WHEN d.timed_out THEN 'failed' ELSE 'submitted'", "finished_at=now()", "t.version=d.version"} {
		if !strings.Contains(reapSQL, fragment) {
			t.Fatal(fragment)
		}
	}
}
