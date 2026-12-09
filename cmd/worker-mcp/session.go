package main

import (
	"context"
	"encoding/json"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/runtime"
)

// Node session transport (contracts/node-sessions-v1.md). A sessionLink keeps
// one outbound session: WebSocket first, long polling as the fallback. It only
// carries heartbeats and state snapshots; the bridge decides what a snapshot
// means, and every state change stays on HTTP.

const (
	sessionSubprotocol  = "corgi.session.v1"
	sessionDialTimeout  = 10 * time.Second
	sessionWriteTimeout = 10 * time.Second
	sessionCloseTimeout = 2 * time.Second
	holdingBackoffCap   = 2 // seconds, while the node holds an unfinished attempt
	wsBreakLimit        = 3
	wsBreakWindow       = 5 * time.Minute
	defaultPollWait     = 25
	// Room for the assignment and its JSON-encoded manifest in session state.
	sessionStateLimit = maxHTTPBody + 3<<20
)

// sessionTuning lets tests shrink the contract's timers. Zero values select
// the contract defaults.
type sessionTuning struct {
	backoffUnit time.Duration // one second in the 2^n backoff formula
	wsRetry     time.Duration
	minPollGap  time.Duration
	syncTimeout time.Duration
}

func (t sessionTuning) withDefaults() sessionTuning {
	if t.backoffUnit == 0 {
		t.backoffUnit = time.Second
	}
	if t.wsRetry == 0 {
		t.wsRetry = 30 * time.Minute
	}
	if t.minPollGap == 0 {
		t.minPollGap = 250 * time.Millisecond
	}
	if t.syncTimeout == 0 {
		t.syncTimeout = 5 * time.Second
	}
	return t
}

type sessionBeat struct {
	Draining                  bool                         `json:"draining"`
	Leases                    []runtime.Lease              `json:"leases,omitempty"`
	AgentResourceCapabilities *agentresources.Capabilities `json:"agent_resource_capabilities,omitempty"`
}

type sessionState struct {
	Type string `json:"type"`
	Ack  *int64 `json:"ack"`
	nodeBeat
	LeaseTTL      int64 `json:"lease_ttl_seconds"`
	WorkAvailable bool  `json:"work_available"`
	Session       struct {
		SessionID  string `json:"session_id"`
		Epoch      int64  `json:"epoch"`
		Transport  string `json:"transport"`
		WakeReason string `json:"wake_reason"`
	} `json:"session"`
}

// sessionEnd is why a link stopped for good.
type sessionEnd int

const (
	sessionStopped    sessionEnd = iota // cancelled, or nothing left to keep alive
	sessionSuperseded                   // another process owns this node now
	sessionRejected                     // the Gateway refused the node credential
)

type stepKind int

const (
	stepRetry  stepKind = iota // reconnect on the same session
	stepReopen                 // open a new session
	stepPoll                   // switch to long polling
	stepSocket                 // try WebSocket again
	stepSuperseded
	stepRejected
	stepStopped
)

type linkStep struct {
	kind  stepKind
	after time.Duration // Retry-After
}

type syncHeartbeatReq struct {
	beat  sessionBeat
	reply chan syncHeartbeatRes
}

type syncHeartbeatRes struct {
	state sessionState
	code  fault
}

type sessionLink struct {
	gateway   gatewayClient
	tuning    sessionTuning
	beat      func() (sessionBeat, bool) // false: nothing left to keep alive
	states    chan sessionState          // holds only the latest snapshot
	kick      chan struct{}              // local lease state may have changed
	reset     <-chan struct{}            // an external Gateway call failed: redial
	syncReset chan struct{}              // a synchronous heartbeat timed out: redial
	syncReq   chan syncHeartbeatReq      // synchronous heartbeat requests on this session
	done      chan struct{}              // closed when run exits

	// Owned by the goroutine in run; end is written before done closes.
	end        sessionEnd
	sessionID  string
	interval   time.Duration
	failures   int
	fallbacks  int
	breaks     []time.Time
	longPoll   bool
	nextSocket time.Time
}

func newSessionLink(gateway gatewayClient, tuning sessionTuning, interval time.Duration,
	beat func() (sessionBeat, bool), reset <-chan struct{}) *sessionLink {
	return &sessionLink{
		gateway: gateway, tuning: tuning.withDefaults(), interval: interval, beat: beat, reset: reset,
		states: make(chan sessionState, 1), kick: make(chan struct{}, 1),
		syncReset: make(chan struct{}, 1), syncReq: make(chan syncHeartbeatReq), done: make(chan struct{}),
	}
}

func (l *sessionLink) sync(ctx context.Context, beat sessionBeat) (sessionState, fault) {
	reqCtx, cancel := context.WithTimeout(ctx, l.tuning.syncTimeout)
	defer cancel()
	req := syncHeartbeatReq{beat: beat, reply: make(chan syncHeartbeatRes, 1)}
	select {
	case l.syncReq <- req:
	case <-l.done:
		return sessionState{}, l.endFault()
	case <-reqCtx.Done():
		if ctx.Err() == nil {
			poke(l.syncReset)
		}
		return sessionState{}, gatewayUnavailable
	}
	select {
	case res := <-req.reply:
		return res.state, res.code
	case <-l.done:
		select {
		case res := <-req.reply:
			return res.state, res.code
		default:
			return sessionState{}, l.endFault()
		}
	case <-reqCtx.Done():
		if ctx.Err() == nil {
			poke(l.syncReset)
		}
		return sessionState{}, gatewayUnavailable
	}
}

func (l *sessionLink) endFault() fault {
	switch l.end {
	case sessionRejected:
		return unauthenticated
	case sessionSuperseded:
		return staleLease
	default:
		return gatewayUnavailable
	}
}

func (l *sessionLink) endedWithSuperseded() bool {
	select {
	case <-l.done:
		return l.end == sessionSuperseded
	default:
		return false
	}
}

func (l *sessionLink) run(ctx context.Context) sessionEnd {
	defer close(l.done)
	defer l.close()
	finish := func(end sessionEnd) sessionEnd {
		l.end = end
		return end
	}
	for ctx.Err() == nil {
		openCtx, cancel := context.WithTimeout(ctx, sessionDialTimeout)
		opened, status, headers, code := l.gateway.openSession(openCtx, l.fallbacks)
		cancel()
		switch {
		case ctx.Err() != nil:
			return finish(sessionStopped)
		case status == http.StatusUnauthorized:
			return finish(sessionRejected)
		case code != "" || !l.gateway.validSession(opened):
			l.backoff(ctx, retryAfter(status, headers, l.tuning.backoffUnit))
			continue
		}
		l.fallbacks = 0
		l.sessionID = opened.SessionID
		l.interval = time.Duration(opened.Interval) * time.Second
		switch l.serve(ctx, opened) {
		case stepReopen:
			l.backoff(ctx, 0)
		case stepSuperseded:
			l.sessionID = ""
			return finish(sessionSuperseded)
		case stepRejected:
			l.sessionID = ""
			return finish(sessionRejected)
		default:
			return finish(sessionStopped)
		}
	}
	return finish(sessionStopped)
}

// close ends the session without touching its leases.
func (l *sessionLink) close() {
	if l.sessionID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), sessionCloseTimeout)
	defer cancel()
	l.gateway.closeSession(ctx, l.sessionID)
}

// serve runs transports for one session until it must be reopened or ends.
func (l *sessionLink) serve(ctx context.Context, opened sessionOpened) stepKind {
	for ctx.Err() == nil {
		for {
			select {
			case <-l.reset: // from before this connection
			case <-l.syncReset:
			default:
				goto dialed
			}
		}
	dialed:
		var step linkStep
		if l.longPoll {
			step = l.runPoll(ctx, opened)
		} else {
			step = l.runSocket(ctx, opened)
		}
		switch step.kind {
		case stepRetry:
			l.backoff(ctx, step.after)
		case stepPoll:
			l.longPoll = true
			l.nextSocket = time.Now().Add(l.tuning.wsRetry + time.Duration(rand.Float64()*float64(l.tuning.wsRetry)/6))
			l.fallbacks++
		case stepSocket:
			l.longPoll = false
			l.fallbacks++
		case stepReopen:
			l.sessionID = "" // the Gateway no longer serves it
			return stepReopen
		default:
			return step.kind
		}
	}
	return stepStopped
}

// backoff waits random(0, min(30, 2^n)) seconds. While an attempt is held the
// cap is 2 seconds, Retry-After included, so a lease outlives a short outage.
func (l *sessionLink) backoff(ctx context.Context, atLeast time.Duration) {
	delay := l.backoffDelay(atLeast)
	l.failures++
	select {
	case <-ctx.Done():
	case <-time.After(delay):
	}
}

func (l *sessionLink) backoffDelay(atLeast time.Duration) time.Duration {
	ceiling := 30
	if beat, ok := l.beat(); ok && len(beat.Leases) > 0 {
		ceiling = holdingBackoffCap
		atLeast = min(atLeast, holdingBackoffCap*l.tuning.backoffUnit)
	}
	limit := min(ceiling, 1<<min(l.failures, 5))
	return max(time.Duration(rand.Float64()*float64(limit)*float64(l.tuning.backoffUnit)), atLeast)
}

func retryAfter(status int, headers http.Header, unit time.Duration) time.Duration {
	if status != http.StatusTooManyRequests && status != http.StatusServiceUnavailable {
		return 0
	}
	seconds, err := strconv.Atoi(headers.Get("Retry-After"))
	if err != nil || seconds <= 0 {
		return 0
	}
	return time.Duration(min(seconds, 300)) * unit
}

// refused maps a Gateway error on an established session to the next step.
func (l *sessionLink) refused(status int, headers http.Header, body []byte) linkStep {
	var envelope struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &envelope)
	switch {
	case status == http.StatusUnauthorized:
		return linkStep{kind: stepRejected}
	case envelope.Error.Code == "session_superseded":
		return linkStep{kind: stepSuperseded}
	case envelope.Error.Code == "session_expired", status == http.StatusNotFound,
		status == http.StatusBadRequest, envelope.Error.Code == string(invalidState):
		return linkStep{kind: stepReopen}
	}
	return linkStep{kind: stepRetry, after: retryAfter(status, headers, l.tuning.backoffUnit)}
}

func (l *sessionLink) deliver(state sessionState) {
	if validHeartbeatInterval(state.Interval) {
		l.interval = time.Duration(state.Interval) * time.Second
	}
	l.failures = 0
	for {
		select {
		case l.states <- state:
			return
		default:
		}
		select {
		case <-l.states:
		default:
		}
	}
}

// ---- WebSocket ----

func (l *sessionLink) runSocket(ctx context.Context, opened sessionOpened) linkStep {
	client := *l.gateway.client
	client.Timeout = 0 // the dial honors its context; a client timeout would cut the stream
	dialCtx, cancelDial := context.WithTimeout(ctx, sessionDialTimeout)
	conn, resp, err := websocket.Dial(dialCtx, l.gateway.rootURL()+opened.Transports.WebSocket, &websocket.DialOptions{
		HTTPClient:   &client,
		HTTPHeader:   http.Header{"Authorization": {"Bearer " + l.gateway.token}},
		Subprotocols: []string{sessionSubprotocol},
	})
	cancelDial()
	if err != nil {
		switch {
		case ctx.Err() != nil:
			return linkStep{kind: stepStopped}
		case resp == nil:
			return l.broke()
		}
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusConflict, http.StatusNotFound,
			http.StatusTooManyRequests, http.StatusServiceUnavailable:
			var body []byte
			if resp.Body != nil {
				body, _ = io.ReadAll(io.LimitReader(resp.Body, 8192))
			}
			return l.refused(resp.StatusCode, resp.Header, body)
		case http.StatusSwitchingProtocols:
			return l.broke()
		}
		// Proxies answer 400, 403, 426, 502 and the like: long polling still works.
		return linkStep{kind: stepPoll}
	}
	defer conn.CloseNow()
	conn.SetReadLimit(sessionStateLimit)

	connCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	idle := max(45*time.Second, 3*l.interval)
	readDone := make(chan error, 1)
	states := make(chan sessionState)
	go func() {
		for {
			readCtx, stop := context.WithTimeout(connCtx, idle)
			var state sessionState
			err := wsjson.Read(readCtx, conn, &state)
			stop()
			if err != nil {
				readDone <- err
				return
			}
			if state.Type != "state" {
				continue
			}
			select {
			case states <- state:
			case <-connCtx.Done():
				readDone <- connCtx.Err()
				return
			}
		}
	}()

	var (
		seq      int64
		sent     sessionBeat
		received bool
	)
	pending := make(map[int64]syncHeartbeatReq)
	failPending := func(code fault) {
		for k, req := range pending {
			req.reply <- syncHeartbeatRes{code: code}
			delete(pending, k)
		}
	}
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		var (
			beat     sessionBeat
			syncItem *syncHeartbeatReq
		)
		select {
		case <-ctx.Done():
			conn.Close(websocket.StatusNormalClosure, "")
			failPending(gatewayUnavailable)
			return linkStep{kind: stepStopped}
		case <-l.reset:
			failPending(gatewayUnavailable)
			return linkStep{kind: stepRetry}
		case <-l.syncReset:
			failPending(gatewayUnavailable)
			return linkStep{kind: stepRetry}
		case state := <-states:
			received, l.breaks = true, nil
			state.nodeBeat.fromSession = true
			l.failures = 0
			if validHeartbeatInterval(state.Interval) {
				l.interval = time.Duration(state.Interval) * time.Second
			}
			if state.Ack != nil {
				if req, ok := pending[*state.Ack]; ok {
					delete(pending, *state.Ack)
					req.reply <- syncHeartbeatRes{state: state}
					continue
				}
			}
			l.deliver(state)
			continue
		case err := <-readDone:
			step := l.socketClosed(ctx, err, received)
			failPending(socketCloseFault(err, step))
			return step
		case req := <-l.syncReq:
			beat = req.beat
			syncItem = &req
		case <-l.kick:
			var ok bool
			beat, ok = l.beat()
			if !ok {
				conn.Close(websocket.StatusNormalClosure, "")
				failPending(gatewayUnavailable)
				return linkStep{kind: stepStopped}
			}
			if seq > 0 && reflect.DeepEqual(beat, sent) {
				continue
			}
		case <-timer.C:
			var ok bool
			beat, ok = l.beat()
			if !ok {
				conn.Close(websocket.StatusNormalClosure, "")
				failPending(gatewayUnavailable)
				return linkStep{kind: stepStopped}
			}
		}
		seq++
		if syncItem == nil {
			sent = beat
		} else {
			pending[seq] = *syncItem
		}
		writeCtx, stop := context.WithTimeout(connCtx, sessionWriteTimeout)
		err := wsjson.Write(writeCtx, conn, struct {
			Type string `json:"type"`
			Seq  int64  `json:"seq"`
			sessionBeat
		}{"heartbeat", seq, beat})
		stop()
		if err != nil {
			// A close frame explains a failed write; give the reader a moment to see it.
			select {
			case readErr := <-readDone:
				err = readErr
			case <-time.After(200 * time.Millisecond):
			}
			step := l.socketClosed(ctx, err, received)
			failPending(socketCloseFault(err, step))
			return step
		}
		timer.Reset(max(l.interval, time.Second))
	}
}

func socketCloseFault(err error, step linkStep) fault {
	switch step.kind {
	case stepRejected:
		return unauthenticated
	case stepSuperseded:
		return staleLease
	}
	if websocket.CloseStatus(err) == 4400 {
		return invalidRequest
	}
	return gatewayUnavailable
}

func (l *sessionLink) socketClosed(ctx context.Context, err error, received bool) linkStep {
	if ctx.Err() != nil {
		return linkStep{kind: stepStopped}
	}
	switch websocket.CloseStatus(err) {
	case 4001:
		return linkStep{kind: stepRejected}
	case 4009:
		return linkStep{kind: stepSuperseded}
	case 4010, 4400:
		return linkStep{kind: stepReopen}
	case 4011:
		return linkStep{kind: stepPoll}
	case websocket.StatusGoingAway, websocket.StatusTryAgainLater:
		return linkStep{kind: stepRetry}
	}
	if received {
		return linkStep{kind: stepRetry}
	}
	return l.broke()
}

// broke records an abnormal break without any state in between. Three within
// five minutes switch to long polling.
func (l *sessionLink) broke() linkStep {
	now := time.Now()
	l.breaks = slices.DeleteFunc(l.breaks, func(t time.Time) bool { return now.Sub(t) >= wsBreakWindow })
	l.breaks = append(l.breaks, now)
	if len(l.breaks) < wsBreakLimit {
		return linkStep{kind: stepRetry}
	}
	l.breaks = nil
	return linkStep{kind: stepPoll}
}

// ---- Long poll ----

type pollReply struct {
	status  int
	headers http.Header
	body    []byte
	ok      bool
}

func (l *sessionLink) runPoll(ctx context.Context, opened sessionOpened) linkStep {
	wait := opened.PollWaitMax
	if wait <= 0 {
		wait = defaultPollWait
	}
	wait = min(wait, 60)
	client := *l.gateway.client
	client.Timeout = 0
	endpoint := l.gateway.rootURL() + opened.Transports.LongPoll
	var pendingSync *syncHeartbeatReq
	failSync := func(code fault) {
		if pendingSync != nil {
			pendingSync.reply <- syncHeartbeatRes{code: code}
			pendingSync = nil
		}
	}
	for ctx.Err() == nil {
		if pendingSync == nil {
			select {
			case req := <-l.syncReq:
				pendingSync = &req
			default:
			}
		}
		if pendingSync == nil && time.Now().After(l.nextSocket) {
			return linkStep{kind: stepSocket}
		}
		var (
			beat    sessionBeat
			reqWait int64
			syncing = pendingSync != nil
		)
		if syncing {
			beat = pendingSync.beat
			reqWait = 1
		} else {
			var ok bool
			beat, ok = l.beat()
			if !ok {
				return linkStep{kind: stepStopped}
			}
			reqWait = wait
		}
		started := time.Now()
		pollCtx, cancel := context.WithTimeout(ctx, time.Duration(reqWait)*time.Second+sessionDialTimeout)
		done := make(chan pollReply, 1)
		go func() {
			status, headers, body, ok := postBoundedJSON(pollCtx, &client, endpoint, l.gateway.token, "", struct {
				sessionBeat
				WaitSeconds int64 `json:"wait_seconds"`
			}{beat, reqWait}, sessionStateLimit)
			done <- pollReply{status, headers, body, ok}
		}()
		var reply pollReply
		restart, reset, preempted := false, false, false
	waiting:
		for {
			var syncCh <-chan syncHeartbeatReq
			if !syncing && !reset && !restart && pendingSync == nil {
				syncCh = l.syncReq
			}
			select {
			case reply = <-done:
				break waiting
			case <-l.reset:
				reset = true
				cancel()
			case <-l.syncReset:
				reset = true
				cancel()
			case req := <-syncCh:
				pendingSync = &req
				preempted = true
				cancel()
			case <-l.kick:
				if !syncing {
					if next, ok := l.beat(); !ok || !reflect.DeepEqual(next, beat) {
						restart = true
						cancel()
					}
				}
			}
		}
		cancel()
		switch {
		case ctx.Err() != nil:
			failSync(gatewayUnavailable)
			return linkStep{kind: stepStopped}
		case reset:
			failSync(gatewayUnavailable)
			return linkStep{kind: stepRetry}
		case preempted:
			if reply.status != 0 && reply.status != http.StatusOK {
				step := l.refused(reply.status, reply.headers, reply.body)
				if step.kind == stepRejected || step.kind == stepSuperseded || step.kind == stepReopen {
					failSync(pollRefusedFault(reply.status, step))
					return step
				}
			}
			continue
		case restart:
			continue
		case reply.status != http.StatusOK:
			step := l.refused(reply.status, reply.headers, reply.body)
			failSync(pollRefusedFault(reply.status, step))
			return step
		}
		var state sessionState
		if !reply.ok || json.Unmarshal(reply.body, &state) != nil {
			failSync(gatewayUnavailable)
			return linkStep{kind: stepRetry}
		}
		state.nodeBeat.fromSession = true
		if reply.headers.Get(agentresources.ProtocolHeader) == "1" {
			state.nodeBeat.resourceProtocol = true
			state.nodeBeat.policyProtocol = reply.headers.Get(agentresources.PolicyProtocolHeader) == "2"
		}
		if syncing {
			l.failures = 0
			if validHeartbeatInterval(state.Interval) {
				l.interval = time.Duration(state.Interval) * time.Second
			}
			req := pendingSync
			pendingSync = nil
			req.reply <- syncHeartbeatRes{state: state}
		} else {
			l.deliver(state)
		}
		if pendingSync == nil {
			// A cancellation or lease mismatch makes every poll answer at once, so
			// pace those at the heartbeat interval instead of spinning.
			gap := l.tuning.minPollGap
			if !syncing && unsettled(beat.Leases, state.Assignments) {
				gap = max(gap, l.interval)
			}
			if rem := gap - time.Since(started); rem > 0 {
				timer := time.NewTimer(rem)
				select {
				case <-ctx.Done():
					timer.Stop()
				case <-l.kick: // the next poll reads the heartbeat content afresh
					timer.Stop()
				case req := <-l.syncReq:
					timer.Stop()
					pendingSync = &req
				case <-timer.C:
				}
			}
		}
	}
	failSync(gatewayUnavailable)
	return linkStep{kind: stepStopped}
}

func pollRefusedFault(status int, step linkStep) fault {
	switch step.kind {
	case stepRejected:
		return unauthenticated
	case stepSuperseded:
		return staleLease
	}
	if status == http.StatusBadRequest {
		return invalidRequest
	}
	return gatewayUnavailable
}

func (l *sessionLink) signal() { poke(l.kick) }

func unsettled(leases []runtime.Lease, assignments []assignment) bool {
	return len(leases) != len(assignments) || slices.ContainsFunc(assignments, func(a assignment) bool {
		return a.CancelRequested || !slices.Contains(leases, a.Lease)
	})
}

// ---- Gateway endpoints ----

type sessionOpened struct {
	SessionID  string `json:"session_id"`
	Transports struct {
		WebSocket string `json:"websocket"`
		LongPoll  string `json:"long_poll"`
	} `json:"transports"`
	Interval    int64 `json:"heartbeat_interval_seconds"`
	PollWaitMax int64 `json:"poll_wait_max_seconds"`
}

// validSession keeps the credential on this node's own session routes.
func (g gatewayClient) validSession(s sessionOpened) bool {
	root := "/v1" + g.nodePath + "/sessions/" + url.PathEscape(s.SessionID)
	return identifier.MatchString(s.SessionID) && s.Transports.WebSocket == root+"/stream" &&
		s.Transports.LongPoll == root+"/poll" && validHeartbeatInterval(s.Interval) && s.Interval <= 3600
}
