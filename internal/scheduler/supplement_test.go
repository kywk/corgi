package scheduler

import (
	"errors"
	"testing"
	"time"
)

func TestSupplementHash(t *testing.T) {
	r := InitialSubmission{Task: Task{TaskKey: TaskKey{TaskID: "job"}, Alias: "demo", ContextID: "ctx"}, Input: []byte(`{"a":1}`)}
	want, err := r.hash()
	if err != nil {
		t.Fatal(err)
	}
	r.Task.Version++
	if got, err := r.hash(); err != nil || got != want {
		t.Fatal(got, err)
	}
	for _, change := range []func(*InitialSubmission){
		func(q *InitialSubmission) { q.Task.TaskID = "" },
		func(q *InitialSubmission) { q.Task.TaskID = "other" },
		func(q *InitialSubmission) { q.Task.ContextID = "other" },
		func(q *InitialSubmission) { q.Task.Alias = "other" },
		func(q *InitialSubmission) { q.Input = []byte(`{"a":2}`) },
	} {
		q := r
		change(&q)
		if got, err := q.hash(); err != nil || got == want {
			t.Fatal(q, got, err)
		}
	}
}

func TestSupplementTransaction(t *testing.T) {
	ctx := t.Context()
	e := newTestEngine(t)
	input := []byte(`{"a":1}`)
	ref := Task{TaskKey: TaskKey{WorkspaceID: "w", ProjectID: "p"}, ClientID: "cli", Alias: "demo", ContextID: "ctx", Revision: 1}
	job, _, err := e.SubmitInitial(ctx, InitialSubmission{Task: ref, MessageID: "initial", Input: input})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = e.SubmitSupplement(ctx, job, "more", input); !errors.Is(err, ErrTransition) {
		t.Fatal(err)
	}
	a, err := e.StartAttempt(ctx, job.TaskKey, "p", "agt", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	paused, err := e.PauseForInput(ctx, AgentKey{WorkspaceID: "w", ProjectID: "p", AgentID: "agt"}, a.AttemptID, a.Version, []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = e.SubmitSupplement(ctx, paused, "initial", input); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	resumed, applied, err := e.SubmitSupplement(ctx, paused, "more", input)
	if err != nil || !applied || resumed.Status != Submitted || resumed.Version != paused.Version+1 {
		t.Fatal(resumed, applied, err)
	}
	if got, applied, err := e.SubmitSupplement(ctx, paused, "more", input); err != nil || applied || got != resumed {
		t.Fatal(got, applied, err)
	}
	if _, _, err = e.SubmitSupplement(ctx, paused, "more", []byte(`{}`)); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	canceled, err := e.Cancel(ctx, resumed)
	if err != nil {
		t.Fatal(err)
	}
	if got, applied, err := e.SubmitSupplement(ctx, paused, "more", input); err != nil || applied || got != canceled {
		t.Fatal(got, applied, err)
	}
	if _, _, err = e.SubmitSupplement(ctx, canceled, "again", input); !errors.Is(err, ErrTransition) {
		t.Fatal(err)
	}
}
