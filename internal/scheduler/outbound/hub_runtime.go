package outbound

import (
	"context"
	"encoding/json"
	"errors"

	r "github.com/redis/go-redis/v9"
)

// RuntimeState returns the live Redis runtime state and online status for an Outbound Agent.
func (h *Hub) RuntimeState(ctx context.Context, ws, proj, agentID string) (RuntimeState, bool, error) {
	states, err := h.RuntimeStates(ctx, ws, proj, []string{agentID})
	if err != nil {
		return RuntimeState{}, false, err
	}
	st, online := states[agentID]
	return st, online, nil
}

// RuntimeStates reads many Outbound Agents in one round trip. Offline Agents
// are absent. A failed entry is reported without hiding the readable ones.
func (h *Hub) RuntimeStates(ctx context.Context, ws, proj string, agentIDs []string) (map[string]RuntimeState, error) {
	out := make(map[string]RuntimeState, len(agentIDs))
	if len(agentIDs) == 0 {
		return out, nil
	}
	type pair struct{ session, runtime *r.StringCmd }
	cmds := make([]pair, len(agentIDs))
	// A pipeline, unlike MGET, also works when the keys span cluster slots.
	_, _ = h.redis.Pipelined(ctx, func(p r.Pipeliner) error {
		for i, id := range agentIDs {
			cmds[i] = pair{p.Get(ctx, h.keys.session(ws, proj, id)), p.Get(ctx, h.keys.runtime(ws, proj, id))}
		}
		return nil
	})
	var failed error
	for i, c := range cmds {
		session, err := c.session.Result()
		if errors.Is(err, r.Nil) || err == nil && session == "" {
			continue
		}
		var raw []byte
		if err == nil {
			raw, err = c.runtime.Bytes()
		}
		if errors.Is(err, r.Nil) {
			continue
		}
		var st RuntimeState
		if err == nil {
			err = json.Unmarshal(raw, &st)
		}
		if err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		out[agentIDs[i]] = st
	}
	return out, failed
}
