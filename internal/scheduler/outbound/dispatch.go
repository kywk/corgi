package outbound

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	r "github.com/redis/go-redis/v9"
	"github.com/whippet/corgi/internal/platform/redis"
	"github.com/whippet/corgi/internal/scheduler"
)

// DispatchTask claims a slot, creates a lease attempt, sends a2a.request, and waits for delivery ack.
func (h *Hub) DispatchTask(ctx context.Context, key scheduler.TaskKey, pubProjectID, agentID string) error {
	if pubProjectID == "" {
		pubProjectID = key.ProjectID
	}
	sessionVal, err := h.ClaimSlot(ctx, key.WorkspaceID, pubProjectID, agentID)
	if err != nil {
		return err
	}
	att, err := h.engine.StartAttempt(ctx, key, pubProjectID, agentID, h.attemptLease)
	if err != nil {
		_ = h.ReleaseSlot(context.WithoutCancel(ctx), key.WorkspaceID, pubProjectID, agentID)
		return err
	}
	h.storeAttemptMeta(ctx, att, pubProjectID)
	op, err := h.resolveRequestOperation(ctx, key, att.AttemptID)
	if err != nil {
		h.recoverFailedDispatch(ctx, att, pubProjectID)
		return err
	}
	frame, err := buildRequestFrame(att, op)
	if err != nil {
		h.recoverFailedDispatch(ctx, att, pubProjectID)
		return err
	}
	if err := h.sendAndAwaitAck(ctx, key.WorkspaceID, pubProjectID, agentID, sessionVal, att.AttemptID, frame); err != nil {
		h.recoverFailedDispatch(ctx, att, pubProjectID)
		return err
	}
	return nil
}

func (h *Hub) resolveRequestOperation(ctx context.Context, key scheduler.TaskKey, attemptID string) (string, error) {
	checker, ok := h.tasks.(ResumeChecker)
	if !ok {
		return "send", nil
	}
	resumed, err := checker.HasPriorInputRequired(ctx, key, attemptID)
	if err != nil {
		return "", err
	}
	if resumed {
		return "input", nil
	}
	return "send", nil
}

func buildRequestFrame(att scheduler.Attempt, operation string) (Frame, error) {
	if operation == "" {
		operation = "send"
	}
	msg := &a2a.Message{
		ID:        att.AttemptID,
		TaskID:    a2a.TaskID(att.TaskID),
		ContextID: att.ContextID,
		Role:      a2a.MessageRoleUser,
		Parts:     a2a.ContentParts{a2a.NewDataPart(att.Input)},
	}
	req := A2ARequestPayload{
		Operation:      operation,
		TaskID:         att.TaskID,
		ContextID:      att.ContextID,
		ParentTaskID:   att.ParentTaskID,
		AttemptID:      att.AttemptID,
		Version:        att.Version,
		Alias:          att.Alias,
		Message:        msg,
		Input:          att.Input,
		LeaseExpiresAt: &att.LeaseExpiresAt,
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return Frame{}, err
	}
	return Frame{FrameType: FrameA2ARequest, CorrelationID: att.AttemptID, Payload: payload}, nil
}

func (h *Hub) sendAndAwaitAck(ctx context.Context, ws, proj, agentID, sessionVal, attemptID string, frame Frame) error {
	ackSub, err := redis.Subscribe(ctx, h.redis, ackChannel(attemptID))
	if err != nil {
		return err
	}
	defer ackSub.Close()

	if err := h.dispatchFrameToSession(ctx, ws, proj, agentID, sessionVal, attemptID, frame); err != nil {
		return err
	}
	waitCtx, cancel := context.WithTimeout(ctx, h.ackTimeout)
	defer cancel()
	stop := context.AfterFunc(waitCtx, func() { _ = ackSub.Close() })
	defer stop()

	_, err = ackSub.ReceiveMessage(waitCtx)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ErrAckTimeout
	}
	return nil
}

func (h *Hub) dispatchFrameToSession(ctx context.Context, ws, proj, agentID, sessionVal, ackID string, frame Frame) error {
	instID, sessID, ok := strings.Cut(sessionVal, ":")
	if !ok || sessID == "" {
		return ErrUnavailable
	}
	if instID == "lp" {
		raw, err := json.Marshal(frame)
		if err != nil {
			return err
		}
		qk := queueKey(ws, proj, agentID)
		if err := h.redis.RPush(ctx, qk, string(raw)).Err(); err != nil {
			return err
		}
		_ = h.redis.Expire(ctx, qk, h.sessionTTL).Err()
		return redis.Publish(ctx, h.redis, wakeChannel(ws, proj, agentID), frame.CorrelationID)
	}
	raw, err := json.Marshal(cmdEnvelope{SessionID: sessID, Frame: frame, AckID: ackID})
	if err != nil {
		return err
	}
	return redis.Publish(ctx, h.redis, cmdChannel(instID), string(raw))
}

func (h *Hub) recoverFailedDispatch(ctx context.Context, att scheduler.Attempt, pubProjectID string) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = h.ReleaseSlot(cleanup, att.WorkspaceID, pubProjectID, att.AgentID)
	_ = h.redis.Del(cleanup, attemptMetaKey(att.AttemptID), attemptArtifactsKey(att.AttemptID)).Err()
	if h.tasks != nil {
		_ = h.tasks.ResetAttemptToSubmitted(cleanup, att)
	}
}

// CancelTask forwards an A2A cancel frame to the currently connected Outbound session.
func (h *Hub) CancelTask(ctx context.Context, key scheduler.TaskKey, pubProjectID, agentID, attemptID string) error {
	if pubProjectID == "" {
		pubProjectID = key.ProjectID
	}
	sessVal, err := h.redis.Get(ctx, sessionKey(key.WorkspaceID, pubProjectID, agentID)).Result()
	if errors.Is(err, r.Nil) || sessVal == "" {
		return ErrUnavailable
	}
	if err != nil {
		return err
	}
	payload, err := json.Marshal(A2ARequestPayload{Operation: "cancel", TaskID: key.TaskID, AttemptID: attemptID})
	if err != nil {
		return err
	}
	corr := attemptID
	if corr == "" {
		corr = key.TaskID
	}
	return h.dispatchFrameToSession(ctx, key.WorkspaceID, pubProjectID, agentID, sessVal, "", Frame{
		FrameType: FrameA2ARequest, CorrelationID: corr, Payload: payload,
	})
}

// WakeOne attempts to dispatch a submitted task to any eligible online Outbound Agent.
func (h *Hub) WakeOne(ctx context.Context, key scheduler.TaskKey) error {
	if h.tasks == nil {
		return nil
	}
	candidates, err := h.tasks.ResolveOutboundCandidates(ctx, key)
	if err != nil {
		return err
	}
	for _, c := range candidates {
		if err := h.DispatchTask(ctx, key, c.PublicationProjectID, c.AgentID); err == nil {
			return nil
		} else if !errors.Is(err, ErrUnavailable) && !errors.Is(err, ErrAckTimeout) {
			return err
		}
	}
	return nil
}

// SubscribeTaskEvents subscribes to real-time task:events:<taskID> Pub/Sub updates.
func (h *Hub) SubscribeTaskEvents(ctx context.Context, taskID string) (<-chan TaskEvent, func(), error) {
	sub, err := redis.Subscribe(ctx, h.redis, taskEventsChannel(taskID))
	if err != nil {
		return nil, nil, err
	}
	ch := make(chan TaskEvent, 64)
	subCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(subCtx, func() { _ = sub.Close() })
	go func() {
		defer close(ch)
		defer func() {
			if stop() {
				_ = sub.Close()
			}
		}()
		for subCtx.Err() == nil {
			msg, err := sub.ReceiveMessage(subCtx)
			if err != nil {
				return
			}
			var ev TaskEvent
			if json.Unmarshal([]byte(msg.Payload), &ev) != nil {
				continue
			}
			select {
			case ch <- ev:
			case <-subCtx.Done():
				return
			}
		}
	}()
	return ch, cancel, nil
}
