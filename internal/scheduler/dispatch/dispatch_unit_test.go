package dispatch_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/billing"
	dpA2A "github.com/whippet/corgi/internal/dataplane/a2a"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/scheduler"
	"github.com/whippet/corgi/internal/scheduler/dispatch"
	"github.com/whippet/corgi/internal/scheduler/outbound"
)

func TestDispatchEngineUnitInvariants(t *testing.T) {
	ctx, testCancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer testCancel()
	rdb := openTestRedis(t)
	keys := dispatchTestKeys()
	cleanupCancelHold(t, rdb, keys, "parent", "w-fast")
	h := newMemHarness()
	h.projects["parent"] = ""
	h.projects["child"] = "parent"
	h.budgetLimit = 1

	h.workers["w-fast"] = dispatch.WorkerRecord{
		WorkspaceID: "ws", ProjectID: "parent", AgentID: "w-fast", Alias: "w-fast", Name: "Fast",
		ConnectionMode: "outbound", Role: "worker", Capacity: 4, PubAlias: "w-fast", PubRevision: 1,
		Amount: "1.00", Currency: "USD",
	}
	h.workers["w-child"] = dispatch.WorkerRecord{
		WorkspaceID: "ws", ProjectID: "child", AgentID: "w-child", Alias: "w-child", Name: "Child",
		ConnectionMode: "outbound", Role: "worker", Capacity: 2, PubAlias: "w-child", PubRevision: 1,
	}
	h.workers["w-dir"] = dispatch.WorkerRecord{
		WorkspaceID: "ws", ProjectID: "parent", AgentID: "w-dir", Alias: "w-dir", Name: "Direct",
		ConnectionMode: "direct", Role: "worker", Endpoint: "https://dir.invalid/a2a", Capacity: 1, PubAlias: "w-dir", PubRevision: 1,
	}
	h.tokens["tok-fast"] = scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "parent", AgentID: "w-fast", Role: "worker"}
	h.tokens["tok-child"] = scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "child", AgentID: "w-child", Role: "worker"}

	hub, err := outbound.NewHub(outbound.HubConfig{
		InstanceID: "gw-u", Redis: rdb, Keys: keys, Engine: h, Tasks: h, SessionTTL: 30 * time.Second, AckTimeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	direct := &fakeDirectRunner{}
	svc, err := dispatch.NewService(dispatch.Config{
		Store: h, Engine: h, Outbound: hub, Billing: h, Direct: direct, Redis: rdb, Keys: keys, PollInterval: 20 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	hub.OnDispatchRoster = svc.HandleRoster
	hub.OnManagerRequest = svc.HandleManagerRequest

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { _ = hub.Run(runCtx) }()
	time.Sleep(25 * time.Millisecond)

	srv := httptest.NewServer(http.HandlerFunc(hub.HandleWS))
	defer srv.Close()

	connFast, sendFast, readFast := connectTestWS(t, srv.URL, "tok-fast", "w-fast", "worker", "fast", 4, 3, []string{"sql", "go"})
	connectTestWS(t, srv.URL, "tok-child", "w-child", "worker", "fast", 2, 2, []string{"sql"})

	// Create parent task in child subproject owned by parent-published manager.
	parentTask, _ := h.Submit(ctx, scheduler.Task{
		TaskKey: scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "child"}, PublicationProjectID: "parent",
		ClientID: "cli", ContextID: "ctx-1", Alias: "mgr-p", Revision: 1,
	}, json.RawMessage(`{"q":"root"}`), nil)
	_, _ = h.StartAttempt(ctx, parentTask.TaskKey, "parent", "mgr-p", time.Minute)

	mgrKey := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "parent", AgentID: "mgr-p", Role: "manager"}
	otherMgr := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "parent", AgentID: "mgr-other", Role: "manager"}
	wrkKey := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "parent", AgentID: "w-fast", Role: "worker"}

	// 1. Role & Hijack checks.
	if _, err := svc.HandleRoster(ctx, wrkKey, outbound.RosterQueryPayload{}); !errors.Is(err, dispatch.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for worker, got %v", err)
	}
	if _, err := svc.HandleManagerRequest(ctx, otherMgr, "c1", outbound.A2ARequestPayload{
		Metadata: map[string]any{dispatch.ManagerDispatchExtURI: map[string]any{"parentTaskId": parentTask.TaskID}},
	}); !errors.Is(err, dispatch.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for non-owner, got %v", err)
	}

	// 2. Roster query in subproject scope ranks w-fast #1.
	roster, err := svc.HandleRoster(ctx, mgrKey, outbound.RosterQueryPayload{
		ParentTaskID: parentTask.TaskID, RequiredSkills: []string{"sql"}, PreferredModel: "fast",
	})
	if err != nil || len(roster.Workers) != 2 || roster.Workers[0].AgentID != "w-fast" || roster.Workers[0].AvailableSlots != 3 {
		t.Fatalf("unexpected roster: %+v err=%v", roster, err)
	}
	allRoster, err := svc.HandleRoster(ctx, mgrKey, outbound.RosterQueryPayload{ParentTaskID: parentTask.TaskID})
	if err != nil || len(allRoster.Workers) != 3 {
		t.Fatalf("unexpected unfiltered roster: %+v err=%v", allRoster, err)
	}

	// 3. Auto-select outbound worker -> input-required -> resume -> completed.
	go func() {
		rp1, ok := readNextWSRequest(ctx, readFast)
		if !ok {
			return
		}
		sendFast(outbound.Frame{
			FrameType: outbound.FrameA2AEvent, CorrelationID: rp1.AttemptID,
			Payload: mustJSON(outbound.A2AEventPayload{
				TaskID: rp1.TaskID, AttemptID: rp1.AttemptID,
				Status: &outbound.EventStatus{State: "input-required"},
				Output: json.RawMessage(`{"ask":"region?"}`),
			}),
		})
		rp2, ok := readNextWSRequest(ctx, readFast)
		if !ok {
			return
		}
		sendFast(outbound.Frame{
			FrameType: outbound.FrameA2AEvent, CorrelationID: rp2.AttemptID,
			Payload: mustJSON(outbound.A2AEventPayload{
				TaskID: rp2.TaskID, AttemptID: rp2.AttemptID,
				Status:    &outbound.EventStatus{State: "completed"},
				Artifacts: []*a2a.Artifact{{ID: "a1", Parts: a2a.ContentParts{a2a.NewDataPart(map[string]any{"ok": true})}}},
			}),
		})
	}()

	raw1, err := svc.HandleManagerRequest(ctx, mgrKey, "d1", outbound.A2ARequestPayload{
		Metadata: map[string]any{dispatch.ManagerDispatchExtURI: map[string]any{
			"parentTaskId": parentTask.TaskID, "requiredSkills": []string{"sql", "go"}, "preferredModel": "fast",
		}},
	})
	if err != nil {
		t.Fatalf("auto-select dispatch failed: %v", err)
	}
	var resp1 dispatch.DispatchResponse
	_ = json.Unmarshal(raw1, &resp1)
	if resp1.Status != "input-required" {
		t.Fatalf("expected input-required, got %+v", resp1)
	}
	st, _, _ := hub.RuntimeState(ctx, "ws", "parent", "w-fast")
	if st.AvailableSlots != 3 {
		t.Fatalf("expected slot released back to 3 on input-required, got %d", st.AvailableSlots)
	}
	raw2, err := svc.HandleManagerRequest(ctx, mgrKey, "d2", outbound.A2ARequestPayload{
		Operation: "input", TaskID: resp1.ChildTaskID, Input: json.RawMessage(`{"region":"TW"}`),
		Metadata: map[string]any{dispatch.ManagerDispatchExtURI: map[string]any{"parentTaskId": parentTask.TaskID, "targetAgentId": "w-fast"}},
	})
	if err != nil {
		t.Fatalf("resume failed: %v", err)
	}
	var resp2 dispatch.DispatchResponse
	_ = json.Unmarshal(raw2, &resp2)
	if resp2.Status != "completed" || resp2.Metadata[scheduler.ReceiptURI] == nil {
		t.Fatalf("expected completed with receipt, got %+v", resp2)
	}

	// 4. Budget limit (1 reservation allowed -> 2nd rejected).
	if _, err := svc.HandleManagerRequest(ctx, mgrKey, "d3", outbound.A2ARequestPayload{
		Metadata: map[string]any{dispatch.ManagerDispatchExtURI: map[string]any{"parentTaskId": parentTask.TaskID, "targetAgentId": "w-fast"}},
	}); !errors.Is(err, dispatch.ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded, got %v", err)
	}

	// 5. Explicit Direct dispatch + CancelCascade test.
	rawDir, err := svc.HandleManagerRequest(ctx, mgrKey, "d4", outbound.A2ARequestPayload{
		Metadata: map[string]any{dispatch.ManagerDispatchExtURI: map[string]any{"parentTaskId": parentTask.TaskID, "targetAgentId": "w-dir"}},
	})
	if err != nil {
		t.Fatalf("direct dispatch failed: %v", err)
	}
	var respDir dispatch.DispatchResponse
	_ = json.Unmarshal(rawDir, &respDir)
	if respDir.Status != "completed" {
		t.Fatalf("expected direct completed, got %+v", respDir)
	}

	// 6. Depth & Cycle guard checks.
	h.mu.Lock()
	h.allAttempts[parentTask.TaskID] = append(h.allAttempts[parentTask.TaskID], "w-child")
	h.mu.Unlock()
	if _, err := svc.HandleManagerRequest(ctx, mgrKey, "cyc", outbound.A2ARequestPayload{
		Metadata: map[string]any{dispatch.ManagerDispatchExtURI: map[string]any{"parentTaskId": parentTask.TaskID, "targetAgentId": "w-child"}},
	}); !errors.Is(err, dispatch.ErrCycleDetected) {
		t.Fatalf("expected ErrCycleDetected, got %v", err)
	}

	cur := parentTask.TaskID
	for range dispatch.MaxDispatchDepth {
		nxt, _ := h.Submit(ctx, scheduler.Task{
			TaskKey: scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "child"}, ParentTaskID: cur, ClientID: "cli", ContextID: "ctx-1", Alias: "mgr-p", Revision: 1,
		}, json.RawMessage(`{}`), nil)
		cur = nxt.TaskID
	}
	_, _ = h.StartAttempt(ctx, scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "child", TaskID: cur}, "parent", "mgr-p", time.Minute)
	if _, err := svc.HandleManagerRequest(ctx, mgrKey, "dep", outbound.A2ARequestPayload{
		Metadata: map[string]any{dispatch.ManagerDispatchExtURI: map[string]any{"parentTaskId": cur, "targetAgentId": "w-dir"}},
	}); !errors.Is(err, dispatch.ErrDepthExceeded) {
		t.Fatalf("expected ErrDepthExceeded, got %v", err)
	}

	// 7. CancelCascade via a2a.WithCancelCascade across working outbound + direct children.
	h.budgetLimit = 10
	outChild, _ := h.Submit(ctx, scheduler.Task{
		TaskKey: scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "child"}, ParentTaskID: parentTask.TaskID, ClientID: "cli", ContextID: "ctx-1", Alias: "w-fast", Revision: 1,
	}, json.RawMessage(`{}`), nil)
	if err := hub.DispatchTask(ctx, outChild.TaskKey, "parent", "w-fast"); err != nil {
		t.Fatal(err)
	}
	_, _ = readNextWSRequest(ctx, readFast) // consume initial request
	resChild, _ := h.Reserve(ctx, billing.Task{WorkspaceID: "ws", ProjectID: "child", TaskID: outChild.TaskID}, "", "1.00", "USD", time.Now().Add(time.Hour))

	dirChild, _ := h.Submit(ctx, scheduler.Task{
		TaskKey: scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "child"}, ParentTaskID: parentTask.TaskID, ClientID: "cli", ContextID: "ctx-1", Alias: "w-dir", Revision: 1,
	}, json.RawMessage(`{}`), nil)
	_, _ = h.StartAttempt(ctx, dirChild.TaskKey, "parent", "w-dir", time.Minute)

	d := dpA2A.Dispatcher{
		Catalog: h, Scheduler: h, Billing: h,
		Open: func(context.Context, dpA2A.Caller) (dpA2A.Repository, error) { return h, nil },
	}
	sess, err := d.SessionWithCancelCascade(ctx, dpA2A.Caller{ProjectGrant: identity.ProjectGrant{WorkspaceID: "ws", ProjectID: "child", ClientID: "cli"}}, svc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sess.Service.Cancel(ctx, "mgr-p", parentTask.TaskID); err != nil {
		t.Fatalf("cascade cancel failed: %v", err)
	}
	if h.tasks[outChild.TaskID].Status != scheduler.Canceled || h.tasks[dirChild.TaskID].Status != scheduler.Canceled {
		t.Fatalf("children not canceled: out=%s dir=%s", h.tasks[outChild.TaskID].Status, h.tasks[dirChild.TaskID].Status)
	}
	if !h.released[resChild.ID] {
		t.Fatal("expected budget reservation released on cancel cascade")
	}
	st, _, _ = hub.RuntimeState(ctx, "ws", "parent", "w-fast")
	if st.AvailableSlots != 2 {
		t.Fatalf("expected canceled execution to retain its slot, got %d", st.AvailableSlots)
	}
	direct.mu.Lock()
	dirCancelCount := len(direct.canceled)
	direct.mu.Unlock()
	if dirCancelCount != 1 {
		t.Fatalf("expected DirectRunner.CancelDirect called once, got %d", dirCancelCount)
	}
	cancelReq, ok := readNextWSRequest(ctx, readFast)
	if !ok || cancelReq.Operation != "cancel" || cancelReq.TaskID != outChild.TaskID {
		t.Fatalf("expected cancel frame on WS, got %+v ok=%v", cancelReq, ok)
	}
	_ = connFast
}
