package workermcp

import (
	"context"
	"sync"
	"time"
)

// Lease expiry cancels domain I/O even if a Gateway request is stalled.
type leaseGuard struct {
	ctx    context.Context
	cancel context.CancelFunc
	mu     sync.Mutex
	expiry time.Time
	timer  *time.Timer
}

func newLeaseGuard(ctx context.Context, deadline time.Time) *leaseGuard {
	ctx, cancel := context.WithCancel(ctx)
	g := &leaseGuard{ctx: ctx, cancel: cancel, expiry: deadline}
	g.renew(deadline)
	return g
}

func (g *leaseGuard) renew(deadline time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.liveLocked() || !deadline.After(time.Now()) {
		g.cancel()
		return
	}
	if g.timer != nil {
		g.timer.Stop()
	}
	g.expiry = deadline
	g.timer = time.AfterFunc(time.Until(deadline), func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if !g.expiry.After(time.Now()) {
			g.cancel()
		}
	})
}

func (g *leaseGuard) live() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.liveLocked()
}

func (g *leaseGuard) liveLocked() bool {
	return g.ctx.Err() == nil && g.expiry.After(time.Now())
}

func (g *leaseGuard) stop() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.timer != nil {
		g.timer.Stop()
	}
	g.cancel()
}

func (g *leaseGuard) bind(request context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(request)
	stop := context.AfterFunc(g.ctx, cancel)
	if !g.live() {
		cancel()
	}
	return ctx, func() {
		stop()
		cancel()
	}
}
