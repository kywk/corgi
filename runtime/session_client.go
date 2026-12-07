package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/whippet/corgi/internal/agentresources"
)

// Node session client (contracts/node-sessions-v1.md). A sessionLink owns one
// outbound connection to the Gateway: it opens the session, prefers WebSocket,
// falls back to long polling, and delivers full "state" snapshots to the
// Manager loop. State-changing calls (claim, finish, ...) stay on HTTP.

const (
	sessionSubprotocol  = "corgi.session.v1"
	sessionReadIdle     = 45 * time.Second
	sessionWriteTimeout = 10 * time.Second
	sessionReadLimit    = 1 << 20
	sessionOpenTimeout  = 10 * time.Second
	wsBreakLimit        = 3
	wsBreakWindow       = 5 * time.Minute
	wsRetryInterval     = 30 * time.Minute
	defaultPollWait     = 25
)

var (
	errSessionSuperseded = &APIError{Status: http.StatusConflict, Code: "session_superseded"}
	errSessionReopen     = errors.New("reopen node session")
	errSwitchToPoll      = errors.New("switch node session to long poll")
	errSwitchToSocket    = errors.New("switch node session to websocket")
)

// retryAfterError asks the link to wait at least this long before retrying.
type retryAfterError struct {
	err   error
	after time.Duration
}

func (e *retryAfterError) Error() string { return e.err.Error() }
func (e *retryAfterError) Unwrap() error { return e.err }

// sessionTuning lets tests shrink the contract's timers. Zero values select
// the contract defaults.
type sessionTuning struct {
	backoffUnit  time.Duration // one second in the 2^n backoff formula
	wsRetry      time.Duration
	minPollGap   time.Duration
	readIdle     time.Duration
	pollOverhead time.Duration
}

func (t sessionTuning) withDefaults() sessionTuning {
	if t.backoffUnit == 0 {
		t.backoffUnit = time.Second
	}
	if t.wsRetry == 0 {
		t.wsRetry = wsRetryInterval
	}
	if t.minPollGap == 0 {
		t.minPollGap = 250 * time.Millisecond
	}
	if t.readIdle == 0 {
		t.readIdle = sessionReadIdle
	}
	if t.pollOverhead == 0 {
		t.pollOverhead = 10 * time.Second
	}
	return t
}

type sessionOpened struct {
	SessionID  string `json:"session_id"`
	Epoch      int64  `json:"epoch"`
	Transports struct {
		WebSocket string `json:"websocket"`
		LongPoll  string `json:"long_poll"`
	} `json:"transports"`
	HeartbeatIntervalSeconds int64 `json:"heartbeat_interval_seconds"`
	LeaseTTLSeconds          int64 `json:"lease_ttl_seconds"`
	PollWaitMaxSeconds       int64 `json:"poll_wait_max_seconds"`
	ModelCallTimeoutSeconds  int64 `json:"model_call_timeout_seconds"`
}

// sessionBeat is the heartbeat content: the same fields as /heartbeat.
type sessionBeat struct {
	nodeReadiness
	Draining bool    `json:"draining"`
	Leases   []Lease `json:"leases"`
}

// sessionState is one Gateway snapshot. It is always the complete latest state.
type sessionState struct {
	Type string `json:"type"`
	Ack  *int64 `json:"ack"`
	heartbeat
	LeaseTTLSeconds int64 `json:"lease_ttl_seconds"`
	WorkAvailable   bool  `json:"work_available"`
	Session         struct {
		SessionID  string `json:"session_id"`
		Epoch      int64  `json:"epoch"`
		Transport  string `json:"transport"`
		WakeReason string `json:"wake_reason"`
	} `json:"session"`
}

type sessionEvent struct {
	state        *sessionState
	gen          uint64 // beat generation this state answers
	registered   bool   // state came from a re-registration
	err          error  // stop the runtime
	unsupported  bool   // Gateway has no node sessions: use the legacy protocol
	beatRejected bool   // Gateway rejected the heartbeat body
}

type sessionLink struct {
	client   *NodeClient
	tuning   sessionTuning
	register func(context.Context) (heartbeat, error)
	events   chan sessionEvent
	kick     chan struct{}
	done     chan struct{}
	cancel   context.CancelFunc

	mu        sync.Mutex
	beat      sessionBeat
	gen       uint64
	failures  int
	fallbacks int
	opened    *sessionOpened
	resource  bool
	policy    bool
	interval  atomic.Int64 // seconds, from the latest state

	useSocket  bool
	wsBreaks   []time.Time
	nextSocket time.Time
	closedByGW bool
}

func newSessionLink(client *NodeClient, tuning sessionTuning, register func(context.Context) (heartbeat, error)) *sessionLink {
	return &sessionLink{
		client: client, tuning: tuning.withDefaults(), register: register,
		events: make(chan sessionEvent, 16), kick: make(chan struct{}, 1), done: make(chan struct{}),
		useSocket: true,
	}
}

func (l *sessionLink) start(ctx context.Context) {
	ctx, l.cancel = context.WithCancel(ctx)
	go l.run(ctx)
}

// stop ends the link and, unless the Gateway already closed the session,
// closes it without touching leases.
func (l *sessionLink) stop() {
	l.cancel()
	<-l.done
	l.mu.Lock()
	opened, gone := l.opened, l.closedByGW
	l.mu.Unlock()
	if opened != nil && !gone {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		l.client.closeSession(ctx, opened.SessionID)
	}
}

// publish records the heartbeat content to send and wakes the transport. An
// unchanged beat is not re-sent unless force is set. It returns the generation
// that a state must reach to reflect this beat.
func (l *sessionLink) publish(beat sessionBeat, force bool) uint64 {
	l.mu.Lock()
	if !force && l.gen != 0 && reflect.DeepEqual(beat, l.beat) {
		gen := l.gen
		l.mu.Unlock()
		return gen
	}
	l.beat = beat
	l.gen++
	gen := l.gen
	l.mu.Unlock()
	select {
	case l.kick <- struct{}{}:
	default:
	}
	return gen
}

func (l *sessionLink) snapshot() (sessionBeat, uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.beat, l.gen
}

func (l *sessionLink) run(ctx context.Context) {
	defer close(l.done)
	registered := false
	for ctx.Err() == nil {
		opened, headers, err := l.open(ctx)
		openFailed := err != nil
		if err == nil {
			registered = false
			l.mu.Lock()
			l.opened, l.closedByGW = opened, false
			l.resource = headers.Get(agentresources.ProtocolHeader) == "1"
			l.policy = headers.Get(agentresources.PolicyProtocolHeader) == "2"
			l.mu.Unlock()
			l.interval.Store(opened.HeartbeatIntervalSeconds)
			err = l.serve(ctx, opened)
		}
		if ctx.Err() != nil {
			return
		}
		var apiErr *APIError
		switch {
		case errors.Is(err, errSessionReopen):
			err = nil
		case openFailed && errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound:
			// Opening a session answers 404 only when the Gateway has no node
			// sessions, including after a rollback to an older release.
			l.send(ctx, sessionEvent{unsupported: true})
			return
		case errors.As(err, &apiErr) && apiErr.Code == "invalid_state" && !registered:
			// The node lost its registration: register again, then reopen.
			registered = true
			h, regErr := l.register(ctx)
			if regErr != nil {
				if registrationRejected(regErr) {
					l.send(ctx, sessionEvent{err: regErr})
					return
				}
				err = regErr
				break
			}
			l.send(ctx, sessionEvent{state: &sessionState{heartbeat: h}, registered: true})
			continue
		case nodeRejected(err) || errors.Is(err, errSessionSuperseded) || errors.Is(err, errNodeIdentity):
			l.send(ctx, sessionEvent{err: err})
			return
		}
		l.sleepBackoff(ctx, err)
	}
}

func (l *sessionLink) send(ctx context.Context, ev sessionEvent) {
	if ev.err == nil && ev.state == nil && !ev.unsupported && !ev.beatRejected {
		return
	}
	select {
	case l.events <- ev:
	case <-ctx.Done():
	}
}

// sleepBackoff waits random(0, min(30, 2^n)) seconds, or the Retry-After the
// Gateway asked for.
func (l *sessionLink) sleepBackoff(ctx context.Context, err error) {
	l.mu.Lock()
	n := l.failures
	if l.failures < 8 {
		l.failures++
	}
	// Holding unfinished attempts: cap the pause at 2 seconds so the lease survives
	// a 45-second outage (contract 1.0.3).
	holding := len(l.beat.Leases) > 0
	l.mu.Unlock()
	ceiling := 30.0
	if holding {
		ceiling = 2
	}
	limit := min(ceiling, float64(uint(1)<<uint(n)))
	d := time.Duration(rand.Float64() * limit * float64(l.tuning.backoffUnit))
	var retry *retryAfterError
	if errors.As(err, &retry) && retry.after > d {
		d = retry.after
		if holding {
			d = min(d, 2*l.tuning.backoffUnit)
		}
	}
	pause(ctx, d)
}

func (l *sessionLink) open(ctx context.Context) (*sessionOpened, http.Header, error) {
	l.mu.Lock()
	fallbacks := l.fallbacks
	l.fallbacks = 0
	l.mu.Unlock()
	var opened sessionOpened
	ctx, cancel := context.WithTimeout(ctx, sessionOpenTimeout)
	defer cancel()
	_, headers, err := l.client.post(ctx, "/sessions", struct {
		ProtocolVersion    int    `json:"protocol_version"`
		ClientName         string `json:"client_name"`
		ClientVersion      string `json:"client_version"`
		TransportFallbacks int    `json:"transport_fallbacks"`
	}{1, "corgi-node", "1", fallbacks}, &opened)
	if err != nil {
		return nil, nil, err
	}
	root := "/v1/nodes/" + url.PathEscape(l.client.nodeID) + "/sessions/" + url.PathEscape(opened.SessionID)
	if !identifier.MatchString(opened.SessionID) || opened.Transports.WebSocket != root+"/stream" ||
		opened.Transports.LongPoll != root+"/poll" || opened.HeartbeatIntervalSeconds <= 0 ||
		opened.HeartbeatIntervalSeconds > 3600 {
		return nil, nil, errors.New("invalid Gateway session response")
	}
	return &opened, headers, nil
}

// serve runs transports for one session until it must be reopened (returns
// errSessionReopen) or stops (any other error).
func (l *sessionLink) serve(ctx context.Context, opened *sessionOpened) error {
	for ctx.Err() == nil {
		var err error
		if l.useSocket {
			err = l.runSocket(ctx, opened)
		} else {
			err = l.runPoll(ctx, opened)
		}
		switch {
		case err == nil || ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(err, errSwitchToPoll):
			l.useSocket = false
			l.nextSocket = time.Now().Add(l.tuning.wsRetry + time.Duration(rand.Float64()*float64(l.tuning.wsRetry)/6))
			l.mu.Lock()
			l.fallbacks++
			l.mu.Unlock()
		case errors.Is(err, errSwitchToSocket):
			l.useSocket = true
		case errors.Is(err, errSessionReopen), errors.Is(err, errSessionSuperseded), errors.Is(err, errNodeIdentity), nodeRejected(err):
			return err
		default:
			l.sleepBackoff(ctx, err) // transient: retry on the same session
		}
	}
	return ctx.Err()
}

// classify maps a Gateway error on an established session to a link action.
func (l *sessionLink) classify(ctx context.Context, err error, headers http.Header) error {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return err
	}
	switch {
	case apiErr.Code == "session_superseded":
		l.markClosed()
		return errSessionSuperseded
	case apiErr.Code == "session_expired":
		l.markClosed()
		return errSessionReopen
	case apiErr.Status == http.StatusNotFound:
		l.markClosed()
		return errSessionReopen
	case apiErr.Status == http.StatusBadRequest && apiErr.Code == "invalid_request":
		l.send(ctx, sessionEvent{beatRejected: true})
		return errSessionReopen
	case apiErr.Status == http.StatusTooManyRequests || apiErr.Status == http.StatusServiceUnavailable:
		if secs, convErr := strconv.Atoi(headers.Get("Retry-After")); convErr == nil && secs > 0 {
			return &retryAfterError{err: err, after: time.Duration(secs) * l.tuning.backoffUnit}
		}
	}
	return err
}

func (l *sessionLink) markClosed() {
	l.mu.Lock()
	l.closedByGW = true
	l.mu.Unlock()
}

func (l *sessionLink) emit(ctx context.Context, st *sessionState, gen uint64, headers http.Header) {
	if st.Session.SessionID != "" && l.opened != nil && st.Session.SessionID != l.opened.SessionID {
		return
	}
	l.mu.Lock()
	l.failures = 0
	if headers != nil {
		if v := headers.Get(agentresources.ProtocolHeader); v != "" {
			l.resource = v == "1"
		}
		if v := headers.Get(agentresources.PolicyProtocolHeader); v != "" {
			l.policy = v == "2"
		}
	}
	st.resourceProtocol, st.policyProtocol = l.resource, l.policy && l.resource
	l.mu.Unlock()
	if st.HeartbeatIntervalSeconds > 0 {
		l.interval.Store(st.HeartbeatIntervalSeconds)
	} else {
		st.HeartbeatIntervalSeconds = l.interval.Load()
	}
	l.send(ctx, sessionEvent{state: st, gen: gen})
}

// ---- WebSocket ----

func (l *sessionLink) runSocket(ctx context.Context, opened *sessionOpened) error {
	httpClient := l.client.client
	httpClient.Timeout = 0 // the dial honors ctx; a client timeout would cut the stream
	dialCtx, cancelDial := context.WithTimeout(ctx, sessionOpenTimeout)
	conn, resp, err := websocket.Dial(dialCtx, l.client.rootURL+opened.Transports.WebSocket, &websocket.DialOptions{
		HTTPClient:   &httpClient,
		HTTPHeader:   http.Header{"Authorization": []string{"Bearer " + l.client.token}},
		Subprotocols: []string{sessionSubprotocol},
	})
	cancelDial()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if resp == nil {
			return l.socketBroke(err) // no HTTP answer: count it like a dropped connection
		}
		return l.upgradeRejected(ctx, resp)
	}
	conn.SetReadLimit(sessionReadLimit)
	defer conn.CloseNow()
	if v := resp.Header.Get(agentresources.ProtocolHeader); v != "" {
		l.mu.Lock()
		l.resource = v == "1"
		l.mu.Unlock()
	}

	var (
		sentMu   sync.Mutex
		sent     = map[int64]uint64{}
		lastAck  atomic.Uint64
		gotState atomic.Bool
	)
	connCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	readErr := make(chan error, 1)
	go func() {
		for {
			readCtx, stop := context.WithTimeout(connCtx, l.tuning.readIdle)
			var st sessionState
			err := wsjson.Read(readCtx, conn, &st)
			stop()
			if err != nil {
				readErr <- err
				return
			}
			if st.Type != "state" {
				continue
			}
			gen := lastAck.Load()
			if st.Ack != nil {
				sentMu.Lock()
				if g, ok := sent[*st.Ack]; ok {
					gen = g
					lastAck.Store(g)
				}
				sentMu.Unlock()
			}
			if gotState.CompareAndSwap(false, true) {
				l.mu.Lock()
				l.wsBreaks = nil
				l.mu.Unlock()
			}
			st.Session.Transport = "websocket"
			l.emit(connCtx, &st, uint64(gen), nil)
		}
	}()

	var seq int64
	write := func() error {
		beat, gen := l.snapshot()
		seq++
		sentMu.Lock()
		sent[seq] = gen
		delete(sent, seq-64)
		sentMu.Unlock()
		writeCtx, stop := context.WithTimeout(connCtx, sessionWriteTimeout)
		defer stop()
		return wsjson.Write(writeCtx, conn, struct {
			Type string `json:"type"`
			Seq  int64  `json:"seq"`
			sessionBeat
		}{"heartbeat", seq, beat})
	}
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			conn.Close(websocket.StatusNormalClosure, "")
			return ctx.Err()
		case err := <-readErr:
			return l.socketClosed(ctx, err, gotState.Load())
		case <-l.kick:
		case <-timer.C:
		}
		if err := write(); err != nil {
			// A close frame explains the failed write; give the reader a moment to see it.
			select {
			case rerr := <-readErr:
				err = rerr
			case <-time.After(200 * time.Millisecond):
			}
			return l.socketClosed(ctx, err, gotState.Load())
		}
		timer.Reset(time.Duration(max(l.interval.Load(), 1)) * time.Second)
	}
}

func (l *sessionLink) upgradeRejected(ctx context.Context, resp *http.Response) error {
	apiErr := &APIError{Status: resp.StatusCode, Code: "unexpected_response"}
	if resp.Body != nil {
		var envelope struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if wsjsonDecode(resp, &envelope) && identifier.MatchString(envelope.Error.Code) {
			apiErr.Code = envelope.Error.Code
		}
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return apiErr
	case http.StatusConflict, http.StatusNotFound, http.StatusTooManyRequests, http.StatusServiceUnavailable:
		return l.classify(ctx, apiErr, resp.Header)
	}
	// Proxies answer 400, 403, 426, 502 and the like: long poll still works.
	return errSwitchToPoll
}

func (l *sessionLink) socketClosed(ctx context.Context, err error, gotState bool) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	switch websocket.CloseStatus(err) {
	case 4009:
		l.markClosed()
		return errSessionSuperseded
	case 4010:
		l.markClosed()
		return errSessionReopen
	case 4011:
		return errSwitchToPoll
	case 4001:
		return &APIError{Status: http.StatusUnauthorized, Code: "unauthenticated"}
	case 4400:
		l.send(ctx, sessionEvent{beatRejected: true})
		return errSessionReopen
	case 1013, 1001:
		return err
	}
	if gotState {
		return err
	}
	return l.socketBroke(err)
}

// socketBroke records an abnormal break without any state in between. Three
// within five minutes switch to long poll.
func (l *sessionLink) socketBroke(err error) error {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	kept := l.wsBreaks[:0]
	for _, t := range l.wsBreaks {
		if now.Sub(t) < wsBreakWindow {
			kept = append(kept, t)
		}
	}
	l.wsBreaks = append(kept, now)
	if len(l.wsBreaks) >= wsBreakLimit {
		l.wsBreaks = nil
		return errSwitchToPoll
	}
	return err
}

// ---- Long poll ----

func (l *sessionLink) runPoll(ctx context.Context, opened *sessionOpened) error {
	wait := opened.PollWaitMaxSeconds
	if wait <= 0 {
		wait = defaultPollWait
	}
	wait = min(wait, 60)
	for ctx.Err() == nil {
		if time.Now().After(l.nextSocket) {
			l.mu.Lock()
			l.fallbacks++ // the switch back counts like the switch away
			l.mu.Unlock()
			return errSwitchToSocket
		}
		select {
		case <-l.kick:
		default:
		}
		beat, gen := l.snapshot()
		started := time.Now()
		pollCtx, cancel := context.WithTimeout(ctx, time.Duration(wait)*time.Second+l.tuning.pollOverhead)
		var kicked atomic.Bool
		go func() {
			select {
			case <-l.kick:
				kicked.Store(true)
				cancel()
			case <-pollCtx.Done():
			}
		}()
		var st sessionState
		httpClient := l.client.client
		httpClient.Timeout = 0
		_, headers, err := postGateway(pollCtx, &httpClient, l.client.rootURL+opened.Transports.LongPoll, l.client.token, "", struct {
			sessionBeat
			WaitSeconds int64 `json:"wait_seconds"`
		}{beat, wait}, &st)
		cancel()
		if err != nil {
			if kicked.Load() && ctx.Err() == nil {
				continue // new heartbeat content: restart the poll with it
			}
			return l.classify(ctx, err, headers)
		}
		st.Session.Transport = "long_poll"
		l.emit(ctx, &st, gen, headers)
		if gap := l.tuning.minPollGap - time.Since(started); gap > 0 {
			pause(ctx, gap)
		}
	}
	return ctx.Err()
}

// ---- HTTP helpers on NodeClient ----

func (c *NodeClient) closeSession(ctx context.Context, sessionID string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete,
		c.baseURL+c.nodePath+"/sessions/"+url.PathEscape(sessionID), nil)
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if resp, err := c.client.Do(req); err == nil {
		resp.Body.Close()
	}
}

func wsjsonDecode(resp *http.Response, v any) bool {
	defer resp.Body.Close()
	return json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(v) == nil
}
