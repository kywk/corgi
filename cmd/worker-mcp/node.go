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
	pools   []runtime.WorkerPool
	offer   *agentresources.Capabilities // what every host group can do

	ready atomic.Bool
	wake  chan struct{} // a seat's journal changed
	link  *sessionLink
	wg    sync.WaitGroup
}

func newNodeLink(parent context.Context, cfg config, tuning sessionTuning, retry time.Duration, members []*bridge) *nodeLink {
	ctx, cancel := context.WithCancel(parent)
	n := &nodeLink{ctx: ctx, cancel: cancel, cfg: cfg, gateway: newGatewayClient(cfg), tuning: tuning, retry: retry,
		members: members, wake: make(chan struct{}, 1)}
	for i, pool := range cfg.WorkerPools {
		n.pools = append(n.pools, pool.declaration())
		if i == 0 {
			n.offer = pool.Host.offer
		} else {
			n.offer = commonOffer(n.offer, pool.Host.offer)
		}
	}
	for _, b := range members {
		b.node, b.wake = n, n.wake
	}
	return n
}

func (p poolConfig) declaration() runtime.WorkerPool {
	return runtime.WorkerPool{PoolID: p.PoolID, HostType: p.Host.Type, ProviderID: p.ProviderID, Model: p.Model, Capacity: p.Capacity}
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

// syncHeartbeat sends one synchronous heartbeat over the shared node session.
func (n *nodeLink) syncHeartbeat(ctx context.Context) (nodeBeat, fault) {
	state, code := n.link.sync(ctx)
	if code == "" && state.WorkAvailable {
		for _, b := range n.members {
			poke(b.hint)
		}
	}
	return state.nodeBeat, code
}

func (n *nodeLink) sessionBeat() (sessionBeat, bool) {
	if n.ctx.Err() != nil {
		return sessionBeat{}, false
	}
	return sessionBeat{Draining: !n.ready.Load(), Leases: n.heldLeases()}, true
}

func (n *nodeLink) fatal(code fault) bool {
	return code == unauthenticated || code == invalidState || code == invalidRequest ||
		code == sessionSuperseded || code == "state_unavailable"
}

// start registers the node and keeps it draining while each seat reconciles its journal.
func (n *nodeLink) start(ctx context.Context) fault {
	offer := n.cfg.resourceOffer(ctx, n.offer)
	var beat nodeBeat
	for {
		var code fault
		beat, code = n.gateway.register(ctx, n.cfg.Kind, n.cfg.Capabilities, n.pools, offer)
		if code == "" && validHeartbeatInterval(beat.Interval) {
			break
		}
		if code == "" {
			code = gatewayUnavailable
		}
		if n.fatal(code) {
			return code
		}
		logf("register_pending: %s", code)
		if !sleep(ctx, n.retry) {
			return ""
		}
	}
	n.link = newSessionLink(n.gateway, n.tuning, time.Duration(beat.Interval)*time.Second, n.sessionBeat)
	n.wg.Add(1)
	go n.link.run(n.ctx)
	go n.keepAlive()

	for _, b := range n.members {
		for code := n.join(ctx, b, beat); code != ""; {
			if n.fatal(code) {
				return code
			}
			logf("check_in_pending: %s %s", b.pool+"-"+strconv.Itoa(b.slot), code)
			if !sleep(ctx, n.retry) {
				return ""
			}
			beat, code = n.syncHeartbeat(ctx)
			if code == "" {
				code = n.join(ctx, b, beat)
			}
		}
	}
	first := n.members[0]
	for {
		n.ready.Store(true)
		var code fault
		beat, code = n.syncHeartbeat(ctx)
		if code == "" {
			first.mu.Lock()
			_, code = first.checkBeat(beat)
			first.mu.Unlock()
		}
		if code == "" {
			break
		}
		n.ready.Store(false)
		n.link.signal()
		if n.fatal(code) {
			return code
		}
		logf("check_in_pending: %s", code)
		if !sleep(ctx, n.retry) {
			return ""
		}
	}
	negotiated := runtime.IntersectResourceCapabilities(offer, beat.Agent.AgentResourceCapabilities)
	for _, b := range n.members {
		b.mu.Lock()
		b.gatewayResourceCapabilities = beat.Agent.AgentResourceCapabilities
		b.resourceOffer, b.resourceCapabilities, b.checkInStarted = n.offer, negotiated, true
		b.ready.Store(true)
		b.mu.Unlock()
	}
	return ""
}

// join settles one seat's previous lease against the registration reply.
func (n *nodeLink) join(ctx context.Context, b *bridge, beat nodeBeat) fault {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stateFailed {
		return "state_unavailable"
	}
	remote, code := b.checkBeat(beat)
	if code != "" {
		return code
	}
	code = b.recover(ctx, remote)
	if b.stateFailed {
		return "state_unavailable"
	}
	return code
}

func (n *nodeLink) keepAlive() {
	defer n.wg.Done()
	for {
		select {
		case <-n.ctx.Done():
			<-n.link.done
			return
		case <-n.link.done:
			for _, b := range n.members {
				b.failSession(n.link.end)
			}
			return
		case state := <-n.link.states:
			for _, b := range n.members {
				b.mu.Lock()
				if b.ready.Load() && !b.done() {
					b.applyState(state)
				}
				b.mu.Unlock()
			}
			if state.WorkAvailable {
				for _, b := range n.members {
					poke(b.hint)
				}
			}
		case <-n.wake:
			n.link.signal()
		}
	}
}
