package scheduler

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestInitialHash(t *testing.T) {
	r := InitialSubmission{Task: Task{Alias: "demo"}, Input: json.RawMessage(`{"a":1,"b":9007199254740993}`)}
	want, err := r.hash()
	if err != nil {
		t.Fatal(err)
	}
	r.Input = json.RawMessage(`{ "b":9007199254740993, "a":1 }`)
	r.Requirements = map[string]string{"gate": "random"}
	if got, err := r.hash(); err != nil || got != want {
		t.Fatal(got, err)
	}
	for _, change := range []func(*InitialSubmission){
		func(q *InitialSubmission) { q.Task.Alias = "other" },
		func(q *InitialSubmission) { q.Task.ContextID = "other" },
		func(q *InitialSubmission) { q.Input = json.RawMessage(`{"a":1,"b":9007199254740992}`) },
	} {
		q := r
		change(&q)
		if got, err := q.hash(); err != nil || got == want {
			t.Fatal(got, err)
		}
	}
}

func TestInitialConcurrent(t *testing.T) {
	e := newTestEngine(t)
	pool, err := pgxpool.NewWithConfig(t.Context(), e.DB.Config())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	peer := &Engine{DB: pool, Key: e.Key, KeyID: e.KeyID, TaskTimeout: e.TaskTimeout}
	nodes := [2]*Engine{e, peer}
	r := InitialSubmission{Task: Task{TaskKey: TaskKey{WorkspaceID: "w", ProjectID: "p"}, ClientID: "cli", Alias: "demo", Revision: 1}, MessageID: "same", Input: json.RawMessage(`{}`)}
	type result struct {
		task    Task
		created bool
		err     error
	}
	results := make(chan result, 12)
	start := make(chan struct{})
	for i := range cap(results) {
		go func(node *Engine, q InitialSubmission) {
			<-start
			task, created, err := node.SubmitInitial(t.Context(), q)
			results <- result{task, created, err}
		}(nodes[i%2], r)
	}
	close(start)
	var first Task
	creators := 0
	for range cap(results) {
		got := <-results
		if got.err != nil {
			t.Fatal(got.err)
		}
		if first.TaskID == "" {
			first = got.task
		}
		if got.task != first || first.ContextID == "" {
			t.Fatal(got)
		}
		if got.created {
			creators++
		}
	}
	if creators != 1 {
		t.Fatal(creators)
	}
	// Drop the first pool before retrying without a task ID.
	e.DB.Close()
	if got, created, err := peer.SubmitInitial(t.Context(), r); err != nil || created || got != first {
		t.Fatal(got, created, err)
	}
	r.Input = json.RawMessage(`{"changed":true}`)
	if _, _, err := peer.SubmitInitial(t.Context(), r); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	r.Task.Tenant = "other"
	if other, created, err := peer.SubmitInitial(t.Context(), r); err != nil || !created || other.TaskID == first.TaskID {
		t.Fatal(other, err)
	}
}
