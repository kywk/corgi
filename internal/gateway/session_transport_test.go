package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// fakeSessionHandler is an in-memory SessionHandler for transport tests.
type fakeSessionHandler struct {
	kind       SessionKind
	epoch      atomic.Int64
	wake       atomic.Bool // heartbeat reports something to act on
	recheckHit atomic.Bool // a recheck state read reports something to act on
	fail       atomic.Value
	heartbeats atomic.Int64
	reads      atomic.Int64
}

func newFakeHandler() *fakeSessionHandler {
	h := &fakeSessionHandler{kind: SessionKindNode}
	h.epoch.Store(1)
	return h
}

func (h *fakeSessionHandler) Kind() SessionKind { return h.kind }

func (h *fakeSessionHandler) Authorize(r *http.Request) (SessionRef, error) {
	if r.Header.Get("Authorization") != "Bearer test-credential" {
		return SessionRef{}, errUnauthenticated
	}
	return SessionRef{Key: SessionKey{Kind: h.kind, ID: r.PathValue("id")}, SessionID: r.PathValue("sid"), Epoch: h.epoch.Load()}, nil
}

func (h *fakeSessionHandler) outcome(wake bool) (SessionOutcome, error) {
	if code, _ := h.fail.Load().(string); code != "" {
		status := map[string]int{"session_superseded": 409, "session_expired": 409, "invalid_request": 400}[code]
		return SessionOutcome{}, &apiError{status, code, "test"}
	}
	return SessionOutcome{Body: map[string]any{"work_available": wake}, Wake: wake}, nil
}

func (h *fakeSessionHandler) Heartbeat(_ context.Context, _ SessionRef, body json.RawMessage) (SessionOutcome, error) {
	h.heartbeats.Add(1)
	return h.outcome(h.wake.Load())
}

func (h *fakeSessionHandler) State(_ context.Context, _ SessionRef, reason WakeReason) (SessionOutcome, error) {
	h.reads.Add(1)
	return h.outcome(reason == WakeRecheck && h.recheckHit.Load() || reason == WakeWork)
}

type transportFixture struct {
	t        *testing.T
	tr       *sessionTransport
	notifier *MemoryNotifier
	handler  *fakeSessionHandler
	server   *httptest.Server
}

func newTransportFixture(t *testing.T, cfg SessionConfig, leaseTTL time.Duration) *transportFixture {
	t.Helper()
	notifier := NewMemoryNotifier()
	cfg.Notifier = notifier
	f := &transportFixture{t: t, notifier: notifier, handler: newFakeHandler(), tr: newSessionTransport(cfg, leaseTTL)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /nodes/{id}/sessions/{sid}/stream", func(w http.ResponseWriter, r *http.Request) { f.tr.ServeStream(w, r, f.handler) })
	mux.HandleFunc("POST /nodes/{id}/sessions/{sid}/poll", func(w http.ResponseWriter, r *http.Request) { f.tr.ServePoll(w, r, f.handler) })
	f.server = httptest.NewServer(mux)
	t.Cleanup(func() { f.tr.Close(); f.server.Close() })
	return f
}

func (f *transportFixture) dial(sid string) (*websocket.Conn, *http.Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return websocket.Dial(ctx, "ws"+strings.TrimPrefix(f.server.URL, "http")+"/nodes/n1/sessions/"+sid+"/stream", &websocket.DialOptions{
		Subprotocols: []string{sessionSubprotocol},
		HTTPHeader:   http.Header{"Authorization": {"Bearer test-credential"}},
	})
}

func (f *transportFixture) mustDial(sid string) *websocket.Conn {
	f.t.Helper()
	c, _, err := f.dial(sid)
	if err != nil {
		f.t.Fatalf("dial: %v", err)
	}
	f.t.Cleanup(func() { c.CloseNow() })
	return c
}

func (f *transportFixture) poll(sid, body string) (*http.Response, map[string]any) {
	f.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, f.server.URL+"/nodes/n1/sessions/"+sid+"/poll", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer test-credential")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	data, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(data, &out)
	return resp, out
}

func readState(t *testing.T, c *websocket.Conn) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, data, err := c.Read(ctx)
	if err != nil {
		t.Fatalf("read state: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func sendHeartbeat(t *testing.T, c *websocket.Conn, seq int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"heartbeat","seq":`+string(rune('0'+seq))+`}`)); err != nil {
		t.Fatal(err)
	}
}

func expectClose(t *testing.T, c *websocket.Conn, want websocket.StatusCode, reason string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _, err := c.Read(ctx)
	if got := websocket.CloseStatus(err); got != want {
		t.Fatalf("close status = %d (%v), want %d", got, err, want)
	}
	var ce websocket.CloseError
	if reason != "" && (!asCloseError(err, &ce) || ce.Reason != reason) {
		t.Fatalf("close reason = %q, want %q", ce.Reason, reason)
	}
}

func asCloseError(err error, out *websocket.CloseError) bool { return errors.As(err, out) }

func notifyNode(t *testing.T, f *transportFixture, sid string, reason WakeReason) {
	t.Helper()
	if err := f.notifier.Notify(context.Background(), nil, Notification{Key: SessionKey{SessionKindNode, "n1"}, SessionID: sid, Reason: reason}); err != nil {
		t.Fatal(err)
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSessionStreamHeartbeatAckAndPush(t *testing.T) {
	f := newTransportFixture(t, SessionConfig{}, time.Minute)
	c := f.mustDial("sess-1")
	sendHeartbeat(t, c, 1)
	state := readState(t, c)
	if state["type"] != "state" || state["ack"] != float64(1) {
		t.Fatalf("heartbeat reply = %v", state)
	}
	session := state["session"].(map[string]any)
	if session["session_id"] != "sess-1" || session["transport"] != "websocket" || session["wake_reason"] != "heartbeat" || session["epoch"] != float64(1) {
		t.Fatalf("session = %v", session)
	}
	notifyNode(t, f, "sess-1", WakeWork)
	pushed := readState(t, c)
	if pushed["ack"] != nil || pushed["session"].(map[string]any)["wake_reason"] != "work" || pushed["work_available"] != true {
		t.Fatalf("pushed state = %v", pushed)
	}
	// A notification for another session of the same identity is not delivered.
	notifyNode(t, f, "other", WakeWork)
	if f.handler.reads.Load() != 1 {
		t.Fatalf("state reads = %d, want 1", f.handler.reads.Load())
	}
}

func TestSessionStreamRejectsBadInput(t *testing.T) {
	f := newTransportFixture(t, SessionConfig{}, time.Minute)
	// Missing credential and missing subprotocol fail before the upgrade.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(f.server.URL, "http")+"/nodes/n1/sessions/s/stream", &websocket.DialOptions{Subprotocols: []string{sessionSubprotocol}})
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated dial: %v %v", resp, err)
	}
	_, resp, err = websocket.Dial(ctx, "ws"+strings.TrimPrefix(f.server.URL, "http")+"/nodes/n1/sessions/s/stream", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer test-credential"}}})
	if err == nil || resp == nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("missing subprotocol dial: %v %v", resp, err)
	}
	for name, message := range map[string]string{
		"not json":       `nope`,
		"unknown type":   `{"type":"hello","seq":1}`,
		"missing seq":    `{"type":"heartbeat"}`,
		"seq not rising": ``,
	} {
		t.Run(name, func(t *testing.T) {
			c := f.mustDial("bad-" + strings.ReplaceAll(name, " ", "-"))
			if message == "" {
				sendHeartbeat(t, c, 2)
				readState(t, c)
				sendHeartbeat(t, c, 2)
			} else if err := c.Write(ctx, websocket.MessageText, []byte(message)); err != nil {
				t.Fatal(err)
			}
			expectClose(t, c, closeInvalidRequest, "invalid_request")
		})
	}
}

func TestSessionStreamClosesWithContractCodes(t *testing.T) {
	for code, want := range map[string]websocket.StatusCode{
		"session_superseded": closeSessionSuperseded, "session_expired": closeSessionExpired, "invalid_request": closeInvalidRequest,
	} {
		t.Run(code, func(t *testing.T) {
			f := newTransportFixture(t, SessionConfig{}, time.Minute)
			c := f.mustDial("s")
			f.handler.fail.Store(code)
			sendHeartbeat(t, c, 1)
			expectClose(t, c, want, code)
		})
	}
	t.Run("superseded by notification", func(t *testing.T) {
		f := newTransportFixture(t, SessionConfig{}, time.Minute)
		c := f.mustDial("s")
		waitFor(t, "subscription", func() bool { return f.notifier.Waiters() == 1 })
		f.handler.fail.Store("session_superseded")
		notifyNode(t, f, "s", WakePolicy)
		expectClose(t, c, closeSessionSuperseded, "session_superseded")
		if f.tr.metrics.supersedes[SessionKindNode] != 1 {
			t.Errorf("superseded metric = %d", f.tr.metrics.supersedes[SessionKindNode])
		}
	})
}

func TestSessionStreamReplacedByNewTransport(t *testing.T) {
	f := newTransportFixture(t, SessionConfig{}, time.Minute)
	first := f.mustDial("s")
	waitFor(t, "first stream", func() bool { return f.notifier.Waiters() == 1 })
	second := f.mustDial("s")
	expectClose(t, first, closeTransportReplaced, "transport_replaced")
	sendHeartbeat(t, second, 1)
	if readState(t, second)["ack"] != float64(1) {
		t.Fatal("replacement stream did not stay usable")
	}
	// A hanging long poll of the same session is also replaced by a new stream.
	done := make(chan map[string]any, 1)
	go func() { _, out := f.poll("s", `{"wait_seconds":30}`); done <- out }()
	waitFor(t, "poll waiter", func() bool { return f.notifier.Waiters() == 2 })
	third := f.mustDial("s")
	defer third.CloseNow()
	select {
	case out := <-done:
		if out["session"].(map[string]any)["wake_reason"] != "replaced" {
			t.Fatalf("replaced poll = %v", out)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("poll was not replaced")
	}
	expectClose(t, second, closeTransportReplaced, "")
}

func TestSessionStreamCapacityLimit(t *testing.T) {
	f := newTransportFixture(t, SessionConfig{MaxWebSockets: 1}, time.Minute)
	f.mustDial("a")
	_, resp, err := f.dial("b")
	if err == nil || resp == nil || resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") != "5" {
		t.Fatalf("over-limit dial: %v %v", resp, err)
	}
}

func TestSessionStreamDropsClientThatAnswersNoPing(t *testing.T) {
	f := newTransportFixture(t, SessionConfig{PingInterval: 50 * time.Millisecond, WriteTimeout: 200 * time.Millisecond}, time.Minute)
	f.mustDial("quiet") // never reads, so it never answers a ping
	waitFor(t, "ping failure", func() bool { return f.notifier.Waiters() == 0 })
}

func TestSessionStreamRecheckOnlySendsWhenActionable(t *testing.T) {
	f := newTransportFixture(t, SessionConfig{}, time.Minute)
	c := f.mustDial("s")
	waitFor(t, "subscription", func() bool { return f.notifier.Waiters() == 1 })
	f.notifier.Recheck()
	waitFor(t, "state read", func() bool { return f.handler.reads.Load() == 1 })
	f.handler.recheckHit.Store(true)
	f.notifier.Recheck()
	state := readState(t, c)
	if state["session"].(map[string]any)["wake_reason"] != "work" || state["ack"] != nil {
		t.Fatalf("recheck state = %v", state)
	}
}

func TestSessionPollWaitFormula(t *testing.T) {
	tr := newSessionTransport(SessionConfig{Notifier: NewMemoryNotifier()}, time.Minute)
	for _, c := range []struct {
		wait, lease, want time.Duration
	}{
		{60 * time.Second, 60 * time.Second, 25 * time.Second},
		{10 * time.Second, 60 * time.Second, 10 * time.Second},
		{60 * time.Second, 30 * time.Second, 10 * time.Second},
		{60 * time.Second, 5 * time.Second, time.Second},
	} {
		tr.leaseTTL = c.lease
		if got := tr.pollWait(c.wait); got != c.want {
			t.Errorf("pollWait(%v, lease %v) = %v, want %v", c.wait, c.lease, got, c.want)
		}
	}
}

func TestSessionPollImmediateTimeoutAndWake(t *testing.T) {
	f := newTransportFixture(t, SessionConfig{PollWaitMax: time.Second}, 20*time.Second)
	// Hangs until the capped wait, then reports timeout.
	started := time.Now()
	resp, out := f.poll("s", `{"wait_seconds":60}`)
	if resp.StatusCode != 200 || out["session"].(map[string]any)["wake_reason"] != "timeout" || time.Since(started) > 3*time.Second {
		t.Fatalf("timeout poll = %d %v after %v", resp.StatusCode, out, time.Since(started))
	}
	if _, typed := out["type"]; typed {
		t.Error("long poll body carries a WebSocket type")
	}
	if out["session"].(map[string]any)["transport"] != "long_poll" {
		t.Errorf("transport = %v", out["session"])
	}
	// Answers at once when the heartbeat already finds work.
	f.handler.wake.Store(true)
	started = time.Now()
	_, out = f.poll("s", `{}`)
	if out["session"].(map[string]any)["wake_reason"] != "heartbeat" || time.Since(started) > 500*time.Millisecond {
		t.Fatalf("immediate poll = %v after %v", out, time.Since(started))
	}
	// A notification ends a hanging poll without holding anything else.
	f.handler.wake.Store(false)
	done := make(chan map[string]any, 1)
	go func() { _, o := f.poll("s", `{"wait_seconds":30}`); done <- o }()
	waitFor(t, "hanging poll", func() bool { return f.notifier.Waiters() == 1 })
	notifyNode(t, f, "", WakeWork)
	select {
	case o := <-done:
		if o["session"].(map[string]any)["wake_reason"] != "work" || o["work_available"] != true {
			t.Fatalf("woken poll = %v", o)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("notification did not wake the poll")
	}
	waitFor(t, "waiter cleanup", func() bool { return f.notifier.Waiters() == 0 })
}

func TestSessionPollRejectsAndLimits(t *testing.T) {
	f := newTransportFixture(t, SessionConfig{MaxPolls: 1, PollWaitMax: time.Second}, 20*time.Second)
	for _, body := range []string{`{"wait_seconds":0}`, `{"wait_seconds":61}`, `{"wait_seconds":2.5}`, `[1]`, `{`} {
		if resp, _ := f.poll("s", body); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("body %s status = %d", body, resp.StatusCode)
		}
	}
	req, _ := http.NewRequest(http.MethodPost, f.server.URL+"/nodes/n1/sessions/s/poll", strings.NewReader(`{}`))
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("unauthenticated poll: %v %v", resp, err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); f.poll("a", `{}`) }()
	waitFor(t, "first poll", func() bool { return f.notifier.Waiters() == 1 })
	resp, _ := f.poll("b", `{}`)
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") != "5" {
		t.Errorf("over-limit poll = %d retry-after %q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	wg.Wait()
	f.handler.fail.Store("session_superseded")
	if resp, out := f.poll("a", `{}`); resp.StatusCode != 409 || out["error"].(map[string]any)["code"] != "session_superseded" {
		t.Errorf("superseded poll = %d %v", resp.StatusCode, out)
	}
}

func TestSessionPollRecheckKeepsWaiting(t *testing.T) {
	f := newTransportFixture(t, SessionConfig{PollWaitMax: 2 * time.Second}, 30*time.Second)
	done := make(chan map[string]any, 1)
	go func() { _, o := f.poll("s", `{"wait_seconds":1}`); done <- o }()
	waitFor(t, "hanging poll", func() bool { return f.notifier.Waiters() == 1 })
	f.notifier.Recheck() // fallback tick finds nothing
	select {
	case o := <-done:
		if o["session"].(map[string]any)["wake_reason"] != "timeout" {
			t.Fatalf("poll ended with %v instead of waiting for the timeout", o)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("poll never ended")
	}
}

func TestSessionTransportCloseEndsConnections(t *testing.T) {
	f := newTransportFixture(t, SessionConfig{}, time.Minute)
	c := f.mustDial("s")
	done := make(chan struct{})
	go func() { f.poll("p", `{"wait_seconds":30}`); close(done) }()
	waitFor(t, "waiters", func() bool { return f.notifier.Waiters() == 2 })
	go f.tr.Close()
	expectClose(t, c, websocket.StatusGoingAway, "going_away")
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("poll still hanging after Close")
	}
}

func TestSessionMetricsExposition(t *testing.T) {
	f := newTransportFixture(t, SessionConfig{}, time.Minute)
	c := f.mustDial("s")
	sendHeartbeat(t, c, 1)
	readState(t, c)
	waitFor(t, "wake counted", func() bool {
		f.tr.metrics.mu.Lock()
		defer f.tr.metrics.mu.Unlock()
		return f.tr.metrics.wakes[sessionWakeKey{SessionKindNode, "heartbeat"}] == 1
	})
	f.tr.RecordTransportFallbacks(SessionKindNode, 2)
	var out metricText
	f.tr.metrics.write(&out)
	for _, want := range []string{
		`corgi_gateway_sessions_active{kind="node",transport="websocket"} 1`,
		`corgi_gateway_poll_waiters{kind="model_provider"} 0`,
		`corgi_gateway_session_wake_total{kind="node",reason="heartbeat"} 1`,
		`corgi_gateway_transport_fallback_total{kind="node"} 2`,
		`corgi_gateway_notify_listener_up 0`,
	} {
		if !strings.Contains(out.String(), "\n"+want+"\n") {
			t.Errorf("metrics omitted %s", want)
		}
	}
	if strings.Contains(out.String(), "test-credential") {
		t.Error("metrics leaked a credential")
	}
}
