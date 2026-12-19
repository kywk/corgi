package redis

import (
	"context"
	"crypto/rand"
	"errors"
	jitter "math/rand/v2"
	"time"

	r "github.com/redis/go-redis/v9"
)

// New selects Sentinel with MasterName, Cluster with multiple seeds or
// IsClusterMode, and standalone otherwise. The caller owns the client.
func New(opts r.UniversalOptions) r.UniversalClient {
	opts.ContextTimeoutEnabled = true
	return r.NewUniversalClient(&opts)
}

// Use the server clock and a unique member even for simultaneous requests.
var slidingWindow = r.NewScript(`
local t = redis.call('TIME')
local now = t[1]*1000000 + t[2]
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', now-tonumber(ARGV[1]))
if redis.call('ZCARD', KEYS[1]) >= tonumber(ARGV[2]) then return 0 end
redis.call('ZADD', KEYS[1], now, ARGV[3])
redis.call('PEXPIRE', KEYS[1], math.ceil(tonumber(ARGV[1])/1000))
return 1`)

func Allow(ctx context.Context, client r.UniversalClient, key string, limit int, window time.Duration) (bool, error) {
	if key == "" || limit <= 0 || window < time.Microsecond {
		return false, errors.New("invalid rate limit")
	}
	n, err := slidingWindow.Run(ctx, client, []string{"rate:" + key}, window.Microseconds(), limit, rand.Text()).Int()
	return n == 1, err
}

type Sessions struct{ Client r.UniversalClient }

// Register also refreshes the heartbeat for a live session.
func (s Sessions) Register(ctx context.Context, id, owner string, ttl time.Duration) error {
	if id == "" || owner == "" || ttl < time.Millisecond {
		return errors.New("invalid session registration")
	}
	return s.Client.Set(ctx, "session:"+id, owner, ttl).Err()
}

// Owner returns redis.Nil for missing or expired sessions.
func (s Sessions) Owner(ctx context.Context, id string) (string, error) {
	return s.Client.Get(ctx, "session:"+id).Result()
}

func (s Sessions) Wake(ctx context.Context, owner, id string) error {
	return s.Client.Publish(ctx, "wake:"+owner, id).Err()
}

// Subscribe waits for acknowledgement. Call Close on the returned subscription.
func (s Sessions) Subscribe(ctx context.Context, owner string) (*r.PubSub, error) {
	sub := s.Client.Subscribe(ctx, "wake:"+owner)
	if _, err := sub.Receive(ctx); err != nil {
		sub.Close()
		return nil, err
	}
	return sub, nil
}

// Listen delivers best-effort wakeups until cancellation. Report disconnects
// so callers can reconcile missed notifications against durable state.
func (s Sessions) Listen(ctx context.Context, owner string, handle func(string), report func(error)) error {
	for ctx.Err() == nil {
		sub, err := s.Subscribe(ctx, owner)
		if err == nil {
			stop := context.AfterFunc(ctx, func() { sub.Close() })
			for ctx.Err() == nil {
				var msg *r.Message
				msg, err = sub.ReceiveMessage(ctx)
				if err != nil {
					break
				}
				handle(msg.Payload)
			}
			if stop() {
				sub.Close()
			}
		}
		if ctx.Err() != nil {
			break
		}
		report(err)
		select {
		case <-ctx.Done():
		case <-time.After(250*time.Millisecond + jitter.N(750*time.Millisecond)):
		}
	}
	return ctx.Err()
}
