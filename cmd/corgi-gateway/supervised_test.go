package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"

	corgi "github.com/kywk/corgi/sdks/go"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type supervisor struct {
	stopFixture
	session *mcp.ClientSession
}

func (f stopFixture) supervised(t *testing.T, url string) {
	binary := os.Getenv("CORGI_TEST_BRIDGE_BINARY")
	if binary == "" {
		t.Skip("set CORGI_TEST_BRIDGE_BINARY to a built corgi-bridge")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	_, token, err := f.auth.engine.IssueAgentCredential(ctx, f.principal(), "supervisor", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, binary, "mcp", "--supervised", "--role", "manager", "--model-profile", "supervised", "--gateway-url", url)
	cmd.Env = []string{"CORGI_AGENT_TOKEN=" + token, "TMPDIR=" + t.TempDir()}
	cl := mcp.NewClient(&mcp.Implementation{Name: "supervisor", Version: "1"}, nil)
	session, err := cl.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	for {
		st, online, err := f.auth.hub.RuntimeState(ctx, "w", "proj-1", f.node)
		if err != nil {
			t.Fatal(err)
		}
		if online && st.ModelProfile == "supervised" {
			break
		}
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		time.Sleep(10 * time.Millisecond)
	}
	s := supervisor{f, session}
	input := managerInput("supervised")
	input["message"].(corgi.Object)["messageId"] = "supervised"
	res, err := f.client.SendMessage(ctx, f.agent, input)
	if err != nil {
		t.Fatal(err)
	}
	id := res["task"].(map[string]any)["id"].(string)
	got := s.tool(t, "corgi_wait_task", map[string]any{})
	task, err := f.client.GetTask(ctx, f.agent, id)
	if err != nil {
		t.Fatal(err)
	}
	claim := task["metadata"].(map[string]any)["https://corgi.internal/ext/claim/v1"].(map[string]any)
	if claim["taskId"] != id || claim["agentId"] != f.node || claim["attemptId"] != got["attemptId"] {
		t.Fatal("claim mismatch")
	}
	s.stopWorker(t, id, claim["attemptId"].(string))
}

func (s supervisor) tool(t *testing.T, name string, args map[string]any) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	res, err := s.session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil || res.IsError {
		t.Fatalf("%s failed: %v %+v", name, err, res)
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var out map[string]any
	if err = json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func (s supervisor) stopWorker(t *testing.T, id, attempt string) {
	ctx := t.Context()
	ref := map[string]any{"projectId": "proj-1", "taskId": id, "attemptId": attempt}
	if s.tool(t, "corgi_check_cancel", ref)["canceled"] != false {
		t.Fatal("premature cancellation")
	}
	worker := exec.CommandContext(ctx, "cat")
	pipe, err := worker.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = worker.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if worker.ProcessState == nil {
			_ = pipe.Close()
			_ = worker.Wait()
		}
	}()
	s.capacity(t, false)
	if _, err = s.client.CancelTask(ctx, s.agent, id); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(3 * time.Second); ; {
		notice := s.tool(t, "corgi_check_cancel", ref)
		if notice["canceled"] == true && notice["attemptId"] == attempt && notice["taskId"] == id {
			break
		}
		if time.Now().After(end) {
			t.Fatal("missing cancellation")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err = io.WriteString(pipe, id); err != nil {
		t.Fatal(err)
	}
	s.capacity(t, false)
	if pipe.Close() != nil || worker.Wait() != nil {
		t.Fatal("exit unconfirmed")
	}
	s.capacity(t, false)
	ref["stoppedAtMs"] = time.Now().UnixMilli()
	result := s.tool(t, "corgi_report_stopped", ref)
	task, err := s.client.GetTask(ctx, s.agent, id)
	if err != nil || !corgi.ConfirmedStop(task, id, attempt, s.node) {
		t.Fatalf("missing stop: %v", err)
	}
	stop := task["metadata"].(map[string]any)[corgi.StopURI].(map[string]any)
	if stop["releasedAtMs"] != result["releasedAtMs"] {
		t.Fatal("release mismatch")
	}
	s.capacity(t, true)
	s.capacity(t, false)
	t.Log("claim matched; cancel observed with worker alive; waited for exit; stop confirmed; ClaimSlot succeeded once")
}
