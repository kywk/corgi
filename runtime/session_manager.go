package runtime

import (
	"context"
	"errors"
	"sort"
	"time"
)

// claimSafetyInterval bounds how long a free slot waits when a work_available
// notification may have been lost (contracts/node-sessions-v1.md).
const claimSafetyInterval = 25 * time.Second

type sessionBeat struct {
	nodeReadiness
	Draining bool    `json:"draining"`
	Leases   []Lease `json:"leases"`
}

func newSessionLink(client *NodeClient, tuning sessionTuning, register func(context.Context) (heartbeat, error)) *sessionLink {
	endpoint := sessionEndpoint{root: client.rootURL, path: "/v1" + client.nodePath, token: client.token,
		client: client.client, accounting: true}
	link := newOutboundLink(endpoint, tuning, func(fallbacks int) any {
		return sessionOpenFields{1, "corgi-node", "1", fallbacks}
	})
	link.register = register
	return link
}

// notify wakes the session loop after a worker finishes. It never blocks.
func (s *nodeSession) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// sessionBeat builds the heartbeat content for the current local state.
func (s *nodeSession) sessionBeat(draining bool) sessionBeat {
	leases, readiness := s.heartbeatInputs(draining)
	sort.Slice(leases, func(i, j int) bool {
		if leases[i].AttemptID != leases[j].AttemptID {
			return leases[i].AttemptID < leases[j].AttemptID
		}
		return leases[i].LeaseVersion < leases[j].LeaseVersion
	})
	return sessionBeat{nodeReadiness: readiness, Draining: draining, Leases: leases}
}

func (s *nodeSession) publish(draining, force bool) uint64 {
	beat := s.sessionBeat(draining)
	gen := s.link.publish(beat, force)
	if offer := beat.AgentResourceCapabilities; offer != nil {
		s.offerGen, s.offerVersion = gen, offer.ManifestVersions[len(offer.ManifestVersions)-1]
	}
	return gen
}

// runSession drives claiming and finishing from session state instead of a
// timer.
func (s *nodeSession) runSession(ctx context.Context) (rejected error) {
	for ctx.Err() == nil {
		if rejected = s.drainEvents(); rejected != nil {
			return rejected
		}
		if s.healthy && !time.Now().Before(s.heartbeatDue) {
			s.healthy = false // no state within the freshness window
		}
		s.collect()
		if rejected = s.finish(ctx); rejected != nil {
			return rejected
		}
		s.publish(false, false)
		if s.healthy && s.canClaim(ctx) {
			before := len(s.attempts)
			s.lastClaim = time.Now()
			if rejected = s.claim(ctx); rejected != nil {
				return rejected
			}
			if len(s.attempts) > before {
				continue
			}
			if s.claimUncertain {
				s.claimRetryAt = time.Now().Add(s.manager.config.PollInterval)
			} else {
				s.workHint = false
			}
		}
		if rejected = s.waitSession(ctx); rejected != nil {
			return rejected
		}
	}
	return nil
}

func (s *nodeSession) canClaim(ctx context.Context) bool {
	now := time.Now()
	return ctx.Err() == nil && len(s.attempts) < s.manager.config.Capacity && !s.hasOrphans() &&
		!now.Before(s.claimRetryAt) && (s.workHint || now.Sub(s.lastClaim) >= claimSafetyInterval)
}

func (s *nodeSession) drainEvents() error {
	for {
		select {
		case ev := <-s.link.events:
			if rejected := s.handleEvent(ev); rejected != nil {
				return rejected
			}
		default:
			return nil
		}
	}
}

func (s *nodeSession) waitSession(ctx context.Context) error {
	timeout := 30 * time.Second
	shorten := func(d time.Duration) { timeout = min(timeout, d) }
	now := time.Now()
	if s.healthy {
		shorten(time.Until(s.heartbeatDue))
		if len(s.attempts) < s.manager.config.Capacity && !s.hasOrphans() {
			shorten(s.lastClaim.Add(claimSafetyInterval).Sub(now))
			if s.claimRetryAt.After(now) {
				shorten(s.claimRetryAt.Sub(now))
			}
		}
	}
	for _, attempt := range s.attempts {
		if attempt.done == nil { // outcome waiting to be delivered, retried on a timer
			shorten(s.manager.config.PollInterval)
			break
		}
	}
	timer := time.NewTimer(max(timeout, time.Millisecond))
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case ev := <-s.link.events:
		return s.handleEvent(ev)
	case <-s.wake:
	case <-timer.C:
	}
	return nil
}

// pulseSession sends one heartbeat through the session and waits for the state
// that answers it. Draining and shutdown use it.
func (s *nodeSession) pulseSession(ctx context.Context, draining bool) error {
	gen := s.publish(draining, true)
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			s.healthy = false
			return nil
		case <-timer.C:
			s.healthy = false
			s.manager.report(errors.New("node session heartbeat timed out"))
			return nil
		case ev := <-s.link.events:
			if rejected := s.handleEvent(ev); rejected != nil {
				return rejected
			}
			if ev.state != nil && ev.gen >= gen {
				return nil
			}
		}
	}
}

// handleEvent applies one link event to the node's local state.
func (s *nodeSession) handleEvent(ev sessionEvent) error {
	switch {
	case ev.err != nil:
		return ev.err
	case ev.beatRejected:
		return &APIError{Status: 400, Code: "invalid_request"}
	case ev.state == nil:
		return nil
	}
	st := ev.state
	s.workHint = s.workHint || st.WorkAvailable
	if ev.gen == 0 && !ev.registered {
		// Pushed state can be built before a claim or before its heartbeat reply.
		// A cancellation remains valid for the exact lease it names.
		for _, a := range st.Assignments {
			if attempt := s.attempts[a.Lease]; attempt != nil && a.CancelRequested {
				attempt.cancel()
			}
		}
		return nil
	}
	err := s.reconcile(st.heartbeat, ev.gen)
	if err != nil {
		s.healthy = false
		if nodeRejected(err) {
			return err
		}
		s.manager.report(err)
		return nil
	}
	if ev.registered {
		s.reportedResourceVersion = 0
		s.manager.registered()
		return nil
	}
	interval := time.Duration(st.HeartbeatIntervalSeconds) * time.Second
	fresh := 3 * interval
	if st.LeaseTTLSeconds > 0 {
		fresh = max(interval, time.Duration(st.LeaseTTLSeconds)*time.Second/2)
	}
	s.heartbeatDue = time.Now().Add(fresh)
	if s.offerGen != 0 && ev.gen >= s.offerGen {
		s.reportedResourceVersion, s.offerGen = s.offerVersion, 0
	}
	return nil
}
