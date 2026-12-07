package runtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"regexp"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
)

var resultReference = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/-]{0,511}$`)
var errNodeIdentity = errors.New("Gateway node identity or model route does not match the configuration")

type Status string

const (
	Succeeded    Status = "succeeded"
	Failed       Status = "failed"
	WaitingInput Status = "waiting_input"
	Cancelled    Status = "cancelled"
)

type Outcome struct {
	Status    Status
	ResultRef string
	// Output is the candidate for a successful gateway_verified assignment.
	Output *string
}

// Worker must honor cancellation and stop its resources before returning.
// The Manager considers an attempt reclaimed only after the Worker returns.
// For resource assignments, it verifies and acknowledges the manifest before
// calling the Worker. The manifest supplies the effective text instructions.
type Worker func(context.Context, Assignment) (Outcome, error)

type ManagerConfig struct {
	Capacity      int
	Capabilities  []string
	Kind          string
	ModelRoute    ModelRoute
	ReadyModelIDs []string
	ReadyModels   map[string][]string
	// RuntimeCapabilities enables v2 for a worker configured to honor these
	// capabilities. Gateway independently checks deployment approval.
	RuntimeCapabilities []string
	PollInterval        time.Duration
	ShutdownTimeout     time.Duration
	OnRegistered        func()
	OnControlError      func(error)
	// UseSession opens a node session (WebSocket, long-poll fallback) instead of
	// polling. A Gateway without sessions (404) returns the Manager to the
	// legacy PollInterval protocol.
	UseSession    bool
	sessionTuning sessionTuning
}

type Manager struct {
	client  *NodeClient
	worker  Worker
	config  ManagerConfig
	ready   nodeReadiness
	running atomic.Bool
}

func NewManager(client *NodeClient, worker Worker, config ManagerConfig) (*Manager, error) {
	if client == nil || worker == nil || config.Capacity < 1 || config.PollInterval < 0 || config.ShutdownTimeout < 0 {
		return nil, errors.New("invalid node runtime configuration")
	}
	if (config.Kind == "") != (config.ModelRoute == "") || config.Kind != "" && config.Kind != "manager" && config.Kind != "worker" ||
		config.ModelRoute != "" && config.ModelRoute != ModelRouteGateway && config.ModelRoute != ModelRouteNodeDirect {
		return nil, errors.New("invalid node kind or model route")
	}
	config.Capabilities = append([]string{}, config.Capabilities...)
	if !validIDs(config.Capabilities) || !validIDs(config.ReadyModelIDs) {
		return nil, errors.New("invalid capability or model ID")
	}
	config.RuntimeCapabilities = slices.Clone(config.RuntimeCapabilities)
	slices.Sort(config.RuntimeCapabilities)
	if len(config.RuntimeCapabilities) != 0 {
		if !slices.Contains(config.RuntimeCapabilities, agentresources.LayeredLoad) ||
			slices.ContainsFunc(config.RuntimeCapabilities, func(capability string) bool {
				return capability != agentresources.LayeredLoad && capability != agentresources.GatewayToolsOnly &&
					capability != agentresources.GatewayVerifiedFinish
			}) || len(slices.Compact(slices.Clone(config.RuntimeCapabilities))) != len(config.RuntimeCapabilities) {
			return nil, errors.New("invalid managed resource policy capabilities")
		}
	}
	var ready nodeReadiness
	if config.ModelRoute == ModelRouteNodeDirect {
		if len(config.ReadyModelIDs) != 0 {
			return nil, errors.New("node_direct requires Project-scoped ready models")
		}
		models := make(map[string][]string, len(config.ReadyModels))
		for projectID, ids := range config.ReadyModels {
			if !identifier.MatchString(projectID) || !validIDs(ids) {
				return nil, errors.New("invalid ready model or Project ID")
			}
			models[projectID] = append([]string{}, ids...)
		}
		ready.ReadyModels = &models
	} else {
		if len(config.ReadyModels) != 0 {
			return nil, errors.New("Project-scoped ready models require node_direct")
		}
		models := append([]string{}, config.ReadyModelIDs...)
		ready.ReadyModelIDs = &models
	}
	if config.PollInterval == 0 {
		config.PollInterval = 500 * time.Millisecond
	}
	if config.ShutdownTimeout == 0 {
		config.ShutdownTimeout = 10 * time.Second
	}
	return &Manager{client: client, worker: worker, config: config, ready: ready}, nil
}

func validIDs(ids []string) bool {
	return !slices.ContainsFunc(ids, func(id string) bool { return !identifier.MatchString(id) })
}

type nodeSession struct {
	manager                 *Manager
	attempts                map[Lease]*localAttempt
	claimID                 string
	claimUncertain          bool
	heartbeatDue            time.Time
	healthy                 bool
	resourceProtocol        bool
	policyProtocol          bool
	reportedResourceVersion int
	resourceCapabilities    *agentresources.Capabilities

	link         *sessionLink
	wake         chan struct{}
	workHint     bool
	lastClaim    time.Time
	claimRetryAt time.Time
	offerLevel   int
	offerGen     uint64
	offerVersion int
}

type localAttempt struct {
	guard           *leaseGuard
	done            <-chan workerCompletion
	outcome         Outcome
	missing         bool
	orphan          bool
	policy          *agentresources.PolicyManifest
	project         string
	expires         time.Time
	dispatchNotSent bool
}

type workerCompletion struct {
	outcome         Outcome
	controlError    error
	dispatchNotSent bool
}

// Run registers, reconciles, and polls for assignments. Provision one live
// runtime per node token. Recovered assignments from a prior runtime are
// reclaimed after registration and never executed a second time.
func (m *Manager) Run(ctx context.Context) error {
	if !m.running.CompareAndSwap(false, true) {
		return errors.New("node runtime is already running")
	}
	workCtx, stopWork := context.WithCancel(ctx)
	session := nodeSession{manager: m, attempts: make(map[Lease]*localAttempt), wake: make(chan struct{}, 1)}
	defer func() {
		stopWork()
		session.collect()
		for _, attempt := range session.attempts {
			if attempt.done != nil {
				go session.releaseAfterWorkers()
				return
			}
		}
		m.running.Store(false)
	}()
	for ctx.Err() == nil {
		h, err := m.client.register(ctx, m.config, m.ready)
		if err == nil {
			err = session.reconcile(h)
		}
		if err == nil {
			m.registered()
			if m.config.UseSession {
				session.link = newSessionLink(m.client, m.config.sessionTuning, func(ctx context.Context) (heartbeat, error) {
					return m.client.register(ctx, m.config, m.ready)
				})
				session.link.start(context.WithoutCancel(ctx))
				defer func() {
					if session.link != nil {
						session.link.stop()
					}
				}()
			}
			return session.run(workCtx, stopWork)
		}
		if registrationRejected(err) {
			return err
		}
		m.report(err)
		pause(ctx, m.config.PollInterval)
	}
	return nil
}

func (s *nodeSession) run(ctx context.Context, stopWork context.CancelFunc) error {
	var rejected error
	if s.link != nil {
		var legacy bool
		if rejected, legacy = s.runSession(ctx); legacy {
			rejected = s.runPolling(ctx)
		}
	} else {
		rejected = s.runPolling(ctx)
	}
	stopWork()
	if rejected != nil {
		// An unauthenticated or disabled node can no longer confirm reclamation.
		// Wait for workers to stop before allowing this Manager to be restarted.
		return errors.Join(rejected, s.waitForWorkers(ctx))
	}
	return s.drain(ctx)
}

func (s *nodeSession) runPolling(ctx context.Context) (rejected error) {
	for ctx.Err() == nil {
		if !time.Now().Before(s.heartbeatDue) {
			if rejected = s.pulse(ctx, false); rejected != nil {
				break
			}
		}
		s.collect()
		if rejected = s.finish(ctx); rejected != nil {
			break
		}
		if s.healthy && time.Now().Before(s.heartbeatDue) && len(s.attempts) < s.manager.config.Capacity && !s.hasOrphans() && ctx.Err() == nil {
			if rejected = s.claim(ctx); rejected != nil {
				break
			}
		}
		pause(ctx, min(s.manager.config.PollInterval, time.Until(s.heartbeatDue)))
	}
	return rejected
}

func (s *nodeSession) hasOrphans() bool {
	for _, attempt := range s.attempts {
		if attempt.orphan {
			return true
		}
	}
	return false
}

func (s *nodeSession) claim(ctx context.Context) error {
	if s.claimID == "" {
		var random [16]byte
		if _, err := rand.Read(random[:]); err != nil {
			return err
		}
		s.claimID = hex.EncodeToString(random[:])
	}
	assignment, err := s.manager.client.claim(ctx, s.claimID)
	if err != nil {
		if nodeRejected(err) {
			return err
		}
		s.claimUncertain = !hasCode(err, "stale_lease")
		if !s.claimUncertain {
			s.claimID = ""
		} else {
			s.manager.report(err)
		}
		return nil
	}
	s.claimUncertain = false
	if assignment == nil {
		return nil
	}
	s.claimID = ""
	if _, known := s.attempts[assignment.Lease]; known {
		return nil
	}
	if assignment.CancelRequested || !assignment.ExpiresAt.After(time.Now()) || ctx.Err() != nil {
		s.attempts[assignment.Lease] = &localAttempt{outcome: Outcome{Status: Cancelled}}
		return nil
	}
	guard := newLeaseGuard(ctx, assignment.ExpiresAt)
	done := make(chan workerCompletion, 1)
	s.attempts[assignment.Lease] = &localAttempt{
		guard: guard, done: done, policy: assignment.PolicyResources, project: assignment.ProjectID, expires: assignment.ExpiresAt,
	}
	capabilities := s.resourceCapabilities
	go func() {
		defer s.notify()
		if guard.ctx.Err() != nil {
			done <- workerCompletion{outcome: Outcome{Status: Cancelled}}
			return
		}
		if assignment.HasAgentResources() {
			if err := s.manager.client.loadAgentResources(guard.ctx, assignment, capabilities, s.manager.config.PollInterval); err != nil {
				if guard.ctx.Err() != nil {
					done <- workerCompletion{outcome: Outcome{Status: Cancelled}}
					return
				}
				status := Failed
				if hasCode(err, "stale_lease") || hasCode(err, "policy_denied") || hasCode(err, "resource_policy_emergency_disabled") {
					status = Cancelled
				}
				done <- workerCompletion{outcome: Outcome{Status: status}, controlError: err}
				return
			}
		}
		outcome, err := s.manager.worker(guard.ctx, *assignment)
		var modelErr *directModelError
		var controlErr error
		if errors.As(err, &modelErr) {
			controlErr = modelErr
		}
		if hasCode(err, "resource_policy_emergency_disabled") || modelErr != nil && modelErr.code == "resource_policy_emergency_disabled" {
			outcome = Outcome{Status: Cancelled}
		} else if err != nil || !validOutcome(outcome, assignment.GatewayVerified()) {
			outcome = Outcome{Status: Failed}
		}
		done <- workerCompletion{outcome: outcome, controlError: controlErr,
			dispatchNotSent: errors.Is(err, errWorkbenchModelNotSent)}
	}()
	return nil
}

func validOutcome(outcome Outcome, gatewayVerified bool) bool {
	if gatewayVerified {
		if outcome.Status == Succeeded {
			return outcome.ResultRef == "" && outcome.Output != nil && ValidGatewayOutput(*outcome.Output)
		}
		if outcome.ResultRef != "" {
			return false
		}
	}
	if outcome.Output != nil {
		return false
	}
	if outcome.ResultRef != "" && !resultReference.MatchString(outcome.ResultRef) {
		return false
	}
	switch outcome.Status {
	case Succeeded, WaitingInput, Failed:
		return true
	case Cancelled:
		return outcome.ResultRef == ""
	default:
		return false
	}
}

func (s *nodeSession) pulse(ctx context.Context, draining bool) error {
	if s.link != nil {
		return s.pulseSession(ctx, draining)
	}
	leases, readiness := s.heartbeatInputs(draining)
	return s.pulseLegacy(ctx, draining, leases, readiness)
}

// heartbeatInputs gathers the heartbeat content shared by /heartbeat and the
// session transports.
func (s *nodeSession) heartbeatInputs(draining bool) ([]Lease, nodeReadiness) {
	leases := make([]Lease, 0, len(s.attempts))
	for lease, attempt := range s.attempts {
		if attempt.missing || attempt.outcome.Status == Cancelled || attempt.done != nil && attempt.guard.ctx.Err() != nil ||
			attempt.done == nil && attempt.pendingModel() != nil {
			continue
		}
		leases = append(leases, lease)
	}
	readiness := s.manager.ready
	offer := s.resourceOffer()
	if !draining && offer != nil &&
		(s.resourceCapabilities == nil || offer.ManifestVersions[len(offer.ManifestVersions)-1] != s.reportedResourceVersion) {
		readiness.AgentResourceCapabilities = offer
	}
	return leases, readiness
}

func (s *nodeSession) pulseLegacy(ctx context.Context, draining bool, leases []Lease, readiness nodeReadiness) error {
	h, err := s.manager.client.heartbeat(ctx, draining, readiness, leases)
	if readiness.AgentResourceCapabilities != nil && len(readiness.AgentResourceCapabilities.RuntimeCapabilities) != 0 && hasCode(err, "invalid_request") {
		readiness.AgentResourceCapabilities = textResourceCapabilities()
		h, err = s.manager.client.heartbeat(ctx, draining, readiness, leases)
	}
	if readiness.AgentResourceCapabilities != nil && hasCode(err, "invalid_request") {
		// A different Gateway instance may still be running the legacy API.
		h, err = s.manager.client.heartbeat(ctx, draining, s.manager.ready, leases)
		readiness = s.manager.ready
	}
	registered := false
	if !draining && hasCode(err, "invalid_state") {
		h, err = s.manager.client.register(ctx, s.manager.config, s.manager.ready)
		if registrationRejected(err) {
			return err
		}
		registered = err == nil
		s.reportedResourceVersion = 0
	}
	if err == nil {
		if sent := readiness.AgentResourceCapabilities; !registered && sent != nil {
			s.reportedResourceVersion = sent.ManifestVersions[len(sent.ManifestVersions)-1]
		}
		err = s.reconcile(h)
	}
	if err == nil {
		if registered {
			s.manager.registered()
		}
		return nil
	}
	s.healthy = false
	s.heartbeatDue = time.Now().Add(s.manager.config.PollInterval)
	if nodeRejected(err) {
		return err
	}
	s.manager.report(err)
	return nil
}

func (s *nodeSession) resourceOffer() *agentresources.Capabilities {
	if !s.resourceProtocol {
		return nil
	}
	offer := textResourceCapabilities()
	if s.policyProtocol && len(s.manager.config.RuntimeCapabilities) != 0 {
		offer.ManifestVersions = append(offer.ManifestVersions, agentresources.PolicyVersion)
		offer.RuntimeCapabilities = s.manager.config.RuntimeCapabilities
	}
	return offer
}

func (s *nodeSession) reconcile(h heartbeat) error {
	m := s.manager
	if m.config.ModelRoute != "" && h.Agent.nodeIdentity != (nodeIdentity{m.client.nodeID, m.config.Kind, m.config.ModelRoute}) {
		return errNodeIdentity
	}
	if h.HeartbeatIntervalSeconds <= 0 || h.HeartbeatIntervalSeconds > int64((1<<63-1)/time.Second) {
		return errors.New("Gateway returned an invalid heartbeat interval")
	}
	s.heartbeatDue = time.Now().Add(time.Duration(h.HeartbeatIntervalSeconds) * time.Second)
	s.healthy = true
	s.resourceProtocol = h.resourceProtocol || s.resourceProtocol && h.Agent.AgentResourceCapabilities != nil
	s.policyProtocol = h.policyProtocol && h.resourceProtocol
	s.resourceCapabilities = IntersectResourceCapabilities(s.resourceOffer(), h.Agent.AgentResourceCapabilities)
	remote := make(map[Lease]leaseStatus, len(h.Assignments))
	for _, a := range h.Assignments {
		remote[a.Lease] = a
	}
	for lease, attempt := range s.attempts {
		a, tracked := remote[lease]
		attempt.missing = !tracked
		if !tracked || a.CancelRequested || attempt.policy != nil && !s.resourceCapabilities.SupportsPolicy(attempt.project, attempt.policy) {
			attempt.cancel()
		} else {
			attempt.expires = a.ExpiresAt
			if attempt.done != nil {
				attempt.guard.renew(a.ExpiresAt)
			}
		}
		delete(remote, lease)
	}
	if s.claimUncertain {
		// Retrying the same claim distinguishes a lost response in this session
		// from an orphaned lease left behind by an earlier session.
		return nil
	}
	for lease := range remote {
		s.attempts[lease] = &localAttempt{outcome: Outcome{Status: Cancelled}, orphan: true}
	}
	return nil
}

func (a *localAttempt) cancel() {
	if a.done != nil {
		a.guard.cancel()
	} else {
		a.outcome = Outcome{Status: Cancelled}
		a.dispatchNotSent = false
	}
}

func (s *nodeSession) collect() {
	for lease, attempt := range s.attempts {
		select {
		case result := <-attempt.done:
			outcome := result.outcome
			attempt.dispatchNotSent = result.dispatchNotSent
			if attempt.guard.stop() {
				outcome = Outcome{Status: Cancelled}
				attempt.dispatchNotSent = false
			}
			attempt.done = nil
			attempt.outcome = outcome
			if result.controlError != nil {
				s.manager.report(result.controlError)
			}
		default:
		}
		if attempt.done == nil && attempt.missing && attempt.pendingModel() == nil {
			delete(s.attempts, lease)
		}
	}
}

func (a *localAttempt) pendingModel() *modelReceipt {
	if a.guard == nil {
		return nil
	}
	return a.guard.model
}

func (s *nodeSession) finish(ctx context.Context) error {
	for lease, attempt := range s.attempts {
		if attempt.done != nil || (attempt.outcome.Status == Cancelled && s.workerStillRunning(lease.AttemptID)) {
			continue
		}
		if s.healthy && !time.Now().Before(s.heartbeatDue) {
			break
		}
		if receipt := attempt.pendingModel(); receipt != nil {
			err := s.reconcileModel(ctx, lease, receipt)
			if err != nil {
				s.manager.report(s.manager.client.directModelError(lease, receipt.requestID, modelControlCode(err), 0))
				if modelControlRetryable(err) {
					continue
				}
			}
			attempt.guard.model = nil
		}
		if attempt.missing {
			delete(s.attempts, lease)
			continue
		}
		request := ctx
		release := func() {}
		if attempt.outcome.Output != nil {
			if !attempt.expires.After(time.Now()) {
				attempt.cancel()
			} else if !s.healthy {
				continue
			} else {
				request, release = context.WithDeadline(ctx, attempt.expires)
			}
		}
		err := s.manager.client.finish(request, lease, attempt.outcome, attempt.dispatchNotSent)
		release()
		if err == nil {
			delete(s.attempts, lease)
			continue
		}
		if hasCode(err, "stale_lease") || hasCode(err, "invalid_state") || hasCode(err, "policy_denied") ||
			hasCode(err, "resource_policy_emergency_disabled") {
			attempt.cancel()
		} else if attempt.outcome.Output != nil &&
			(hasCode(err, "resource_policy_step_failed") || hasCode(err, "resource_policy_result_mismatch")) {
			attempt.outcome = Outcome{Status: Failed}
			s.manager.report(err)
		} else if nodeRejected(err) {
			return err
		} else {
			s.manager.report(err)
		}
		// Back off finishing until the next pass so a lost connection cannot
		// starve the heartbeats of other still-running attempts.
		break
	}
	return nil
}

func (s *nodeSession) reconcileModel(ctx context.Context, lease Lease, receipt *modelReceipt) error {
	if s.healthy {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, s.heartbeatDue)
		defer cancel()
	}
	return receipt.reconcile(ctx, s.manager.client, lease)
}

func (s *nodeSession) workerStillRunning(attemptID string) bool {
	for lease, attempt := range s.attempts {
		if lease.AttemptID == attemptID && attempt.done != nil {
			return true
		}
	}
	return false
}

func (s *nodeSession) drain(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.manager.config.ShutdownTimeout)
	defer cancel()
	s.claimUncertain = false
	for {
		if err := s.pulse(ctx, true); err != nil {
			return errors.Join(err, s.waitForWorkers(ctx))
		}
		s.collect()
		if err := s.finish(ctx); err != nil {
			return err
		}
		if len(s.attempts) == 0 && s.healthy {
			return nil
		}
		if ctx.Err() != nil {
			return errors.New("timed out draining the node")
		}
		pause(ctx, s.manager.config.PollInterval)
	}
}

func (s *nodeSession) waitForWorkers(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.manager.config.ShutdownTimeout)
	defer cancel()
	for _, attempt := range s.attempts {
		if attempt.done != nil {
			select {
			case <-attempt.done:
				attempt.guard.stop()
				attempt.done = nil
			case <-ctx.Done():
				return errors.New("timed out stopping the worker")
			}
		}
	}
	return nil
}

func (s *nodeSession) releaseAfterWorkers() {
	for _, attempt := range s.attempts {
		if attempt.done != nil {
			<-attempt.done
			attempt.guard.stop()
		}
	}
	s.manager.running.Store(false)
}

func nodeRejected(err error) bool {
	var apiError *APIError
	return errors.Is(err, errNodeIdentity) || errors.As(err, &apiError) && (apiError.Status == 400 || apiError.Status == 401 || apiError.Status == 403)
}

func registrationRejected(err error) bool {
	return nodeRejected(err) || hasCode(err, "invalid_state") || hasCode(err, "not_found")
}

func (m *Manager) registered() {
	if m.config.OnRegistered != nil {
		m.config.OnRegistered()
	}
}

func (m *Manager) report(err error) {
	if m.config.OnControlError != nil {
		m.config.OnControlError(err)
	}
}

func pause(ctx context.Context, delay time.Duration) {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// The timer keeps local cancellation independent of control-plane requests.
// An acknowledgement received after the old deadline cannot revive a worker.
type leaseGuard struct {
	ctx       context.Context
	cancel    context.CancelFunc
	mu        sync.Mutex
	expiresAt time.Time
	timer     *time.Timer
	model     *modelReceipt // Owned by the worker until it returns.
}

type leaseGuardKey struct{}

func newLeaseGuard(ctx context.Context, expiresAt time.Time) *leaseGuard {
	ctx, cancel := context.WithCancel(ctx)
	guard := &leaseGuard{cancel: cancel}
	guard.ctx = context.WithValue(ctx, leaseGuardKey{}, guard)
	guard.renew(expiresAt)
	return guard
}

func (g *leaseGuard) active() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.ctx.Err() == nil && time.Now().Before(g.expiresAt)
}

func (g *leaseGuard) renew(expiresAt time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	if g.ctx.Err() != nil || !expiresAt.After(now) || !g.expiresAt.IsZero() && !g.expiresAt.After(now) {
		g.cancel()
		return
	}
	if g.timer != nil {
		g.timer.Stop()
	}
	g.expiresAt = expiresAt
	g.timer = time.AfterFunc(time.Until(expiresAt), func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if !g.expiresAt.After(time.Now()) {
			g.cancel()
		}
	})
}

func (g *leaseGuard) stop() (cancelled bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.timer != nil {
		g.timer.Stop()
	}
	cancelled = g.ctx.Err() != nil || !g.expiresAt.After(time.Now())
	g.cancel()
	return cancelled
}
