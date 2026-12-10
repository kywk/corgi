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
	"github.com/whippet/corgi/internal/modelmeter"
)

// Session client (contracts/node-sessions-v1.md). A sessionLink owns one
// outbound connection to the Gateway: it opens the session, prefers WebSocket,
// falls back to long polling, and delivers full "state" snapshots. State-changing
// calls (claim, finish, accept, result) stay on HTTP.

const (
	sessionSubprotocol  = "corgi.session.v1"
	sessionReadIdle     = 45 * time.Second
	sessionWriteTimeout = 10 * time.Second
	sessionReadLimit    = 1 << 20
	sessionOpenTimeout  = 10 * time.Second
	sessionPostTimeout  = 5 * time.Second
	wsBreakLimit        = 3
	wsBreakWindow       = 5 * time.Minute
	wsRetryInterval     = 30 * time.Minute
	defaultPollWait     = 25
)

var (
	errSessionSuperseded = &APIError{Status: http.StatusConflict, Code: "session_superseded"}
	errSessionReopen     = errors.New("reopen session")
	errSwitchToPoll      = errors.New("switch session to long poll")
	errSwitchToSocket    = errors.New("switch session to websocket")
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

type sessionOpenFields struct {
	ProtocolVersion    int    `json:"protocol_version"`
	ClientName         string `json:"client_name"`
	ClientVersion      string `json:"client_version"`
	TransportFallbacks int    `json:"transport_fallbacks"`
}

type sessionPayload struct {
	*sessionBeat
	*providerBeat
}

// sessionState is one Gateway snapshot. It is always the complete latest state.
type sessionState struct {
	Type string `json:"type"`
	Ack  *int64 `json:"ack"`
	heartbeat
	LeaseTTLSeconds int64           `json:"lease_ttl_seconds"`
	WorkAvailable   bool            `json:"work_available"`
	Offers          []providerOffer `json:"offers"`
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
	beatRejected bool   // Gateway rejected the heartbeat body
}

type sessionEndpoint struct {
	root, path, token string
	client            http.Client
	accounting        bool
}

func (e sessionEndpoint) addHeaders(headers http.Header) {
	if e.accounting {
		headers.Set(modelmeter.AccountingHeader, "1")
	}
}

type sessionLink struct {
	endpoint     sessionEndpoint
	tuning       sessionTuning
	openBody     func(int) any
	register     func(context.Context) (heartbeat, error)
	providerBeat func() providerBeat
	accepted     atomic.Bool // Provider has an accepted call awaiting a result receipt.
	events       chan sessionEvent
	kick         chan struct{}
	done         chan struct{}
	cancel       context.CancelFunc

	mu        sync.Mutex
	beat      sessionBeat
	gen       uint64
	failures  int
	fallbacks int
	opened    *sessionOpened
	interval  atomic.Int64 // seconds, from the latest state

	useSocket  bool
	wsBreaks   []time.Time
	nextSocket time.Time
	closedByGW bool
}

func newOutboundLink(endpoint sessionEndpoint, tuning sessionTuning, openBody func(int) any) *sessionLink {
	return &sessionLink{
		endpoint: endpoint, tuning: tuning.withDefaults(), openBody: openBody,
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
		l.endpoint.closeSession(ctx, opened.SessionID)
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
	l.signal()
	return gen
}

func (l *sessionLink) signal() {
	select {
	case l.kick <- struct{}{}:
	default:
	}
}

func (l *sessionLink) snapshot() (sessionPayload, uint64) {
	if l.providerBeat != nil {
		beat := l.providerBeat()
		return sessionPayload{providerBeat: &beat}, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	beat := l.beat
	return sessionPayload{sessionBeat: &beat}, l.gen
}

func (l *sessionLink) run(ctx context.Context) {
	defer close(l.done)
	registered := false
	for ctx.Err() == nil {
		opened, _, err := l.open(ctx)
		if err == nil {
			registered = false
			l.mu.Lock()
			l.opened, l.closedByGW = opened, false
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
		case l.register != nil && errors.As(err, &apiErr) && apiErr.Code == "invalid_state" && !registered:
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
		case l.rejected(err):
			l.send(ctx, sessionEvent{err: err})
			return
		}
		l.sleepBackoff(ctx, err)
	}
}

func (l *sessionLink) rejected(err error) bool {
	return nodeRejected(err) || errors.Is(err, errSessionSuperseded) || l.providerBeat != nil &&
		(hasCode(err, "invalid_state") || hasCode(err, "manager_revision_conflict"))
}

func (l *sessionLink) send(ctx context.Context, ev sessionEvent) {
	if ev.err == nil && ev.state == nil && !ev.beatRejected {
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
	// Keep unfinished attempts and accepted calls within the contract's 2s cap.
	holding := len(l.beat.Leases) > 0 || l.accepted.Load()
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
	ctx, cancel := context.WithTimeout(ctx, sessionPostTimeout)
	defer cancel()
	_, headers, err := postGateway(ctx, &l.endpoint.client, l.endpoint.root+l.endpoint.path+"/sessions",
		l.endpoint.token, "", l.openBody(fallbacks), &opened, func(req *http.Request) { l.endpoint.addHeaders(req.Header) })
	if err != nil {
		return nil, headers, l.retryAfter(err, headers)
	}
	root := l.endpoint.path + "/sessions/" + url.PathEscape(opened.SessionID)
	if !identifier.MatchString(opened.SessionID) || opened.Transports.WebSocket != root+"/stream" ||
		opened.Transports.LongPoll != root+"/poll" || opened.HeartbeatIntervalSeconds <= 0 ||
		opened.HeartbeatIntervalSeconds > 3600 {
		return nil, nil, errors.New("invalid Gateway session response")
	}
	if l.providerBeat != nil {
		// Provider availability has its own fixed 60s window.
		opened.HeartbeatIntervalSeconds = min(opened.HeartbeatIntervalSeconds, 30)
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
		case errors.Is(err, errSessionReopen), l.rejected(err):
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
	case apiErr.Status == http.StatusUnauthorized && l.providerBeat != nil:
		l.markClosed()
		return err
	case apiErr.Status == http.StatusNotFound:
		l.markClosed()
		return errSessionReopen
	case apiErr.Status == http.StatusBadRequest && apiErr.Code == "invalid_request":
		l.send(ctx, sessionEvent{beatRejected: true})
		return errSessionReopen
	}
	return l.retryAfter(err, headers)
}

func (l *sessionLink) retryAfter(err error, headers http.Header) error {
	var apiErr *APIError
	if errors.As(err, &apiErr) && (apiErr.Status == http.StatusTooManyRequests || apiErr.Status == http.StatusServiceUnavailable) {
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

func (l *sessionLink) currentSession(id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.opened != nil && l.opened.SessionID == id && !l.closedByGW
}

func (l *sessionLink) emit(ctx context.Context, opened *sessionOpened, st *sessionState, gen uint64) {
	if st.Session.SessionID != "" && st.Session.SessionID != opened.SessionID {
		return
	}
	l.mu.Lock()
	l.failures = 0
	l.mu.Unlock()
	if st.HeartbeatIntervalSeconds > 0 {
		l.interval.Store(st.HeartbeatIntervalSeconds)
	} else {
		st.HeartbeatIntervalSeconds = l.interval.Load()
	}
	if l.providerBeat != nil && len(st.Offers) == 0 {
		return
	}
	st.Session.SessionID = opened.SessionID
	l.send(ctx, sessionEvent{state: st, gen: gen})
}

// ---- WebSocket ----

func (l *sessionLink) runSocket(ctx context.Context, opened *sessionOpened) error {
	httpClient := l.endpoint.client
	httpClient.Timeout = 0 // the dial honors ctx; a client timeout would cut the stream
	dialCtx, cancelDial := context.WithTimeout(ctx, sessionOpenTimeout)
	headers := http.Header{"Authorization": {"Bearer " + l.endpoint.token}}
	l.endpoint.addHeaders(headers)
	conn, resp, err := websocket.Dial(dialCtx, l.endpoint.root+opened.Transports.WebSocket, &websocket.DialOptions{
		HTTPClient:   &httpClient,
		HTTPHeader:   headers,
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

	var (
		sentMu   sync.Mutex
		sent     = map[int64]uint64{}
		gotState atomic.Bool
	)
	connCtx, cancel := context.WithCancel(ctx)
	readErr := make(chan error, 1)
	readerDone := make(chan struct{})
	defer func() {
		cancel()
		conn.CloseNow()
		<-readerDone
	}()
	go func() {
		defer close(readerDone)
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
			var gen uint64
			if st.Ack != nil {
				sentMu.Lock()
				gen = sent[*st.Ack]
				sentMu.Unlock()
			}
			if gotState.CompareAndSwap(false, true) {
				l.mu.Lock()
				l.wsBreaks = nil
				l.mu.Unlock()
			}
			st.Session.Transport = "websocket"
			l.emit(connCtx, opened, &st, gen)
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
			sessionPayload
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
		return l.classify(ctx, apiErr, resp.Header)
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
		l.markClosed()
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
	if l.providerBeat != nil {
		wait = min(wait, defaultPollWait)
	}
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
		httpClient := l.endpoint.client
		httpClient.Timeout = 0
		_, headers, err := postGateway(pollCtx, &httpClient, l.endpoint.root+opened.Transports.LongPoll, l.endpoint.token, "", struct {
			sessionPayload
			WaitSeconds int64 `json:"wait_seconds"`
		}{beat, wait}, &st, func(req *http.Request) {
			l.endpoint.addHeaders(req.Header)
		})
		cancel()
		if err != nil {
			if kicked.Load() && ctx.Err() == nil {
				continue // new heartbeat content: restart the poll with it
			}
			return l.classify(ctx, err, headers)
		}
		st.Session.Transport = "long_poll"
		l.emit(ctx, opened, &st, gen)
		if gap := l.tuning.minPollGap - time.Since(started); gap > 0 {
			pause(ctx, gap)
		}
	}
	return ctx.Err()
}

func (e sessionEndpoint) closeSession(ctx context.Context, sessionID string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete,
		e.root+e.path+"/sessions/"+url.PathEscape(sessionID), nil)
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+e.token)
	if resp, err := e.client.Do(req); err == nil {
		resp.Body.Close()
	}
}

func wsjsonDecode(resp *http.Response, v any) bool {
	defer resp.Body.Close()
	return json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(v) == nil
}
