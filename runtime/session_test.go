package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// fixtureDoc reads the frozen node-sessions-v1 examples so the fake Gateway
// speaks exactly the documented shapes.
func fixtureDoc(t *testing.T, name string) map[string]any {
	t.Helper()
	data, err := os.ReadFile("../contracts/fixtures/node-sessions/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

const (
	sessNode  = "notes-team"
	sessToken = "node-test-token"
	sessBase  = "/v1/nodes/" + sessNode
)

type fakeGateway struct {
	t       *testing.T
	srv     *httptest.Server
	open    map[string]any
	session string

	mu         sync.Mutex
	opens      int
	streams    int
	polls      int
	deletes    int
	heartbeats int // legacy /heartbeat calls
	claims     int
	beats      [][]Lease // leases carried by session heartbeats
	pollWaits  []float64
	claimed    atomic.Bool
	work       atomic.Bool
	finished   chan struct{}
	leaseSeen  chan struct{} // closed once a heartbeat carried attempt-1
	seenOnce   sync.Once

	// per-test behavior
	openHandler   func(n int, w http.ResponseWriter) bool
	streamHandler func(n int, w http.ResponseWriter, r *http.Request) bool // true: handled
	pollHandler   func(n int, w http.ResponseWriter, r *http.Request) bool
	sessionOpened func() // called after each successful open
}

func newFakeGateway(t *testing.T) *fakeGateway {
	t.Helper()
	g := &fakeGateway{t: t, finished: make(chan struct{}, 4), leaseSeen: make(chan struct{})}
	g.open = fixtureDoc(t, "session-open.json")["node_open"].(map[string]any)["response"].(map[string]any)
	g.open["heartbeat_interval_seconds"] = 1
	g.session = g.open["session_id"].(string)
	g.work.Store(true)
	g.srv = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.srv.Close)
	return g
}

func (g *fakeGateway) count(f func() int) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return f()
}

func (g *fakeGateway) recordBeat(leases []Lease) {
	g.mu.Lock()
	g.beats = append(g.beats, leases)
	g.mu.Unlock()
	for _, l := range leases {
		if l.AttemptID == "attempt-1" {
			g.seenOnce.Do(func() { close(g.leaseSeen) })
		}
	}
}

func (g *fakeGateway) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (g *fakeGateway) errorJSON(w http.ResponseWriter, status int, code string) {
	g.writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": code}})
}

func (g *fakeGateway) state(ack any, leases []Lease, transport, wake string) map[string]any {
	assignments := []map[string]any{}
	for _, l := range leases {
		assignments = append(assignments, map[string]any{
			"attempt_id": l.AttemptID, "lease_version": l.LeaseVersion,
			"expires_at": time.Now().Add(time.Minute).UTC().Format(time.RFC3339), "cancel_requested": false,
		})
	}
	return map[string]any{
		"type": "state", "ack": ack,
		"agent":       map[string]any{"node_id": sessNode, "kind": "worker", "model_route": "gateway", "status": "idle"},
		"assignments": assignments, "heartbeat_interval_seconds": 1, "lease_ttl_seconds": 60,
		"work_available": g.work.Load(),
		"session":        map[string]any{"session_id": g.session, "epoch": 4, "transport": transport, "wake_reason": wake},
	}
}

func (g *fakeGateway) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+sessToken {
		g.t.Error("request without the node credential")
		g.errorJSON(w, 401, "unauthenticated")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, sessBase)
	prefix := "/sessions/" + g.session
	switch {
	case path == "/register":
		g.writeJSON(w, 200, g.state(nil, nil, "", ""))
	case path == "/heartbeat":
		var req struct {
			Leases []Lease `json:"leases"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		g.mu.Lock()
		g.heartbeats++
		g.mu.Unlock()
		g.recordBeat(req.Leases)
		g.writeJSON(w, 200, g.state(nil, req.Leases, "", ""))
	case path == "/sessions" && r.Method == http.MethodPost:
		g.mu.Lock()
		g.opens++
		n := g.opens
		g.mu.Unlock()
		if g.openHandler != nil && g.openHandler(n, w) {
			return
		}
		g.writeJSON(w, 200, g.open)
		if g.sessionOpened != nil {
			g.sessionOpened()
		}
	case path == prefix+"/stream":
		g.mu.Lock()
		g.streams++
		n := g.streams
		g.mu.Unlock()
		if g.streamHandler != nil && g.streamHandler(n, w, r) {
			return
		}
		g.acceptSocket(w, r)
	case path == prefix+"/poll":
		g.mu.Lock()
		g.polls++
		n := g.polls
		g.mu.Unlock()
		if g.pollHandler != nil && g.pollHandler(n, w, r) {
			return
		}
		g.answerPoll(w, r)
	case path == prefix && r.Method == http.MethodDelete:
		g.mu.Lock()
		g.deletes++
		g.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	case path == "/claim":
		g.mu.Lock()
		g.claims++
		g.mu.Unlock()
		if !g.claimed.CompareAndSwap(false, true) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		g.writeJSON(w, 200, map[string]any{"assignment": Assignment{
			Lease: Lease{AttemptID: "attempt-1", LeaseVersion: 3}, ExpiresAt: time.Now().Add(time.Minute),
			TaskID: "task-1", ProjectID: "p", WorkspaceID: "w", UserID: "u", Input: json.RawMessage(`{}`),
		}})
	case path == "/attempts/attempt-1/finish":
		g.finished <- struct{}{}
		g.writeJSON(w, 200, map[string]any{})
	default:
		g.t.Errorf("unexpected node operation %q", path)
		g.errorJSON(w, 404, "not_found")
	}
}

func (g *fakeGateway) acceptSocket(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Sec-WebSocket-Protocol") != sessionSubprotocol {
		g.t.Error("upgrade without the corgi.session.v1 subprotocol")
	}
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{sessionSubprotocol}})
	if err != nil {
		return
	}
	defer c.CloseNow()
	for {
		var beat struct {
			Type   string  `json:"type"`
			Seq    int64   `json:"seq"`
			Leases []Lease `json:"leases"`
		}
		if wsjson.Read(r.Context(), c, &beat) != nil {
			return
		}
		if beat.Type != "heartbeat" || beat.Seq < 1 {
			g.t.Errorf("unexpected websocket message %q seq=%d", beat.Type, beat.Seq)
		}
		g.recordBeat(beat.Leases)
		if wsjson.Write(r.Context(), c, g.state(beat.Seq, beat.Leases, "websocket", "heartbeat")) != nil {
			return
		}
	}
}

func (g *fakeGateway) answerPoll(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Leases      []Lease `json:"leases"`
		WaitSeconds float64 `json:"wait_seconds"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	g.mu.Lock()
	g.pollWaits = append(g.pollWaits, req.WaitSeconds)
	g.mu.Unlock()
	g.recordBeat(req.Leases)
	select {
	case <-time.After(30 * time.Millisecond):
	case <-r.Context().Done():
		return
	}
	st := g.state(nil, req.Leases, "long_poll", "timeout")
	delete(st, "type")
	delete(st, "ack")
	g.writeJSON(w, 200, st)
}

type sessionRun struct {
	g      *fakeGateway
	cancel context.CancelFunc
	done   chan error
	ran    chan struct{}
}

func startSessionManager(t *testing.T, g *fakeGateway, tuning sessionTuning, session bool) *sessionRun {
	t.Helper()
	node, err := NewNodeClient(g.srv.URL, sessNode, sessToken, nil)
	if err != nil {
		t.Fatal(err)
	}
	ran := make(chan struct{}, 4)
	manager, err := NewManager(node, func(ctx context.Context, _ Assignment) (Outcome, error) {
		ran <- struct{}{}
		select { // stay leased until a heartbeat has carried the lease
		case <-g.leaseSeen:
		case <-ctx.Done():
		case <-time.After(3 * time.Second):
		}
		return Outcome{Status: Succeeded, ResultRef: "result/1"}, nil
	}, ManagerConfig{
		Capacity: 1, Capabilities: []string{"summarize"}, PollInterval: 10 * time.Millisecond, ShutdownTimeout: 3 * time.Second,
		UseSession: session, sessionTuning: tuning,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	run := &sessionRun{g: g, cancel: cancel, done: make(chan error, 1), ran: ran}
	go func() { run.done <- manager.Run(ctx) }()
	t.Cleanup(cancel)
	return run
}

func fastTuning() sessionTuning {
	return sessionTuning{backoffUnit: time.Millisecond, wsRetry: time.Hour, minPollGap: time.Millisecond}
}

func (r *sessionRun) await(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case err := <-r.done:
		t.Fatalf("manager stopped before %s: %v", what, err)
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func (r *sessionRun) stop(t *testing.T) error {
	t.Helper()
	r.cancel()
	select {
	case err := <-r.done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("manager did not stop")
		return nil
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSessionWebSocketReplacesPolling(t *testing.T) {
	g := newFakeGateway(t)
	run := startSessionManager(t, g, fastTuning(), true)
	run.await(t, run.ran, "the worker")
	run.await(t, g.finished, "the attempt result")
	time.Sleep(300 * time.Millisecond) // the old runtime would poll /claim about 30 times here
	if err := run.stop(t); err != nil {
		t.Fatal(err)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.opens != 1 || g.streams != 1 || g.polls != 0 || g.heartbeats != 0 || g.deletes != 1 {
		t.Fatalf("opens=%d streams=%d polls=%d legacy heartbeats=%d deletes=%d", g.opens, g.streams, g.polls, g.heartbeats, g.deletes)
	}
	if g.claims > 3 {
		t.Fatalf("claimed %d times: the node is still polling", g.claims)
	}
	carried := false
	for _, leases := range g.beats {
		carried = carried || len(leases) == 1 && leases[0] == (Lease{AttemptID: "attempt-1", LeaseVersion: 3})
	}
	if !carried {
		t.Fatal("no session heartbeat carried the running lease")
	}
}

func TestSessionFallsBackToLongPollWhenUpgradeRejected(t *testing.T) {
	for _, status := range []int{403, 426, 502} {
		g := newFakeGateway(t)
		g.streamHandler = func(_ int, w http.ResponseWriter, _ *http.Request) bool {
			g.errorJSON(w, status, "forbidden")
			return true
		}
		run := startSessionManager(t, g, fastTuning(), true)
		run.await(t, run.ran, "the worker over long poll")
		run.await(t, g.finished, "the attempt result")
		if err := run.stop(t); err != nil {
			t.Fatal(err)
		}
		g.mu.Lock()
		if g.opens != 1 || g.streams != 1 || g.polls == 0 || g.heartbeats != 0 {
			t.Fatalf("status %d: opens=%d streams=%d polls=%d legacy heartbeats=%d", status, g.opens, g.streams, g.polls, g.heartbeats)
		}
		if g.pollWaits[0] != 25 {
			t.Fatalf("poll waited %v seconds, want the session's 25", g.pollWaits[0])
		}
		g.mu.Unlock()
	}
}

func TestSessionStopsOnUnauthenticatedUpgrade(t *testing.T) {
	g := newFakeGateway(t)
	g.streamHandler = func(_ int, w http.ResponseWriter, _ *http.Request) bool {
		g.errorJSON(w, 401, "unauthenticated")
		return true
	}
	run := startSessionManager(t, g, fastTuning(), true)
	select {
	case err := <-run.done:
		if !hasCode(err, "unauthenticated") {
			t.Fatalf("manager stopped with %v, want unauthenticated", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("manager kept running after a 401")
	}
	if g.count(func() int { return g.polls }) != 0 {
		t.Fatal("a 401 must not fall back to long poll")
	}
}

func TestSessionSwitchesToLongPollAfterThreeDropsWithoutState(t *testing.T) {
	g := newFakeGateway(t)
	g.streamHandler = func(_ int, w http.ResponseWriter, r *http.Request) bool {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{sessionSubprotocol}})
		if err == nil {
			c.CloseNow() // established, then dropped before any state
		}
		return true
	}
	run := startSessionManager(t, g, fastTuning(), true)
	run.await(t, run.ran, "the worker after the fallback")
	if err := run.stop(t); err != nil {
		t.Fatal(err)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.streams != 3 || g.polls == 0 || g.opens != 1 {
		t.Fatalf("streams=%d polls=%d opens=%d: want 3 websocket attempts, then long poll on one session", g.streams, g.polls, g.opens)
	}
}

func TestSessionLongPollRetriesWebSocketAndKeepsSession(t *testing.T) {
	g := newFakeGateway(t)
	g.streamHandler = func(n int, w http.ResponseWriter, _ *http.Request) bool {
		if n == 1 {
			g.errorJSON(w, 403, "forbidden")
			return true
		}
		return false
	}
	tuning := fastTuning()
	tuning.wsRetry = 100 * time.Millisecond
	run := startSessionManager(t, g, tuning, true)
	run.await(t, run.ran, "the worker")
	waitFor(t, "the websocket retry", func() bool {
		return g.count(func() int { return len(g.beats) }) > 0 && g.count(func() int { return g.streams }) >= 2
	})
	if err := run.stop(t); err != nil {
		t.Fatal(err)
	}
	if g.count(func() int { return g.opens }) != 1 {
		t.Fatal("switching transports must keep the session")
	}
}

func TestSessionSupersededStopsWithoutReopening(t *testing.T) {
	t.Run("websocket 4009", func(t *testing.T) {
		g := newFakeGateway(t)
		g.streamHandler = func(_ int, w http.ResponseWriter, r *http.Request) bool {
			if c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{sessionSubprotocol}}); err == nil {
				c.Close(websocket.StatusCode(4009), "session_superseded")
			}
			return true
		}
		assertSuperseded(t, g)
	})
	t.Run("long poll 409", func(t *testing.T) {
		g := newFakeGateway(t)
		g.streamHandler = func(_ int, w http.ResponseWriter, _ *http.Request) bool { g.errorJSON(w, 403, "x"); return true }
		g.pollHandler = func(_ int, w http.ResponseWriter, _ *http.Request) bool {
			g.errorJSON(w, 409, "session_superseded")
			return true
		}
		assertSuperseded(t, g)
	})
}

func assertSuperseded(t *testing.T, g *fakeGateway) {
	t.Helper()
	run := startSessionManager(t, g, fastTuning(), true)
	select {
	case err := <-run.done:
		if !hasCode(err, "session_superseded") {
			t.Fatalf("manager stopped with %v, want session_superseded", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("manager kept running after being superseded")
	}
	time.Sleep(50 * time.Millisecond)
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.opens != 1 || g.deletes != 0 {
		t.Fatalf("opens=%d deletes=%d: a superseded node must neither reopen nor close the newer session", g.opens, g.deletes)
	}
}

func TestSessionExpiredReopensAndReconciles(t *testing.T) {
	for _, name := range []string{"websocket 4010", "long poll 409"} {
		t.Run(name, func(t *testing.T) {
			g := newFakeGateway(t)
			expired := func() bool { return g.count(func() int { return g.opens }) < 2 } // gone until reopened
			if strings.HasPrefix(name, "websocket") {
				g.streamHandler = func(_ int, w http.ResponseWriter, r *http.Request) bool {
					if expired() {
						if c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{sessionSubprotocol}}); err == nil {
							c.Close(websocket.StatusCode(4010), "session_expired")
						}
						return true
					}
					return false
				}
			} else {
				g.streamHandler = func(_ int, w http.ResponseWriter, _ *http.Request) bool { g.errorJSON(w, 403, "x"); return true }
				g.pollHandler = func(_ int, w http.ResponseWriter, _ *http.Request) bool {
					if expired() {
						g.errorJSON(w, 409, "session_expired")
						return true
					}
					return false
				}
			}
			run := startSessionManager(t, g, fastTuning(), true)
			waitFor(t, "a second session", func() bool { return g.count(func() int { return g.opens }) >= 2 })
			run.await(t, run.ran, "the worker after reopening")
			if err := run.stop(t); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSessionNotFoundFallsBackToLegacyProtocol(t *testing.T) {
	g := newFakeGateway(t)
	g.openHandler = func(_ int, w http.ResponseWriter) bool {
		g.errorJSON(w, 404, "not_found")
		return true
	}
	run := startSessionManager(t, g, fastTuning(), true)
	run.await(t, run.ran, "the worker over the legacy protocol")
	waitFor(t, "legacy heartbeats", func() bool { return g.count(func() int { return g.heartbeats }) > 0 })
	if err := run.stop(t); err != nil {
		t.Fatal(err)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.opens != 1 || g.streams != 0 || g.polls != 0 {
		t.Fatalf("opens=%d streams=%d polls=%d: a 404 must not be retried as a session", g.opens, g.streams, g.polls)
	}
}

func TestSessionReopenNotFoundFallsBackAfterRollback(t *testing.T) {
	g := newFakeGateway(t)
	g.openHandler = func(n int, w http.ResponseWriter) bool {
		if n == 1 {
			return false
		}
		// The Gateway was rolled back to a release without node sessions.
		g.errorJSON(w, 404, "not_found")
		return true
	}
	gone := func(_ int, w http.ResponseWriter, _ *http.Request) bool {
		g.errorJSON(w, 404, "not_found")
		return true
	}
	g.streamHandler, g.pollHandler = gone, gone
	run := startSessionManager(t, g, fastTuning(), true)
	waitFor(t, "legacy heartbeats after the rollback", func() bool { return g.count(func() int { return g.heartbeats }) > 0 })
	if err := run.stop(t); err != nil {
		t.Fatal(err)
	}
	if opens := g.count(func() int { return g.opens }); opens != 2 {
		t.Fatalf("opens=%d: the reopen 404 must switch to the legacy protocol at once", opens)
	}
}

func TestSessionDisabledUsesLegacyProtocol(t *testing.T) {
	g := newFakeGateway(t)
	run := startSessionManager(t, g, fastTuning(), false)
	run.await(t, run.ran, "the worker")
	if err := run.stop(t); err != nil {
		t.Fatal(err)
	}
	if g.count(func() int { return g.opens }) != 0 {
		t.Fatal("a disabled session must never be opened")
	}
}

func TestSessionOpenRetriesWithBackoffAfterServerError(t *testing.T) {
	g := newFakeGateway(t)
	g.openHandler = func(n int, w http.ResponseWriter) bool {
		if n < 3 {
			g.errorJSON(w, 503, "unavailable")
			return true
		}
		return false
	}
	run := startSessionManager(t, g, fastTuning(), true)
	run.await(t, run.ran, "the worker after 5xx retries")
	if err := run.stop(t); err != nil {
		t.Fatal(err)
	}
	if got := g.count(func() int { return g.opens }); got != 3 {
		t.Fatalf("opened %d times, want 3", got)
	}
}

func TestSessionRegistersAgainWhenOpenReportsInvalidState(t *testing.T) {
	g := newFakeGateway(t)
	g.openHandler = func(n int, w http.ResponseWriter) bool {
		if n == 1 {
			g.errorJSON(w, 409, "invalid_state")
			return true
		}
		return false
	}
	run := startSessionManager(t, g, fastTuning(), true)
	run.await(t, run.ran, "the worker after re-registering")
	if err := run.stop(t); err != nil {
		t.Fatal(err)
	}
}

func TestSessionRejectsRedirectedTransportPaths(t *testing.T) {
	g := newFakeGateway(t)
	g.open["transports"] = map[string]any{"websocket": "/elsewhere/stream", "long_poll": "/elsewhere/poll"}
	run := startSessionManager(t, g, fastTuning(), true) // the invalid response is retried with backoff
	time.Sleep(150 * time.Millisecond)
	if g.count(func() int { return g.streams + g.polls }) != 0 {
		t.Fatal("client connected to a transport path outside the node's session")
	}
	_ = run.stop(t)
}

func TestSessionBackoffStaysWithinContractBounds(t *testing.T) {
	l := newSessionLink(nil, sessionTuning{backoffUnit: time.Millisecond}, nil)
	for i := 0; i < 20; i++ {
		start := time.Now()
		l.sleepBackoff(context.Background(), nil)
		if time.Since(start) > 200*time.Millisecond {
			t.Fatalf("backoff %d exceeded min(30, 2^n) units", i)
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.failures == 0 {
		t.Fatal("backoff did not advance")
	}
}

func TestSessionBackoffCapsAtTwoUnitsWhileHoldingLeases(t *testing.T) {
	l := newSessionLink(nil, sessionTuning{backoffUnit: 50 * time.Millisecond}, nil)
	l.beat.Leases = []Lease{{AttemptID: "attempt-1", LeaseVersion: 1}}
	for i := 0; i < 12; i++ {
		start := time.Now()
		l.sleepBackoff(context.Background(), &retryAfterError{after: 30 * 50 * time.Millisecond})
		if got := time.Since(start); got > 2*50*time.Millisecond+80*time.Millisecond {
			t.Fatalf("backoff %d took %s while holding a lease; cap is 2 units", i, got)
		}
	}
}
