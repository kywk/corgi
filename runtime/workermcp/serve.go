package workermcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// serveOptions lets tests shorten the daemon's timers and replace the environment.
type serveOptions struct {
	environ    []string
	claimEvery time.Duration // claim at least this often while a slot is free
	retry      time.Duration // wait after a retryable Gateway or store fault
	watch      time.Duration // how often a running host is checked
	tuning     sessionTuning
}

func (o serveOptions) withDefaults() serveOptions {
	if o.environ == nil {
		o.environ = os.Environ()
	}
	if o.claimEvery == 0 {
		o.claimEvery = 25 * time.Second
	}
	if o.retry == 0 {
		o.retry = 2 * time.Second
	}
	if o.watch == 0 {
		o.watch = 200 * time.Millisecond
	}
	return o
}

// slot is one worker seat of one group: its own journal, working directory and
// bridge. A group of N seats is N slots; Worker mode has exactly one.
type slot struct {
	cfg    config
	opt    serveOptions
	pool   poolConfig
	index  int
	dir    string // state_dir/slots/<pool>-<index>: journal, attempts/, child.json
	attach string // state_dir/attach
	store  *journalStore
	state  journal
	bridge *bridge
}

func (s *slot) name() string { return s.pool.PoolID + "-" + strconv.Itoa(s.index) }

func logf(format string, args ...any) { fmt.Fprintf(os.Stderr, format+"\n", args...) }

// runServe holds the node session and one journal per seat until it is stopped.
// Every seat of every group claims on its own; they share one node session.
func runServe(ctx context.Context, cfg config, opt serveOptions) fault {
	opt = opt.withDefaults()
	if len(cfg.WorkerPools) == 0 {
		return "invalid_configuration"
	}
	if os.MkdirAll(cfg.StateDir, 0700) != nil {
		return "state_unavailable"
	}
	attach := filepath.Join(cfg.StateDir, "attach")
	if os.MkdirAll(attach, 0700) != nil {
		return "state_unavailable"
	}
	sweepSockets(attach) // no host of a previous daemon can reach an attempt any more
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var slots []*slot
	defer func() {
		for _, s := range slots {
			if s.bridge != nil {
				s.bridge.close()
			}
			s.store.close()
		}
	}()
	for _, pool := range cfg.WorkerPools {
		for i := 0; i < pool.Capacity; i++ {
			s := &slot{cfg: cfg, opt: opt, pool: pool, index: i, attach: attach}
			s.dir = filepath.Join(cfg.StateDir, "slots", s.name())
			scope := digest([]byte(cfg.journalScope() + "\x00" + s.name()))
			if os.MkdirAll(filepath.Dir(s.dir), 0700) != nil {
				return "state_unavailable"
			}
			store, state, ok := openJournal(s.dir, scope)
			if !ok {
				return "state_unavailable"
			}
			s.store, s.state = store, state
			s.bridge = newBridge(ctx, cfg, store, state)
			s.bridge.pool, s.bridge.slot = pool.PoolID, i
			slots = append(slots, s)
		}
	}
	members := make([]*bridge, len(slots))
	for i, s := range slots {
		members[i] = s.bridge
	}
	node := newNodeLink(ctx, cfg, opt.tuning, opt.retry, members)
	defer node.close()

	// Every old host group must be gone before the node accounts for its leases.
	if code := fanOut(slots, cancel, func(s *slot) fault { return s.prepare(ctx) }); code != "" {
		return code
	}
	if ctx.Err() != nil {
		return ""
	}
	if cfg.ModelProvider != nil {
		provider, err := newServeProvider(cfg, slots)
		if err != nil {
			return "state_unavailable"
		}
		providerCtx, stopProvider := context.WithCancel(ctx)
		providerDone := make(chan struct{})
		go func() {
			defer close(providerDone)
			runServeProvider(providerCtx, provider)
		}()
		defer func() {
			stopProvider()
			<-providerDone
		}()
	}
	if code := node.start(ctx); code != "" {
		return code
	}
	return fanOut(slots, cancel, func(s *slot) fault { return s.run(ctx) })
}

// fanOut runs one step per seat concurrently. The first failure stops the others.
func fanOut(slots []*slot, stop context.CancelFunc, step func(*slot) fault) fault {
	results := make(chan fault, len(slots))
	var running sync.WaitGroup
	for _, s := range slots {
		running.Add(1)
		go func() {
			defer running.Done()
			code := step(s)
			if code != "" {
				stop()
			}
			results <- code
		}()
	}
	running.Wait()
	close(results)
	var first fault
	for code := range results {
		if code != "" && first == "" {
			first = code
		}
	}
	return first
}

func sweepSockets(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) == ".sock" {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (s *slot) grace() time.Duration {
	return time.Duration(s.pool.Host.StopGraceSeconds) * time.Second
}

// run claims for this seat until the daemon stops.
func (s *slot) run(ctx context.Context) fault {
	b := s.bridge
	for ctx.Err() == nil {
		select {
		case <-b.lostSignal:
			return b.sessionFailure
		default:
		}
		result, code := b.claim(ctx)
		if code != "" {
			if fatal := s.claimFault(ctx, b, code); fatal != "" {
				return fatal
			}
			continue
		}
		reply, _ := result.(map[string]any)
		if reply["status"] != "assigned" {
			b.rearm()
			s.idle(ctx, b)
			continue
		}
		assigned, ok := reply["assignment"].(publicAssignment)
		if !ok {
			return "invalid_state"
		}
		logf("claimed: pool=%s slot=%d attempt=%s task=%s", s.pool.PoolID, s.index, assigned.AttemptID, assigned.TaskID)
		if code := s.attempt(ctx, b, assigned.AttemptID); code != "" {
			return code
		}
	}
	return ""
}

// prepare stops any host the previous daemon left behind and marks an old lease
// as stopped. The node then accounts for the lease once nothing runs for it.
func (s *slot) prepare(ctx context.Context) fault {
	b := s.bridge
	for ctx.Err() == nil {
		if reapOrphan(ctx, s.dir, s.grace()) {
			break
		}
		logf("host_group_alive: %s", s.name())
		if !sleep(ctx, s.opt.retry) {
			return ""
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if lease := b.state.Lease; lease != nil && !b.done() {
		s.store.snapshot(lease.AttemptID)
		b.state.Stopped = true
		if !b.store.write(b.state) {
			return "state_unavailable"
		}
	}
	return ""
}

// claimFault decides whether a failed claim is worth another try.
func (s *slot) claimFault(ctx context.Context, b *bridge, code fault) fault {
	b.mu.Lock()
	failed, lost, leased := b.stateFailed, b.sessionFailure, b.state.Lease != nil && !b.done()
	attempt := ""
	if leased {
		attempt = b.state.Lease.AttemptID
	}
	b.mu.Unlock()
	switch {
	case failed:
		return "state_unavailable"
	case lost != "":
		return lost
	case code == unauthenticated || code == sessionSuperseded:
		return code
	}
	if leased {
		// The Gateway handed out a lease the host never saw (for example an
		// unsupported resource manifest): close it with no host to wait for.
		s.settle(ctx, b, attempt, true)
		return ""
	}
	logf("claim_failed: %s %s", s.name(), code)
	sleep(ctx, s.opt.retry)
	return ""
}

// idle waits for a Gateway hint or the periodic claim.
func (s *slot) idle(ctx context.Context, b *bridge) {
	timer := time.NewTimer(s.opt.claimEvery)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-b.lostSignal:
	case <-b.hint:
	case <-timer.C:
	}
}

type exitKind int

const (
	exitHostDone    exitKind = iota // the host finished the attempt itself
	exitHostGone                    // the host ended without finishing
	exitCancelled                   // the Gateway or the lease stopped the work
	exitTimeout                     // max_runtime_seconds elapsed
	exitSessionLost                 // the Gateway terminated the session
	exitShutdown                    // the daemon is stopping
	exitHostFailure                 // the host could not be started
)

// attempt runs the host for one claimed attempt and closes the attempt afterwards.
func (s *slot) attempt(ctx context.Context, b *bridge, attemptID string) fault {
	server, err := listenAttach(s.attach, attemptID)
	if err != nil {
		logf("attach_unavailable: %s", s.name())
		s.settle(ctx, b, attemptID, true)
		return ""
	}
	server.serve(ctx, attachHost{bridge: b, attempt: attemptID, offer: s.pool.Host.offer})
	host := s.pool.Host
	process, err := startHost(host, filepath.Join(host.WorkingDir, s.name()), server.path, s.opt.environ)
	var kind exitKind
	if err != nil {
		logf("host_start_failed: %s", s.name())
		kind = exitHostFailure
	} else {
		if !writeChild(s.dir, childRecord{PID: process.cmd.Process.Pid, PGID: process.pgid, AttemptID: attemptID}) {
			kind = exitHostFailure
		} else {
			kind = s.watch(ctx, b, process, time.Duration(host.MaxRuntimeSeconds)*time.Second)
		}
		stopped := process.terminate(context.WithoutCancel(ctx), time.Second)
		if !stopped {
			// Nothing may be reclaimed while a process of the group may still act.
			logf("host_group_alive: %s", s.name())
			server.close()
			return "host_unstoppable"
		}
		_ = os.Remove(recordPath(s.dir))
	}
	server.close()
	switch kind {
	case exitSessionLost:
		b.mu.Lock()
		b.state.Stopped = true
		b.save()
		b.mu.Unlock()
		return b.sessionFailure
	case exitShutdown:
		s.settleOnce(b, attemptID, false)
		return ""
	}
	s.settle(ctx, b, attemptID, kind == exitHostGone || kind == exitTimeout || kind == exitHostFailure)
	return ""
}

// watch returns when the attempt is over, one way or another. For cancellation
// and timeout it first gives the host stop_grace_seconds to finish by itself.
func (s *slot) watch(ctx context.Context, b *bridge, p *hostProcess, limit time.Duration) exitKind {
	deadline := time.NewTimer(limit)
	defer deadline.Stop()
	tick := time.NewTicker(s.opt.watch)
	defer tick.Stop()
	var graceEnd <-chan time.Time
	reason := exitHostDone
	for {
		select {
		case <-ctx.Done():
			return exitShutdown
		case <-b.lostSignal:
			return exitSessionLost
		case <-p.exited:
			if kind, ok := s.afterExit(b); ok {
				return kind
			}
			return exitHostGone
		case <-deadline.C:
			deadline.Reset(time.Hour)
			if graceEnd == nil {
				b.mu.Lock()
				if b.state.StopReason == "" {
					b.softStop = "max_runtime_exceeded"
					reason = exitTimeout
				} else {
					reason = exitCancelled
				}
				b.mu.Unlock()
				graceEnd = time.After(s.grace())
			}
		case <-graceEnd:
			return reason
		case <-tick.C:
			b.mu.Lock()
			done, stopping := b.done(), b.state.StopReason != ""
			b.mu.Unlock()
			if done {
				return exitHostDone
			}
			if stopping && graceEnd == nil {
				reason = exitCancelled
				graceEnd = time.After(s.grace())
			}
		}
	}
}

// afterExit tells a clean finish from a host that vanished.
func (s *slot) afterExit(b *bridge) (exitKind, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case b.done():
		return exitHostDone, true
	case b.state.StopReason != "":
		return exitCancelled, true
	}
	return exitHostGone, false
}

// settle closes the attempt at the Gateway, archives its journal and frees the seat.
func (s *slot) settle(ctx context.Context, b *bridge, attemptID string, failed bool) {
	for {
		code := s.settleOnce(b, attemptID, failed)
		if code == "" {
			return
		}
		if ctx.Err() != nil || !sleep(ctx, s.opt.retry) {
			return
		}
	}
}

// settleOnce returns "" when the attempt was closed or can no longer be, and
// the fault when it must be tried again. The host group is already gone here.
func (s *slot) settleOnce(b *bridge, attemptID string, failed bool) fault {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	b.mu.Lock()
	if b.state.Lease == nil {
		b.mu.Unlock()
		return ""
	}
	unknown := b.unknownCalls()
	code := b.settleStopped(ctx, failed)
	b.mu.Unlock()
	switch code {
	case "":
	case gatewayUnavailable, resultStoreUnavailable, reclaimPending:
		return code
	default:
		logf("attempt_closed_by_gateway: %s", code)
	}
	if len(unknown) > 0 {
		s.recordUnknown(attemptID, unknown)
	}
	s.store.archive(attemptID)
	b.rearm()
	return ""
}

func (s *slot) recordUnknown(attemptID string, calls map[string]callReceipt) {
	dir := filepath.Join(s.dir, "attempts")
	if !identifier.MatchString(attemptID) || os.MkdirAll(dir, 0700) != nil {
		return
	}
	out := make(map[string]string, len(calls))
	for id, call := range calls {
		out[id] = call.ToolID + " " + call.Digest + " " + string(toolOutcomeUnknown)
	}
	body, _ := json.Marshal(out)
	_ = os.WriteFile(filepath.Join(dir, attemptID+".tool_outcome_unknown.json"), body, 0600)
}

// unknownCalls lists calls that were dispatched without a recorded outcome.
func (b *bridge) unknownCalls() map[string]callReceipt {
	out := make(map[string]callReceipt)
	for id, call := range b.state.Calls {
		if call.Stage == callDispatched {
			out[id] = call
		}
	}
	return out
}

// settleStopped submits the terminal status once the daemon has confirmed that
// the host process group is gone, so unanswered tool calls no longer hold the seat.
func (b *bridge) settleStopped(ctx context.Context, failed bool) fault {
	if !b.state.Stopped {
		b.state.Stopped = true
		if code := b.save(); code != "" {
			return code
		}
	}
	if b.state.Finish == nil {
		if failed && b.state.StopReason == "" {
			b.state.Finish = &finishRecord{Status: "failed"}
			if code := b.save(); code != "" {
				return code
			}
		} else if code := b.beginCancellation(); code != "" {
			return code
		}
	}
	if b.done() {
		return ""
	}
	if code := b.submit(ctx); code != "" {
		return code
	}
	return ""
}
