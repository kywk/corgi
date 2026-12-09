package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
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
	ready                       bool
	interval                    time.Duration
	remoteRunning               bool
	guard                       *leaseGuard
	assignment                  *assignment
	tools                       *boundTools
	preparing                   bool
	storing                     bool
	activeCalls                 map[string]bool
	resourceProtocol            bool
	policyProtocol              bool
	gatewayResourceCapabilities *agentresources.Capabilities
	resourceOffer               *agentresources.Capabilities
	resourceCapabilities        *agentresources.Capabilities
	resourceReceipt             *agentresources.LoadReceipt
	resourceFailure             string
	resourceReportAttempts      int
	packageEntrypoints          []packageEntrypoint
	superseded                  bool

	// serve mode: the bridge outlives one attempt and the daemon owns the host.
	persistent bool
	softStop   string        // a daemon-side stop (runtime limit) the host must observe as cancelling
	lostSignal chan struct{} // closed once another process holds the node
	hint       chan struct{} // the Gateway reported claimable work

	tuning       sessionTuning
	wake         chan struct{} // the journal changed
	reset        chan struct{} // a Gateway call failed: redial
	readyFlag    atomic.Bool
	finishedFlag atomic.Bool

	// Standalone stdio mode owns its session; serve/Manager mode shares node.
	link          *sessionLink
	sessionCancel context.CancelFunc
	sessionDone   chan struct{}

	// Manager and serve mode: the seat this bridge works for, and the node
	// session shared by every seat. Without node the bridge owns its session.
	node   *nodeLink
	pool   string
	slot   int
	heldMu sync.Mutex
	held   *heldLease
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
	defer b.heldMu.Unlock()
	b.held = nil
	if b.guard != nil && b.state.Lease != nil {
		b.held = &heldLease{lease: b.state.Lease.Lease, guard: b.guard}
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
func (b *bridge) sendHeartbeat(ctx context.Context, offer *agentresources.Capabilities) (nodeBeat, fault) {
	if b.node != nil {
		return b.node.syncHeartbeat(ctx, offer)
	}
	if b.link == nil {
		return nodeBeat{}, invalidState
	}
	var leases []runtime.Lease
	if b.active() {
		leases = []runtime.Lease{b.state.Lease.Lease}
	}
	state, code := b.link.sync(ctx, sessionBeat{
		Draining:                  !b.ready,
		Leases:                    leases,
		AgentResourceCapabilities: offer,
	})
	if code != "" {
		if code == staleLease && b.state.Lease == nil {
			code = invalidState
		}
		return nodeBeat{}, code
	}
	if state.WorkAvailable {
		poke(b.hint)
	}
	return state.nodeBeat, ""
}

func newBridge(parent context.Context, cfg config, store *journalStore, state journal) *bridge {
	ctx, cancel := context.WithCancel(parent)
	b := &bridge{ctx: ctx, cancel: cancel, cfg: cfg, gateway: newGatewayClient(cfg), store: store,
		state: state, activeCalls: make(map[string]bool), wake: make(chan struct{}, 1), reset: make(chan struct{}, 1),
		lostSignal: make(chan struct{}), hint: make(chan struct{}, 1)}
	b.refreshFlags()
	return b
}

func (b *bridge) setReady(v bool) {
	b.ready = v
	b.readyFlag.Store(v)
}

func (b *bridge) refreshFlags() {
	b.finishedFlag.Store(b.finished())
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
		b.tools.mcp.close(b.ctx)
	}
	b.state = journal{Scope: b.state.Scope}
	b.publishHeld()
	b.assignment, b.tools, b.packageEntrypoints = nil, nil, nil
	b.preparing, b.storing, b.remoteRunning = false, false, false
	b.activeCalls = make(map[string]bool)
	b.resourceReceipt, b.resourceFailure, b.resourceReportAttempts = nil, "", 0
	b.softStop = ""
	b.refreshFlags()
}

func (b *bridge) close() {
	b.cancel()
	b.heartbeats.Wait()
	if b.guard != nil {
		b.guard.stop()
	}
	if b.tools != nil && b.tools.mcp != nil {
		b.tools.mcp.close(b.ctx)
	}
}

func (b *bridge) save() fault {
	if b.stateFailed {
		return reclaimPending
	}
	if b.store.write(b.state) {
		b.refreshFlags()
		poke(b.wake)
		return ""
	}
	b.stateFailed = true
	b.refreshFlags()
	if b.guard != nil {
		b.guard.stop()
	}
	return reclaimPending
}

func (b *bridge) startSession() {
	sctx, cancel := context.WithCancel(b.ctx)
	done := make(chan struct{})
	link := newSessionLink(b.gateway, b.tuning, b.interval, b.sessionBeat, b.reset)
	b.link, b.sessionCancel, b.sessionDone = link, cancel, done
	b.heartbeats.Add(1)
	go b.keepAlive(sctx, link, b.interval, done)
}

func (b *bridge) checkIn(ctx context.Context, offer *agentresources.Capabilities) (any, fault) {
	b.mu.Lock()
	if b.stateFailed || b.storing {
		b.mu.Unlock()
		return nil, reclaimPending
	}
	if b.superseded || b.checkInStarted && !sameResourceOffer(b.resourceOffer, offer) {
		b.mu.Unlock()
		return nil, invalidState
	}
	if b.ready {
		out := b.readiness()
		b.mu.Unlock()
		return out, ""
	}
	b.checkInStarted, b.resourceOffer = true, offer
	var regOffer *agentresources.Capabilities
	if lease := b.state.Lease; lease != nil && lease.PolicySnapshotDigest != "" && b.state.Finish != nil && !b.done() {
		// Register clears readiness; preserve v2 capabilities so a stopped v2 attempt can finish reconciling.
		regOffer = v2RegisterOffer(ctx, b.cfg, offer)
	}
	beat, code := b.gateway.register(ctx, b.cfg.Kind, b.cfg.Capabilities, nil, regOffer)
	if code == invalidRequest && regOffer != nil {
		beat, code = b.gateway.register(ctx, b.cfg.Kind, b.cfg.Capabilities, nil, nil)
	}
	if code == invalidRequest {
		b.mu.Unlock()
		return nil, invalidState // A Gateway without the external registration contract.
	}
	if code != "" {
		b.mu.Unlock()
		return nil, code
	}
	remote, code := b.checkBeat(beat)
	if code != "" {
		b.mu.Unlock()
		return nil, code
	}
	if code := b.recover(ctx, remote); code != "" {
		b.mu.Unlock()
		return nil, code
	}
	b.setReady(true)
	b.startSession()
	negotiated, code := b.negotiateResources(ctx, offer)
	if code != "" {
		b.setReady(false)
		cancel, done := b.sessionCancel, b.sessionDone
		b.link, b.sessionCancel, b.sessionDone = nil, nil, nil
		if b.superseded {
			code = invalidState
		}
		b.mu.Unlock()
		if cancel != nil {
			cancel()
			<-done
		}
		return nil, code
	}
	b.resourceCapabilities = negotiated
	out := b.readiness()
	b.mu.Unlock()
	return out, ""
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

// keepAlive holds the node session, which carries the heartbeats and pushes
// cancellations. Whenever the session stays quiet, a synchronous session heartbeat checks it.
func (b *bridge) keepAlive(ctx context.Context, link *sessionLink, interval time.Duration, done chan struct{}) {
	defer close(done)
	defer b.heartbeats.Done()
	linkCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	ended := make(chan sessionEnd, 1)
	go func() { ended <- link.run(linkCtx) }()
	stop := func() {
		cancel()
		<-ended
	}
	var leaseTTL int64
	resetSilence := func(timer *time.Timer) {
		d := interval
		if leaseTTL > 0 && b.resourceFailure == "" {
			d = max(2*interval, time.Duration(min(leaseTTL, 3600))*time.Second/2)
		}
		timer.Reset(d)
	}
	timer := time.NewTimer(interval)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			stop()
			return
		case how := <-ended:
			switch how {
			case sessionSuperseded:
				b.supersede()
			case sessionRejected:
				fmt.Fprintln(os.Stderr, unauthenticated)
			}
			return
		case state := <-link.states:
			b.mu.Lock()
			if b.finished() {
				b.mu.Unlock()
				stop()
				return
			}
			b.applyState(state.nodeBeat)
			interval = b.interval
			leaseTTL = state.LeaseTTL
			timer.Reset(max(2*interval, time.Duration(min(leaseTTL, 3600))*time.Second/2))
			b.mu.Unlock()
			if state.WorkAvailable {
				poke(b.hint)
			}
		case <-b.wake:
			b.mu.Lock()
			finished := b.finished()
			b.mu.Unlock()
			if finished {
				stop()
				return
			}
			link.signal()
		case <-timer.C:
			b.mu.Lock()
			if b.finished() {
				b.mu.Unlock()
				stop()
				return
			}
			b.tick()
			interval = b.interval
			resetSilence(timer)
			b.mu.Unlock()
		}
	}
}

func (b *bridge) finished() bool {
	if b.persistent {
		return b.stateFailed || b.ctx.Err() != nil
	}
	return b.done() || b.stateFailed || b.ctx.Err() != nil
}

// tick is one synchronous session heartbeat.
func (b *bridge) tick() {
	if code := b.pulse(b.ctx); code == "" && b.resourceFailure != "" {
		_ = b.rejectResources(b.ctx)
	}
}

func (b *bridge) sessionBeat() (sessionBeat, bool) {
	if b.finishedFlag.Load() || b.ctx.Err() != nil {
		return sessionBeat{}, false
	}
	var leases []runtime.Lease
	if lease, ok := b.heldLease(); ok {
		leases = []runtime.Lease{lease}
	}
	return sessionBeat{Draining: !b.readyFlag.Load(), Leases: leases}, true
}

// applyState acts on a pushed snapshot. A snapshot can be older than the local
// journal, so only a renewal or a cancellation of the held lease is taken as is.
// Any other difference is confirmed by a session heartbeat first. The resource
// protocol headers come only from HTTP replies and are left untouched here.
func (b *bridge) applyState(beat nodeBeat) {
	if b.expire() != "" || b.state.Lease == nil {
		return
	}
	var remote *assignment
	if b.node != nil {
		if own := b.ownRemote(beat.Assignments); own != nil && b.matchesLease(*own) && validReceiptLease(*own) {
			remote = own
		}
	} else if len(beat.Assignments) == 1 && b.matchesLease(beat.Assignments[0]) && validReceiptLease(beat.Assignments[0]) {
		remote = &beat.Assignments[0]
	}
	switch {
	case b.resourceFailure != "" || remote == nil:
		b.tick()
	case remote.CancelRequested: // a cancellation is never taken back
		_ = b.observe(remote)
	case beat.Agent.NodeID != b.cfg.NodeID || beat.Agent.ModelRoute != "external" ||
		!reflect.DeepEqual(beat.Agent.AgentResourceCapabilities, b.gatewayResourceCapabilities):
		b.tick()
	case b.state.StopReason == "" && remote.ExpiresAt.After(b.state.Lease.ExpiresAt):
		_ = b.observe(remote)
	}
}

// supersede stops claiming and working once another process holds this node.
func (b *bridge) supersede() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.superseded {
		b.superseded = true
		close(b.lostSignal)
	}
	if b.state.Lease != nil && !b.done() {
		_ = b.stopWork("stale_lease")
	}
	fmt.Fprintln(os.Stderr, "session_superseded")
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
	if !beat.fromSession {
		b.resourceProtocol = beat.resourceProtocol
		b.policyProtocol = beat.policyProtocol
	}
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
	return b.pulseWithResources(ctx, nil)
}

func (b *bridge) pulseWithResources(ctx context.Context, offer *agentresources.Capabilities) fault {
	if code := b.expire(); code != "" {
		return code
	}
	beat, code := b.sendHeartbeat(ctx, offer)
	if offer != nil && len(offer.ReadyPackages) != 0 && (code == invalidRequest || code == notFound) {
		// A text-only Gateway rejects nonempty B4 capability arrays.
		text := *offer
		text.PackageHosts, text.ReadyPackages = nil, nil
		offer = &text
		beat, code = b.sendHeartbeat(ctx, offer)
	}
	if offer != nil && len(offer.RuntimeCapabilities) != 0 && code == invalidRequest {
		offer = legacyResourceOffer(offer)
		beat, code = b.sendHeartbeat(ctx, offer)
	}
	if offer != nil && code == invalidRequest {
		beat, code = b.sendHeartbeat(ctx, nil)
	}
	if code == gatewayUnavailable {
		// The Gateway may be unreachable: do not let an old stream hide that.
		poke(b.reset)
	}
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

func (b *bridge) active() bool {
	return b.guard != nil && b.state.StopReason == "" && b.guard.live()
}

func (b *bridge) matchesLease(a assignment) bool {
	return b.state.Lease != nil && b.state.Lease.Lease == a.Lease && b.state.Lease.TaskID == a.TaskID
}

func (b *bridge) observe(remote *assignment) fault {
	b.remoteRunning = remote != nil && !remote.CancelRequested && remote.ExpiresAt.After(time.Now())
	switch {
	case remote == nil:
		return b.stopWork("stale_lease")
	case remote.CancelRequested:
		return b.stopWork(cancellationReason(remote.ReasonCode))
	case !b.remoteRunning:
		return b.stopWork("lease_expired")
	}
	if code := b.expire(); code != "" || b.state.StopReason != "" {
		return code
	}
	if !b.validWork(*remote) || b.state.Lease.ProjectID != remote.ProjectID ||
		b.state.Lease.WorkspaceID != remote.WorkspaceID || b.state.Lease.UserID != remote.UserID {
		if code := b.stopWork("policy_revoked"); code != "" {
			return code
		}
		return invalidState
	}
	lease := b.state.Lease
	if lease.PolicySnapshotDigest != "" {
		manifest, policy := remote.AgentResourceDigests()
		if manifest != lease.ManifestSHA256 || policy != lease.PolicySnapshotDigest {
			return b.stopWork("policy_revoked")
		}
	}
	if b.state.Offered && b.assignment != nil && !b.assignment.resourcesSupported(b.effectiveResources()) {
		return b.stopWork("policy_revoked")
	}
	if b.state.Lease.ExpiresAt.Equal(remote.ExpiresAt) {
		return ""
	}
	b.guard.renew(remote.ExpiresAt)
	if !b.guard.live() {
		return b.stopWork("lease_expired")
	}
	b.state.Lease.ExpiresAt = remote.ExpiresAt.UTC()
	return b.save()
}

func cancellationReason(reason string) string {
	switch reason {
	case "cancelled", "policy_revoked", "lease_expired", string(resourcePolicyEmergency):
		return reason
	default:
		return "cancelled"
	}
}

func (b *bridge) expire() fault {
	if b.guard != nil && !b.guard.live() && b.state.StopReason == "" {
		return b.stopWork("lease_expired")
	}
	return ""
}

func (b *bridge) stopWork(reason string) fault {
	if b.guard != nil {
		b.guard.stop()
	}
	if b.state.StopReason == reason || b.state.StopReason != "" && reason != string(resourcePolicyEmergency) {
		return ""
	}
	b.state.StopReason = reason
	for id, call := range b.state.Calls {
		call.Output = nil
		b.state.Calls[id] = call
	}
	b.packageEntrypoints = nil
	if reason == string(resourcePolicyEmergency) {
		b.resourceReceipt = nil
		if f := b.state.Finish; f != nil && !f.Confirmed && f.GatewayVerified {
			f.Output, f.Rejected, f.Rejection = "", true, resourcePolicyEmergency
		}
	}
	return b.save()
}

func (b *bridge) observePolicyFault(code fault) fault {
	if code == resourcePolicyEmergency {
		if disk := b.stopWork(string(code)); disk != "" {
			return disk
		}
	}
	return code
}

func (b *bridge) inactiveFault() fault {
	if b.state.StopReason == string(resourcePolicyEmergency) {
		return resourcePolicyEmergency
	}
	return staleLease
}

func (b *bridge) validWork(a assignment) bool {
	_, projectAllowed := b.cfg.project(a.WorkspaceID, a.ProjectID)
	return validReceiptLease(a) && a.ModelRoute == "external" && !a.CancelRequested && a.ModelID == "" &&
		a.ModelRequests == 0 && projectAllowed && identifier.MatchString(a.WorkspaceID) && identifier.MatchString(a.UserID) &&
		slices.Contains(b.cfg.Capabilities, a.Capability) && a.Input != nil
}

func (b *bridge) recordLease(a assignment) fault {
	lease := leaseOf(a)
	b.state.Lease = &lease
	b.guard = newLeaseGuard(b.ctx, lease.ExpiresAt)
	b.publishHeld()
	b.remoteRunning = !a.CancelRequested && a.ExpiresAt.After(time.Now())
	return b.save()
}

func (b *bridge) claim(ctx context.Context) (any, fault) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stateFailed {
		return nil, reclaimPending
	}
	if !b.ready || b.superseded && b.assignment == nil || b.state.Finish != nil && b.resourceFailure == "" {
		return nil, invalidState
	}
	if b.state.Empty {
		return map[string]string{"status": "empty"}, ""
	}
	if !b.done() {
		if code := b.pulse(ctx); code != "" {
			return nil, code
		}
	}
	if b.state.StopReason != "" && b.resourceFailure == "" {
		if b.assignment != nil && b.assignment.hasPackages() && !b.state.Offered && !b.preparing {
			return nil, b.failResources(ctx, "asset_unavailable")
		}
		return nil, b.inactiveFault()
	}
	if b.assignment == nil {
		if code := b.acquire(ctx); code != "" {
			return nil, code
		}
		if b.state.Empty {
			return map[string]string{"status": "empty"}, ""
		}
	}
	if b.resourceFailure != "" {
		return nil, b.rejectResources(ctx)
	}
	if code := b.prepareAssignment(ctx); code != "" {
		return nil, code
	}
	a := b.assignment
	if !b.active() {
		if a.hasPackages() && !b.state.Offered {
			return nil, b.failResources(ctx, "asset_unavailable")
		}
		return nil, b.inactiveFault()
	}
	if !b.state.Offered {
		if a.hasPackages() && !a.resourcesSupported(b.effectiveResources()) {
			return nil, b.failResources(ctx, "package_not_ready")
		}
		if a.PolicyResources != nil && !a.resourcesSupported(b.effectiveResources()) {
			return nil, b.failResources(ctx, "unsupported_format")
		}
		b.state.Offered = true
		if code := b.save(); code != "" {
			return nil, code
		}
	}
	harness, domain := a.Harness, a.DomainInstructions
	var manifest any
	if a.HasAgentResources() {
		harness, domain = "", ""
		if a.PolicyResources != nil {
			manifest = a.PolicyResources
		} else {
			manifest = a.deliveredResources
		}
	}
	return map[string]any{"status": "assigned", "assignment": publicAssignment{
		TaskID: a.TaskID, AttemptID: a.AttemptID, ExpiresAt: b.state.Lease.ExpiresAt,
		ProjectID: a.ProjectID, WorkspaceID: a.WorkspaceID, AgentID: a.AgentID, Capability: a.Capability, Input: a.Input,
		Background: a.Background, Tools: b.tools.specs, ResumeInput: a.ResumeInput, PriorResultRef: a.PriorResultRef,
		Harness: harness, DomainInstructions: domain, Skills: a.Skills, AgentResources: manifest,
		PackageEntrypoints: b.packageEntrypoints,
	}}, ""
}

func (b *bridge) acquire(ctx context.Context) fault {
	if b.state.ClaimID == "" {
		var random [16]byte
		if _, err := rand.Read(random[:]); err != nil {
			return invalidState
		}
		b.state.ClaimID = "worker-" + hex.EncodeToString(random[:])
		if code := b.save(); code != "" {
			return code
		}
	}
	a, code := b.gateway.claim(ctx, b.state.ClaimID, b.pool, b.slot)
	if code == capacityExhausted {
		// The Gateway still counts an attempt on this seat or group: nothing to take yet.
		b.state.Empty = true
		return b.save()
	}
	if code != "" {
		return code
	}
	if a != nil && b.pool != "" && (a.workerPool != b.pool || a.workerSlot != b.slot) {
		return invalidState // the Gateway placed the work on another seat
	}
	if a == nil {
		b.state.Empty = true
		return b.save()
	}
	if !b.validWork(*a) {
		return invalidState
	}
	b.assignment = a
	b.resourceFailure = a.resourceLoadError(b.effectiveResources())
	return b.recordLease(*a)
}

func (b *bridge) prepareAssignment(ctx context.Context) fault {
	if !b.active() {
		return staleLease
	}
	if b.tools != nil {
		return ""
	}
	if b.preparing {
		return reclaimPending
	}
	a := *b.assignment
	hasPackages := a.hasPackages()
	if hasPackages && !a.resourcesSupported(b.effectiveResources()) {
		return b.failResources(ctx, "package_not_ready")
	}
	b.preparing = true
	work, release := b.guard.bind(ctx)
	b.mu.Unlock()
	entrypoints, failure, code := b.loadPackages(work, a)
	var tools *boundTools
	if failure == "" && code == "" {
		tools, code = discoverTools(work, b.cfg, a)
	}
	release()
	b.mu.Lock()
	b.preparing = false
	b.tools = tools
	if code == resourcePolicyEmergency {
		return b.observePolicyFault(code)
	}
	if code == staleLease {
		if disk := b.stopWork("stale_lease"); disk != "" {
			return disk
		}
	}
	if failure != "" {
		return b.failResources(ctx, failure)
	}
	if !b.active() {
		if hasPackages {
			return b.failResources(ctx, "asset_unavailable")
		}
		return b.inactiveFault()
	}
	if code != "" {
		return code
	}
	b.packageEntrypoints = entrypoints
	if a.PolicyResources != nil || tools.mcp != nil || len(entrypoints) > 0 {
		return b.pulse(ctx)
	}
	return ""
}

type publicAssignment struct {
	TaskID             string              `json:"task_id"`
	AttemptID          string              `json:"attempt_id"`
	ExpiresAt          time.Time           `json:"expires_at"`
	ProjectID          string              `json:"project_id"`
	WorkspaceID        string              `json:"workspace_id"`
	AgentID            string              `json:"agent_id,omitempty"`
	Capability         string              `json:"capability"`
	Input              json.RawMessage     `json:"input"`
	Background         string              `json:"background"`
	Tools              []toolSpec          `json:"tools"`
	ResumeInput        json.RawMessage     `json:"resume_input,omitempty"`
	PriorResultRef     string              `json:"prior_result_ref,omitempty"`
	Harness            string              `json:"harness,omitempty"`
	DomainInstructions string              `json:"domain_instructions,omitempty"`
	Skills             []string            `json:"skills,omitempty"`
	AgentResources     any                 `json:"agent_resources,omitempty"`
	PackageEntrypoints []packageEntrypoint `json:"package_entrypoints,omitempty"`
}

func (b *bridge) ownedAttempt(id string) fault {
	if b.stateFailed {
		return reclaimPending
	}
	if !b.ready || !b.state.Offered || b.state.Lease == nil || b.state.Lease.AttemptID != id {
		return notFound
	}
	return ""
}

func (b *bridge) status(ctx context.Context, id string) (any, fault) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if code := b.ownedAttempt(id); code != "" {
		return nil, code
	}
	if b.done() {
		return b.terminal(), ""
	}
	code := b.pulse(ctx)
	if disk := b.expire(); disk != "" {
		return nil, disk
	}
	if code == "" && b.state.StopReason == "stale_lease" && b.canReplayFinish() {
		if code = b.submit(ctx); code == "" {
			return b.terminal(), ""
		}
	}
	if reason := b.state.StopReason; reason != "" {
		return map[string]any{"attempt_id": id, "status": "cancelling", "reason_code": reason, "expires_at": b.state.Lease.ExpiresAt}, ""
	}
	if b.softStop != "" {
		return map[string]any{"attempt_id": id, "status": "cancelling", "reason_code": b.softStop, "expires_at": b.state.Lease.ExpiresAt}, ""
	}
	if code != "" {
		return nil, code
	}
	return map[string]any{"attempt_id": id, "status": "running", "expires_at": b.state.Lease.ExpiresAt}, ""
}

func (b *bridge) terminal() any {
	return map[string]string{"attempt_id": b.state.Lease.AttemptID, "status": b.state.Finish.Status}
}
