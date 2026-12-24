package main

import (
	"encoding/json"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/whippet/corgi/internal/scheduler/outbound"
)

func assertStaleCallsDenied(t *testing.T, cs *mcp.ClientSession, old WaitTaskOutput) {
	t.Helper()
	for name, args := range map[string]map[string]any{
		"corgi_report_progress": {"statusText": "late"},
		"corgi_request_input":   {"prompt": "late"},
		"corgi_complete_task":   {"status": "completed"},
	} {
		args["taskId"] = old.TaskID
		for _, id := range []string{"", old.AttemptID} {
			args["attemptId"] = id
			res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
			if err != nil || !res.IsError {
				t.Fatalf("%s expected rejection for attempt %q, got %+v, %v", name, id, res, err)
			}
		}
	}
}

func TestMCPAttemptLifecycle(t *testing.T) {
	tr := &Transport{activeTasks: make(map[string]struct{})}
	tr.runtimeMeta.MaxSlots = 1
	_, b := NewMCPServer(tr)
	send := func(op, id string) {
		raw, err := json.Marshal(outbound.A2ARequestPayload{Operation: op, TaskID: "task", AttemptID: id})
		if err != nil {
			t.Fatal(err)
		}
		tr.handleIncomingFrame(t.Context(), outbound.Frame{FrameType: outbound.FrameA2ARequest, Payload: raw})
	}
	send("send", "old")
	send("cancel", "old")
	b.finishLocalTask("task", "old")
	if tr.AvailableSlots() != 0 {
		t.Fatal("cancel released before exit")
	}
	if _, err := b.getActiveTask("task", "old"); err == nil {
		t.Fatal("canceled execution still active")
	}
	tr = &Transport{activeTasks: make(map[string]struct{})}
	tr.runtimeMeta.MaxSlots = 1
	_, b = NewMCPServer(tr)
	send("send", "replaced")
	send("send", "new")
	send("cancel", "old")
	send("cancel", "")
	b.finishLocalTask("task", "replaced")
	if tr.AvailableSlots() != 0 {
		t.Fatal("stale cleanup released current slot")
	}
	_, got, err := b.waitTask(t.Context(), nil, WaitTaskInput{})
	if err != nil || got.AttemptID != "new" {
		t.Fatalf("got %q, err %v", got.AttemptID, err)
	}
	b.finishLocalTask("task", "new")
	if tr.AvailableSlots() != 1 {
		t.Fatal("finish did not release slot")
	}
}
