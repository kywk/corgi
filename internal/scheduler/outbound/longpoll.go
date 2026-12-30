package outbound

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	r "github.com/redis/go-redis/v9"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/platform/redis"
	"github.com/whippet/corgi/internal/scheduler"
)

// HandlePoll blocks up to PollTimeout (25s) waiting for an outbound frame on the agent's queue.
func (h *Hub) HandlePoll(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		httpkit.WriteProblem(w, httpkit.ProblemDetail{Status: http.StatusMethodNotAllowed})
		return
	}
	agent, err := h.Authenticate(req.Context(), req)
	if err != nil {
		httpkit.WriteProblem(w, httpkit.ProblemDetail{Status: http.StatusUnauthorized, Detail: "invalid or expired agent token"})
		return
	}
	rc := http.NewResponseController(w)
	if err := rc.SetWriteDeadline(time.Now().Add(h.pollTimeout + 5*time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		httpkit.WriteProblem(w, httpkit.ProblemDetail{Status: http.StatusInternalServerError})
		return
	}

	frame, ok, err := h.awaitPollFrame(req.Context(), agent)
	if err != nil {
		if req.Context().Err() != nil {
			return
		}
		httpkit.WriteProblem(w, httpkit.ProblemDetail{Status: http.StatusInternalServerError, Detail: err.Error()})
		return
	}
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if frame.CorrelationID != "" {
		_ = h.publishAck(req.Context(), frame.CorrelationID)
	}
	writeJSON(w, http.StatusOK, frame)
}

func (h *Hub) awaitPollFrame(ctx context.Context, agent scheduler.AgentKey) (Frame, bool, error) {
	session := h.refreshLongPollTTL(ctx, agent)
	if session == "" {
		return Frame{}, false, nil
	}
	queue := h.keys.queue(agent.WorkspaceID, agent.ProjectID, session)
	sub, err := redis.Subscribe(ctx, h.redis, h.keys.wake(agent.WorkspaceID, agent.ProjectID, agent.AgentID))
	if err != nil {
		return Frame{}, false, err
	}
	defer sub.Close()

	if f, ok, err := h.popQueuedFrame(ctx, queue); err != nil || ok {
		return f, ok, err
	}

	waitCtx, cancel := context.WithTimeout(ctx, h.pollTimeout)
	defer cancel()
	stop := context.AfterFunc(waitCtx, func() { _ = sub.Close() })
	defer stop()
	wakeCh := make(chan struct{}, 4)
	go forwardWakes(waitCtx, sub, wakeCh)

	// A lost Pub/Sub wake must not leave a queued request past its ACK deadline.
	recheck := time.NewTicker(max(time.Millisecond, h.ackTimeout/2))
	defer recheck.Stop()
	for {
		select {
		case <-waitCtx.Done():
			return Frame{}, false, ctx.Err()
		case <-wakeCh:
		case <-recheck.C:
		}
		if f, ok, err := h.popQueuedFrame(waitCtx, queue); err != nil || ok {
			return f, ok, err
		}
	}
}

// forwardWakes never blocks: one pending wake is enough to recheck the queue.
func forwardWakes(ctx context.Context, sub *r.PubSub, wake chan<- struct{}) {
	for ctx.Err() == nil {
		if _, err := sub.ReceiveMessage(ctx); err != nil {
			return
		}
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

func (h *Hub) refreshLongPollTTL(ctx context.Context, agent scheduler.AgentKey) string {
	sk := h.keys.session(agent.WorkspaceID, agent.ProjectID, agent.AgentID)
	rk := h.keys.runtime(agent.WorkspaceID, agent.ProjectID, agent.AgentID)
	val, err := h.redis.Get(ctx, sk).Result()
	if err == nil && matchesSession(agent, "lp:"+agent.AgentID, val) {
		_ = h.redis.Expire(ctx, sk, h.sessionTTL).Err()
		_ = h.redis.Expire(ctx, rk, h.sessionTTL).Err()
		return val
	}
	return ""
}

func (h *Hub) popQueuedFrame(ctx context.Context, queue string) (Frame, bool, error) {
	raw, err := h.redis.LPop(ctx, queue).Result()
	if errors.Is(err, r.Nil) || raw == "" {
		return Frame{}, false, nil
	}
	if err != nil {
		return Frame{}, false, err
	}
	var f Frame
	if err := json.Unmarshal([]byte(raw), &f); err != nil {
		return Frame{}, false, err
	}
	return f, true, nil
}

// HandleSend accepts register, heartbeat, a2a.event, a2a.response, and dispatch.roster frames over HTTP.
func (h *Hub) HandleSend(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		httpkit.WriteProblem(w, httpkit.ProblemDetail{Status: http.StatusMethodNotAllowed})
		return
	}
	agent, err := h.Authenticate(req.Context(), req)
	if err != nil {
		httpkit.WriteProblem(w, httpkit.ProblemDetail{Status: http.StatusUnauthorized, Detail: "invalid or expired agent token"})
		return
	}
	req.Body = http.MaxBytesReader(w, req.Body, wsReadLimit)
	var frame Frame
	if err := json.NewDecoder(req.Body).Decode(&frame); err != nil || !isAllowedInboundFrame(frame.FrameType) {
		httpkit.WriteProblem(w, httpkit.ProblemDetail{Status: http.StatusBadRequest, Detail: "invalid outbound frame"})
		return
	}
	reply := h.ProcessFrame(req.Context(), agent, "lp:"+agent.AgentID, frame)
	if reply.FrameType == FrameError {
		var ep ErrorPayload
		_ = json.Unmarshal(reply.Payload, &ep)
		status := http.StatusBadRequest
		if ep.Code == "forbidden" {
			status = http.StatusForbidden
		}
		httpkit.WriteProblem(w, httpkit.ProblemDetail{Status: status, Title: ep.Code, Detail: ep.Message})
		return
	}
	writeJSON(w, http.StatusAccepted, reply)
}

func isAllowedInboundFrame(ft string) bool {
	switch ft {
	case FrameClaim, FrameStop, FrameRegister, FrameHeartbeat, FrameA2AEvent, FrameA2AResponse, FrameDispatchRoster, FrameA2ARequest, FrameAck:
		return true
	default:
		return false
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
