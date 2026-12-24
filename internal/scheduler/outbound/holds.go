package outbound

import (
	"context"
	"encoding/json"

	"github.com/whippet/corgi/internal/platform/redis"
	"github.com/whippet/corgi/internal/scheduler"
)

// Holds outlive the session and lease. A cancel transfers ownership from the
// expiring attempt key to the hold, fencing late events and ordinary cleanup.
func (k keyspace) holds(a scheduler.AgentKey) string {
	return k.Of("outbound:holds:" + a.WorkspaceID + ":" + a.ProjectID + ":" + a.AgentID)
}

type ExecutionRef struct {
	ProjectID string `json:"projectId"`
	TaskID    string `json:"taskId"`
	AttemptID string `json:"attemptId"`
}

var holdScript = redis.NewScript(`
-- execution hold
if redis.call('GET',KEYS[1]) ~= ARGV[1] then return 0 end
if ARGV[3] == 'cancel' then
 redis.call('DEL',KEYS[1],KEYS[4])
else
 if redis.call('GET',KEYS[5]) ~= ARGV[5] then return 0 end
end
redis.call('HSET',KEYS[2],ARGV[2],ARGV[4])
local raw = redis.call('GET',KEYS[3])
if raw then
 local rt = cjson.decode(raw)
 local limit = math.max(0,rt.maxSlots-redis.call('HLEN',KEYS[2]))
 if rt.availableSlots > limit then
  rt.availableSlots = limit
  redis.call('SET',KEYS[3],cjson.encode(rt),'KEEPTTL')
 end
end
return 1`)

func (h *Hub) hold(ctx context.Context, a scheduler.AgentKey, m attemptMeta, op string) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	value := ""
	if op == "cancel" {
		ref, _ := json.Marshal(ExecutionRef{m.ProjectID, m.TaskID, m.AttemptID})
		value = string(ref)
	}
	keys := []string{h.keys.attempt(m.AttemptID), h.keys.holds(a), h.keys.runtime(a.WorkspaceID, a.ProjectID, a.AgentID), h.keys.artifacts(m.AttemptID), h.keys.session(a.WorkspaceID, a.ProjectID, a.AgentID)}
	n, err := redis.EvalScript(ctx, h.redis, holdScript, keys, string(raw), m.AttemptID, op, value, m.Session).Int()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrUnavailable
	}
	return nil
}

// Only a matching cancellation can restore one slot, including on reconnect.
// Replays after an ACK loss are no-ops even if another task now owns the slot.
var stoppedScript = redis.NewScript(`
-- confirmed release
if redis.call('HGET',KEYS[1],ARGV[1]) ~= ARGV[2] then return 0 end
redis.call('HDEL',KEYS[1],ARGV[1])
local raw = redis.call('GET',KEYS[2])
if raw then
 local rt = cjson.decode(raw)
 local limit = math.max(0,rt.maxSlots-redis.call('HLEN',KEYS[1]))
 rt.availableSlots = math.min(limit,rt.availableSlots+1)
 redis.call('SET',KEYS[2],cjson.encode(rt),'KEEPTTL')
end
return 1`)

func (h *Hub) releaseStopped(ctx context.Context, a scheduler.AgentKey, r stopReport) error {
	raw, _ := json.Marshal(ExecutionRef{r.ProjectID, r.TaskID, r.AttemptID})
	keys := []string{h.keys.holds(a), h.keys.runtime(a.WorkspaceID, a.ProjectID, a.AgentID)}
	return redis.EvalScript(ctx, h.redis, stoppedScript, keys, r.AttemptID, string(raw)).Err()
}
