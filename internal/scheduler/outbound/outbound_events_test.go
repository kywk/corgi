package outbound

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/coder/websocket"
	"github.com/whippet/corgi/internal/scheduler"
)

func TestLongPollAndAckTimeoutRecovery(t *testing.T) {
	hub, eng, _, _ := setupTestHub(t, 120*time.Millisecond, 120*time.Millisecond)
	agent := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "proj", AgentID: "agt-lp", Role: "manager"}
	eng.tokens["tok-lp"] = agent
	hub.OnDispatchRoster = func(_ context.Context, _ scheduler.AgentKey, _ RosterQueryPayload) (RosterResponsePayload, error) {
		return RosterResponsePayload{Workers: []RosterWorker{{AgentID: "w1", Alias: "w1", Role: "worker", Online: true, AvailableSlots: 1}}}, nil
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/upstream/outbound/poll", hub.HandlePoll)
	mux.HandleFunc("/v1/upstream/outbound/send", hub.HandleSend)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	postJSON := func(path string, body any) *http.Response {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest(http.MethodPost, srv.URL+path, bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer tok-lp")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	r1 := postJSON("/v1/upstream/outbound/send", Frame{
		FrameType: FrameRegister, CorrelationID: "reg-lp",
		Payload: makeAgentCardPayload("mgr", "manager", "gpt-5", 1, 1, []string{"plan"}),
	})
	r1.Body.Close()
	if r1.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", r1.StatusCode)
	}

	rIdle := postJSON("/v1/upstream/outbound/poll", nil)
	rIdle.Body.Close()
	if rIdle.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 on idle poll, got %d", rIdle.StatusCode)
	}

	rRoster := postJSON("/v1/upstream/outbound/send", Frame{
		FrameType: FrameDispatchRoster, CorrelationID: "ros-1", Payload: json.RawMessage(`{}`),
	})
	var rosterFrame Frame
	_ = json.NewDecoder(rRoster.Body).Decode(&rosterFrame)
	rRoster.Body.Close()
	if rRoster.StatusCode != http.StatusAccepted || rosterFrame.FrameType != FrameDispatchRoster {
		t.Fatalf("unexpected roster response: status=%d frame=%+v", rRoster.StatusCode, rosterFrame)
	}

	eng.addTask("ws", "proj", "task-lp", "mgr", json.RawMessage(`{"goal":"build"}`))
	pollCh := make(chan Frame, 1)
	go func() {
		rp := postJSON("/v1/upstream/outbound/poll", nil)
		defer rp.Body.Close()
		var f Frame
		if rp.StatusCode == http.StatusOK {
			_ = json.NewDecoder(rp.Body).Decode(&f)
		}
		pollCh <- f
	}()
	time.Sleep(25 * time.Millisecond)
	if err := hub.DispatchTask(t.Context(), scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "proj", TaskID: "task-lp"}, "proj", "agt-lp"); err != nil {
		t.Fatalf("DispatchTask over long-poll: %v", err)
	}
	got := <-pollCh
	if got.FrameType != FrameA2ARequest {
		t.Fatalf("expected a2a.request from poll, got %+v", got)
	}

	eng.addTask("ws", "proj", "task-stale", "mgr", json.RawMessage(`{"goal":"retry"}`))
	hub.ProcessFrame(t.Context(), agent, "ghost-inst:ghost-sess", Frame{
		FrameType: FrameRegister, Payload: makeAgentCardPayload("mgr", "manager", "gpt-5", 1, 1, nil),
	})
	err := hub.DispatchTask(t.Context(), scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "proj", TaskID: "task-stale"}, "proj", "agt-lp")
	if !errors.Is(err, ErrAckTimeout) {
		t.Fatalf("expected ErrAckTimeout, got %v", err)
	}
	if eng.resetCount != 1 || eng.tasks["task-stale"].Status != scheduler.Submitted {
		t.Fatalf("expected task reset to submitted after ack timeout, resetCount=%d status=%s", eng.resetCount, eng.tasks["task-stale"].Status)
	}
	st, _, _ := hub.RuntimeState(t.Context(), "ws", "proj", "agt-lp")
	if st.AvailableSlots != 1 {
		t.Fatalf("expected slot released after ack timeout, got %d", st.AvailableSlots)
	}
}

func TestArtifactBufferingRawStorageManagerHookAndWakeOne(t *testing.T) {
	hub, eng, _, _ := setupTestHub(t, time.Second, time.Second)
	mgr := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "proj", AgentID: "agt-1", Role: "manager"}
	eng.tokens["tok-mgr"] = mgr
	hub.OnManagerRequest = func(_ context.Context, agent scheduler.AgentKey, corrID string, req A2ARequestPayload) (json.RawMessage, error) {
		return json.Marshal(map[string]string{"delegatedBy": agent.AgentID, "corr": corrID, "parent": req.ParentTaskID})
	}

	srv := httptest.NewServer(http.HandlerFunc(hub.HandleWS))
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, _, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer tok-mgr"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()

	sendWS := func(f Frame) {
		b, _ := json.Marshal(f)
		if err := conn.Write(t.Context(), websocket.MessageText, b); err != nil {
			t.Fatal(err)
		}
	}
	readWS := func() Frame {
		_, data, err := conn.Read(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var f Frame
		_ = json.Unmarshal(data, &f)
		return f
	}

	sendWS(Frame{FrameType: FrameRegister, CorrelationID: "reg-m", Payload: makeAgentCardPayload("mgr", "manager", "sonnet", 1, 1, []string{"plan"})})
	if f := readWS(); f.FrameType != FrameAck {
		t.Fatalf("expected ack, got %+v", f)
	}

	eng.addTask("ws", "proj", "task-w", "mgr", json.RawMessage(`{"x":1}`))
	if err := hub.WakeOne(t.Context(), scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "proj", TaskID: "task-w"}); err != nil {
		t.Fatalf("WakeOne: %v", err)
	}
	reqFrame := readWS()
	var reqPayload A2ARequestPayload
	_ = json.Unmarshal(reqFrame.Payload, &reqPayload)

	delPayload, _ := json.Marshal(A2ARequestPayload{ParentTaskID: reqPayload.TaskID, Operation: "send"})
	sendWS(Frame{FrameType: FrameA2ARequest, CorrelationID: "del-1", Payload: delPayload})
	delResp := readWS()
	if delResp.FrameType != FrameA2AResponse || !strings.Contains(string(delResp.Payload), `"delegatedBy":"agt-1"`) {
		t.Fatalf("unexpected manager response: %+v", delResp)
	}

	artPart := a2a.NewRawPart([]byte("hello-binary-blob"))
	artPart.MediaType = "application/octet-stream"
	artEv, _ := json.Marshal(A2AEventPayload{
		TaskID: reqPayload.TaskID, AttemptID: reqPayload.AttemptID,
		Artifact:  &a2a.Artifact{ID: "bin-1", Parts: a2a.ContentParts{artPart}},
		LastChunk: true,
	})
	sendWS(Frame{FrameType: FrameA2AEvent, CorrelationID: reqPayload.AttemptID, Payload: artEv})
	if ack := readWS(); ack.FrameType != FrameAck {
		t.Fatalf("expected ack for artifact-update, got %+v", ack)
	}

	doneEv, _ := json.Marshal(A2AEventPayload{
		TaskID: reqPayload.TaskID, AttemptID: reqPayload.AttemptID,
		Status: &EventStatus{State: "TASK_STATE_COMPLETED"},
	})
	sendWS(Frame{FrameType: FrameA2AEvent, CorrelationID: reqPayload.AttemptID, Payload: doneEv})
	if ack := readWS(); ack.FrameType != FrameAck {
		t.Fatalf("expected ack for completion, got %+v", ack)
	}
	if len(eng.fileArts) != 1 {
		t.Fatalf("expected 1 stored file artifact object key, got %v", eng.fileArts)
	}
	gotObj, err := hub.objects.Get(t.Context(), eng.fileArts[0])
	if err != nil {
		t.Fatalf("objects.Get: %v", err)
	}
	gotObj.Close()
}
