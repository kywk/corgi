package redis

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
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
	n, err := slidingWindow.Run(ctx, client, []string{key}, window.Microseconds(), limit, rand.Text()).Int()
	return n == 1, err
}

// NewScript compiles a Redis Lua script for reuse with EvalScript.
func NewScript(src string) *r.Script {
	return r.NewScript(src)
}

// EvalScript executes a Lua script against client using KEYS and ARGV.
func EvalScript(ctx context.Context, client r.UniversalClient, script *r.Script, keys []string, args ...any) *r.Cmd {
	if client == nil || script == nil {
		cmd := r.NewCmd(ctx)
		cmd.SetErr(errors.New("invalid redis client or script"))
		return cmd
	}
	return script.Run(ctx, client, keys, args...)
}

// Publish sends a payload to a Redis Pub/Sub channel.
func Publish(ctx context.Context, client r.UniversalClient, channel string, payload any) error {
	if client == nil || channel == "" {
		return errors.New("invalid redis publish target")
	}
	return client.Publish(ctx, channel, payload).Err()
}

// Subscribe waits for subscription acknowledgement. Call Close on the returned PubSub.
func Subscribe(ctx context.Context, client r.UniversalClient, channels ...string) (*r.PubSub, error) {
	if client == nil || len(channels) == 0 {
		return nil, errors.New("invalid redis subscription")
	}
	sub := client.Subscribe(ctx, channels...)
	if _, err := sub.Receive(ctx); err != nil {
		sub.Close()
		return nil, err
	}
	return sub, nil
}

// Keys names everything Corgi stores or publishes. The prefix separates
// deployments that share one Redis. It is also the hash tag, because scripts
// that touch several keys must stay on one Cluster slot.
type Keys struct{ Prefix string }

func (k Keys) Of(name string) string { return "{" + cmp.Or(k.Prefix, "corgi") + "}:" + name }
