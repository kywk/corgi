package store

import (
	"encoding/json"
	"testing"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/dataplane/a2a"
	"github.com/whippet/corgi/internal/protocol"
)

func TestUsageOfLatestAttemptDB(t *testing.T) {
	ctx := t.Context()
	db, s, route := openDirectStoreTest(t)
	record := func(id, task string, state sdk.TaskState, usage any) protocol.Task {
		t.Helper()
		m := protocol.Message{Alias: "d1", MessageID: id, TaskID: task, Input: json.RawMessage(`{}`)}
		out, _, err := s.RecordRemoteAttempt(ctx, route, m, &sdk.Task{ID: "up", ContextID: "up-ctx", Status: sdk.TaskStatus{State: state},
			Artifacts: []*sdk.Artifact{{ID: "a", Parts: sdk.ContentParts{sdk.NewDataPart(map[string]any{"ok": true})}}}, Metadata: map[string]any{a2a.UsageURI: usage}})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	usage := func(s Tasks, task protocol.Task) *a2a.TaskUsage {
		t.Helper()
		got, err := s.Usage(ctx, task)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	valid := map[string]any{"inputTokens": 0, "estimatedCost": "0.0100", "currency": "USD"}

	done := record("m1", "", sdk.TaskStateCompleted, valid)
	got := usage(s, done)
	if got == nil || got.AttemptID == "" || got.InputTokens == nil || *got.InputTokens != 0 || got.OutputTokens != nil || got.ModelProfile != "" {
		t.Fatalf("usage = %+v", got)
	}
	for name, change := range map[string]func(*Tasks){
		"client":  func(s *Tasks) { s.Caller.ClientID = "other" },
		"tenant":  func(s *Tasks) { s.Caller.Tenant = "other" },
		"project": func(s *Tasks) { s.Caller.ProjectID = "other" },
	} {
		other := s
		change(&other)
		if got := usage(other, done); got != nil {
			t.Errorf("another %s read %+v", name, got)
		}
	}

	// Usage of an attempt that did not complete is not recorded.
	if got := usage(s, record("m2", "", sdk.TaskStateFailed, valid)); got != nil {
		t.Fatalf("failed task = %+v", got)
	}
	// PostgreSQL rejects the NUL byte, and the task still completes.
	broken := record("m3", "", sdk.TaskStateCompleted, map[string]any{"modelProfile": "a\x00", "estimatedCost": "1", "currency": "USD"})
	if got := usage(s, broken); got != nil || broken.Status != "succeeded" {
		t.Fatalf("rejected entry = %+v, task %+v", got, broken)
	}

	// Entries of another source, and of an earlier attempt, never stand in.
	if _, err := db.Exec(ctx, `UPDATE billing_cost_ledger SET source='manual'`); err != nil {
		t.Fatal(err)
	}
	if got := usage(s, done); got != nil {
		t.Fatalf("manual entry = %+v", got)
	}
	if _, err := db.Exec(ctx, `UPDATE billing_cost_ledger SET source='usage_ext'`); err != nil {
		t.Fatal(err)
	}
	if usage(s, done) == nil {
		t.Fatal("the entry did not come back")
	}
	if _, err := db.Exec(ctx, `INSERT INTO scheduler_task_attempts(publication_project_id,workspace_id,project_id,task_id,attempt_id,agent_id,lease_expires_at,finished_at,created_at)
 SELECT publication_project_id,workspace_id,project_id,task_id,'later',agent_id,lease_expires_at,finished_at,created_at+interval '1 second' FROM scheduler_task_attempts WHERE task_id=$1`, done.ID); err != nil {
		t.Fatal(err)
	}
	if got := usage(s, done); got != nil {
		t.Fatalf("earlier attempt = %+v", got)
	}
}
