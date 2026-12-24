package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/scheduler/outbound"
)

func (t *Transport) runLongPoll(ctx context.Context) error {
	lpCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	if err := t.sendRegister(lpCtx); err != nil {
		return err
	}
	t.readyOnce.Do(func() { close(t.readyCh) })

	hbDone := make(chan struct{})
	go func() {
		defer close(hbDone)
		t.heartbeatLoop(lpCtx)
	}()

	err := t.pollLoop(lpCtx)
	cancel()
	<-hbDone
	return err
}

func (t *Transport) pollLoop(ctx context.Context) error {
	for ctx.Err() == nil {
		frame, ok, err := t.pollOnce(ctx)
		if err != nil {
			return err
		}
		if ok {
			t.handleIncomingFrame(ctx, frame)
		}
	}
	return ctx.Err()
}

func (t *Transport) pollOnce(ctx context.Context) (outbound.Frame, bool, error) {
	reqCtx, cancel := context.WithTimeout(ctx, longPollRequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, t.pollURL, nil)
	if err != nil {
		return outbound.Frame{}, false, t.SafeErr(err)
	}
	req.Header.Set("Authorization", "Bearer "+t.token)
	resp, err := t.httpClient.Do(req)
	if err != nil {
		return outbound.Frame{}, false, t.SafeErr(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent {
		return outbound.Frame{}, false, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return outbound.Frame{}, false, t.SafeErr(err)
	}
	if resp.StatusCode != http.StatusOK {
		return outbound.Frame{}, false, fmt.Errorf("poll HTTP %d: %s", resp.StatusCode, t.Redact(string(body)))
	}
	var frame outbound.Frame
	if err := json.Unmarshal(body, &frame); err != nil {
		return outbound.Frame{}, false, t.SafeErr(err)
	}
	return frame, true, nil
}

func (t *Transport) postSend(ctx context.Context, frame outbound.Frame) (outbound.Frame, error) {
	raw, err := json.Marshal(frame)
	if err != nil {
		return outbound.Frame{}, t.SafeErr(err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.sendURL, bytes.NewReader(raw))
	if err != nil {
		return outbound.Frame{}, t.SafeErr(err)
	}
	req.Header.Set("Authorization", "Bearer "+t.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := t.httpClient.Do(req)
	if err != nil {
		return outbound.Frame{}, t.SafeErr(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return outbound.Frame{}, t.SafeErr(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return outbound.Frame{}, fmt.Errorf("send HTTP %d: %s", resp.StatusCode, t.Redact(string(body)))
	}
	var reply outbound.Frame
	if len(body) > 0 && json.Unmarshal(body, &reply) == nil && reply.FrameType == outbound.FrameError {
		return reply, t.decodeErrorFrame(reply)
	}
	return reply, nil
}

func (t *Transport) sendRegister(ctx context.Context) error {
	payload, err := t.buildRegisterPayload()
	if err != nil {
		return t.SafeErr(err)
	}
	rCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	reply, err := t.SendAndWait(rCtx, outbound.Frame{
		FrameType: outbound.FrameRegister,
		Payload:   payload,
	})
	if err != nil {
		return err
	}
	var ack outbound.AckPayload
	if len(reply.Payload) > 0 && json.Unmarshal(reply.Payload, &ack) == nil {
		t.replayCancellations(ctx, ack)
		if ack.HeartbeatIntervalMs > 0 {
			t.hbNanos.Store(int64(time.Duration(ack.HeartbeatIntervalMs) * time.Millisecond))
		}
	}
	return nil
}

func (t *Transport) buildRegisterPayload() (json.RawMessage, error) {
	var card a2a.AgentCard
	if err := json.Unmarshal(t.agentCard, &card); err != nil {
		return nil, err
	}
	meta := t.runtimeMeta
	meta.AvailableSlots = t.AvailableSlots()
	applyRuntimeExtension(&card, meta)
	cardBytes, err := json.Marshal(card)
	if err != nil {
		return nil, err
	}
	return json.Marshal(outbound.RegisterPayload{
		AgentCard:   cardBytes,
		RuntimeMeta: meta,
	})
}

func (t *Transport) heartbeatLoop(ctx context.Context) {
	interval := time.Duration(t.hbNanos.Load())
	if interval <= 0 {
		interval = defaultHeartbeatInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.hbTrigger:
			_ = t.sendHeartbeat(ctx)
		case <-ticker.C:
			_ = t.sendHeartbeat(ctx)
		}
	}
}

func (t *Transport) sendHeartbeat(ctx context.Context) error {
	avail := t.AvailableSlots()
	maxSlots := t.runtimeMeta.MaxSlots
	payload, err := json.Marshal(outbound.HeartbeatPayload{
		AvailableSlots: &avail,
		MaxSlots:       &maxSlots,
	})
	if err != nil {
		return t.SafeErr(err)
	}
	hCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	reply, err := t.SendAndWait(hCtx, outbound.Frame{
		FrameType: outbound.FrameHeartbeat,
		Payload:   payload,
	})
	var ack outbound.AckPayload
	if err == nil && reply.FrameType == outbound.FrameAck && json.Unmarshal(reply.Payload, &ack) == nil {
		t.replayCancellations(ctx, ack)
	}
	return err
}

func (t *Transport) replayCancellations(ctx context.Context, ack outbound.AckPayload) {
	t.reqMu.RLock()
	fn, inline := t.onRequest, t.inlineRequest
	t.reqMu.RUnlock()
	if !inline || fn == nil {
		return
	}
	for _, c := range ack.Cancellations {
		fn(ctx, outbound.A2ARequestPayload{Operation: "cancel", ProjectID: c.ProjectID, TaskID: c.TaskID, AttemptID: c.AttemptID})
	}
}

func (t *Transport) SendEvent(ctx context.Context, corrID string, ev outbound.A2AEventPayload) error {
	payload, err := json.Marshal(ev)
	if err != nil {
		return t.SafeErr(err)
	}
	if corrID == "" {
		corrID = ev.AttemptID
	}
	reply, err := t.SendAndWait(ctx, outbound.Frame{
		FrameType:     outbound.FrameA2AEvent,
		CorrelationID: corrID,
		Payload:       payload,
	})
	if err != nil || !ev.Final || ev.Status == nil {
		return err
	}
	// A delivery ACK for a cancel may use the same correlation ID. Only a
	// confirmed terminal transition permits local cleanup.
	var ack outbound.AckPayload
	state, ok := outbound.NormalizeTaskState(ev.Status.State)
	if !ok || reply.FrameType != outbound.FrameAck || json.Unmarshal(reply.Payload, &ack) != nil ||
		ack.AttemptID != ev.AttemptID || ack.TaskID != ev.TaskID || ack.Status != string(state) {
		return fmt.Errorf("unconfirmed final event")
	}
	return nil
}

func (t *Transport) RequestRoster(ctx context.Context, q outbound.RosterQueryPayload) (outbound.RosterResponsePayload, error) {
	payload, err := json.Marshal(q)
	if err != nil {
		return outbound.RosterResponsePayload{}, t.SafeErr(err)
	}
	reply, err := t.SendAndWait(ctx, outbound.Frame{
		FrameType: outbound.FrameDispatchRoster,
		Payload:   payload,
	})
	if err != nil {
		return outbound.RosterResponsePayload{}, err
	}
	var resp outbound.RosterResponsePayload
	if err := json.Unmarshal(reply.Payload, &resp); err != nil {
		return outbound.RosterResponsePayload{}, t.SafeErr(err)
	}
	return resp, nil
}

func (t *Transport) DelegateTask(ctx context.Context, req outbound.A2ARequestPayload) (json.RawMessage, error) {
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, t.SafeErr(err)
	}
	reply, err := t.SendAndWait(ctx, outbound.Frame{
		FrameType: outbound.FrameA2ARequest,
		Payload:   payload,
	})
	if err != nil {
		return nil, err
	}
	return reply.Payload, nil
}
