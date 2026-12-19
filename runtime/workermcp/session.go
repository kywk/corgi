package workermcp

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"net/http"
	"strconv"
	"time"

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
	Draining bool            `json:"draining"`
	Leases   []runtime.Lease `json:"leases,omitempty"`
}

type sessionState struct {
	Type string `json:"type"`
	Ack  *int64 `json:"ack"`
	nodeBeat
	WorkAvailable bool `json:"work_available"`
	Session       struct {
		WakeReason string `json:"wake_reason"`
	} `json:"session"`
	syncReply bool
}

const sessionSuperseded fault = "session_superseded"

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
	ctx   context.Context
	reply chan syncHeartbeatRes
}

type syncHeartbeatRes struct {
	state sessionState
	code  fault
}

type sessionLink struct {
	gateway gatewayClient
	tuning  sessionTuning
	beat    func() (sessionBeat, bool) // false: nothing left to keep alive
	states  chan sessionState          // holds only the latest snapshot
	kick    chan struct{}              // local lease state may have changed
	syncReq chan syncHeartbeatReq      // synchronous heartbeat requests on this session
	done    chan struct{}              // closed when run exits

	// Owned by the goroutine in run; end is written before done closes.
	end        fault
	sessionID  string
	interval   time.Duration
	failures   int
	fallbacks  int
	breaks     []time.Time
	longPoll   bool
	nextSocket time.Time
}

func newSessionLink(gateway gatewayClient, tuning sessionTuning, interval time.Duration,
	beat func() (sessionBeat, bool)) *sessionLink {
	return &sessionLink{
		gateway: gateway, tuning: tuning.withDefaults(), interval: interval, beat: beat,
		states: make(chan sessionState, 1), kick: make(chan struct{}, 1),
		syncReq: make(chan syncHeartbeatReq), done: make(chan struct{}),
	}
}

func (l *sessionLink) sync(ctx context.Context) (sessionState, fault) {
	reqCtx, cancel := context.WithTimeout(ctx, l.tuning.syncTimeout)
	defer cancel()
	req := syncHeartbeatReq{ctx: reqCtx, reply: make(chan syncHeartbeatRes, 1)}
	select {
	case l.syncReq <- req:
	case <-l.done:
		return sessionState{}, l.endFault()
	case <-reqCtx.Done():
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
		return sessionState{}, gatewayUnavailable
	}
}

func (l *sessionLink) endFault() fault {
	if l.end != "" {
		return l.end
	}
	return gatewayUnavailable
}

func (l *sessionLink) run(ctx context.Context) {
	defer close(l.done)
	defer l.close()
	for ctx.Err() == nil {
		openCtx, cancel := context.WithTimeout(ctx, sessionDialTimeout)
		opened, status, headers, code := l.gateway.openSession(openCtx, l.fallbacks)
		cancel()
		switch {
		case ctx.Err() != nil:
			return
		case status == http.StatusUnauthorized:
			l.end = unauthenticated
			return
		case status == http.StatusNotFound:
			l.end = invalidState
			return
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
			l.end = sessionSuperseded
			return
		case stepRejected:
			l.sessionID = ""
			l.end = unauthenticated
			return
		default:
			return
		}
	}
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

func (l *sessionLink) confirm(req syncHeartbeatReq, state sessionState) {
	// The heartbeat renews every reported lease, including the other seats
	// sharing the session.
	state.syncReply = true
	l.deliver(state)
	req.reply <- syncHeartbeatRes{state: state}
}
