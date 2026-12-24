package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"sync"
	"testing"
	"time"

	corgi "github.com/kywk/corgi/sdks/go"
	"github.com/whippet/corgi/internal/scheduler"
	"github.com/whippet/corgi/internal/scheduler/outbound"
)

type stopAuth struct {
	hub        *outbound.Hub
	engine     *scheduler.Engine
	credential string
	reconnect  func(string)
}

type stopFixture struct {
	client *corgi.Client
	agent  corgi.Agent
	node   string
	send   func(outbound.Frame)
	read   func() outbound.Frame
	other  func(string, *outbound.Frame) *http.Response
	auth   stopAuth
}

func (f stopFixture) check(t *testing.T) recoveredExecution {
	ctx := t.Context()
	input := managerInput("stop")
	input["message"].(corgi.Object)["messageId"] = "stop-1"
	res, err := f.client.SendMessage(ctx, f.agent, input)
	if err != nil {
		t.Fatal(err)
	}
	id := res["task"].(map[string]any)["id"].(string)
	var claim, notice outbound.A2ARequestPayload
	if json.Unmarshal(f.read().Payload, &claim) != nil || claim.TaskID != id {
		t.Fatal("wrong claim")
	}
	f.claim(t, claim)
	var slot sync.Mutex
	slot.Lock()
	worker := exec.CommandContext(ctx, "cat")
	inputPipe, err := worker.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := worker.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = worker.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if worker.ProcessState == nil {
			_ = worker.Process.Kill()
			_ = worker.Wait()
		}
	}()
	if _, err = f.client.CancelTask(ctx, f.agent, id); err != nil {
		t.Fatal(err)
	}
	if json.Unmarshal(f.read().Payload, &notice) != nil || notice.Operation != "cancel" || notice.TaskID != id || notice.AttemptID != claim.AttemptID {
		t.Fatal("wrong cancel")
	}
	f.verify(t, notice, "pending")
	f.capacity(t, false)
	if _, err = io.WriteString(inputPipe, id); err != nil {
		t.Fatal(err)
	}
	reply := make([]byte, len(id))
	if _, err = io.ReadFull(output, reply); err != nil || string(reply) != id || slot.TryLock() {
		t.Fatal("expected live worker holding slot")
	}
	if inputPipe.Close() != nil || worker.Wait() != nil || slot.TryLock() {
		t.Fatal("expected exited worker with slot still held")
	}
	f.report(t, notice, &slot)
	return recoveredExecution{id, "stop-1", notice.AttemptID, f.node}
}

func (f stopFixture) report(t *testing.T, notice outbound.A2ARequestPayload, slot *sync.Mutex) {
	id := notice.TaskID
	report := map[string]any{"projectId": notice.ProjectID, "taskId": id, "attemptId": notice.AttemptID, "stoppedAtMs": 1}
	submit := func(want string) {
		b, _ := json.Marshal(report)
		f.send(outbound.Frame{FrameType: outbound.FrameStop, CorrelationID: notice.AttemptID, Payload: b})
		if got := f.read(); got.FrameType != want {
			t.Fatalf("stop reply %+v want %s", got, want)
		}
	}
	submit(outbound.FrameError)
	report["stoppedAtMs"] = time.Now().UnixMilli()
	b, _ := json.Marshal(report)
	resp := f.other("/send", &outbound.Frame{FrameType: outbound.FrameStop, CorrelationID: notice.AttemptID, Payload: b})
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("other node status %d", resp.StatusCode)
	}
	report["taskId"] = "wrong"
	submit(outbound.FrameError)
	report["taskId"] = id
	f.rejectRevoked(t, notice, submit)
	submit(outbound.FrameAck)
	f.verify(t, notice, "exited")
	f.capacity(t, false)
	slot.Unlock()
	if !slot.TryLock() {
		t.Fatal("slot unavailable")
	}
	slot.Unlock()
	report["releasedAtMs"] = time.Now().UnixMilli()
	f.rejectRotated(t, notice, submit)
	submit(outbound.FrameAck)
	f.capacity(t, true)
	submit(outbound.FrameAck)
	f.capacity(t, false)
	report["stoppedAtMs"] = 1
	submit(outbound.FrameError)
	f.verify(t, notice, "released")
}

func (f stopFixture) verify(t *testing.T, n outbound.A2ARequestPayload, phase string) {
	want := phase == "released"
	t.Helper()
	task, err := f.client.GetTask(t.Context(), f.agent, n.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	recovered, err := f.client.GetTaskByMessageID(t.Context(), f.agent, "stop-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []corgi.Object{task, recovered} {
		md, _ := item["metadata"].(map[string]any)
		e, _ := md[corgi.StopURI].(map[string]any)
		if e["attemptId"] != n.AttemptID || e["agentId"] != f.node || (e["stoppedAtMs"] != nil) != (phase != "pending") || (e["releasedAtMs"] != nil) != want {
			t.Fatalf("invalid %s evidence: %+v", phase, e)
		}
		if corgi.ConfirmedStop(item, n.TaskID, n.AttemptID, f.node) != want {
			t.Fatalf("confirmation want %v: %+v", want, item)
		}
	}
}

func (f stopFixture) principal() scheduler.AgentKey {
	return scheduler.AgentKey{WorkspaceID: "w", ProjectID: "proj-1", AgentID: f.node}
}

func (f stopFixture) rejectRevoked(t *testing.T, n outbound.A2ARequestPayload, submit func(string)) {
	ctx := t.Context()
	// A second valid credential for this same agent must not authorize the old socket.
	_, next, err := f.auth.engine.IssueAgentCredential(ctx, f.principal(), "replacement", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if err = f.auth.engine.RevokeAgentCredential(ctx, f.principal(), f.auth.credential); err != nil {
		t.Fatal(err)
	}
	submit(outbound.FrameError)
	f.verify(t, n, "pending")
	f.auth.reconnect(next)
}

func (f stopFixture) rejectRotated(t *testing.T, n outbound.A2ARequestPayload, submit func(string)) {
	ctx := t.Context()
	_, next, err := f.auth.engine.RotateAgentCredential(ctx, f.principal(), "replacement", "rotated", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	submit(outbound.FrameError)
	f.verify(t, n, "exited")
	f.auth.reconnect(next)
	_, err = f.auth.engine.DB.Exec(ctx, `UPDATE scheduler_agent_credentials SET expires_at=clock_timestamp()
 WHERE workspace_id='w' AND project_id='proj-1' AND agent_id=$1 AND credential_id='rotated'`, f.node)
	if err != nil {
		t.Fatal(err)
	}
	submit(outbound.FrameError)
	f.verify(t, n, "exited")
	_, fresh, err := f.auth.engine.IssueAgentCredential(ctx, f.principal(), "fresh", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	f.auth.reconnect(fresh)
}

func (f stopFixture) capacity(t *testing.T, want bool) {
	t.Helper()
	_, err := f.auth.hub.ClaimSlot(t.Context(), "w", "proj-1", f.node)
	if want && err != nil || !want && !errors.Is(err, outbound.ErrUnavailable) {
		t.Fatalf("claimable want %v, err %v", want, err)
	}
}

func (f stopFixture) claim(t *testing.T, n outbound.A2ARequestPayload) {
	t.Helper()
	read := func() map[string]any {
		task, err := f.client.GetTask(t.Context(), f.agent, n.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		md, _ := task["metadata"].(map[string]any)
		if md[corgi.StopURI] != nil {
			t.Fatal("stop before cancellation")
		}
		claim, _ := md["https://corgi.internal/ext/claim/v1"].(map[string]any)
		return claim
	}
	if read() != nil {
		t.Fatal("delivery alone certified a claim")
	}
	c := outbound.Claim{ExecutionRef: outbound.ExecutionRef{ProjectID: n.ProjectID, TaskID: n.TaskID, AttemptID: n.AttemptID}, Version: n.Version}
	var first any
	for _, version := range []int64{n.Version + 1, n.Version, n.Version} {
		c.Version = version
		raw, _ := json.Marshal(c)
		f.send(outbound.Frame{FrameType: outbound.FrameClaim, CorrelationID: "claim", Payload: raw})
		reply := f.read()
		if version != n.Version {
			if reply.FrameType != outbound.FrameError || read() != nil {
				t.Fatal("wrong generation accepted")
			}
			continue
		}
		claim := read()
		if reply.FrameType != outbound.FrameAck || claim["attemptId"] != n.AttemptID || claim["taskId"] != n.TaskID || claim["agentId"] != f.node || claim["claimedAtMs"] == nil {
			t.Fatalf("missing claim %v, %s", claim, reply.Payload)
		}
		if first != nil && first != claim["claimedAtMs"] {
			t.Fatal("claim changed on retry")
		}
		first = claim["claimedAtMs"]
	}
}
