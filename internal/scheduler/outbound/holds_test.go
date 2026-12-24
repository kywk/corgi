package outbound

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/scheduler"
)

func TestHoldSurvivesLostCancelAndHeartbeat(t *testing.T) {
	ctx := t.Context()
	h, eng, _, _ := setupTestHub(t, time.Second, time.Second)
	a := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "pub", AgentID: "hold", Role: "worker"}
	reg := Frame{FrameType: FrameRegister, Payload: makeAgentCardPayload("worker", "worker", "fast", 1, 1, nil)}
	h.ProcessFrame(ctx, a, "gw:old", reg)
	probe := func(want bool) {
		t.Helper()
		_, err := h.ClaimSlot(ctx, "ws", "pub", "hold")
		if want && err != nil || !want && !errors.Is(err, ErrUnavailable) {
			t.Fatalf("claimable want %v, err %v", want, err)
		}
	}
	probe(true)
	task := eng.addTask("ws", "consumer", "held", "w", nil)
	att, err := eng.StartAttempt(ctx, task.TaskKey, "pub", "hold", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.storeAttemptMeta(ctx, att, "pub", "gw:old"); err != nil {
		t.Fatal(err)
	}
	ref := ExecutionRef{att.ProjectID, att.TaskID, att.AttemptID}
	payload, _ := json.Marshal(Claim{ref, att.Version})
	if h.ProcessFrame(ctx, a, "gw:old", Frame{FrameType: FrameClaim, Payload: payload}).FrameType != FrameAck {
		t.Fatal("claim")
	}
	if h.ReleaseAttempt(ctx, task.TaskKey, a, att.AttemptID) == nil {
		t.Fatal("expiry released claimed attempt")
	}
	if err = h.UnregisterSession(ctx, a, "gw:old"); err != nil {
		t.Fatal(err)
	}
	if err = h.CancelTask(ctx, task.TaskKey, a, att.AttemptID); err != nil {
		t.Fatal(err)
	}
	hb := Frame{FrameType: FrameHeartbeat, Payload: json.RawMessage(`{"availableSlots":1}`)}
	for _, frame := range []Frame{reg, hb, hb} {
		reply := h.ProcessFrame(ctx, a, "gw:new", frame)
		var ack AckPayload
		if json.Unmarshal(reply.Payload, &ack) != nil || len(ack.Cancellations) != 1 || ack.Cancellations[0] != ref {
			t.Fatalf("cancel replay %s", reply.Payload)
		}
		probe(false)
	}
	r := stopReport{ProjectID: ref.ProjectID, TaskID: ref.TaskID, AttemptID: ref.AttemptID}
	if err = h.releaseStopped(ctx, a, r); err != nil {
		t.Fatal(err)
	}
	probe(true)
	if err = h.releaseStopped(ctx, a, r); err != nil {
		t.Fatal(err)
	}
	probe(false)
}
