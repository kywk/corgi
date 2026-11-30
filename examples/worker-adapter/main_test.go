package main

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/whippet/corgi/runtime"
)

func TestWorkerSuccess(t *testing.T) {
	assignment := runtime.Assignment{
		Lease:  runtime.Lease{AttemptID: "attempt-test", LeaseVersion: 2},
		TaskID: "task-test", ProjectID: "project-test", WorkspaceID: "workspace-test", UserID: "user-test",
		Input: json.RawMessage(`{"text":"one two three"}`),
	}
	store := func(_ context.Context, a runtime.Assignment, output string) (string, error) {
		if a.Lease != assignment.Lease || a.TaskID != assignment.TaskID || a.ProjectID != assignment.ProjectID ||
			a.WorkspaceID != assignment.WorkspaceID || a.UserID != assignment.UserID || output != "3 words" {
			t.Fatalf("unexpected result storage for %v with %q", a, output)
		}
		return "results/attempt-test", nil
	}
	got, err := newWorker(countWords, store)(context.Background(), assignment)
	if err != nil || got.Status != runtime.Succeeded || got.ResultRef != "results/attempt-test" {
		t.Fatalf("outcome = %+v, %v", got, err)
	}
}

func TestWorkerCancellationWaitsForCleanup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started, interrupted, cleanup := make(chan struct{}), make(chan struct{}), make(chan struct{})
	stored := make(chan struct{}, 1)
	run := func(ctx context.Context, _ frameworkInput) (string, error) {
		close(started)
		<-ctx.Done()
		close(interrupted)
		<-cleanup
		return "late output", nil
	}
	store := func(context.Context, runtime.Assignment, string) (string, error) {
		stored <- struct{}{}
		return "results/unexpected", nil
	}
	done := make(chan runtime.Outcome, 1)
	go func() {
		outcome, _ := newWorker(run, store)(ctx, runtime.Assignment{Input: json.RawMessage(`{"text":"test"}`)})
		done <- outcome
	}()
	<-started
	cancel()
	<-interrupted
	select {
	case got := <-done:
		close(cleanup)
		t.Fatalf("worker returned before resources stopped: %+v", got)
	default:
	}
	close(cleanup)
	if got := <-done; got.Status != runtime.Cancelled || got.ResultRef != "" {
		t.Fatalf("outcome = %+v", got)
	}
	select {
	case <-stored:
		t.Fatal("late output reached result storage")
	default:
	}
}
