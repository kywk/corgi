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
	// Room for the assignment and its JSON-encoded manifest, as on /heartbeat.
	sessionStateLimit = maxHTTPBody + 3<<20
)

// sessionTuning lets tests shrink the contract's timers. Zero values select
// the contract defaults.
type sessionTuning struct {
	backoffUnit time.Duration // one second in the 2^n backoff formula
	wsRetry     time.Duration
	minPollGap  time.Duration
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
	return t
}

type sessionBeat struct {
	Draining bool            `json:"draining"`
	Leases   []runtime.Lease `json:"leases,omitempty"`
}

type sessionState struct {
	Type string `json:"type"`
	nodeBeat
	LeaseTTL      int64 `json:"lease_ttl_seconds"`
	WorkAvailable bool  `json:"work_available"`
}

// sessionEnd is why a link stopped for good.
type sessionEnd int

const (
	sessionStopped     sessionEnd = iota // cancelled, or nothing left to keep alive
	sessionUnsupported                   // the Gateway has no node sessions
	sessionSuperseded                    // another process owns this node now
	sessionRejected                      // the Gateway refused the node credential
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

type sessionLink struct {
	gateway gatewayClient
	tuning  sessionTuning
	beat    func() (sessionBeat, bool) // false: nothing left to keep alive
	states  chan sessionState          // holds only the latest snapshot
	kick    chan struct{}              // local lease state may have changed
	reset   <-chan struct{}            // an HTTP request failed: redial

	// Owned by the goroutine in run.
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
	}
}

func (l *sessionLink) run(ctx context.Context) sessionEnd {
	defer l.close()
	for ctx.Err() == nil {
		openCtx, cancel := context.WithTimeout(ctx, sessionDialTimeout)
		opened, status, headers, code := l.gateway.openSession(openCtx, l.fallbacks)
		cancel()
		switch {
		case ctx.Err() != nil:
			return sessionStopped
		case status == http.StatusUnauthorized:
			return sessionRejected
		case status == http.StatusNotFound:
			// Opening answers 404 only when the Gateway has no node sessions,
			// including after a rollback to an older release.
			return sessionUnsupported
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
			return sessionSuperseded
		case stepRejected:
			l.sessionID = ""
			return sessionRejected
		default:
			return sessionStopped
		}
	}
	return sessionStopped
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
		select {
		case <-l.reset: // from before this connection
		default:
		}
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
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		periodic := false
		select {
		case <-ctx.Done():
			conn.Close(websocket.StatusNormalClosure, "")
			return linkStep{kind: stepStopped}
		case <-l.reset:
			return linkStep{kind: stepRetry}
		case state := <-states:
			received, l.breaks = true, nil
			l.deliver(state)
			continue
		case err := <-readDone:
			return l.socketClosed(ctx, err, received)
		case <-l.kick:
		case <-timer.C:
			periodic = true
		}
		beat, ok := l.beat()
		if !ok {
			conn.Close(websocket.StatusNormalClosure, "")
			return linkStep{kind: stepStopped}
		}
		if !periodic && seq > 0 && reflect.DeepEqual(beat, sent) {
			continue
		}
		seq++
		sent = beat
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
			return l.socketClosed(ctx, err, received)
		}
		timer.Reset(max(l.interval, time.Second))
	}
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
	for ctx.Err() == nil {
		if time.Now().After(l.nextSocket) {
			return linkStep{kind: stepSocket}
		}
		beat, ok := l.beat()
		if !ok {
			return linkStep{kind: stepStopped}
		}
		started := time.Now()
		pollCtx, cancel := context.WithTimeout(ctx, time.Duration(wait)*time.Second+sessionDialTimeout)
		done := make(chan pollReply, 1)
		go func() {
			status, headers, body, ok := postBoundedJSON(pollCtx, &client, endpoint, l.gateway.token, "", struct {
				sessionBeat
				WaitSeconds int64 `json:"wait_seconds"`
			}{beat, wait}, sessionStateLimit)
			done <- pollReply{status, headers, body, ok}
		}()
		var reply pollReply
		restart, reset := false, false
	waiting:
		for {
			select {
			case reply = <-done:
				break waiting
			case <-l.reset:
				reset = true
				cancel()
			case <-l.kick:
				if next, ok := l.beat(); !ok || !reflect.DeepEqual(next, beat) {
					restart = true
					cancel()
				}
			}
		}
		cancel()
		switch {
		case ctx.Err() != nil:
			return linkStep{kind: stepStopped}
		case reset:
			return linkStep{kind: stepRetry}
		case restart:
			continue
		case reply.status != http.StatusOK:
			return l.refused(reply.status, reply.headers, reply.body)
		}
		var state sessionState
		if !reply.ok || json.Unmarshal(reply.body, &state) != nil {
			return linkStep{kind: stepRetry}
		}
		l.deliver(state)
		// A cancellation or lease mismatch makes every poll answer at once, so
		// pace those at the heartbeat interval instead of spinning.
		gap := l.tuning.minPollGap
		if unsettled(beat.Leases, state.Assignments) {
			gap = max(gap, l.interval)
		}
		select {
		case <-ctx.Done():
		case <-l.kick: // the next poll reads the heartbeat content afresh
		case <-time.After(gap - time.Since(started)):
		}
	}
	return linkStep{kind: stepStopped}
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
