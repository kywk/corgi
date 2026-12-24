package outbound

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	r "github.com/redis/go-redis/v9"
	"github.com/whippet/corgi/internal/mount"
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
	agent := scheduler.AgentKey{WorkspaceID: key.WorkspaceID, ProjectID: pubProjectID, AgentID: agentID}
	att, err := h.engine.StartAttempt(ctx, key, pubProjectID, agentID, h.attemptLease)
	if err != nil {
		_, _ = h.releaseSlot(context.WithoutCancel(ctx), agent, attemptMeta{Session: sessionVal})
		return err
	}
	if err := h.storeAttemptMeta(ctx, att, pubProjectID, sessionVal); err != nil {
		h.recoverFailedDispatch(ctx, att, agent, attemptMeta{Session: sessionVal})
		return err
	}
	meta := newAttemptMeta(att, pubProjectID, sessionVal)
	if store, ok := h.tasks.(stopRecorder); ok {
		if err := store.recordDispatch(ctx, att); err != nil {
			h.recoverFailedDispatch(ctx, att, agent, meta)
			return err
		}
	}
	op, err := h.resolveRequestOperation(ctx, key, att.AttemptID)
	if err != nil {
		h.recoverFailedDispatch(ctx, att, agent, meta)
		return err
	}
	frame, err := buildRequestFrame(att, op)
	if err != nil {
		h.recoverFailedDispatch(ctx, att, agent, meta)
		return err
	}
	if err := h.sendAndAwaitAck(ctx, key.WorkspaceID, pubProjectID, agentID, sessionVal, att.AttemptID, frame); err != nil {
		h.recoverFailedDispatch(ctx, att, agent, meta)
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
		Metadata:  mount.Attach(nil, att.Mounts),
	}
	req := A2ARequestPayload{
		WorkspaceID:    att.WorkspaceID,
		ProjectID:      att.ProjectID,
		AgentID:        att.AgentID,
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
	ackSub, err := redis.Subscribe(ctx, h.redis, h.keys.ack(attemptID))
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
		qk := h.keys.queue(ws, proj, sessionVal)
		if err := h.redis.RPush(ctx, qk, string(raw)).Err(); err != nil {
			return err
		}
		_ = h.redis.Expire(ctx, qk, h.sessionTTL).Err()
		return redis.Publish(ctx, h.redis, h.keys.wake(ws, proj, agentID), frame.CorrelationID)
	}
	raw, err := json.Marshal(cmdEnvelope{SessionID: sessID, Frame: frame, AckID: ackID})
	if err != nil {
		return err
	}
	return redis.Publish(ctx, h.redis, h.keys.commands(instID), string(raw))
}

func (h *Hub) recoverFailedDispatch(ctx context.Context, att scheduler.Attempt, agent scheduler.AgentKey, meta attemptMeta) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := h.releaseSlot(cleanup, agent, meta); err != nil {
		return
	}
	if h.tasks != nil {
		_ = h.tasks.ResetAttemptToSubmitted(cleanup, att)
	}
}

// ReleaseAttempt returns a slot only for the original task, agent and session.
func (h *Hub) ReleaseAttempt(ctx context.Context, key scheduler.TaskKey, agent scheduler.AgentKey, id string) error {
	meta, err := h.ownedAttempt(ctx, key, agent, id)
	if err != nil {
		return err
	}
	ok, err := h.releaseSlot(ctx, agent, meta)
	if err == nil && !ok {
		return ErrUnavailable
	}
	return err
}

func (h *Hub) ownedAttempt(ctx context.Context, key scheduler.TaskKey, agent scheduler.AgentKey, id string) (attemptMeta, error) {
	meta, err := h.resolveAttemptMeta(ctx, agent, id, A2AEventPayload{})
	if err == nil && (key.WorkspaceID != meta.WorkspaceID || key.ProjectID != meta.ProjectID || key.TaskID != meta.TaskID) {
		return attemptMeta{}, ErrUnauthorized
	}
	return meta, err
}

// CancelTask retains the slot and routes cancellation only to its original owner.
func (h *Hub) CancelTask(ctx context.Context, key scheduler.TaskKey, agent scheduler.AgentKey, attemptID string) error {
	meta, err := h.ownedAttempt(ctx, key, agent, attemptID)
	if err != nil {
		return err
	}
	if err = h.hold(ctx, agent, meta, "cancel"); err != nil {
		return err
	}
	session := meta.Session
	payload, err := json.Marshal(A2ARequestPayload{Operation: "cancel", ProjectID: key.ProjectID, TaskID: key.TaskID, AttemptID: attemptID})
	if err != nil {
		return err
	}
	return h.dispatchFrameToSession(ctx, key.WorkspaceID, agent.ProjectID, agent.AgentID, session, "", Frame{
		FrameType: FrameA2ARequest, CorrelationID: attemptID, Payload: payload,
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
		} else if !errors.Is(err, ErrUnavailable) && !errors.Is(err, ErrAckTimeout) && !errors.Is(err, mount.ErrRevoked) {
			return err
		}
	}
	return nil
}

// SubscribeTaskEvents subscribes to real-time task:events:<taskID> Pub/Sub updates.
func (h *Hub) SubscribeTaskEvents(ctx context.Context, taskID string) (<-chan TaskEvent, func(), error) {
	sub, err := redis.Subscribe(ctx, h.redis, h.keys.taskEvents(taskID))
	if err != nil {
		return nil, nil, err
	}
	ch := make(chan TaskEvent, 64)
	subCtx, cancel := context.WithCancel(ctx)
	go h.forwardTaskEvents(subCtx, taskID, sub, ch)
	return ch, cancel, nil
}

// A task-only event asks consumers to reload the authorized snapshot. Signal
// both edges of a gap so a change during resubscription cannot be missed.
func (h *Hub) forwardTaskEvents(ctx context.Context, taskID string, sub *r.PubSub, ch chan<- TaskEvent) {
	defer close(ch)
	delay := 250 * time.Millisecond
	for {
		if receiveTaskEvents(ctx, sub, ch, taskID) {
			delay = 250 * time.Millisecond
		}
		if ctx.Err() != nil || !sendTaskEvent(ctx, ch, TaskEvent{TaskID: taskID}) {
			return
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
			delay = min(2*delay, 4*time.Second)
			next, err := redis.Subscribe(ctx, h.redis, h.keys.taskEvents(taskID))
			if err != nil {
				continue
			}
			sub = next
			break
		}
		if !sendTaskEvent(ctx, ch, TaskEvent{TaskID: taskID}) {
			_ = sub.Close()
			return
		}
	}
}

func receiveTaskEvents(ctx context.Context, sub *r.PubSub, ch chan<- TaskEvent, taskID string) bool {
	stop := context.AfterFunc(ctx, func() { _ = sub.Close() })
	defer func() {
		if stop() {
			_ = sub.Close()
		}
	}()
	received := false
	for ctx.Err() == nil {
		msg, err := sub.ReceiveMessage(ctx)
		if err != nil {
			break
		}
		var ev TaskEvent
		if json.Unmarshal([]byte(msg.Payload), &ev) != nil || ev.TaskID != taskID {
			continue
		}
		if !sendTaskEvent(ctx, ch, ev) {
			break
		}
		received = true
	}
	return received
}

func sendTaskEvent(ctx context.Context, ch chan<- TaskEvent, ev TaskEvent) bool {
	select {
	case ch <- ev:
		return true
	case <-ctx.Done():
		return false
	}
}
