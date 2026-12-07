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

// notify wakes the session loop after a worker finishes. It never blocks.
func (s *nodeSession) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// sessionBeat builds the heartbeat content for the current local state. The
// degrade level mirrors the legacy fallbacks for Gateways that reject the
// agent-resource capability offer.
func (s *nodeSession) sessionBeat(draining bool) sessionBeat {
	leases, readiness := s.heartbeatInputs(draining)
	sort.Slice(leases, func(i, j int) bool {
		if leases[i].AttemptID != leases[j].AttemptID {
			return leases[i].AttemptID < leases[j].AttemptID
		}
		return leases[i].LeaseVersion < leases[j].LeaseVersion
	})
	caps := readiness.AgentResourceCapabilities
	switch {
	case caps == nil:
	case s.offerLevel >= 2:
		readiness.AgentResourceCapabilities = nil
	case s.offerLevel == 1 && len(caps.RuntimeCapabilities) != 0:
		readiness.AgentResourceCapabilities = textResourceCapabilities()
	}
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
// timer. legacy reports that the Gateway has no sessions.
func (s *nodeSession) runSession(ctx context.Context) (rejected error, legacy bool) {
	for ctx.Err() == nil {
		if rejected, legacy = s.drainEvents(); rejected != nil || legacy {
			return rejected, legacy
		}
		if s.healthy && !time.Now().Before(s.heartbeatDue) {
			s.healthy = false // no state within the freshness window
		}
		s.collect()
		if rejected = s.finish(ctx); rejected != nil {
			return rejected, false
		}
		s.publish(false, false)
		if s.healthy && s.canClaim(ctx) {
			before := len(s.attempts)
			s.lastClaim = time.Now()
			if rejected = s.claim(ctx); rejected != nil {
				return rejected, false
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
		if rejected, legacy = s.waitSession(ctx); rejected != nil || legacy {
			return rejected, legacy
		}
	}
	return nil, false
}

func (s *nodeSession) canClaim(ctx context.Context) bool {
	now := time.Now()
	return ctx.Err() == nil && len(s.attempts) < s.manager.config.Capacity && !s.hasOrphans() &&
		!now.Before(s.claimRetryAt) && (s.workHint || now.Sub(s.lastClaim) >= claimSafetyInterval)
}

func (s *nodeSession) drainEvents() (error, bool) {
	for {
		select {
		case ev := <-s.link.events:
			if rejected, legacy := s.handleEvent(ev); rejected != nil || legacy {
				return rejected, legacy
			}
		default:
			return nil, false
		}
	}
}

func (s *nodeSession) waitSession(ctx context.Context) (error, bool) {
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
	return nil, false
}

// pulseSession sends one heartbeat through the session and waits for the state
// that answers it. Draining and shutdown use it the way /heartbeat was used.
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
			rejected, legacy := s.handleEvent(ev)
			if rejected != nil {
				return rejected
			}
			if legacy {
				return s.pulse(ctx, draining)
			}
			if ev.state != nil && ev.gen >= gen {
				return nil
			}
		}
	}
}

// handleEvent applies one link event to the node's local state.
func (s *nodeSession) handleEvent(ev sessionEvent) (rejected error, legacy bool) {
	switch {
	case ev.unsupported:
		s.link.stop()
		s.link = nil
		return nil, true
	case ev.err != nil:
		return ev.err, false
	case ev.beatRejected:
		if s.offerLevel >= 2 {
			return &APIError{Status: 400, Code: "invalid_request"}, false
		}
		s.offerLevel++
		s.offerGen = 0
		return nil, false
	case ev.state == nil:
		return nil, false
	}
	st := ev.state
	err := s.reconcile(st.heartbeat)
	if err != nil {
		s.healthy = false
		if nodeRejected(err) {
			return err, false
		}
		s.manager.report(err)
		return nil, false
	}
	if ev.registered {
		s.reportedResourceVersion = 0
		s.manager.registered()
		return nil, false
	}
	interval := time.Duration(st.HeartbeatIntervalSeconds) * time.Second
	fresh := 3 * interval
	if st.LeaseTTLSeconds > 0 {
		fresh = max(interval, time.Duration(st.LeaseTTLSeconds)*time.Second/2)
	}
	s.heartbeatDue = time.Now().Add(fresh)
	s.workHint = s.workHint || st.WorkAvailable
	if s.offerGen != 0 && ev.gen >= s.offerGen {
		s.reportedResourceVersion, s.offerGen = s.offerVersion, 0
	}
	return nil, false
}
