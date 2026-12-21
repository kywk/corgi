package dispatch_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/coder/websocket"
	"github.com/whippet/corgi/internal/scheduler"
	"github.com/whippet/corgi/internal/scheduler/dispatch"
	"github.com/whippet/corgi/internal/scheduler/outbound"
)

func readWSRequestNoFail(ctx context.Context, conn *websocket.Conn) (outbound.A2ARequestPayload, bool) {
	for ctx.Err() == nil {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return outbound.A2ARequestPayload{}, false
		}
		var f outbound.Frame
		if json.Unmarshal(data, &f) != nil || f.FrameType != outbound.FrameA2ARequest {
			continue
		}
		var rp outbound.A2ARequestPayload
		if json.Unmarshal(f.Payload, &rp) == nil {
			return rp, true
		}
	}
	return outbound.A2ARequestPayload{}, false
}

func TestResumeChildWithoutTargetAgentIDPinsOriginalWorker(t *testing.T) {
	ctx, testCancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer testCancel()
	rdb := openTestRedis(t)
	h := newMemHarness()
	h.projects["proj"] = ""

	// a-other has more slots and sorts ahead of z-orig, and lacks "sql" skill.
	h.workers["a-other"] = dispatch.WorkerRecord{
		WorkspaceID: "ws", ProjectID: "proj", AgentID: "a-other", Alias: "a-other", Name: "Other",
		ConnectionMode: "outbound", Role: "worker", Capacity: 4, PubAlias: "a-other", PubRevision: 1,
	}
	h.workers["z-orig"] = dispatch.WorkerRecord{
		WorkspaceID: "ws", ProjectID: "proj", AgentID: "z-orig", Alias: "z-orig", Name: "Original",
		ConnectionMode: "outbound", Role: "worker", Capacity: 1, PubAlias: "z-orig", PubRevision: 1,
	}
	h.tokens["tok-other"] = scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "proj", AgentID: "a-other", Role: "worker"}
	h.tokens["tok-orig"] = scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "proj", AgentID: "z-orig", Role: "worker"}

	hub, err := outbound.NewHub(outbound.HubConfig{
		InstanceID: "gw-res", Redis: rdb, Engine: h, Tasks: h, SessionTTL: 30 * time.Second, AckTimeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	svc, err := dispatch.NewService(dispatch.Config{
		Store: h, Engine: h, Outbound: hub, Billing: h, Redis: rdb, PollInterval: 20 * time.Millisecond,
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

	connOther, sendOther, _ := connectTestWS(t, srv.URL, "tok-other", "a-other", "worker", "fast", 4, 4, []string{"text"})
	connOrig, sendOrig, _ := connectTestWS(t, srv.URL, "tok-orig", "z-orig", "worker", "fast", 1, 1, []string{"sql"})

	parentTask, _ := h.Submit(ctx, scheduler.Task{
		TaskKey:  scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "proj"},
		ClientID: "cli", ContextID: "ctx-1", Alias: "mgr-1", Revision: 1,
	}, json.RawMessage(`{"q":"root"}`), nil)
	_, _ = h.StartAttempt(ctx, parentTask.TaskKey, "proj", "mgr-1", time.Minute)
	mgrKey := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "proj", AgentID: "mgr-1", Role: "manager"}

	wrongRouted := make(chan string, 1)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		rp, ok := readWSRequestNoFail(runCtx, connOther)
		if !ok {
			return
		}
		wrongRouted <- rp.TaskID
		sendOther(outbound.Frame{
			FrameType: outbound.FrameA2AEvent, CorrelationID: rp.AttemptID,
			Payload: mustJSON(outbound.A2AEventPayload{
				TaskID: rp.TaskID, AttemptID: rp.AttemptID,
				Status: &outbound.EventStatus{State: "failed"},
			}),
		})
	}()
	go func() {
		defer wg.Done()
		rp1, ok := readWSRequestNoFail(runCtx, connOrig)
		if !ok {
			return
		}
		sendOrig(outbound.Frame{
			FrameType: outbound.FrameA2AEvent, CorrelationID: rp1.AttemptID,
			Payload: mustJSON(outbound.A2AEventPayload{
				TaskID: rp1.TaskID, AttemptID: rp1.AttemptID,
				Status: &outbound.EventStatus{State: "input-required"},
				Output: json.RawMessage(`{"prompt":"need city"}`),
			}),
		})
		rp2, ok := readWSRequestNoFail(runCtx, connOrig)
		if !ok {
			return
		}
		sendOrig(outbound.Frame{
			FrameType: outbound.FrameA2AEvent, CorrelationID: rp2.AttemptID,
			Payload: mustJSON(outbound.A2AEventPayload{
				TaskID: rp2.TaskID, AttemptID: rp2.AttemptID,
				Status:    &outbound.EventStatus{State: "completed"},
				Artifacts: []*a2a.Artifact{{ID: "a1", Parts: a2a.ContentParts{a2a.NewDataPart(map[string]any{"city": "Taipei"})}}},
			}),
		})
	}()

	raw1, err := svc.HandleManagerRequest(ctx, mgrKey, "d1", outbound.A2ARequestPayload{
		Metadata: map[string]any{dispatch.ManagerDispatchExtURI: map[string]any{
			"parentTaskId": parentTask.TaskID, "requiredSkills": []string{"sql"},
		}},
	})
	if err != nil {
		t.Fatalf("initial skill-routed dispatch failed: %v", err)
	}
	var resp1 dispatch.DispatchResponse
	_ = json.Unmarshal(raw1, &resp1)
	if resp1.Status != "input-required" {
		t.Fatalf("expected input-required, got %+v", resp1)
	}

	// Resume paused child per SKILL.md without repeating targetAgentId.
	raw2, err := svc.HandleManagerRequest(ctx, mgrKey, "d2", outbound.A2ARequestPayload{
		Operation: "input",
		TaskID:    resp1.ChildTaskID,
		Input:     json.RawMessage(`{"city":"Taipei"}`),
		Metadata:  map[string]any{dispatch.ManagerDispatchExtURI: map[string]any{"parentTaskId": parentTask.TaskID}},
	})
	cancel()
	wg.Wait()

	select {
	case wrongID := <-wrongRouted:
		t.Fatalf("resumed child task %s was misrouted to unrelated worker a-other instead of original worker z-orig", wrongID)
	default:
	}
	if err != nil {
		t.Fatalf("resume failed: %v", err)
	}
	var resp2 dispatch.DispatchResponse
	_ = json.Unmarshal(raw2, &resp2)
	if resp2.Status != "completed" {
		t.Fatalf("expected completed on z-orig, got %+v", resp2)
	}
}
