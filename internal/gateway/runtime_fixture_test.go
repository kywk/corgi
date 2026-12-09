package gateway

import (
	"context"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/runtime"
)

type fixtureRuntimeWork struct {
	ctx        context.Context
	assignment runtime.Assignment
	finish     chan runtime.Outcome
}

// Run the real Manager so a fake host receives an activated resource manifest.
func startFixtureRuntime(t *testing.T, client *runtime.NodeClient, config runtime.ManagerConfig) <-chan fixtureRuntimeWork {
	t.Helper()
	config.Capacity = 1
	config.Capabilities = []string{"work"}
	config.RuntimeCapabilities = []string{agentresources.LayeredLoad}
	config.OnControlError = func(err error) { t.Logf("fixture runtime control error: %v", err) }
	config.PollInterval = 100 * time.Millisecond
	received := make(chan fixtureRuntimeWork, 1)
	manager, err := runtime.NewManager(client, func(ctx context.Context, a runtime.Assignment) (runtime.Outcome, error) {
		work := fixtureRuntimeWork{ctx: ctx, assignment: a, finish: make(chan runtime.Outcome, 1)}
		select {
		case received <- work:
		case <-ctx.Done():
			return runtime.Outcome{Status: runtime.Cancelled}, nil
		}
		select {
		case outcome := <-work.finish:
			return outcome, nil
		case <-ctx.Done():
			return runtime.Outcome{Status: runtime.Cancelled}, nil
		}
	}, config)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- manager.Run(ctx) }()
	t.Cleanup(func() {
		stop()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("fixture runtime stopped: %v", err)
			}
		case <-time.After(12 * time.Second):
			t.Error("fixture runtime did not stop")
		}
	})
	return received
}

func (f fixture) awaitRuntimeWork(received <-chan fixtureRuntimeWork, taskID string) fixtureRuntimeWork {
	f.t.Helper()
	timer := time.NewTimer(8 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case work := <-received:
			if work.assignment.TaskID != taskID {
				f.t.Fatalf("fixture runtime claimed %s, want %s", work.assignment.TaskID, taskID)
			}
			return work
		case <-ticker.C:
			if task := f.adminTask(taskID); task.Status == "cancelled" || task.Status == "failed" {
				f.t.Fatalf("fixture runtime ended before delivering work: status=%s reason=%s", task.Status, task.ReasonCode)
			}
		case <-timer.C:
			task := f.adminTask(taskID)
			f.t.Fatalf("fixture runtime did not receive the task: status=%s reason=%s", task.Status, task.ReasonCode)
		}
	}
}

func (f fixture) awaitTaskStatus(taskID, status string) {
	f.t.Helper()
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if f.adminTask(taskID).Status == status {
			return
		}
	}
	f.t.Fatalf("fixture runtime did not finish the task as %s", status)
}
