package dispatch_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/scheduler"
	"github.com/whippet/corgi/internal/scheduler/dispatch"
	"github.com/whippet/corgi/internal/scheduler/outbound"
)

func TestSelectWorkerDirectAndResumeOperationAndAsyncWait(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	rdb := openTestRedis(t)
	h := newMemHarness()
	h.projects["proj"] = ""

	h.workers["w-out"] = dispatch.WorkerRecord{
		WorkspaceID: "ws", ProjectID: "proj", AgentID: "w-out", Alias: "w-out", Name: "Out",
		ConnectionMode: "outbound", Role: "worker", Capacity: 4, PubAlias: "w-out", PubRevision: 1,
	}
	h.workers["w-dir"] = dispatch.WorkerRecord{
		WorkspaceID: "ws", ProjectID: "proj", AgentID: "w-dir", Alias: "w-dir", Name: "Direct",
		ConnectionMode: "direct", Role: "worker", Endpoint: "https://dir.invalid/a2a", Capacity: 2,
		RuntimeMeta: json.RawMessage(`{"modelProfile":"fast","skills":["sql","vision"]}`),
		PubAlias:    "w-dir", PubRevision: 1, Amount: "1.00", Currency: "USD",
	}
	h.tokens["tok-out"] = scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "proj", AgentID: "w-out", Role: "worker"}

	hub, err := outbound.NewHub(outbound.HubConfig{
		InstanceID: "gw-dir", Redis: rdb, Engine: h, Tasks: h, SessionTTL: 30 * time.Second, AckTimeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	var ops []string
	var opsMu sync.Mutex
	direct := &fakeDirectRunner{}
	svc, err := dispatch.NewService(dispatch.Config{
		Store: h, Engine: h, Outbound: hub, Billing: h, Direct: direct, Redis: rdb, PollInterval: 20 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	hub.OnManagerRequest = svc.HandleManagerRequest
	runCtx, stopHub := context.WithCancel(ctx)
	defer stopHub()
	go func() { _ = hub.Run(runCtx) }()
	time.Sleep(25 * time.Millisecond)

	srv := httptest.NewServer(http.HandlerFunc(hub.HandleWS))
	defer srv.Close()
	connectTestWS(t, srv.URL, "tok-out", "w-out", "worker", "slow", 4, 4, []string{"text"})

	parentTask, _ := h.Submit(ctx, scheduler.Task{
		TaskKey:  scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "proj"},
		ClientID: "cli", ContextID: "ctx-1", Alias: "mgr-1", Revision: 1,
	}, json.RawMessage(`{"q":"root"}`), nil)
	_, _ = h.StartAttempt(ctx, parentTask.TaskKey, "proj", "mgr-1", time.Minute)
	mgrKey := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "proj", AgentID: "mgr-1", Role: "manager"}
	dirKey := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "proj", AgentID: "w-dir", Role: "worker"}

	direct.runFn = func(_ context.Context, req dispatch.DirectDispatchInput) (dispatch.DirectDispatchResult, error) {
		opsMu.Lock()
		ops = append(ops, req.Operation)
		opsMu.Unlock()
		if req.Operation == "send" {
			return dispatch.DirectDispatchResult{Status: scheduler.InputRequired, Output: json.RawMessage(`{"ask":"pin"}`)}, nil
		}
		go func(attID string, taskID string) {
			time.Sleep(40 * time.Millisecond)
			h.mu.Lock()
			_, open := h.attempts[attID]
			ver := h.tasks[taskID].Version
			st := h.tasks[taskID].Status
			h.mu.Unlock()
			if !open || st != scheduler.Working {
				return
			}
			_, _, _ = h.FinishAttempt(ctx, dirKey, attID, ver, scheduler.Completed, json.RawMessage(`{"resumed":"ok"}`))
		}(req.AttemptID, req.TaskID)
		return dispatch.DirectDispatchResult{Status: scheduler.Working}, nil
	}

	raw1, err := svc.HandleManagerRequest(ctx, mgrKey, "d1", outbound.A2ARequestPayload{
		Metadata: map[string]any{dispatch.ManagerDispatchExtURI: map[string]any{
			"parentTaskId": parentTask.TaskID, "requiredSkills": []string{"sql"}, "preferredModel": "fast",
		}},
	})
	if err != nil {
		t.Fatalf("auto-select direct worker failed: %v", err)
	}
	var resp1 dispatch.DispatchResponse
	_ = json.Unmarshal(raw1, &resp1)
	if resp1.Status != "input-required" || resp1.Metadata["targetAgentId"] != "w-dir" {
		t.Fatalf("expected input-required from w-dir, got %+v", resp1)
	}

	if _, err := svc.HandleManagerRequest(ctx, mgrKey, "d-bad", outbound.A2ARequestPayload{
		Operation: "input", TaskID: resp1.ChildTaskID, Input: json.RawMessage(`{"pin":"123"}`),
		Metadata: map[string]any{dispatch.ManagerDispatchExtURI: map[string]any{"parentTaskId": parentTask.TaskID, "targetAgentId": "w-out"}},
	}); !errors.Is(err, dispatch.ErrInvalidRequest) {
		t.Fatalf("expected ErrInvalidRequest for mismatched targetAgentId, got %v", err)
	}

	raw2, err := svc.HandleManagerRequest(ctx, mgrKey, "d2", outbound.A2ARequestPayload{
		Operation: "input", TaskID: resp1.ChildTaskID, Input: json.RawMessage(`{"pin":"123"}`),
		Metadata: map[string]any{dispatch.ManagerDispatchExtURI: map[string]any{"parentTaskId": parentTask.TaskID}},
	})
	if err != nil {
		t.Fatalf("direct resume without targetAgentId failed: %v", err)
	}
	var resp2 dispatch.DispatchResponse
	_ = json.Unmarshal(raw2, &resp2)
	if resp2.Status != "completed" || resp2.Metadata[scheduler.ReceiptURI] == nil {
		t.Fatalf("expected completed with receipt after async wait, got %+v", resp2)
	}
	opsMu.Lock()
	defer opsMu.Unlock()
	if !slices.Equal(ops, []string{"send", "input"}) {
		t.Fatalf("expected DirectDispatchInput.Operation sequence [send input], got %v", ops)
	}
}

func TestDirectSubmittedWaitsUntilFinished(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	h := newMemHarness()
	h.projects["proj"] = ""
	h.workers["w-dir"] = dispatch.WorkerRecord{
		WorkspaceID: "ws", ProjectID: "proj", AgentID: "w-dir", Alias: "w-dir", Name: "Direct",
		ConnectionMode: "direct", Role: "worker", Endpoint: "https://dir.invalid/a2a", Capacity: 1,
		RuntimeMeta: json.RawMessage(`{"skills":["sql"]}`), PubAlias: "w-dir", PubRevision: 1,
	}
	direct := &fakeDirectRunner{}
	svc, err := dispatch.NewService(dispatch.Config{
		Store: h, Engine: h, Billing: h, Direct: direct, PollInterval: 20 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	parentTask, _ := h.Submit(ctx, scheduler.Task{
		TaskKey: scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "proj"}, ClientID: "cli", ContextID: "ctx-1", Alias: "mgr-1", Revision: 1,
	}, json.RawMessage(`{"q":"root"}`), nil)
	_, _ = h.StartAttempt(ctx, parentTask.TaskKey, "proj", "mgr-1", time.Minute)
	mgrKey := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "proj", AgentID: "mgr-1", Role: "manager"}
	dirKey := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "proj", AgentID: "w-dir", Role: "worker"}

	direct.runFn = func(_ context.Context, req dispatch.DirectDispatchInput) (dispatch.DirectDispatchResult, error) {
		go func() {
			time.Sleep(40 * time.Millisecond)
			h.mu.Lock()
			ver := h.tasks[req.TaskID].Version
			h.mu.Unlock()
			_, _, _ = h.FinishAttempt(ctx, dirKey, req.AttemptID, ver, scheduler.Completed, json.RawMessage(`{"sub":"done"}`))
		}()
		return dispatch.DirectDispatchResult{Status: scheduler.Submitted}, nil
	}
	raw, err := svc.HandleManagerRequest(ctx, mgrKey, "d-sub", outbound.A2ARequestPayload{
		Metadata: map[string]any{dispatch.ManagerDispatchExtURI: map[string]any{"parentTaskId": parentTask.TaskID, "requiredSkills": []string{"sql"}}},
	})
	if err != nil {
		t.Fatalf("submitted direct dispatch failed: %v", err)
	}
	var resp dispatch.DispatchResponse
	_ = json.Unmarshal(raw, &resp)
	if resp.Status != "completed" {
		t.Fatalf("expected completed after submitted wait, got %+v", resp)
	}
}
