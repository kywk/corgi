package main

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/runtime"
)

// nodeLink is the one Gateway session of a node, shared by every worker seat
// (Manager mode has many, Worker mode one). It registers once, sends the
// heartbeats with the leases of all seats, and hands each pushed state to the
// seat that holds the lease. Seats keep their own journals and lease state.
type nodeLink struct {
	ctx     context.Context
	cancel  context.CancelFunc
	cfg     config
	gateway gatewayClient
	tuning  sessionTuning
	retry   time.Duration
	members []*bridge
	pools   []wirePool
	offer   *agentresources.Capabilities // what every host group can do

	ready atomic.Bool
	wake  chan struct{} // a seat's journal changed
	reset chan struct{} // an HTTP heartbeat failed
	wg    sync.WaitGroup
}

func newNodeLink(parent context.Context, cfg config, tuning sessionTuning, retry time.Duration, members []*bridge) *nodeLink {
	ctx, cancel := context.WithCancel(parent)
	n := &nodeLink{ctx: ctx, cancel: cancel, cfg: cfg, gateway: newGatewayClient(cfg), tuning: tuning, retry: retry,
		members: members, wake: make(chan struct{}, 1), reset: make(chan struct{}, 1)}
	for i, pool := range cfg.WorkerPools {
		n.pools = append(n.pools, wirePool{PoolID: pool.PoolID, HostType: pool.Host.Type, Model: pool.Model, Capacity: pool.Capacity})
		if i == 0 {
			n.offer = pool.Host.offer
		} else {
			n.offer = commonOffer(n.offer, pool.Host.offer)
		}
	}
	for _, b := range members {
		b.node, b.wake, b.reset = n, n.wake, n.reset
	}
	return n
}

// commonOffer is what two host groups both support; a group without an offer is text only.
func commonOffer(a, b *agentresources.Capabilities) *agentresources.Capabilities {
	if a == nil || b == nil {
		return nil
	}
	return runtime.IntersectResourceCapabilities(a, b)
}

func (n *nodeLink) close() {
	n.cancel()
	n.wg.Wait()
}

func (n *nodeLink) heldLeases() []runtime.Lease {
	var leases []runtime.Lease
	for _, b := range n.members {
		if lease, ok := b.heldLease(); ok {
			leases = append(leases, lease)
		}
	}
	return leases
}

// heartbeat is one HTTP heartbeat carrying every seat's lease.
func (n *nodeLink) heartbeat(ctx context.Context, offer *agentresources.Capabilities) (nodeBeat, fault) {
	return n.gateway.heartbeat(ctx, n.heldLeases(), !n.ready.Load(), offer)
}

func (n *nodeLink) sessionBeat() (sessionBeat, bool) {
	if n.ctx.Err() != nil {
		return sessionBeat{}, false
	}
	return sessionBeat{Draining: !n.ready.Load(), Leases: n.heldLeases()}, true
}

func (n *nodeLink) fatal(code fault) bool {
	return code == unauthenticated || code == invalidState || code == invalidRequest
}

// start registers the node, lets every seat account for its old lease, and only
// then opens the node for work. It returns "" once the session is being kept alive.
func (n *nodeLink) start(ctx context.Context) fault {
	var beat nodeBeat
	for {
		var code fault
		beat, code = n.gateway.register(ctx, n.cfg.Kind, n.cfg.Capabilities, n.pools)
		if code == "" {
			break
		}
		if n.fatal(code) {
			return code
		}
		logf("register_pending: %s", code)
		if !sleep(ctx, n.retry) {
			return ""
		}
	}
	for _, b := range n.members {
		for {
			code := n.join(ctx, b, beat)
			if code == "" {
				break
			}
			if b.stateFailed {
				return "state_unavailable"
			}
			if n.fatal(code) {
				return code
			}
			logf("check_in_pending: %s %s", b.pool+"-"+strconv.Itoa(b.slot), code)
			if !sleep(ctx, n.retry) {
				return ""
			}
		}
	}
	first := n.members[0]
	var negotiated *agentresources.Capabilities
	for {
		first.mu.Lock()
		n.ready.Store(true)
		var code fault
		negotiated, code = first.negotiateResources(ctx, n.offer)
		if code != "" {
			n.ready.Store(false)
		}
		first.mu.Unlock()
		if code == "" {
			break
		}
		if n.fatal(code) {
			return code
		}
		logf("negotiate_pending: %s", code)
		if !sleep(ctx, n.retry) {
			return ""
		}
	}
	first.mu.Lock()
	interval, resourceProtocol, policyProtocol, gatewayCaps := first.interval, first.resourceProtocol, first.policyProtocol, first.gatewayResourceCapabilities
	first.mu.Unlock()
	for _, b := range n.members {
		b.mu.Lock()
		b.interval, b.resourceProtocol, b.policyProtocol, b.gatewayResourceCapabilities = interval, resourceProtocol, policyProtocol, gatewayCaps
		b.resourceOffer, b.resourceCapabilities, b.checkInStarted, b.ready = n.offer, negotiated, true, true
		b.mu.Unlock()
	}
	n.wg.Add(1)
	go n.keepAlive(interval)
	return ""
}

// join settles one seat's previous lease against the registration reply.
func (n *nodeLink) join(ctx context.Context, b *bridge, beat nodeBeat) fault {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stateFailed {
		return reclaimPending
	}
	remote, code := b.checkBeat(beat)
	if code != "" {
		return code
	}
	return b.recover(ctx, remote)
}

func (n *nodeLink) keepAlive(interval time.Duration) {
	defer n.wg.Done()
	ctx, cancel := context.WithCancel(n.ctx)
	defer cancel()
	link := newSessionLink(n.gateway, n.tuning, interval, n.sessionBeat, n.reset)
	ended := make(chan sessionEnd, 1)
	go func() { ended <- link.run(ctx) }()
	stop := func() {
		cancel()
		<-ended
	}
	timer := time.NewTimer(interval)
	defer timer.Stop()
	for {
		select {
		case <-n.ctx.Done():
			stop()
			return
		case how := <-ended:
			switch how {
			case sessionUnsupported:
				logf("sessions_unsupported: using timed heartbeats")
				for _, b := range n.members {
					b.mu.Lock()
					b.noSessions = true
					b.mu.Unlock()
				}
				n.heartbeatLoop(interval)
			case sessionSuperseded:
				for _, b := range n.members {
					b.supersede()
				}
			case sessionRejected:
				logf("%s", unauthenticated)
			}
			return
		case state := <-link.states:
			for _, b := range n.members {
				b.mu.Lock()
				b.applyState(state.nodeBeat)
				b.mu.Unlock()
			}
			if validHeartbeatInterval(state.Interval) {
				interval = time.Duration(state.Interval) * time.Second
			}
			if state.WorkAvailable {
				for _, b := range n.members {
					poke(b.hint)
				}
			}
			// The session is alive: step in only if it stays silent for half a lease.
			timer.Reset(max(2*interval, time.Duration(min(state.LeaseTTL, 3600))*time.Second/2))
		case <-n.wake:
			link.signal()
		case <-timer.C:
			n.pulse()
			timer.Reset(interval)
		}
	}
}

func (n *nodeLink) heartbeatLoop(interval time.Duration) {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	for {
		select {
		case <-n.ctx.Done():
			return
		case <-timer.C:
		}
		n.pulse()
		timer.Reset(interval)
	}
}

// pulse is one HTTP heartbeat whose reply every seat acts on.
func (n *nodeLink) pulse() {
	beat, code := n.heartbeat(n.ctx, nil)
	if code == gatewayUnavailable {
		poke(n.reset)
	}
	if code != "" {
		return
	}
	for _, b := range n.members {
		b.mu.Lock()
		if b.expire() == "" && b.applyBeat(beat) == "" && b.resourceFailure != "" {
			_ = b.rejectResources(b.ctx)
		}
		b.mu.Unlock()
	}
}
