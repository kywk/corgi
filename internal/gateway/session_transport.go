package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	sessionSubprotocol        = "corgi.session.v1"
	defaultSessionConnections = 10000
	defaultPollWaitMax        = 25 * time.Second
	defaultSessionWrite       = 10 * time.Second
	defaultSessionPing        = 20 * time.Second
	defaultNotifyFallback     = 2 * time.Second
	sessionMessageLimit       = 1 << 20

	// Application close codes reserved by contracts/node-sessions-v1.md.
	closeUnauthenticated   websocket.StatusCode = 4001
	closeSessionSuperseded websocket.StatusCode = 4009
	closeSessionExpired    websocket.StatusCode = 4010
	closeTransportReplaced websocket.StatusCode = 4011
	closeInvalidRequest    websocket.StatusCode = 4400
)

// SessionConfig tunes session transport and notification. Zero values select
// the contract defaults.
type SessionConfig struct {
	// MaxWebSockets and MaxPolls cap open WebSocket connections and hanging
	// long polls per Gateway instance. Beyond them the transport answers 503
	// with Retry-After: 5.
	MaxWebSockets int
	MaxPolls      int
	// PollWaitMax is poll_wait_max_seconds (default 25 seconds).
	PollWaitMax time.Duration
	// NotifyFallback is how often every waiter re-reads its state while the
	// LISTEN connection is down (default 2 seconds).
	NotifyFallback time.Duration
	// WriteTimeout and PingInterval default to 10 and 20 seconds.
	WriteTimeout time.Duration
	PingInterval time.Duration
	// Notifier replaces the PostgreSQL notifier. Tests of OS03 and OS09 inject
	// a MemoryNotifier here.
	Notifier SessionNotifier
}

// SessionRef names one authenticated session.
type SessionRef struct {
	Key       SessionKey
	SessionID string
	Epoch     int64
}

// SessionOutcome is what a SessionHandler returns for one heartbeat or one
// state read. Body is the complete state without the transport fields; the
// transport adds type, ack and session.{session_id,epoch,transport,wake_reason}.
type SessionOutcome struct {
	Body map[string]any
	// Wake is true when the state holds something the client must act on
	// immediately (cancel_requested, a lease mismatch, work_available...). A
	// long poll answers at once instead of hanging, and a recheck that finds
	// nothing is dropped.
	Wake bool
	// Reason overrides the reported wake_reason for a recheck that found work.
	Reason WakeReason
}

// SessionHandler is implemented by the node session (OS03) and the inference
// provider session (OS09). The transport never opens a database connection of
// its own while a client waits; handlers use one only inside these calls.
//
// Handlers return *apiError. The transport maps the codes unauthenticated,
// session_superseded, session_expired and invalid_request to WebSocket close
// codes 4001, 4009, 4010 and 4400; anything else closes with 1011.
type SessionHandler interface {
	// Kind is the identity kind this handler serves, used for metric labels.
	Kind() SessionKind
	// Authorize checks the Bearer token, the path identity, the session id and
	// its epoch. It runs before a WebSocket upgrade or a long poll starts.
	Authorize(r *http.Request) (SessionRef, error)
	// Heartbeat applies the heartbeat body (the raw WebSocket message or poll
	// request body) in the same transaction as /heartbeat, commits, and returns
	// the resulting state.
	Heartbeat(ctx context.Context, ref SessionRef, body json.RawMessage) (SessionOutcome, error)
	// State reads the current state with a read-only query. It runs after a
	// notification, a timeout or a replacement.
	State(ctx context.Context, ref SessionRef, reason WakeReason) (SessionOutcome, error)
}

// sessionTransport owns WebSocket connections and hanging long polls.
type sessionTransport struct {
	cfg      SessionConfig
	leaseTTL time.Duration
	notifier SessionNotifier
	listener *pgNotifier
	// publishReplaced informs other instances; nil without PostgreSQL.
	publishReplaced func(Notification)
	metrics         *sessionMetrics

	mu       sync.Mutex
	websock  int
	polls    int
	active   map[sessionSlot]*sessionHandle
	shutdown chan struct{}
	closed   bool
	wg       sync.WaitGroup
}

type sessionSlot struct {
	key       SessionKey
	sessionID string
}

// sessionHandle is the single active transport of one session.
type sessionHandle struct {
	transport string
	replaced  chan struct{}
}

func newSessionTransport(cfg SessionConfig, leaseTTL time.Duration) *sessionTransport {
	if cfg.MaxWebSockets <= 0 {
		cfg.MaxWebSockets = defaultSessionConnections
	}
	if cfg.MaxPolls <= 0 {
		cfg.MaxPolls = defaultSessionConnections
	}
	if cfg.PollWaitMax <= 0 {
		cfg.PollWaitMax = defaultPollWaitMax
	}
	if cfg.NotifyFallback <= 0 {
		cfg.NotifyFallback = defaultNotifyFallback
	}
	if cfg.WriteTimeout <= 0 {
		cfg.WriteTimeout = defaultSessionWrite
	}
	if cfg.PingInterval <= 0 {
		cfg.PingInterval = defaultSessionPing
	}
	return &sessionTransport{
		cfg: cfg, leaseTTL: leaseTTL, notifier: cfg.Notifier, metrics: newSessionMetrics(),
		active: make(map[sessionSlot]*sessionHandle), shutdown: make(chan struct{}),
	}
}

// Notifier is the seam for code that writes state: call Notify inside the
// writing transaction and Subscribe before reading state.
func (t *sessionTransport) Notifier() SessionNotifier { return t.notifier }

// start launches the PostgreSQL listener when no notifier was injected.
func (t *sessionTransport) start(ctx context.Context, wg *sync.WaitGroup, dsn string, publish func(context.Context, Notification) error) {
	if t.notifier != nil {
		return
	}
	pg := newPGNotifier(dsn, t.cfg.NotifyFallback)
	t.notifier, t.listener = pg, pg
	t.metrics.listenerUp = pg.ListenerUp
	if publish != nil {
		pub := newReplacementPublisher(publish)
		t.publishReplaced = pub.enqueue
		wg.Add(1)
		go func() {
			defer wg.Done()
			pub.run(ctx)
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		pg.run(ctx)
	}()
}

func (t *sessionTransport) origin() string {
	if t.listener == nil {
		return ""
	}
	return t.listener.origin
}

// RecordTransportFallbacks adds the transport switches a client reported when
// it opened a session (transport_fallbacks in the open request).
func (t *sessionTransport) RecordTransportFallbacks(kind SessionKind, n uint64) {
	t.metrics.transportFallbacks(kind, n)
}

// Close ends every connection and hanging poll. It is idempotent.
func (t *sessionTransport) Close() {
	t.mu.Lock()
	if !t.closed {
		t.closed = true
		close(t.shutdown)
	}
	t.mu.Unlock()
	t.wg.Wait()
}

func (t *sessionTransport) reserve(poll bool) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return false
	}
	if poll {
		if t.polls >= t.cfg.MaxPolls {
			return false
		}
		t.polls++
		return true
	}
	if t.websock >= t.cfg.MaxWebSockets {
		return false
	}
	t.websock++
	return true
}

func (t *sessionTransport) release(poll bool) {
	t.mu.Lock()
	if poll {
		t.polls--
	} else {
		t.websock--
	}
	t.mu.Unlock()
}

// register makes a new transport the only active one of its session and tells
// the older one. It returns the handle and a function that unregisters it.
func (t *sessionTransport) register(ref SessionRef, transport string) (*sessionHandle, func()) {
	slot := sessionSlot{key: ref.Key, sessionID: ref.SessionID}
	h := &sessionHandle{transport: transport, replaced: make(chan struct{})}
	t.mu.Lock()
	old := t.active[slot]
	t.active[slot] = h
	t.mu.Unlock()
	t.metrics.add(ref.Key.Kind, transport, 1)
	if old != nil {
		close(old.replaced)
	}
	// Announcing costs a database round trip, so only the rare WebSocket
	// (re)connection does it; a long poll replaces only same-instance transports.
	if t.publishReplaced != nil && transport == "websocket" {
		t.publishReplaced(Notification{Key: ref.Key, SessionID: ref.SessionID, Reason: WakeReplaced})
	}
	return h, func() {
		t.mu.Lock()
		if t.active[slot] == h {
			delete(t.active, slot)
		}
		t.mu.Unlock()
		t.metrics.add(ref.Key.Kind, transport, -1)
	}
}

var errTransportBusy = &apiError{http.StatusServiceUnavailable, "unavailable", "Session capacity is full; retry later"}

func (t *sessionTransport) writeBusy(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "5")
	writeError(w, errTransportBusy)
}

func asAPIError(err error) *apiError {
	var api *apiError
	if errors.As(err, &api) {
		return api
	}
	return errInternal
}

func (t *sessionTransport) fail(kind SessionKind, w http.ResponseWriter, err error) {
	api := asAPIError(err)
	if api.Code == "session_superseded" {
		t.metrics.superseded(kind)
	}
	writeError(w, api)
}

func closeFor(err error) (websocket.StatusCode, string) {
	switch code := asAPIError(err).Code; code {
	case "unauthenticated":
		return closeUnauthenticated, code
	case "session_superseded":
		return closeSessionSuperseded, code
	case "session_expired":
		return closeSessionExpired, code
	case "invalid_request":
		return closeInvalidRequest, code
	}
	return websocket.StatusInternalError, "internal_error"
}

// stateMessage merges the handler's body with the transport fields.
func stateMessage(ref SessionRef, transport string, reason WakeReason, body map[string]any, ws bool, ack *int64) ([]byte, error) {
	msg := make(map[string]any, len(body)+3)
	for k, v := range body {
		msg[k] = v
	}
	msg["session"] = map[string]any{
		"session_id": ref.SessionID, "epoch": ref.Epoch, "transport": transport, "wake_reason": string(reason),
	}
	if ws {
		msg["type"] = "state"
		if ack == nil {
			msg["ack"] = nil
		} else {
			msg["ack"] = *ack
		}
	}
	return json.Marshal(msg)
}

// reportedReason turns a notification reason into a wake_reason a client sees.
func reportedReason(kind SessionKind, n Notification, out SessionOutcome) WakeReason {
	if n.Reason != WakeRecheck {
		return n.Reason
	}
	if out.Reason != "" {
		return out.Reason
	}
	if kind == SessionKindModelProvider {
		return WakeCall
	}
	return WakeWork
}

// ServePoll serves POST .../sessions/{session_id}/poll.
func (t *sessionTransport) ServePoll(w http.ResponseWriter, r *http.Request, h SessionHandler) {
	ref, err := h.Authorize(r)
	if err != nil {
		t.fail(h.Kind(), w, err)
		return
	}
	body, wait, apiErr := readPollRequest(w, r)
	if apiErr != nil {
		writeError(w, apiErr)
		return
	}
	if !t.reserve(true) {
		t.writeBusy(w)
		return
	}
	t.wg.Add(1)
	defer t.wg.Done()
	defer t.release(true)
	t.metrics.addPoll(ref.Key.Kind, 1)
	defer t.metrics.addPoll(ref.Key.Kind, -1)

	// Register first, so a notification during the heartbeat is not lost.
	sub := t.notifier.Subscribe(ref.Key, ref.SessionID)
	defer sub.Close()
	handle, unregister := t.register(ref, "long_poll")
	defer unregister()

	ctx := r.Context()
	outcome, err := h.Heartbeat(ctx, ref, body)
	if err != nil {
		t.fail(ref.Key.Kind, w, err)
		return
	}
	if outcome.Wake {
		t.respondPoll(w, r, ref, WakeHeartbeat, outcome, time.Time{})
		return
	}
	timer := time.NewTimer(t.pollWait(wait))
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.shutdown:
			t.finishPoll(w, r, h, ref, WakeTimeout, Notification{})
			return
		case <-handle.replaced:
			t.finishPoll(w, r, h, ref, WakeReplaced, Notification{})
			return
		case <-timer.C:
			t.finishPoll(w, r, h, ref, WakeTimeout, Notification{})
			return
		case <-sub.Ready():
			n, ok := sub.Take()
			if !ok {
				continue
			}
			if n.Reason == WakeReplaced {
				t.finishPoll(w, r, h, ref, WakeReplaced, n)
				return
			}
			out, err := h.State(ctx, ref, n.Reason)
			if err != nil {
				t.fail(ref.Key.Kind, w, err)
				return
			}
			if n.Reason == WakeRecheck && !out.Wake {
				continue
			}
			t.respondPoll(w, r, ref, reportedReason(ref.Key.Kind, n, out), out, n.received)
			return
		}
	}
}

func (t *sessionTransport) finishPoll(w http.ResponseWriter, r *http.Request, h SessionHandler, ref SessionRef, reason WakeReason, n Notification) {
	out, err := h.State(r.Context(), ref, reason)
	if err != nil {
		t.fail(ref.Key.Kind, w, err)
		return
	}
	t.respondPoll(w, r, ref, reason, out, n.received)
}

func (t *sessionTransport) respondPoll(w http.ResponseWriter, _ *http.Request, ref SessionRef, reason WakeReason, out SessionOutcome, received time.Time) {
	data, err := stateMessage(ref, "long_poll", reason, out.Body, false, nil)
	if err != nil {
		writeError(w, errInternal)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(data); err == nil {
		t.metrics.wake(ref.Key.Kind, reason)
		if !received.IsZero() {
			t.metrics.latency(ref.Key.Kind, "long_poll", time.Since(received))
		}
	}
}

// pollWait is min(wait_seconds, poll_wait_max_seconds, lease_ttl/2 - 5s), at least 1s.
func (t *sessionTransport) pollWait(wait time.Duration) time.Duration {
	d := min(wait, t.cfg.PollWaitMax, t.leaseTTL/2-5*time.Second)
	return max(d, time.Second)
}

func readPollRequest(w http.ResponseWriter, r *http.Request) (json.RawMessage, time.Duration, *apiError) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, sessionMessageLimit))
	if err != nil {
		return nil, 0, invalid("Could not read JSON body")
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	var fields struct {
		WaitSeconds *int `json:"wait_seconds"`
	}
	if raw[0] != '{' || json.Unmarshal(raw, &fields) != nil {
		return nil, 0, invalid("Expected a JSON object")
	}
	wait := 25
	if fields.WaitSeconds != nil {
		wait = *fields.WaitSeconds
		if wait < 1 || wait > 60 {
			return nil, 0, invalid("wait_seconds must be between 1 and 60")
		}
	}
	return raw, time.Duration(wait) * time.Second, nil
}

type outboundFrame struct {
	data     []byte
	kind     SessionKind
	received time.Time
	reason   WakeReason
}

// ServeStream serves GET .../sessions/{session_id}/stream.
func (t *sessionTransport) ServeStream(w http.ResponseWriter, r *http.Request, h SessionHandler) {
	ref, err := h.Authorize(r)
	if err != nil {
		t.fail(h.Kind(), w, err)
		return
	}
	if !offersSubprotocol(r) {
		writeError(w, invalid("Sec-WebSocket-Protocol must offer "+sessionSubprotocol))
		return
	}
	if !t.reserve(false) {
		t.writeBusy(w)
		return
	}
	defer t.release(false)
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{sessionSubprotocol}})
	if err != nil {
		return // Accept already answered.
	}
	t.wg.Add(1)
	defer t.wg.Done()
	conn.SetReadLimit(sessionMessageLimit)

	readCtx := r.Context()
	ctx, cancel := context.WithCancel(readCtx)
	defer cancel()
	sub := t.notifier.Subscribe(ref.Key, ref.SessionID)
	defer sub.Close()
	handle, unregister := t.register(ref, "websocket")
	defer unregister()

	// Canceling a Read context closes the socket without a close frame, so the
	// reader keeps the request context and finish closes with the right code.
	var closeOnce sync.Once
	closed := make(chan struct{})
	end := func(code websocket.StatusCode, reason string, hard bool) {
		closeOnce.Do(func() {
			cancel()
			go func() {
				if hard {
					// The peer is unresponsive: a close handshake would wait for it.
					_ = conn.CloseNow()
				} else {
					_ = conn.Close(code, reason)
				}
				close(closed)
			}()
		})
	}
	finish := func(code websocket.StatusCode, reason string) { end(code, reason, false) }
	out := make(chan outboundFrame, 16)
	enqueue := func(f outboundFrame) {
		select {
		case out <- f:
		default: // The client does not keep up. Drop it rather than buffer without bound.
			end(websocket.StatusTryAgainLater, "slow_consumer", true)
		}
	}

	var workers sync.WaitGroup
	workers.Add(2)
	go func() { // single writer
		defer workers.Done()
		ping := time.NewTicker(t.cfg.PingInterval)
		defer ping.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case f := <-out:
				wctx, wcancel := context.WithTimeout(ctx, t.cfg.WriteTimeout)
				err := conn.Write(wctx, websocket.MessageText, f.data)
				wcancel()
				if err != nil {
					end(websocket.StatusGoingAway, "write_failed", true)
					return
				}
				t.metrics.wake(f.kind, f.reason)
				if !f.received.IsZero() {
					t.metrics.latency(f.kind, "websocket", time.Since(f.received))
				}
			case <-ping.C:
				pctx, pcancel := context.WithTimeout(ctx, t.cfg.WriteTimeout)
				err := conn.Ping(pctx)
				pcancel()
				if err != nil {
					end(websocket.StatusGoingAway, "ping_failed", true)
					return
				}
			}
		}
	}()
	go func() { // notifications, replacement and shutdown
		defer workers.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.shutdown:
				finish(websocket.StatusGoingAway, "going_away")
				return
			case <-handle.replaced:
				finish(closeTransportReplaced, "transport_replaced")
				return
			case <-sub.Ready():
				n, ok := sub.Take()
				if !ok {
					continue
				}
				if n.Reason == WakeReplaced {
					finish(closeTransportReplaced, "transport_replaced")
					return
				}
				state, err := h.State(ctx, ref, n.Reason)
				if err != nil {
					t.closeForError(ctx, ref.Key.Kind, err, finish)
					return
				}
				if n.Reason == WakeRecheck && !state.Wake {
					continue
				}
				reason := reportedReason(ref.Key.Kind, n, state)
				data, err := stateMessage(ref, "websocket", reason, state.Body, true, nil)
				if err != nil {
					finish(websocket.StatusInternalError, "internal_error")
					return
				}
				enqueue(outboundFrame{data: data, kind: ref.Key.Kind, received: n.received, reason: reason})
			}
		}
	}()

	var lastSeq int64
	for ctx.Err() == nil {
		_, data, err := conn.Read(readCtx)
		if err != nil {
			finish(websocket.StatusNormalClosure, "")
			break
		}
		var msg struct {
			Type string `json:"type"`
			Seq  int64  `json:"seq"`
		}
		if json.Unmarshal(data, &msg) != nil || msg.Type != "heartbeat" || msg.Seq <= lastSeq {
			finish(closeInvalidRequest, "invalid_request")
			break
		}
		lastSeq = msg.Seq
		outcome, err := h.Heartbeat(ctx, ref, json.RawMessage(data))
		if err != nil {
			t.closeForError(ctx, ref.Key.Kind, err, finish)
			break
		}
		ack := msg.Seq
		reply, err := stateMessage(ref, "websocket", WakeHeartbeat, outcome.Body, true, &ack)
		if err != nil {
			finish(websocket.StatusInternalError, "internal_error")
			break
		}
		enqueue(outboundFrame{data: reply, kind: ref.Key.Kind, reason: WakeHeartbeat})
	}
	finish(websocket.StatusNormalClosure, "")
	workers.Wait()
	<-closed
}

func (t *sessionTransport) closeForError(ctx context.Context, kind SessionKind, err error, finish func(websocket.StatusCode, string)) {
	if ctx.Err() != nil {
		return
	}
	code, reason := closeFor(err)
	if code == closeSessionSuperseded {
		t.metrics.superseded(kind)
	}
	finish(code, reason)
}

func offersSubprotocol(r *http.Request) bool {
	for _, line := range r.Header.Values("Sec-WebSocket-Protocol") {
		for _, p := range strings.Split(line, ",") {
			if strings.TrimSpace(p) == sessionSubprotocol {
				return true
			}
		}
	}
	return false
}

// replacementPublisher announces WebSocket replacements to other instances off
// the request path. Announcements coalesce per session and go out one at a time
// over a single pooled connection, so a burst of registrations never competes
// with request transactions for the connection pool.
type replacementPublisher struct {
	publish func(context.Context, Notification) error
	mu      sync.Mutex
	pending map[sessionSlot]Notification
	wake    chan struct{}
}

func newReplacementPublisher(publish func(context.Context, Notification) error) *replacementPublisher {
	return &replacementPublisher{publish: publish, pending: map[sessionSlot]Notification{}, wake: make(chan struct{}, 1)}
}

func (p *replacementPublisher) enqueue(n Notification) {
	p.mu.Lock()
	p.pending[sessionSlot{key: n.Key, sessionID: n.SessionID}] = n
	p.mu.Unlock()
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

func (p *replacementPublisher) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.wake:
		}
		p.mu.Lock()
		batch := p.pending
		p.pending = map[sessionSlot]Notification{}
		p.mu.Unlock()
		failed := 0
		for _, n := range batch {
			if ctx.Err() != nil {
				return
			}
			pubCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			if err := p.publish(pubCtx, n); err != nil {
				failed++
			}
			cancel()
		}
		if failed > 0 {
			log.Printf("gateway: session replacement could not be announced (%d of %d)", failed, len(batch))
		}
	}
}
