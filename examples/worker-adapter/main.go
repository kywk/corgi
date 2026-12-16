package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/whippet/corgi/runtime"
)

type frameworkInput struct {
	Text string `json:"text"`
}

// A framework call returns only after its work and resources have stopped.
type framework func(context.Context, frameworkInput) (string, error)

func newWorker(run framework, store runtime.ResultStore) runtime.Worker {
	return func(ctx context.Context, a runtime.Assignment) (runtime.Outcome, error) {
		if ctx.Err() != nil {
			return runtime.Outcome{Status: runtime.Cancelled}, nil
		}
		var input frameworkInput
		if json.Unmarshal(a.Input, &input) != nil || input.Text == "" {
			return runtime.Outcome{Status: runtime.Failed}, nil
		}
		output, err := run(ctx, input)
		if ctx.Err() != nil {
			return runtime.Outcome{Status: runtime.Cancelled}, nil
		}
		if err != nil {
			return runtime.Outcome{Status: runtime.Failed}, nil
		}
		if a.RequiresOutput() {
			if a.OutputRequired {
				data, err := json.Marshal(map[string]string{"answer": output})
				if err != nil {
					return runtime.Outcome{Status: runtime.Failed}, nil
				}
				output = string(data)
			}
			if !a.ValidOutput(output) {
				return runtime.Outcome{Status: runtime.Failed}, nil
			}
			return runtime.Outcome{Status: runtime.Succeeded, Output: &output}, nil
		}
		ref, err := store(ctx, a, output)
		if ctx.Err() != nil {
			return runtime.Outcome{Status: runtime.Cancelled}, nil
		}
		if err != nil || ref == "" {
			return runtime.Outcome{Status: runtime.Failed}, nil
		}
		return runtime.Outcome{Status: runtime.Succeeded, ResultRef: ref}, nil
	}
}

func countWords(_ context.Context, input frameworkInput) (string, error) {
	return fmt.Sprintf("%d words", len(strings.Fields(input.Text))), nil
}

func main() {
	// The demo runs one attempt and keeps its results in memory.
	results := make(map[string]string)
	store := func(_ context.Context, a runtime.Assignment, output string) (string, error) {
		if saved, exists := results[a.AttemptID]; exists && saved != output {
			return "", errors.New("idempotency_conflict")
		}
		results[a.AttemptID] = output
		return "results/" + a.AttemptID, nil
	}
	assignment := runtime.Assignment{
		Lease:       runtime.Lease{AttemptID: "attempt-example", LeaseVersion: 1},
		TaskID:      "task-example",
		WorkspaceID: "example-team",
		ProjectID:   "prj_00000000-0000-4000-8000-000000000001",
		UserID:      "example-user",
		Input:       json.RawMessage(`{"text":"one two three"}`),
	}
	outcome, _ := newWorker(countWords, store)(context.Background(), assignment)
	fmt.Println(outcome.Status, outcome.ResultRef, results[assignment.AttemptID])
}
