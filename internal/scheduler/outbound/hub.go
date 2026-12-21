package outbound

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	r "github.com/redis/go-redis/v9"
	"github.com/whippet/corgi/internal/artifact"
	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/platform/redis"
	"github.com/whippet/corgi/internal/scheduler"
)

const (
	defaultSessionTTL        = 30 * time.Second
	defaultHeartbeatInterval = 10 * time.Second
	defaultAttemptLease      = 180 * time.Second
	defaultAckTimeout        = 2 * time.Second
	defaultPollTimeout       = 25 * time.Second
)

type SchedulerEngine interface {
	StartAttempt(ctx context.Context, k scheduler.TaskKey, pubProjectID, agentID string, lease time.Duration) (scheduler.Attempt, error)
	FinishAttempt(ctx context.Context, agent scheduler.AgentKey, id string, version int64, to scheduler.Status, output json.RawMessage) (scheduler.Task, *scheduler.Receipt, error)
	PauseForInput(ctx context.Context, agent scheduler.AgentKey, attemptID string, version int64, parts json.RawMessage) (scheduler.Task, error)
	AuthenticateAgent(ctx context.Context, token string) (scheduler.AgentKey, error)
}

type CatalogUpdater interface {
	UpdateAgentRuntime(ctx context.Context, q catalog.Scope, agentID string, card, runtimeMeta json.RawMessage, seenAt time.Time) error
}

type BillingRecorder interface {
	RecordUsageLedger(ctx context.Context, t billing.Task, agentID, attemptID string, report billing.UsageReport) error
}

type DispatchRosterHandler func(ctx context.Context, agent scheduler.AgentKey, req RosterQueryPayload) (RosterResponsePayload, error)
type ManagerRequestHandler func(ctx context.Context, agent scheduler.AgentKey, correlationID string, req A2ARequestPayload) (json.RawMessage, error)

type HubConfig struct {
	InstanceID        string
	Redis             r.UniversalClient
	Engine            SchedulerEngine
	Catalog           CatalogUpdater
	Billing           BillingRecorder
	Objects           artifact.Objects
	Tasks             TaskStore
	DB                *pgxpool.Pool
	SessionTTL        time.Duration
	HeartbeatInterval time.Duration
	AttemptLease      time.Duration
	AckTimeout        time.Duration
	PollTimeout       time.Duration
	OnDispatchRoster  DispatchRosterHandler
	OnManagerRequest  ManagerRequestHandler
}

type Hub struct {
	instanceID        string
	redis             r.UniversalClient
	engine            SchedulerEngine
	catalog           CatalogUpdater
	billing           BillingRecorder
	objects           artifact.Objects
	tasks             TaskStore
	sessionTTL        time.Duration
	heartbeatInterval time.Duration
	attemptLease      time.Duration
	ackTimeout        time.Duration
	pollTimeout       time.Duration

	OnDispatchRoster DispatchRosterHandler
	OnManagerRequest ManagerRequestHandler

	mu            sync.RWMutex
	localSessions map[string]*localSession
	respWaiters   map[string]chan Frame
}

type outboundMsg struct {
	frame        Frame
	ackAttemptID string
}

type localSession struct {
	id     string
	agent  scheduler.AgentKey
	sendCh chan outboundMsg
}

type cmdEnvelope struct {
	SessionID string `json:"sessionId"`
	Frame     Frame  `json:"frame"`
	AckID     string `json:"ackId,omitempty"`
}

type attemptMeta struct {
	Session              string `json:"session"`
	WorkspaceID          string `json:"workspaceId"`
	ProjectID            string `json:"projectId"`
	PublicationProjectID string `json:"publicationProjectId"`
	TaskID               string `json:"taskId"`
	AttemptID            string `json:"attemptId"`
	AgentID              string `json:"agentId"`
	Version              int64  `json:"version"`
}

var (
	claimSlotScript = redis.NewScript(`
local sess = redis.call('GET', KEYS[1])
if not sess then return nil end
local raw = redis.call('GET', KEYS[2])
if not raw then return nil end
local rt = cjson.decode(raw)
if not rt or not rt['availableSlots'] or tonumber(rt['availableSlots']) <= 0 then
  return nil
end
rt['availableSlots'] = tonumber(rt['availableSlots']) - 1
local ttl = redis.call('PTTL', KEYS[2])
if ttl > 0 then
  redis.call('SET', KEYS[2], cjson.encode(rt), 'PX', ttl)
else
  redis.call('SET', KEYS[2], cjson.encode(rt))
end
return sess`)

	releaseSlotScript = redis.NewScript(`
if KEYS[3] then
  if redis.call('GET', KEYS[3]) ~= ARGV[2] then return 0 end
  redis.call('DEL', KEYS[3], KEYS[4])
end
if redis.call('GET', KEYS[2]) ~= ARGV[1] then return 0 end
local raw = redis.call('GET', KEYS[1])
if not raw then return 0 end
local rt = cjson.decode(raw)
if not rt then return 0 end
local cur = tonumber(rt['availableSlots']) or 0
local maxS = tonumber(rt['maxSlots']) or 1
if cur >= maxS then return cur end
cur = cur + 1
rt['availableSlots'] = cur
local ttl = redis.call('PTTL', KEYS[1])
if ttl > 0 then
  redis.call('SET', KEYS[1], cjson.encode(rt), 'PX', ttl)
else
  redis.call('SET', KEYS[1], cjson.encode(rt))
end
return cur`)

	unregisterSessionScript = redis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then
  return redis.call('DEL', KEYS[1], KEYS[2])
end
return 0`)
)

func NewHub(cfg HubConfig) (*Hub, error) {
	if cfg.Redis == nil || cfg.Engine == nil {
		return nil, errors.New("outbound: redis client and scheduler engine are required")
	}
	tasks := cfg.Tasks
	if tasks == nil && cfg.DB != nil {
		tasks = pgTaskStore{pool: cfg.DB}
	}
	h := &Hub{
		instanceID:        orDefault(cfg.InstanceID, rand.Text()),
		redis:             cfg.Redis,
		engine:            cfg.Engine,
		catalog:           cfg.Catalog,
		billing:           cfg.Billing,
		objects:           cfg.Objects,
		tasks:             tasks,
		sessionTTL:        durOrDefault(cfg.SessionTTL, defaultSessionTTL),
		heartbeatInterval: durOrDefault(cfg.HeartbeatInterval, defaultHeartbeatInterval),
		attemptLease:      durOrDefault(cfg.AttemptLease, defaultAttemptLease),
		ackTimeout:        durOrDefault(cfg.AckTimeout, defaultAckTimeout),
		pollTimeout:       durOrDefault(cfg.PollTimeout, defaultPollTimeout),
		OnDispatchRoster:  cfg.OnDispatchRoster,
		OnManagerRequest:  cfg.OnManagerRequest,
		localSessions:     map[string]*localSession{},
		respWaiters:       map[string]chan Frame{},
	}
	return h, nil
}

func orDefault(v, d string) string {
	if v != "" {
		return v
	}
	return d
}

func durOrDefault(v, d time.Duration) time.Duration {
	if v > 0 {
		return v
	}
	return d
}

func sessionKey(ws, proj, agent string) string {
	return "session:agent:" + ws + ":" + proj + ":" + agent
}
func runtimeKey(ws, proj, agent string) string {
	return "runtime:agent:" + ws + ":" + proj + ":" + agent
}
func cmdChannel(instanceID string) string { return "outbound:cmd:" + instanceID }
func ackChannel(attemptID string) string  { return "outbound:ack:" + attemptID }
func wakeChannel(ws, proj, agent string) string {
	return "outbound:wake:" + ws + ":" + proj + ":" + agent
}
func queueKey(ws, proj, agent string) string {
	return "outbound:queue:" + ws + ":" + proj + ":" + agent
}
func attemptMetaKey(attemptID string) string      { return "outbound:attempt:" + attemptID }
func attemptArtifactsKey(attemptID string) string { return "outbound:artifacts:" + attemptID }
func taskEventsChannel(taskID string) string      { return "task:events:" + taskID }

// Run listens on this instance's Redis command channel and delivers frames to local WS sessions.
func (h *Hub) Run(ctx context.Context) error {
	for ctx.Err() == nil {
		sub, err := redis.Subscribe(ctx, h.redis, cmdChannel(h.instanceID))
		if err == nil {
			h.consumeCommands(ctx, sub)
		}
		if ctx.Err() != nil {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(250 * time.Millisecond):
		}
	}
	return ctx.Err()
}

func (h *Hub) consumeCommands(ctx context.Context, sub *r.PubSub) {
	stop := context.AfterFunc(ctx, func() { _ = sub.Close() })
	defer func() {
		if stop() {
			_ = sub.Close()
		}
	}()
	for ctx.Err() == nil {
		msg, err := sub.ReceiveMessage(ctx)
		if err != nil {
			return
		}
		var env cmdEnvelope
		if json.Unmarshal([]byte(msg.Payload), &env) != nil || env.SessionID == "" {
			continue
		}
		h.deliverLocal(env)
	}
}

func (h *Hub) deliverLocal(env cmdEnvelope) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	sess := h.localSessions[env.SessionID]
	if sess == nil {
		return
	}
	select {
	case sess.sendCh <- outboundMsg{frame: env.Frame, ackAttemptID: env.AckID}:
	default:
	}
}

// Authenticate validates the Bearer agent token on WS or HTTP Long-Poll requests.
func (h *Hub) Authenticate(ctx context.Context, req *http.Request) (scheduler.AgentKey, error) {
	vals := req.Header.Values("Authorization")
	if len(vals) != 1 {
		return scheduler.AgentKey{}, ErrUnauthorized
	}
	scheme, token, ok := strings.Cut(vals[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(token) == "" {
		return scheduler.AgentKey{}, ErrUnauthorized
	}
	agent, err := h.engine.AuthenticateAgent(ctx, strings.TrimSpace(token))
	if err != nil {
		return scheduler.AgentKey{}, ErrUnauthorized
	}
	return agent, nil
}

func (h *Hub) registerLocalSession(id string, agent scheduler.AgentKey) *localSession {
	sess := &localSession{id: id, agent: agent, sendCh: make(chan outboundMsg, 64)}
	h.mu.Lock()
	h.localSessions[id] = sess
	h.mu.Unlock()
	return sess
}

func (h *Hub) removeLocalSession(id string) {
	h.mu.Lock()
	sess, ok := h.localSessions[id]
	if ok {
		delete(h.localSessions, id)
	}
	h.mu.Unlock()
	if ok {
		close(sess.sendCh)
	}
}

// ClaimSlot atomically verifies an active session and decrements availableSlots.
func (h *Hub) ClaimSlot(ctx context.Context, ws, proj, agentID string) (string, error) {
	sess, err := redis.EvalScript(ctx, h.redis, claimSlotScript, []string{sessionKey(ws, proj, agentID), runtimeKey(ws, proj, agentID)}).Text()
	if errors.Is(err, r.Nil) || sess == "" {
		return "", ErrUnavailable
	}
	if err != nil {
		return "", err
	}
	return sess, nil
}

// Consume the exact attempt record once, even if its session has disconnected.
// Only a failed claim before metadata was stored can omit the attempt.
func (h *Hub) releaseSlot(ctx context.Context, agent scheduler.AgentKey, meta attemptMeta) (bool, error) {
	ws, proj, id := agent.WorkspaceID, agent.ProjectID, agent.AgentID
	if meta.Session == "" || ws == "" || proj == "" || id == "" {
		return false, ErrInvalidPayload
	}
	keys := []string{runtimeKey(ws, proj, id), sessionKey(ws, proj, id)}
	args := []any{meta.Session}
	if meta.AttemptID != "" {
		raw, err := json.Marshal(meta)
		if err != nil {
			return false, err
		}
		keys = append(keys, attemptMetaKey(meta.AttemptID), attemptArtifactsKey(meta.AttemptID))
		args = append(args, string(raw))
	}
	n, err := redis.EvalScript(ctx, h.redis, releaseSlotScript, keys, args...).Int()
	return n > 0, err
}

// UnregisterSession atomically deletes session and runtime keys only if value matches sessionVal.
func (h *Hub) UnregisterSession(ctx context.Context, agent scheduler.AgentKey, sessionVal string) error {
	if sessionVal == "" {
		return nil
	}
	return redis.EvalScript(ctx, h.redis, unregisterSessionScript,
		[]string{sessionKey(agent.WorkspaceID, agent.ProjectID, agent.AgentID), runtimeKey(agent.WorkspaceID, agent.ProjectID, agent.AgentID)},
		sessionVal).Err()
}

// RuntimeState returns the live Redis runtime state and online status for an Outbound Agent.
func (h *Hub) RuntimeState(ctx context.Context, ws, proj, agentID string) (RuntimeState, bool, error) {
	sess, err := h.redis.Get(ctx, sessionKey(ws, proj, agentID)).Result()
	if errors.Is(err, r.Nil) || sess == "" {
		return RuntimeState{}, false, nil
	}
	if err != nil {
		return RuntimeState{}, false, err
	}
	raw, err := h.redis.Get(ctx, runtimeKey(ws, proj, agentID)).Bytes()
	if errors.Is(err, r.Nil) {
		return RuntimeState{}, false, nil
	}
	if err != nil {
		return RuntimeState{}, false, err
	}
	var st RuntimeState
	if err := json.Unmarshal(raw, &st); err != nil {
		return RuntimeState{}, false, err
	}
	return st, true, nil
}
