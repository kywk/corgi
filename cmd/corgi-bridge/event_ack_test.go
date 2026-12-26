package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/scheduler/outbound"
)

func TestDelayedDeliveryAckCannotConfirmEvent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	tr, err := NewTransport(TransportConfig{GatewayURL: "http://localhost", Token: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	out := make(chan outbound.Frame)
	tr.setWSOut(out)
	ev := outbound.A2AEventPayload{TaskID: "task", AttemptID: "attempt", Final: true,
		Status: &outbound.EventStatus{State: "input-required"}}
	done := make(chan error, 1)
	go func() { done <- tr.SendEvent(ctx, ev.AttemptID, ev) }()
	select {
	case f := <-out:
		// The gateway acknowledges receipt of the delivery ACK before the event.
		tr.handleIncomingFrame(ctx, outbound.Frame{FrameType: outbound.FrameAck,
			CorrelationID: ev.AttemptID, Payload: json.RawMessage(`{"status":"ok"}`)})
		tr.handleIncomingFrame(ctx, outbound.Frame{FrameType: outbound.FrameAck,
			CorrelationID: f.CorrelationID, Payload: json.RawMessage(`{"taskId":"task","attemptId":"attempt","status":"input-required"}`)})
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
