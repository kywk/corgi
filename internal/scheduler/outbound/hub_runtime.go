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
		st, err := decodeRuntime(c.session, c.runtime)
		if err == nil {
			out[agentIDs[i]] = st
		} else if !errors.Is(err, r.Nil) {
			failed = errors.Join(failed, err)
		}
	}
	return out, failed
}

// decodeRuntime returns redis.Nil for an Agent without a live session.
func decodeRuntime(session, runtime *r.StringCmd) (st RuntimeState, err error) {
	id, err := session.Result()
	if err != nil {
		return st, err
	}
	if id == "" {
		return st, r.Nil
	}
	raw, err := runtime.Bytes()
	if err != nil {
		return st, err
	}
	return st, json.Unmarshal(raw, &st)
}
