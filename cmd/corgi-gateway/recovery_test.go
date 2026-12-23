package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"testing"
	"time"

	corgi "github.com/whippet/corgi/sdks/go"
)

func checkRecovery(t *testing.T, client *corgi.Client, agent corgi.Agent, want string) {
	t.Helper()
	for _, key := range []string{"mm-1", "mm-2"} {
		task, err := client.GetTaskByMessageID(t.Context(), agent, key)
		if err != nil || task["id"] != want || task["artifacts"] != nil {
			t.Fatalf("recovery %s: wrong task or unexpected artifacts: %v", key, err)
		}
	}
	if task, err := client.GetTaskByMessageID(t.Context(), agent, "not-sent"); err != nil || task != nil {
		t.Fatalf("unknown operation returned a task or error: %v", err)
	}
}

type recoveredExecution struct{ task, message, attempt, node string }

// Set the classpath only in the cross-language job. Its dependencies are
// prebuilt so the test needs neither package installation nor a network.
func checkRecoveryExamples(t *testing.T, base, token string, want recoveredExecution) {
	t.Helper()
	cp := os.Getenv("CORGI_TEST_JAVA_CLASSPATH")
	if cp == "" {
		return
	}
	for _, args := range [][]string{{"go", "run", "."}, {"node", "main.mjs"}, {"java", "-cp", cp, "Main"}} {
		t.Run("recover-"+args[0], func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, args[0], args[1:]...)
			cmd.Dir = "../../examples/consumer-a2a"
			cmd.Env = append(os.Environ(), "CORGI_URL="+base, "CORGI_TOKEN="+token, "CORGI_PROJECT=proj-1", "CORGI_ALIAS=mgr", "CORGI_RECOVER_MESSAGE_ID="+want.message)
			if want.attempt != "" {
				cmd.Env = append(cmd.Env, "CORGI_STOP_TASK="+want.task, "CORGI_STOP_ATTEMPT="+want.attempt, "CORGI_STOP_AGENT="+want.node)
			}
			out, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			var task struct{ ID string }
			if err = json.Unmarshal(out, &task); err != nil || task.ID != want.task {
				t.Fatalf("wrong recovered task: %v", err)
			}
		})
	}
}
