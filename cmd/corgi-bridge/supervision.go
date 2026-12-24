package main

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/whippet/corgi/internal/scheduler/outbound"
)

type executionStatus struct {
	outbound.ExecutionRef
	Canceled     bool  `json:"canceled"`
	ReleasedAtMs int64 `json:"releasedAtMs,omitempty"`
}

type exitInput struct {
	outbound.ExecutionRef
	StoppedAtMs int64 `json:"stoppedAtMs"`
}

// Keep the original timestamps through lost ACKs and transport reconnects.
// The supervisor owns the child processes. Bridge never infers exit from EOF.
type stopObservation struct {
	mu       sync.Mutex
	stopped  int64
	released int64
}

func (a activeTask) ref() outbound.ExecutionRef {
	return outbound.ExecutionRef{ProjectID: a.ProjectID, TaskID: a.TaskID, AttemptID: a.AttemptID}
}

func (b *MCPBridge) claim(ctx context.Context, att activeTask) error {
	b.mu.Lock()
	current := b.active[att.TaskID]
	if current.AttemptID != att.AttemptID || current.Canceled || current.Claimed {
		b.mu.Unlock()
		return errors.New("inactive execution")
	}
	current.Claimed = true
	b.active[att.TaskID] = current
	b.mu.Unlock()
	if !b.tr.supervised {
		return nil
	}
	raw, _ := json.Marshal(outbound.Claim{ExecutionRef: att.ref(), Version: att.Version})
	return b.executionAck(ctx, outbound.Frame{FrameType: outbound.FrameClaim, Payload: raw}, outbound.AckPayload{TaskID: att.TaskID, AttemptID: att.AttemptID, Status: "claimed"})
}

func (b *MCPBridge) executionAck(ctx context.Context, f outbound.Frame, want outbound.AckPayload) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	reply, err := b.tr.SendAndWait(ctx, f)
	if err != nil {
		return b.tr.SafeErr(err)
	}
	var ack outbound.AckPayload
	if reply.FrameType != outbound.FrameAck || json.Unmarshal(reply.Payload, &ack) != nil || ack.Status != want.Status || ack.TaskID != want.TaskID || ack.AttemptID != want.AttemptID ||
		ack.StoppedAtMs != want.StoppedAtMs || ack.ReleasedAtMs != want.ReleasedAtMs {
		return errors.New("unconfirmed execution observation")
	}
	return nil
}

func (b *MCPBridge) cancelExecution(req outbound.A2ARequestPayload) {
	b.mu.Lock()
	defer b.mu.Unlock()
	att, ok := b.active[req.TaskID]
	if !ok || req.AttemptID == "" || att.AttemptID != req.AttemptID || att.ProjectID != req.ProjectID || att.Canceled {
		return
	}
	att.Canceled = true
	att.Stop = &stopObservation{}
	b.active[req.TaskID] = att
}

func (b *MCPBridge) execution(ref outbound.ExecutionRef) (activeTask, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	att, ok := b.active[ref.TaskID]
	if !ok || !att.Claimed || ref.AttemptID == "" || att.ref() != ref {
		return activeTask{}, errors.New("unknown execution")
	}
	return att, nil
}

func (b *MCPBridge) checkCancel(_ context.Context, _ *mcp.CallToolRequest, ref outbound.ExecutionRef) (*mcp.CallToolResult, executionStatus, error) {
	att, err := b.execution(ref)
	return nil, executionStatus{ExecutionRef: ref, Canceled: att.Canceled}, err
}

func (b *MCPBridge) reportStopped(ctx context.Context, _ *mcp.CallToolRequest, in exitInput) (*mcp.CallToolResult, executionStatus, error) {
	att, err := b.execution(in.ExecutionRef)
	if err != nil || !att.Canceled || in.StoppedAtMs <= 0 || in.StoppedAtMs > time.Now().UnixMilli() {
		return nil, executionStatus{}, errors.New("matching cancellation and observed exit required")
	}
	obs := att.Stop
	obs.mu.Lock()
	defer obs.mu.Unlock()
	if obs.stopped != 0 && obs.stopped != in.StoppedAtMs {
		return nil, executionStatus{}, errors.New("exit time changed")
	}
	obs.stopped = in.StoppedAtMs
	if obs.released == 0 {
		if err = b.sendStop(ctx, in, 0); err != nil {
			return nil, executionStatus{}, err
		}
		b.tr.ReleaseSlot(att.TaskID)
		obs.released = time.Now().UnixMilli()
	}
	if err = b.sendStop(ctx, in, obs.released); err != nil {
		return nil, executionStatus{}, err
	}
	b.mu.Lock()
	if b.active[att.TaskID].Stop == obs {
		delete(b.active, att.TaskID)
	}
	b.mu.Unlock()
	return nil, executionStatus{ExecutionRef: in.ExecutionRef, Canceled: true, ReleasedAtMs: obs.released}, nil
}

func (b *MCPBridge) sendStop(ctx context.Context, in exitInput, released int64) error {
	raw, _ := json.Marshal(struct {
		exitInput
		Released int64 `json:"releasedAtMs,omitempty"`
	}{in, released})
	f := outbound.Frame{FrameType: outbound.FrameStop, CorrelationID: in.AttemptID, Payload: raw}
	return b.executionAck(ctx, f, outbound.AckPayload{Status: "recorded", TaskID: in.TaskID, AttemptID: in.AttemptID, StoppedAtMs: in.StoppedAtMs, ReleasedAtMs: released})
}
