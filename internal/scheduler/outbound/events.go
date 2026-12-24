package outbound

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"strings"
	"time"

	r "github.com/redis/go-redis/v9"
	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/platform/redis"
	"github.com/whippet/corgi/internal/scheduler"
)

func (h *Hub) ProcessFrame(ctx context.Context, agent scheduler.AgentKey, sessionVal string, frame Frame) Frame {
	if frame.FrameType == FrameRegister {
		return h.handleRegister(ctx, agent, sessionVal, frame)
	}
	if frame.FrameType != FrameHeartbeat || sessionVal == "lp:"+agent.AgentID {
		current, err := h.redis.Get(ctx, h.keys.session(agent.WorkspaceID, agent.ProjectID, agent.AgentID)).Result()
		if err != nil || !matchesSession(agent, sessionVal, current) {
			return errorFrame(frame.CorrelationID, "forbidden", "inactive session")
		}
		sessionVal = current
	}
	switch frame.FrameType {
	case FrameClaim:
		return h.handleClaim(ctx, agent, sessionVal, frame)
	case FrameStop:
		return h.handleStop(ctx, agent, frame)
	case FrameHeartbeat:
		return h.handleHeartbeat(ctx, agent, sessionVal, frame)
	case FrameA2AEvent:
		return h.handleA2AEvent(ctx, agent, sessionVal, frame)
	case FrameA2AResponse:
		return h.handleA2AResponse(ctx, agent, sessionVal, frame)
	case FrameDispatchRoster:
		return h.handleDispatchRoster(ctx, agent, frame)
	case FrameA2ARequest:
		return h.handleManagerRequest(ctx, agent, frame)
	case FrameAck:
		if frame.CorrelationID != "" {
			_ = h.publishAck(ctx, frame.CorrelationID)
		}
		return ackFrame(frame.CorrelationID, AckPayload{Status: "ok"})
	default:
		return errorFrame(frame.CorrelationID, "invalid_frame", "unsupported frameType")
	}
}

func matchesSession(agent scheduler.AgentKey, presented, current string) bool {
	if presented == "lp:"+agent.AgentID {
		return strings.HasPrefix(current, presented+":")
	}
	return current != "" && current == presented
}

func (h *Hub) handleRegister(ctx context.Context, agent scheduler.AgentKey, sessionVal string, frame Frame) Frame {
	reg, err := ParseRegisterPayload(frame.Payload, agent.Role)
	if err != nil {
		return errorFrame(frame.CorrelationID, "invalid_register", err.Error())
	}
	now := time.Now().UTC()
	state := RuntimeState{
		AvailableSlots: reg.RuntimeMeta.AvailableSlots,
		MaxSlots:       reg.RuntimeMeta.MaxSlots,
		ModelProfile:   reg.RuntimeMeta.ModelProfile,
		Skills:         reg.RuntimeMeta.Skills,
		Crew:           reg.RuntimeMeta.Crew,
		Role:           reg.RuntimeMeta.Role,
		UpdatedAt:      now,
	}
	// LP clients do not echo a generation. Fence server-side releases and queues
	// without changing the registration ACK or treating LP as proof for renewal.
	owner := sessionVal
	if sessionVal == "lp:"+agent.AgentID {
		owner += ":" + rand.Text()
	}
	pending, err := h.saveSessionAndRuntime(ctx, agent, owner, &state, true)
	if err != nil {
		return errorFrame(frame.CorrelationID, "redis_error", err.Error())
	}
	if h.catalog != nil {
		reg.RuntimeMeta.AvailableSlots = state.AvailableSlots
		metaJSON, _ := json.Marshal(reg.RuntimeMeta)
		scope := catalog.Scope{WorkspaceID: agent.WorkspaceID, ProjectID: agent.ProjectID}
		if err := h.catalog.UpdateAgentRuntime(ctx, scope, agent.AgentID, reg.AgentCard, metaJSON, now); err != nil {
			return errorFrame(frame.CorrelationID, "catalog_error", err.Error())
		}
	}
	if state.AvailableSlots > 0 {
		h.wakeAgentBestEffort(agent)
	}
	_, sessID, _ := strings.Cut(sessionVal, ":")
	return ackFrame(frame.CorrelationID, AckPayload{
		SessionID:           sessID,
		Cancellations:       pending,
		InstanceID:          h.instanceID,
		HeartbeatIntervalMs: h.heartbeatInterval.Milliseconds(),
		Status:              "registered",
	})
}

func (h *Hub) handleHeartbeat(ctx context.Context, agent scheduler.AgentKey, sessionVal string, frame Frame) Frame {
	hb, err := ParseHeartbeatPayload(frame.Payload)
	if err != nil {
		return errorFrame(frame.CorrelationID, "invalid_heartbeat", err.Error())
	}
	state, err := h.mergeRuntimeState(ctx, agent, hb)
	if err != nil {
		return errorFrame(frame.CorrelationID, "invalid_heartbeat", err.Error())
	}
	pending, err := h.saveSessionAndRuntime(ctx, agent, sessionVal, &state, false)
	if err != nil {
		if errors.Is(err, ErrUnauthorized) {
			return errorFrame(frame.CorrelationID, "forbidden", "inactive session")
		}
		return errorFrame(frame.CorrelationID, "redis_error", err.Error())
	}
	if h.catalog != nil {
		metaJSON, _ := json.Marshal(RuntimeMeta{
			Role: state.Role, ModelProfile: state.ModelProfile, Skills: state.Skills,
			MaxSlots: state.MaxSlots, AvailableSlots: state.AvailableSlots, Crew: state.Crew,
		})
		scope := catalog.Scope{WorkspaceID: agent.WorkspaceID, ProjectID: agent.ProjectID}
		if err := h.catalog.UpdateAgentRuntime(ctx, scope, agent.AgentID, nil, metaJSON, state.UpdatedAt); err != nil {
			return errorFrame(frame.CorrelationID, "catalog_error", err.Error())
		}
	}
	if state.AvailableSlots > 0 {
		h.wakeAgentBestEffort(agent)
	}
	return ackFrame(frame.CorrelationID, AckPayload{Status: "ok", Cancellations: pending})
}

func (h *Hub) mergeRuntimeState(ctx context.Context, agent scheduler.AgentKey, hb HeartbeatPayload) (RuntimeState, error) {
	state := RuntimeState{Role: agent.Role, MaxSlots: 1, AvailableSlots: 1, UpdatedAt: time.Now().UTC()}
	raw, err := h.redis.Get(ctx, h.keys.runtime(agent.WorkspaceID, agent.ProjectID, agent.AgentID)).Bytes()
	if err == nil {
		_ = json.Unmarshal(raw, &state)
	} else if !errors.Is(err, r.Nil) {
		return RuntimeState{}, err
	}
	state.UpdatedAt = time.Now().UTC()
	if hb.MaxSlots != nil {
		state.MaxSlots = *hb.MaxSlots
	}
	if hb.AvailableSlots != nil {
		state.AvailableSlots = *hb.AvailableSlots
	}
	if hb.ModelProfile != "" {
		state.ModelProfile = hb.ModelProfile
	}
	if hb.Skills != nil {
		state.Skills = hb.Skills
	}
	if hb.Crew != nil {
		state.Crew = hb.Crew
	}
	if state.MaxSlots < 1 || state.AvailableSlots < 0 || state.AvailableSlots > state.MaxSlots {
		return RuntimeState{}, ErrInvalidPayload
	}
	return state, nil
}

var saveSessionScript = redis.NewScript(`
if ARGV[4] == '0' and redis.call('GET', KEYS[1]) ~= ARGV[1] then return '' end
local rt = cjson.decode(ARGV[2])
local limit = math.max(0,rt.maxSlots-redis.call('HLEN',KEYS[3]))
if rt.availableSlots > limit then
 rt.availableSlots = limit
 ARGV[2] = cjson.encode(rt)
end
redis.call('SET', KEYS[1], ARGV[1], 'PX', ARGV[3])
redis.call('SET', KEYS[2], ARGV[2], 'PX', ARGV[3])
local reply = tostring(rt.availableSlots)
for _,v in ipairs(redis.call('HVALS',KEYS[3])) do
 if v ~= '' then reply = reply .. '\n' .. v end
end
return reply`)

func (h *Hub) saveSessionAndRuntime(ctx context.Context, agent scheduler.AgentKey, sessionVal string, state *RuntimeState, register bool) ([]ExecutionRef, error) {
	raw, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	sk := h.keys.session(agent.WorkspaceID, agent.ProjectID, agent.AgentID)
	rk := h.keys.runtime(agent.WorkspaceID, agent.ProjectID, agent.AgentID)
	saved, err := redis.EvalScript(ctx, h.redis, saveSessionScript, []string{sk, rk, h.keys.holds(agent)}, sessionVal, string(raw), h.sessionTTL.Milliseconds(), register).Text()
	if err != nil {
		return nil, err
	}
	if saved == "" {
		return nil, ErrUnauthorized
	}
	parts := strings.Split(saved, "\n")
	if json.Unmarshal([]byte(parts[0]), &state.AvailableSlots) != nil {
		return nil, ErrInvalidPayload
	}
	var pending []ExecutionRef
	for _, v := range parts[1:] {
		var ref ExecutionRef
		if json.Unmarshal([]byte(v), &ref) != nil {
			return nil, ErrInvalidPayload
		}
		pending = append(pending, ref)
	}
	return pending, nil
}

func (h *Hub) handleA2AResponse(ctx context.Context, agent scheduler.AgentKey, sessionVal string, frame Frame) Frame {
	h.mu.RLock()
	ch := h.respWaiters[frame.CorrelationID]
	h.mu.RUnlock()
	if ch != nil {
		select {
		case ch <- frame:
		default:
		}
		return ackFrame(frame.CorrelationID, AckPayload{Status: "ok"})
	}
	var ev A2AEventPayload
	if len(frame.Payload) > 0 && json.Unmarshal(frame.Payload, &ev) == nil && ev.Status != nil {
		return h.handleA2AEvent(ctx, agent, sessionVal, frame)
	}
	return ackFrame(frame.CorrelationID, AckPayload{Status: "ok"})
}

func (h *Hub) handleDispatchRoster(ctx context.Context, agent scheduler.AgentKey, frame Frame) Frame {
	var q RosterQueryPayload
	if len(frame.Payload) > 0 && json.Unmarshal(frame.Payload, &q) != nil {
		return errorFrame(frame.CorrelationID, "invalid_query", "malformed dispatch.roster payload")
	}
	if h.OnDispatchRoster == nil {
		return errorFrame(frame.CorrelationID, "not_configured", "dispatch roster handler is not configured")
	}
	resp, err := h.OnDispatchRoster(ctx, agent, q)
	if err != nil {
		return errorFrame(frame.CorrelationID, "dispatch_error", err.Error())
	}
	b, _ := json.Marshal(resp)
	return Frame{FrameType: FrameDispatchRoster, CorrelationID: frame.CorrelationID, Payload: b}
}

func (h *Hub) handleManagerRequest(ctx context.Context, agent scheduler.AgentKey, frame Frame) Frame {
	if agent.Role != "manager" {
		return errorFrame(frame.CorrelationID, "forbidden", "manager role required")
	}
	var req A2ARequestPayload
	if len(frame.Payload) == 0 || json.Unmarshal(frame.Payload, &req) != nil {
		return errorFrame(frame.CorrelationID, "invalid_request", "malformed a2a.request payload")
	}
	if h.OnManagerRequest == nil {
		return errorFrame(frame.CorrelationID, "not_configured", "manager request handler is not configured")
	}
	resp, err := h.OnManagerRequest(ctx, agent, frame.CorrelationID, req)
	if err != nil {
		return errorFrame(frame.CorrelationID, "dispatch_error", err.Error())
	}
	return Frame{FrameType: FrameA2AResponse, CorrelationID: frame.CorrelationID, Payload: resp}
}

func (h *Hub) publishAck(ctx context.Context, attemptID string) error {
	if attemptID == "" {
		return nil
	}
	return redis.Publish(ctx, h.redis, h.keys.ack(attemptID), "ok")
}

func (h *Hub) publishTaskEvent(ctx context.Context, ev TaskEvent) error {
	if ev.TaskID == "" {
		return nil
	}
	b, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	return redis.Publish(ctx, h.redis, h.keys.taskEvents(ev.TaskID), string(b))
}

func (h *Hub) wakeAgentBestEffort(agent scheduler.AgentKey) {
	if h.tasks == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		key, ok, err := h.tasks.FindPendingTaskForAgent(ctx, agent)
		if err != nil || !ok {
			return
		}
		_ = h.DispatchTask(ctx, key, agent.ProjectID, agent.AgentID)
	}()
}

func ackFrame(corrID string, p AckPayload) Frame {
	b, _ := json.Marshal(p)
	return Frame{FrameType: FrameAck, CorrelationID: corrID, Payload: b}
}

func errorFrame(corrID, code, msg string) Frame {
	b, _ := json.Marshal(ErrorPayload{Code: code, Message: msg})
	return Frame{FrameType: FrameError, CorrelationID: corrID, Payload: b}
}
