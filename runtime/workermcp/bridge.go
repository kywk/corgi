package workermcp

import (
	"context"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/runtime"
)

type bridge struct {
	ctx     context.Context
	cancel  context.CancelFunc
	cfg     config
	gateway gatewayClient
	store   *journalStore

	mu                          sync.Mutex // serializes Gateway control and changes to the journal
	heartbeats                  sync.WaitGroup
	state                       journal
	stateFailed                 bool
	checkInStarted              bool
	ready                       atomic.Bool
	interval                    time.Duration
	remoteRunning               bool
	guard                       *leaseGuard
	assignment                  *assignment
	tools                       *boundTools
	preparing                   bool
	storing                     bool
	activeCalls                 map[string]bool
	gatewayResourceCapabilities *agentresources.Capabilities
	resourceOffer               *agentresources.Capabilities
	resourceCapabilities        *agentresources.Capabilities
	resourceReceipt             *agentresources.LoadReceipt
	resourceFailure             string
	resourceReportAttempts      int
	packageEntrypoints          []packageEntrypoint
	sessionFailure              fault

	// serve mode: the bridge outlives one attempt and the daemon owns the host.
	softStop   string        // a daemon-side stop (runtime limit) the host must observe as cancelling
	lostSignal chan struct{} // closed when the Gateway terminates the session
	hint       chan struct{} // the Gateway reported claimable work

	tuning sessionTuning
	wake   chan struct{} // the journal changed

	// Standalone stdio mode owns its session; serve/Manager mode shares node.
	link *sessionLink

	// Manager and serve mode: the seat this bridge works for, and the node
	// session shared by every seat. Without node the bridge owns its session.
	node         *nodeLink
	pool         string
	slot         int
	heldMu       sync.Mutex
	held         *heldLease
	providerWake chan<- struct{}
}

// heldLease is what the node session reports for one seat. It is readable
// without the bridge lock, so the shared heartbeat never waits on a seat.
type heldLease struct {
	lease runtime.Lease
	guard *leaseGuard
}

// publishHeld refreshes the seat's lease view. The caller holds b.mu.
func (b *bridge) publishHeld() {
	b.heldMu.Lock()
	wasBusy := b.held != nil
	b.held = nil
	if b.guard != nil && b.state.Lease != nil {
		b.held = &heldLease{lease: b.state.Lease.Lease, guard: b.guard}
	}
	changed := wasBusy != (b.held != nil)
	b.heldMu.Unlock()
	if changed {
		poke(b.providerWake)
	}
}

func (b *bridge) heldLease() (runtime.Lease, bool) {
	b.heldMu.Lock()
	held := b.held
	b.heldMu.Unlock()
	if held == nil || !held.guard.live() {
		return runtime.Lease{}, false
	}
	return held.lease, true
}

// sendHeartbeat sends one synchronous heartbeat over the existing session and waits for its confirmation.
func (b *bridge) sendHeartbeat(ctx context.Context) (nodeBeat, fault) {
	if b.node != nil {
		return b.node.syncHeartbeat(ctx)
	}
	if b.link == nil {
		return nodeBeat{}, invalidState
	}
	state, code := b.link.sync(ctx)
	if code == "" && state.WorkAvailable {
		poke(b.hint)
	}
	return state.nodeBeat, code
}

func newBridge(parent context.Context, cfg config, store *journalStore, state journal) *bridge {
	ctx, cancel := context.WithCancel(parent)
	return &bridge{ctx: ctx, cancel: cancel, cfg: cfg, gateway: newGatewayClient(cfg), store: store,
		state: state, activeCalls: make(map[string]bool), wake: make(chan struct{}, 1),
		lostSignal: make(chan struct{}), hint: make(chan struct{}, 1)}
}

// rearm clears everything that belongs to one attempt so the node can claim
// again. Registration, readiness and the node session stay as they are.
func (b *bridge) rearm() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.guard != nil {
		b.guard.stop()
		b.guard = nil
	}
	if b.tools != nil && b.tools.mcp != nil {
		b.tools.mcp.Close()
	}
	b.state = journal{Scope: b.state.Scope}
	b.publishHeld()
	b.assignment, b.tools, b.packageEntrypoints = nil, nil, nil
	b.preparing, b.storing, b.remoteRunning = false, false, false
	b.activeCalls = make(map[string]bool)
	b.resourceReceipt, b.resourceFailure, b.resourceReportAttempts = nil, "", 0
	b.softStop = ""
}

func (b *bridge) close() {
	b.cancel()
	b.heartbeats.Wait()
	if b.guard != nil {
		b.guard.stop()
	}
	if b.tools != nil && b.tools.mcp != nil {
		b.tools.mcp.Close()
	}
}

func (b *bridge) save() fault {
	if b.stateFailed {
		return reclaimPending
	}
	if b.store.write(b.state) {
		poke(b.wake)
		return ""
	}
	b.stateFailed = true
	poke(b.wake)
	if b.guard != nil {
		b.guard.stop()
	}
	return reclaimPending
}

func (b *bridge) startSession() {
	sctx, cancel := context.WithCancel(b.ctx)
	link := newSessionLink(b.gateway, b.tuning, b.interval, b.sessionBeat)
	b.link = link
	b.heartbeats.Add(1)
	go link.run(sctx)
	go func() {
		defer b.heartbeats.Done()
		b.keepAlive(sctx, link)
		cancel()
		<-link.done
	}()
}

func (b *bridge) checkIn(ctx context.Context, offer *agentresources.Capabilities) (any, fault) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stateFailed || b.storing {
		return nil, reclaimPending
	}
	if b.sessionFailure != "" || b.checkInStarted && !sameResourceOffer(b.resourceOffer, offer) {
		return nil, invalidState
	}
	if b.ready.Load() {
		return b.readiness(), ""
	}
	b.checkInStarted, b.resourceOffer = true, offer
	var beat nodeBeat
	var code fault
	if b.link == nil {
		// Register draining so the first check-in can reconcile the journal safely.
		b.resourceCapabilities = b.cfg.resourceOffer(ctx, offer)

		if len(b.cfg.WorkerPools) == 1 {
			b.pool = b.cfg.WorkerPools[0].PoolID
		}
		beat, code = b.gateway.register(ctx, b.cfg, b.resourceCapabilities)
	} else {
		beat, code = b.sendHeartbeat(ctx)
	}
	if code != "" {
		return nil, code
	}
	remote, code := b.checkBeat(beat)
	if code != "" {
		return nil, code
	}
	if b.link == nil {
		b.startSession()
	}
	if code := b.recover(ctx, remote); code != "" {
		return nil, code
	}
	b.ready.Store(true)
	if code := b.pulse(ctx); code != "" {
		b.ready.Store(false)
		b.link.signal()
		return nil, code
	}
	b.resourceCapabilities = b.effectiveResources()
	return b.readiness(), ""
}

func (b *bridge) readiness() any {
	var capabilities *agentresources.Capabilities
	if b.resourceCapabilities != nil {
		public := *b.resourceCapabilities
		public.ReadyPackages = nil
		capabilities = &public
	}
	return struct {
		Status                    string                       `json:"status"`
		NodeID                    string                       `json:"node_id"`
		ContractVersion           int                          `json:"contract_version"`
		AgentResourceCapabilities *agentresources.Capabilities `json:"agent_resource_capabilities,omitempty"`
	}{"ready", b.cfg.NodeID, 1, capabilities}
}

func (b *bridge) done() bool {
	return b.state.Empty || b.state.Finish != nil && b.state.Finish.Confirmed
}

// keepAlive applies session snapshots and forwards journal changes to the transport.
func (b *bridge) keepAlive(ctx context.Context, link *sessionLink) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-link.done:
			b.failSession(link.end)
			return
		case state := <-link.states:
			b.mu.Lock()
			if b.ready.Load() && !b.done() {
				b.applyState(state)
			}
			b.mu.Unlock()
			if state.WorkAvailable {
				poke(b.hint)
			}
		case <-b.wake:
			b.mu.Lock()
			finished := b.stateFailed || b.ready.Load() && b.done()
			b.mu.Unlock()
			if finished {
				return
			}
			link.signal()
		}
	}
}

// tick is one synchronous session heartbeat.
func (b *bridge) tick() {
	if code := b.pulse(b.ctx); code == "" && b.resourceFailure != "" {
		_ = b.rejectResources(b.ctx)
	}
}

func (b *bridge) sessionBeat() (sessionBeat, bool) {
	if b.ctx.Err() != nil {
		return sessionBeat{}, false
	}
	var leases []runtime.Lease
	if lease, ok := b.heldLease(); ok {
		leases = []runtime.Lease{lease}
	}
	return sessionBeat{Draining: !b.ready.Load(), Leases: leases}, true
}

// applyState acts on a pushed snapshot. A snapshot can be older than the local
// journal, so only a renewal or a cancellation of the held lease is taken as is.
// Any other difference is confirmed by a session heartbeat first.
func (b *bridge) applyState(state sessionState) {
	if b.expire() != "" || b.state.Lease == nil {
		return
	}
	if b.resourceFailure != "" && !state.syncReply {
		b.tick()
		return
	}
	beat := state.nodeBeat
	var remote *assignment
	if b.node != nil {
		if own := b.ownRemote(beat.Assignments); own != nil && b.matchesLease(*own) && validReceiptLease(*own) {
			remote = own
		}
	} else if len(beat.Assignments) == 1 && b.matchesLease(beat.Assignments[0]) && validReceiptLease(beat.Assignments[0]) {
		remote = &beat.Assignments[0]
	}
	switch {
	case remote != nil && remote.CancelRequested: // a cancellation is never taken back
		_ = b.observe(remote)
	case b.state.StopReason != "":
		return
	case remote == nil || beat.Agent.NodeID != b.cfg.NodeID || beat.Agent.ModelRoute != "external" ||
		!reflect.DeepEqual(beat.Agent.AgentResourceCapabilities, b.gatewayResourceCapabilities):
		if !state.syncReply {
			b.tick()
		}
	case remote.ExpiresAt.After(b.state.Lease.ExpiresAt):
		_ = b.observe(remote)
	}
}

func (b *bridge) failSession(code fault) {
	if code == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sessionFailure == "" {
		b.sessionFailure = code
		close(b.lostSignal)
	}
	if b.state.Lease != nil && !b.done() {
		_ = b.stopWork("stale_lease")
	}
}

func poke(ch chan<- struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (b *bridge) checkBeat(beat nodeBeat) (*assignment, fault) {
	if beat.Agent.NodeID != b.cfg.NodeID || beat.Agent.Kind != b.cfg.Kind ||
		beat.Agent.Mode != "self_managed" || beat.Agent.ModelRoute != "external" {
		return nil, invalidState
	}
	if !validHeartbeatInterval(beat.Interval) || b.node == nil && len(beat.Assignments) > 1 {
		return nil, gatewayUnavailable
	}
	b.interval = time.Duration(beat.Interval) * time.Second
	b.gatewayResourceCapabilities = beat.Agent.AgentResourceCapabilities
	a := b.ownRemote(beat.Assignments)
	if a == nil {
		return nil, ""
	}
	if !validReceiptLease(*a) {
		return nil, gatewayUnavailable
	}
	return a, ""
}

// ownRemote picks this seat's assignment out of a heartbeat. A seat on a shared
// node session sees every seat's assignments and takes only the one it holds.
func (b *bridge) ownRemote(assignments []assignment) *assignment {
	if b.node == nil {
		if len(assignments) == 0 {
			return nil
		}
		return &assignments[0]
	}
	if b.state.Lease == nil {
		return nil
	}
	for i := range assignments {
		if assignments[i].AttemptID == b.state.Lease.AttemptID {
			return &assignments[i]
		}
	}
	return nil
}

func (b *bridge) pulse(ctx context.Context) fault {
	if code := b.expire(); code != "" {
		return code
	}
	beat, code := b.sendHeartbeat(ctx)
	if code != "" {
		return b.observePolicyFault(code)
	}
	return b.applyBeat(beat)
}

// applyBeat acts on a heartbeat reply for this seat's lease.
func (b *bridge) applyBeat(beat nodeBeat) fault {
	remote, code := b.checkBeat(beat)
	if code != "" {
		return code
	}
	if b.state.Lease == nil {
		if remote != nil && b.state.ClaimID == "" {
			return reclaimPending
		}
		return ""
	}
	if remote != nil && !b.matchesLease(*remote) {
		if code := b.stopWork("stale_lease"); code != "" {
			return code
		}
		return reclaimPending
	}
	return b.observe(remote)
}
