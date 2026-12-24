package main

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/scheduler/outbound"
)

func TestSupervisorReconnectAndStopRetry(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tr, err := NewTransport(TransportConfig{GatewayURL: "http://localhost", Token: "fixture", Supervised: true, RuntimeMeta: outbound.RuntimeMeta{MaxSlots: 1, Role: "worker"}})
	if err != nil {
		t.Fatal(err)
	}
	_, b := NewMCPServer(tr)
	ref := outbound.ExecutionRef{ProjectID: "child", TaskID: "task", AttemptID: "attempt"}
	b.handleRequest(ctx, outbound.A2ARequestPayload{Operation: "send", ProjectID: ref.ProjectID, TaskID: ref.TaskID, AttemptID: ref.AttemptID})
	att := b.active[ref.TaskID]
	att.Claimed = true
	b.active[ref.TaskID] = att
	in := exitInput{ref, time.Now().UnixMilli()}
	report := func(in exitInput) error { _, _, err := b.reportStopped(ctx, nil, in); return err }
	wrong := ref
	wrong.ProjectID = "parent"
	tr.replayCancellations(ctx, outbound.AckPayload{Cancellations: []outbound.ExecutionRef{wrong}})
	if report(in) == nil || b.active[ref.TaskID].Canceled {
		t.Fatal("accepted foreign cancel")
	}
	ack := outbound.AckPayload{Cancellations: []outbound.ExecutionRef{ref}}
	tr.replayCancellations(ctx, ack)
	if report(in) == nil || tr.AvailableSlots() != 0 {
		t.Fatal("disconnected exit released a slot")
	}
	changed := in
	changed.StoppedAtMs--
	if report(changed) == nil {
		t.Fatal("accepted changed exit time")
	}
	tr.replayCancellations(ctx, ack)
	testStopRetry(t, b, in)
}

func testStopRetry(t *testing.T, b *MCPBridge, in exitInput) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	out := make(chan outbound.Frame)
	b.tr.setWSOut(out)
	replies := make(chan error, 1)
	send := func() { go func() { _, _, err := b.reportStopped(ctx, nil, in); replies <- err }() }
	receive := func() outbound.Frame {
		select {
		case f := <-out:
			return f
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return outbound.Frame{}
		}
	}
	reply := func(f outbound.Frame, released int64) {
		raw, _ := json.Marshal(outbound.AckPayload{TaskID: in.TaskID, AttemptID: in.AttemptID, Status: "recorded", StoppedAtMs: in.StoppedAtMs, ReleasedAtMs: released})
		b.tr.handleIncomingFrame(ctx, outbound.Frame{FrameType: outbound.FrameAck, CorrelationID: f.CorrelationID, Payload: raw})
	}
	send()
	exit := receive()
	if b.tr.AvailableSlots() != 0 {
		t.Fatal("released before exit ACK")
	}
	reply(exit, 0)
	release := receive()
	reply(release, 0)
	if <-replies == nil {
		t.Fatal("stale exit ACK mistaken for release")
	}
	var r executionStatus
	if json.Unmarshal(release.Payload, &r) != nil || r.ReleasedAtMs < in.StoppedAtMs {
		t.Fatal("invalid release")
	}
	b.tr.AcquireSlot("next")
	send()
	retry := receive()
	if !bytes.Equal(retry.Payload, release.Payload) {
		t.Fatal("retry changed observation")
	}
	reply(retry, r.ReleasedAtMs)
	if err := <-replies; err != nil || b.tr.AvailableSlots() != 0 {
		t.Fatalf("retry freed new work: %v", err)
	}
}
