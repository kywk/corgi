package redis

import (
	"context"
	"time"

	r "github.com/redis/go-redis/v9"
)

// Attempts counts attempts in fixed windows that all instances share.
type Attempts struct {
	Client r.UniversalClient
	Keys   Keys
	Window time.Duration
}

// Taken describes a reserved attempt.
type Taken struct {
	// Wait is positive when the limit was reached before this attempt.
	Wait time.Duration
	// First marks the first attempt beyond the limit in this window.
	First bool
}

// Take reserves an attempt before its outcome is known, so parallel attempts
// cannot exceed the limit together.
func (a Attempts) Take(ctx context.Context, name string, limit int) (Taken, error) {
	key := a.Keys.Of("attempts:" + name)
	var count *r.IntCmd
	var left *r.DurationCmd
	_, err := a.Client.Pipelined(ctx, func(p r.Pipeliner) error {
		p.SetNX(ctx, key, 0, a.Window)
		count, left = p.Incr(ctx, key), p.PTTL(ctx, key)
		return nil
	})
	if err != nil {
		return Taken{}, err
	}
	wait := left.Val()
	if wait <= 0 { // The key expired between the commands and came back without a limit.
		wait = a.Window
		if err = a.Client.Expire(ctx, key, a.Window).Err(); err != nil {
			return Taken{}, err
		}
	}
	if count.Val() <= int64(limit) {
		return Taken{}, nil
	}
	return Taken{Wait: wait, First: count.Val() == int64(limit)+1}, nil
}

// Refund returns an attempt that should not count.
func (a Attempts) Refund(ctx context.Context, name string) error {
	return a.Client.Decr(ctx, a.Keys.Of("attempts:"+name)).Err()
}

// Reset forgets the attempts of a name.
func (a Attempts) Reset(ctx context.Context, name string) error {
	return a.Client.Del(ctx, a.Keys.Of("attempts:"+name)).Err()
}
