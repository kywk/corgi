package dispatch_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/billing"
	dpA2A "github.com/whippet/corgi/internal/dataplane/a2a"
	a2astore "github.com/whippet/corgi/internal/dataplane/a2a/store"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/scheduler"
	"github.com/whippet/corgi/internal/scheduler/dispatch"
	"github.com/whippet/corgi/internal/scheduler/outbound"
)

func TestAuthorizationAndHijackRejection(t *testing.T) {
	env := setupDispatchEnv(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	env.createProjectAndGrant(t, "p1", "proj-1")
	env.createUpstreamAndPublish(t, "p1", "mgr-1", "mgr-1", "outbound", "manager", "", 1, nil, true)
	env.createUpstreamAndPublish(t, "p1", "mgr-2", "mgr-2", "outbound", "manager", "", 1, nil, true)
	env.createUpstreamAndPublish(t, "p1", "wrk-1", "wrk-1", "outbound", "worker", "", 1, nil, false)

	parent, err := env.engine.Submit(ctx, scheduler.Task{
		TaskKey: scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "p1"}, ClientID: "cli", ContextID: "ctx-1", Alias: "mgr-1", Revision: 1,
	}, json.RawMessage(`{"goal":"root"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	reqPayload := outbound.A2ARequestPayload{
		Operation: "send",
		Metadata:  map[string]any{dispatch.ManagerDispatchExtURI: map[string]any{"parentTaskId": parent.TaskID, "targetAgentId": "wrk-1"}},
	}
	mgr1Key := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "p1", AgentID: "mgr-1", Role: "manager"}
	mgr2Key := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "p1", AgentID: "mgr-2", Role: "manager"}
	wrk1Key := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "p1", AgentID: "wrk-1", Role: "worker"}

	if _, err := env.svc.HandleManagerRequest(ctx, mgr1Key, "c0", reqPayload); !errors.Is(err, dispatch.ErrForbidden) {
		t.Fatalf("expected ErrForbidden before StartAttempt, got %v", err)
	}

	att, err := env.engine.StartAttempt(ctx, parent.TaskKey, "p1", "mgr-1", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.svc.HandleRoster(ctx, wrk1Key, outbound.RosterQueryPayload{}); !errors.Is(err, dispatch.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for worker roster query, got %v", err)
	}
	if _, err := env.svc.HandleManagerRequest(ctx, wrk1Key, "c1", reqPayload); !errors.Is(err, dispatch.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for worker delegation, got %v", err)
	}
	if _, err := env.svc.HandleRoster(ctx, mgr2Key, outbound.RosterQueryPayload{ParentTaskID: parent.TaskID}); !errors.Is(err, dispatch.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for non-owner roster, got %v", err)
	}
	if _, err := env.svc.HandleManagerRequest(ctx, mgr2Key, "c2", reqPayload); !errors.Is(err, dispatch.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for non-owner delegation, got %v", err)
	}
	otherWS := scheduler.AgentKey{WorkspaceID: "ws-other", ProjectID: "p1", AgentID: "mgr-1", Role: "manager"}
	if _, err := env.svc.HandleManagerRequest(ctx, otherWS, "c3", reqPayload); !errors.Is(err, dispatch.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for cross-workspace delegation, got %v", err)
	}
	if _, _, err := env.engine.FinishAttempt(ctx, mgr1Key, att.AttemptID, att.Version, scheduler.Completed, json.RawMessage(`{"ok":true}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := env.svc.HandleManagerRequest(ctx, mgr1Key, "c4", reqPayload); !errors.Is(err, dispatch.ErrForbidden) {
		t.Fatalf("expected ErrForbidden after attempt finished, got %v", err)
	}
}

func TestRosterSubprojectScopeAndAutoSelectAndBilling(t *testing.T) {
	env := setupDispatchEnv(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	env.createProjectAndGrant(t, "parent", "parent-proj")
	env.createSubproject(t, "parent", "child", "ext-1", "child-proj")

	env.createUpstreamAndPublish(t, "parent", "mgr-p", "mgr-p", "outbound", "manager", "", 2, nil, true)
	tokFast := env.createUpstreamAndPublish(t, "parent", "w-fast", "w-fast", "outbound", "worker", "", 4,
		json.RawMessage(`{"name":"w-fast","amount":"1.50","currency":"USD"}`), false)
	tokSlow := env.createUpstreamAndPublish(t, "parent", "w-slow", "w-slow", "outbound", "worker", "", 2, nil, false)
	env.createUpstreamAndPublish(t, "parent", "w-off", "w-off", "outbound", "worker", "", 1, nil, false)
	tokChild := env.createUpstreamAndPublish(t, "child", "w-child", "w-child", "outbound", "worker", "", 2, nil, false)

	now := time.Now().UTC()
	if err := env.bill.PutBudgetPolicy(ctx, billing.BudgetPolicy{
		WorkspaceID: "ws", PolicyID: "pol-1", ProjectID: "parent",
		Amount: "2.00", Currency: "USD", PeriodStart: now.Add(-time.Hour), PeriodEnd: now.Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(env.hub.HandleWS))
	defer srv.Close()

	_, sendFast, readFast := connectTestWS(t, srv.URL, tokFast, "w-fast", "worker", "fast", 4, 3, []string{"sql", "go"})
	connectTestWS(t, srv.URL, tokSlow, "w-slow", "worker", "reasoning", 2, 2, []string{"sql", "review"})
	connectTestWS(t, srv.URL, tokChild, "w-child", "worker", "fast", 2, 2, []string{"sql"})

	parentTask, err := env.engine.Submit(ctx, scheduler.Task{
		TaskKey:              scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "child"},
		PublicationProjectID: "parent",
		ClientID:             "cli",
		ContextID:            "ctx-sub",
		Alias:                "mgr-p",
		Revision:             1,
	}, json.RawMessage(`{"goal":"subproject"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.engine.StartAttempt(ctx, parentTask.TaskKey, "parent", "mgr-p", time.Minute); err != nil {
		t.Fatal(err)
	}

	mgrKey := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "parent", AgentID: "mgr-p", Role: "manager"}
	roster, err := env.svc.HandleRoster(ctx, mgrKey, outbound.RosterQueryPayload{
		ParentTaskID: parentTask.TaskID, RequiredSkills: []string{"sql"}, PreferredModel: "fast",
	})
	if err != nil {
		t.Fatalf("HandleRoster failed: %v", err)
	}
	if len(roster.Workers) != 3 {
		t.Fatalf("expected 3 online sql workers across {parent,child}, got %+v", roster.Workers)
	}
	if roster.Workers[0].AgentID != "w-fast" || roster.Workers[0].AvailableSlots != 3 || len(roster.Workers[0].Crew) != 1 {
		t.Fatalf("unexpected top ranked worker: %+v", roster.Workers[0])
	}

	fullRoster, err := env.svc.HandleRoster(ctx, mgrKey, outbound.RosterQueryPayload{ParentTaskID: parentTask.TaskID, IncludeOffline: true})
	if err != nil || len(fullRoster.Workers) != 4 {
		t.Fatalf("expected 4 workers with IncludeOffline, got %d err=%v", len(fullRoster.Workers), err)
	}

	go func() {
		rp, ok := readNextWSRequest(ctx, readFast)
		if !ok {
			return
		}
		sendFast(outbound.Frame{
			FrameType: outbound.FrameA2AEvent, CorrelationID: rp.AttemptID,
			Payload: mustJSON(outbound.A2AEventPayload{
				TaskID: rp.TaskID, AttemptID: rp.AttemptID,
				Status: &outbound.EventStatus{State: "working"},
			}),
		})
		sendFast(outbound.Frame{
			FrameType: outbound.FrameA2AEvent, CorrelationID: rp.AttemptID,
			Payload: mustJSON(outbound.A2AEventPayload{
				TaskID: rp.TaskID, AttemptID: rp.AttemptID,
				Status: &outbound.EventStatus{State: "completed"},
				Artifacts: []*a2a.Artifact{{
					ID: "art-1", Parts: a2a.ContentParts{a2a.NewDataPart(map[string]any{"answer": 42})},
				}},
				Metadata: map[string]any{
					billing.UsageExtURI: map[string]any{"modelProfile": "fast", "inputTokens": 10, "outputTokens": 5, "estimatedCost": "1.50", "currency": "USD"},
				},
			}),
		})
	}()

	delRespRaw, err := env.svc.HandleManagerRequest(ctx, mgrKey, "corr-1", outbound.A2ARequestPayload{
		Operation: "send",
		Input:     json.RawMessage(`{"q":"hello"}`),
		Metadata: map[string]any{
			dispatch.ManagerDispatchExtURI: map[string]any{
				"parentTaskId":   parentTask.TaskID,
				"requiredSkills": []string{"sql", "go"},
				"preferredModel": "fast",
			},
		},
	})
	if err != nil {
		t.Fatalf("HandleManagerRequest auto-select failed: %v", err)
	}
	var resp dispatch.DispatchResponse
	if err := json.Unmarshal(delRespRaw, &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Status != "completed" || resp.ChildTaskID == "" || len(resp.Artifacts) != 1 {
		t.Fatalf("unexpected DispatchResponse: %+v", resp)
	}

	var childProj, childPubProj, childParentID string
	if err := env.db.QueryRow(ctx, `SELECT project_id, publication_project_id, parent_task_id FROM scheduler_tasks WHERE task_id=$1`, resp.ChildTaskID).
		Scan(&childProj, &childPubProj, &childParentID); err != nil {
		t.Fatal(err)
	}
	if childProj != "child" || childPubProj != "parent" || childParentID != parentTask.TaskID {
		t.Fatalf("subproject isolation mismatch: proj=%s pubProj=%s parent=%s", childProj, childPubProj, childParentID)
	}

	_, err = env.svc.HandleManagerRequest(ctx, mgrKey, "corr-2", outbound.A2ARequestPayload{
		Operation: "send",
		Input:     json.RawMessage(`{"q":"second"}`),
		Metadata: map[string]any{
			dispatch.ManagerDispatchExtURI: map[string]any{
				"parentTaskId":  parentTask.TaskID,
				"targetAgentId": "w-fast",
			},
		},
	})
	if !errors.Is(err, dispatch.ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded on 2nd delegation, got %v", err)
	}
}

func TestDirectExplicitInputRequiredAndCycleAndDepthGuards(t *testing.T) {
	env := setupDispatchEnv(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	env.createProjectAndGrant(t, "p1", "proj-1")

	env.createUpstreamAndPublish(t, "p1", "mgr-1", "mgr-1", "outbound", "manager", "", 1, nil, true)
	env.createUpstreamAndPublish(t, "p1", "w-dir", "w-dir", "direct", "worker", "https://dir.invalid/a2a", 1, nil, false)
	tokOut := env.createUpstreamAndPublish(t, "p1", "w-out", "w-out", "outbound", "worker", "", 1, nil, false)

	t0, err := env.engine.Submit(ctx, scheduler.Task{
		TaskKey: scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "p1"}, ClientID: "cli", ContextID: "ctx", Alias: "mgr-1", Revision: 1,
	}, json.RawMessage(`{"q":"root"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.engine.StartAttempt(ctx, t0.TaskKey, "p1", "mgr-1", time.Minute); err != nil {
		t.Fatal(err)
	}
	mgrKey := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "p1", AgentID: "mgr-1", Role: "manager"}
	rawDir, err := env.svc.HandleManagerRequest(ctx, mgrKey, "d1", outbound.A2ARequestPayload{
		Operation: "send",
		Metadata:  map[string]any{dispatch.ManagerDispatchExtURI: map[string]any{"parentTaskId": t0.TaskID, "targetAgentId": "w-dir"}},
	})
	if err != nil {
		t.Fatalf("explicit direct dispatch failed: %v", err)
	}
	var dirResp dispatch.DispatchResponse
	_ = json.Unmarshal(rawDir, &dirResp)
	if dirResp.Status != "completed" || dirResp.Metadata[scheduler.ReceiptURI] == nil {
		t.Fatalf("expected completed direct response with receipt, got %+v", dirResp)
	}

	srv := httptest.NewServer(http.HandlerFunc(env.hub.HandleWS))
	defer srv.Close()
	_, send, read := connectTestWS(t, srv.URL, tokOut, "w-out", "worker", "fast", 1, 1, []string{"edit"})
	go func() {
		rp1, ok := readNextWSRequest(ctx, read)
		if !ok {
			return
		}
		send(outbound.Frame{
			FrameType: outbound.FrameA2AEvent, CorrelationID: rp1.AttemptID,
			Payload: mustJSON(outbound.A2AEventPayload{
				TaskID: rp1.TaskID, AttemptID: rp1.AttemptID,
				Status: &outbound.EventStatus{State: "input-required"},
				Output: json.RawMessage(`{"prompt":"provide city"}`),
			}),
		})
		rp2, ok := readNextWSRequest(ctx, read)
		if !ok {
			return
		}
		send(outbound.Frame{
			FrameType: outbound.FrameA2AEvent, CorrelationID: rp2.AttemptID,
			Payload: mustJSON(outbound.A2AEventPayload{
				TaskID: rp2.TaskID, AttemptID: rp2.AttemptID,
				Status:    &outbound.EventStatus{State: "completed"},
				Artifacts: []*a2a.Artifact{{ID: "fin", Parts: a2a.ContentParts{a2a.NewDataPart(map[string]any{"city": "Taipei"})}}},
			}),
		})
	}()

	rawIR, err := env.svc.HandleManagerRequest(ctx, mgrKey, "ir-1", outbound.A2ARequestPayload{
		Operation: "send",
		Metadata:  map[string]any{dispatch.ManagerDispatchExtURI: map[string]any{"parentTaskId": t0.TaskID, "targetAgentId": "w-out"}},
	})
	if err != nil {
		t.Fatalf("input-required dispatch failed: %v", err)
	}
	var irResp dispatch.DispatchResponse
	_ = json.Unmarshal(rawIR, &irResp)
	if irResp.Status != "input-required" {
		t.Fatalf("expected input-required status, got %+v", irResp)
	}
	st, online, _ := env.hub.RuntimeState(ctx, "ws", "p1", "w-out")
	if !online || st.AvailableSlots != 1 {
		t.Fatalf("expected slot released on input-required, online=%v slots=%d", online, st.AvailableSlots)
	}

	rawResumed, err := env.svc.HandleManagerRequest(ctx, mgrKey, "ir-2", outbound.A2ARequestPayload{
		Operation: "input",
		TaskID:    irResp.ChildTaskID,
		Input:     json.RawMessage(`{"city":"Taipei"}`),
		Metadata:  map[string]any{dispatch.ManagerDispatchExtURI: map[string]any{"parentTaskId": t0.TaskID, "targetAgentId": "w-out"}},
	})
	if err != nil {
		t.Fatalf("resume failed: %v", err)
	}
	var resumedResp dispatch.DispatchResponse
	_ = json.Unmarshal(rawResumed, &resumedResp)
	if resumedResp.Status != "completed" {
		t.Fatalf("expected completed after resume, got %+v", resumedResp)
	}

	env.createUpstreamAndPublish(t, "p1", "mgr-cyc", "mgr-cyc", "outbound", "worker", "", 1, nil, false)
	env.createUpstreamAndPublish(t, "p1", "mgr-cyc-m", "mgr-cyc-m", "outbound", "manager", "", 1, nil, true)
	cycTask, _ := env.engine.Submit(ctx, scheduler.Task{
		TaskKey: scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "p1"}, ParentTaskID: t0.TaskID, ClientID: "cli", ContextID: "ctx", Alias: "mgr-1", Revision: 1,
	}, json.RawMessage(`{}`), nil)
	if _, err := env.db.Exec(ctx, `INSERT INTO scheduler_task_attempts (publication_project_id, workspace_id, project_id, task_id, attempt_id, agent_id, lease_expires_at, finished_at)
 VALUES ('p1', 'ws', 'p1', $1, 'att-anc', 'mgr-cyc', now() + interval '1 hour', now())`, t0.TaskID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.engine.StartAttempt(ctx, cycTask.TaskKey, "p1", "mgr-cyc-m", time.Minute); err != nil {
		t.Fatal(err)
	}
	_, err = env.svc.HandleManagerRequest(ctx, scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "p1", AgentID: "mgr-cyc-m", Role: "manager"}, "cyc-1", outbound.A2ARequestPayload{
		Metadata: map[string]any{dispatch.ManagerDispatchExtURI: map[string]any{"parentTaskId": cycTask.TaskID, "targetAgentId": "mgr-cyc"}},
	})
	if !errors.Is(err, dispatch.ErrCycleDetected) {
		t.Fatalf("expected ErrCycleDetected, got %v", err)
	}

	curID := t0.TaskID
	for i := 1; i <= dispatch.MaxDispatchDepth; i++ {
		next, err := env.engine.Submit(ctx, scheduler.Task{
			TaskKey: scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "p1"}, ParentTaskID: curID, ClientID: "cli", ContextID: "ctx", Alias: "mgr-1", Revision: 1,
		}, json.RawMessage(`{}`), nil)
		if err != nil {
			t.Fatal(err)
		}
		curID = next.TaskID
	}
	if _, err := env.engine.StartAttempt(ctx, scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "p1", TaskID: curID}, "p1", "mgr-1", time.Minute); err != nil {
		t.Fatal(err)
	}
	_, err = env.svc.HandleManagerRequest(ctx, mgrKey, "dep-1", outbound.A2ARequestPayload{
		Metadata: map[string]any{dispatch.ManagerDispatchExtURI: map[string]any{"parentTaskId": curID, "targetAgentId": "w-dir"}},
	})
	if !errors.Is(err, dispatch.ErrDepthExceeded) {
		t.Fatalf("expected ErrDepthExceeded at depth %d, got %v", dispatch.MaxDispatchDepth, err)
	}
}

func TestCancelCascadeAcrossDataplaneA2A(t *testing.T) {
	env := setupDispatchEnv(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	env.createProjectAndGrant(t, "p1", "proj-1")

	env.createUpstreamAndPublish(t, "p1", "mgr-1", "mgr-1", "outbound", "manager", "", 1, nil, true)
	tokOut1 := env.createUpstreamAndPublish(t, "p1", "w-out1", "w-out1", "outbound", "worker", "", 1, nil, false)
	env.createUpstreamAndPublish(t, "p1", "w-dir1", "w-dir1", "direct", "worker", "https://dir.invalid/a2a", 1, nil, false)

	now := time.Now().UTC()
	if err := env.bill.PutBudgetPolicy(ctx, billing.BudgetPolicy{
		WorkspaceID: "ws", PolicyID: "pol-c", ProjectID: "p1",
		Amount: "10.00", Currency: "USD", PeriodStart: now.Add(-time.Hour), PeriodEnd: now.Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(env.hub.HandleWS))
	defer srv.Close()
	_, _, readOut := connectTestWS(t, srv.URL, tokOut1, "w-out1", "worker", "fast", 1, 1, []string{"work"})

	parent, err := env.engine.Submit(ctx, scheduler.Task{
		TaskKey: scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "p1"}, ClientID: "cli", ContextID: "ctx", Alias: "mgr-1", Revision: 1,
	}, json.RawMessage(`{"root":1}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	c1, _ := env.engine.Submit(ctx, scheduler.Task{
		TaskKey: scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "p1"}, ParentTaskID: parent.TaskID, ClientID: "cli", ContextID: "ctx", Alias: "w-out1", Revision: 1,
	}, json.RawMessage(`{"c":1}`), nil)
	g1, _ := env.engine.Submit(ctx, scheduler.Task{
		TaskKey: scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "p1"}, ParentTaskID: c1.TaskID, ClientID: "cli", ContextID: "ctx", Alias: "w-out1", Revision: 1,
	}, json.RawMessage(`{"g":1}`), nil)
	c2, _ := env.engine.Submit(ctx, scheduler.Task{
		TaskKey: scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "p1"}, ParentTaskID: parent.TaskID, ClientID: "cli", ContextID: "ctx", Alias: "w-dir1", Revision: 1,
	}, json.RawMessage(`{"c":2}`), nil)

	if err := env.hub.DispatchTask(ctx, c1.TaskKey, "p1", "w-out1"); err != nil {
		t.Fatal(err)
	}
	_, _ = readNextWSRequest(ctx, readOut)
	if _, err := env.engine.StartAttempt(ctx, c2.TaskKey, "p1", "w-dir1", time.Minute); err != nil {
		t.Fatal(err)
	}
	res, err := env.bill.Reserve(ctx, billing.Task{WorkspaceID: "ws", ProjectID: "p1", TaskID: c1.TaskID}, "", "4.00", "USD", now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}

	d := dpA2A.Dispatcher{
		Catalog:   env.cat,
		Scheduler: env.engine,
		Billing:   env.bill,
		Open: func(_ context.Context, c dpA2A.Caller) (dpA2A.Repository, error) {
			return a2astore.Tasks{Pool: env.db, Caller: c, ReceiptKey: env.pubKey, KeyID: "k1"}, nil
		},
	}
	sess, err := d.SessionWithCancelCascade(ctx, dpA2A.Caller{ProjectGrant: identity.ProjectGrant{WorkspaceID: "ws", ProjectID: "p1", ClientID: "cli"}}, env.svc)
	if err != nil {
		t.Fatal(err)
	}
	canceledParent, err := sess.Service.Cancel(ctx, "mgr-1", parent.TaskID)
	if err != nil || canceledParent.Status != "cancelled" {
		t.Fatalf("parent cancel failed: task=%+v err=%v", canceledParent, err)
	}

	for _, id := range []string{c1.TaskID, g1.TaskID, c2.TaskID} {
		var status string
		if err := env.db.QueryRow(ctx, `SELECT status FROM scheduler_tasks WHERE task_id=$1`, id).Scan(&status); err != nil {
			t.Fatal(err)
		}
		if status != "canceled" {
			t.Fatalf("expected child %s canceled, got %s", id, status)
		}
	}

	cancelReq, ok := readNextWSRequest(ctx, readOut)
	if !ok || cancelReq.Operation != "cancel" || cancelReq.TaskID != c1.TaskID {
		t.Fatalf("unexpected cancel request: %+v ok=%v", cancelReq, ok)
	}
	st, _, _ := env.hub.RuntimeState(ctx, "ws", "p1", "w-out1")
	if st.AvailableSlots != 1 {
		t.Fatalf("expected slot released back to 1, got %d", st.AvailableSlots)
	}
	env.direct.mu.Lock()
	dirCanceled := len(env.direct.canceled)
	env.direct.mu.Unlock()
	if dirCanceled != 1 {
		t.Fatalf("expected DirectRunner.CancelDirect called once, got %d", dirCanceled)
	}

	var settled bool
	if err := env.db.QueryRow(ctx, `SELECT settled_at IS NOT NULL FROM billing_budget_reservations WHERE reservation_id=$1`, res.ID).Scan(&settled); err != nil {
		t.Fatal(err)
	}
	if !settled {
		t.Fatal("expected budget reservation released (settled_at set)")
	}
}

func TestDirectAutoSelectResumeOperationAndAsyncWorkingPG(t *testing.T) {
	env := setupDispatchEnv(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	env.createProjectAndGrant(t, "p1", "proj-1")
	env.createUpstreamAndPublish(t, "p1", "mgr-1", "mgr-1", "outbound", "manager", "", 1, nil, true)
	tokOut := env.createUpstreamAndPublish(t, "p1", "w-out", "w-out", "outbound", "worker", "", 4, nil, false)
	env.createUpstreamAndPublish(t, "p1", "w-dir", "w-dir", "direct", "worker", "https://dir.invalid/a2a", 2,
		json.RawMessage(`{"name":"w-dir","amount":"1.00","currency":"USD","skills":[{"id":"sql","name":"sql"}]}`), false)
	if _, err := env.db.Exec(ctx, `UPDATE catalog_upstream_agents SET runtime_meta=$1 WHERE workspace_id='ws' AND project_id='p1' AND agent_id='w-dir'`,
		json.RawMessage(`{"modelProfile":"fast","skills":["sql"]}`)); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := env.bill.PutBudgetPolicy(ctx, billing.BudgetPolicy{
		WorkspaceID: "ws", PolicyID: "pol-dir", ProjectID: "p1",
		Amount: "5.00", Currency: "USD", PeriodStart: now.Add(-time.Hour), PeriodEnd: now.Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(env.hub.HandleWS))
	defer srv.Close()
	connectTestWS(t, srv.URL, tokOut, "w-out", "worker", "slow", 4, 4, []string{"text"})

	parent, err := env.engine.Submit(ctx, scheduler.Task{
		TaskKey: scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "p1"}, ClientID: "cli", ContextID: "ctx-dir", Alias: "mgr-1", Revision: 1,
	}, json.RawMessage(`{"q":"root"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.engine.StartAttempt(ctx, parent.TaskKey, "p1", "mgr-1", time.Minute); err != nil {
		t.Fatal(err)
	}
	mgrKey := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "p1", AgentID: "mgr-1", Role: "manager"}
	dirKey := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "p1", AgentID: "w-dir", Role: "worker"}

	var gotOps []string
	var mu sync.Mutex
	env.direct.runFn = func(_ context.Context, req dispatch.DirectDispatchInput) (dispatch.DirectDispatchResult, error) {
		mu.Lock()
		gotOps = append(gotOps, req.Operation)
		mu.Unlock()
		if req.Operation == "send" {
			return dispatch.DirectDispatchResult{Status: scheduler.InputRequired, Output: json.RawMessage(`{"need":"approval"}`)}, nil
		}
		go func(taskID, attID string) {
			time.Sleep(50 * time.Millisecond)
			var status string
			var finished bool
			var ver int64
			err := env.db.QueryRow(ctx, `SELECT t.status, t.version, a.finished_at IS NOT NULL
 FROM scheduler_tasks t JOIN scheduler_task_attempts a ON (a.workspace_id,a.project_id,a.task_id)=(t.workspace_id,t.project_id,t.task_id)
 WHERE t.task_id=$1 AND a.attempt_id=$2`, taskID, attID).Scan(&status, &ver, &finished)
			if err != nil || status != "working" || finished {
				return
			}
			_, _, _ = env.engine.FinishAttempt(ctx, dirKey, attID, ver, scheduler.Completed, json.RawMessage(`{"approved":true}`))
		}(req.TaskID, req.AttemptID)
		return dispatch.DirectDispatchResult{Status: scheduler.Working}, nil
	}

	raw1, err := env.svc.HandleManagerRequest(ctx, mgrKey, "d-init", outbound.A2ARequestPayload{
		Metadata: map[string]any{dispatch.ManagerDispatchExtURI: map[string]any{
			"parentTaskId": parent.TaskID, "requiredSkills": []string{"sql"}, "preferredModel": "fast",
		}},
	})
	if err != nil {
		t.Fatalf("auto-select direct failed: %v", err)
	}
	var resp1 dispatch.DispatchResponse
	_ = json.Unmarshal(raw1, &resp1)
	if resp1.Status != "input-required" || resp1.Metadata["targetAgentId"] != "w-dir" {
		t.Fatalf("expected input-required from w-dir, got %+v", resp1)
	}

	if _, err := env.svc.HandleManagerRequest(ctx, mgrKey, "d-mismatch", outbound.A2ARequestPayload{
		Operation: "input", TaskID: resp1.ChildTaskID, Input: json.RawMessage(`{"ok":false}`),
		Metadata: map[string]any{dispatch.ManagerDispatchExtURI: map[string]any{"parentTaskId": parent.TaskID, "targetAgentId": "w-out"}},
	}); !errors.Is(err, dispatch.ErrInvalidRequest) {
		t.Fatalf("expected ErrInvalidRequest on mismatched targetAgentId, got %v", err)
	}

	raw2, err := env.svc.HandleManagerRequest(ctx, mgrKey, "d-resume", outbound.A2ARequestPayload{
		Operation: "input", TaskID: resp1.ChildTaskID, Input: json.RawMessage(`{"ok":true}`),
		Metadata: map[string]any{dispatch.ManagerDispatchExtURI: map[string]any{"parentTaskId": parent.TaskID}},
	})
	if err != nil {
		t.Fatalf("direct resume failed: %v", err)
	}
	var resp2 dispatch.DispatchResponse
	_ = json.Unmarshal(raw2, &resp2)
	if resp2.Status != "completed" || resp2.Metadata[scheduler.ReceiptURI] == nil {
		t.Fatalf("expected completed with receipt, got %+v", resp2)
	}
	var settled bool
	if err := env.db.QueryRow(ctx, `SELECT settled_at IS NOT NULL FROM billing_budget_reservations WHERE task_id=$1`, resp2.ChildTaskID).Scan(&settled); err != nil || !settled {
		t.Fatalf("expected reservation settled, settled=%v err=%v", settled, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(gotOps) != 2 || gotOps[0] != "send" || gotOps[1] != "input" {
		t.Fatalf("expected operations [send input], got %v", gotOps)
	}
}
