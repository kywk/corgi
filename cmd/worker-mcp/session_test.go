package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/whippet/corgi/runtime"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// sessionGateway serves node sessions in front of the HTTP fixture.
type sessionGateway struct {
	f             *fixture
	mu            sync.Mutex
	upgradeStatus int  // refuse the WebSocket upgrade with this status
	expireNext    bool // answer the next long poll with session_expired
	empty         bool // push snapshots that omit the assignment
	closeCode     int  // close the stream with this application code
	opens, closes int
	frames, polls int
	leased        int  // heartbeats that carried the lease
	rolledBack    bool // answer every session request with 404, as an older Gateway
	legacyBeats   int  // timed /heartbeat requests forwarded to the fixture
}

func newSessionGateway(t *testing.T, f *fixture) (*sessionGateway, config) {
	t.Helper()
	g := &sessionGateway{f: f}
	server := httptest.NewServer(g)
	t.Cleanup(server.Close)
	cfg := testConfig(t, f, false)
	cfg.GatewayURL = server.URL + "/corgi"
	cfg.gatewayHTTP.Transport = nil
	return g, cfg
}

func (g *sessionGateway) change(fn func()) {
	g.mu.Lock()
	defer g.mu.Unlock()
	fn()
}

func (g *sessionGateway) wait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		g.mu.Lock()
		done := ok()
		g.mu.Unlock()
		if done {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for " + what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (g *sessionGateway) state(beat sessionBeat) map[string]any {
	g.f.mu.Lock()
	defer g.f.mu.Unlock()
	if len(beat.Leases) > 0 && g.f.assigned && g.f.cancelReason == "" {
		g.f.expiry = time.Now().UTC().Add(g.f.leaseTTL())
	}
	state := g.f.beat()
	state["type"] = "state"
	return state
}

func (g *sessionGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const root = "/corgi/v1/nodes/node-test/sessions"
	if !strings.HasPrefix(r.URL.Path, root) {
		if strings.HasSuffix(r.URL.Path, "/heartbeat") {
			g.change(func() { g.legacyBeats++ })
		}
		forward := r.Clone(r.Context())
		forward.URL.Scheme, forward.URL.Host = "https", "gateway.test"
		resp, err := g.f.RoundTrip(forward)
		if err != nil {
			panic(http.ErrAbortHandler)
		}
		for name, values := range resp.Header {
			w.Header()[name] = values
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
		return
	}
	if r.Header.Get("Authorization") != "Bearer GATEWAY_NODE_TOKEN" {
		g.f.t.Error("session request without the node credential")
	}
	g.mu.Lock()
	gone := g.rolledBack
	g.mu.Unlock()
	if gone {
		if r.URL.Path == root {
			g.change(func() { g.opens++ })
		}
		writeJSON(w, 404, map[string]any{"error": map[string]string{"code": "not_found"}})
		return
	}
	switch {
	case r.URL.Path == root:
		g.change(func() { g.opens++ })
		writeJSON(w, 200, map[string]any{
			"session_id": "sess-1", "epoch": 1, "heartbeat_interval_seconds": 1, "lease_ttl_seconds": 10,
			"poll_wait_max_seconds": 1,
			"transports": map[string]string{
				"websocket": "/v1/nodes/node-test/sessions/sess-1/stream",
				"long_poll": "/v1/nodes/node-test/sessions/sess-1/poll",
			},
		})
	case r.Method == http.MethodDelete:
		g.change(func() { g.closes++ })
		w.WriteHeader(204)
	case strings.HasSuffix(r.URL.Path, "/poll"):
		var beat sessionBeat
		g.f.decode(r, &beat)
		g.mu.Lock()
		g.polls++
		if len(beat.Leases) == 1 {
			g.leased++
		}
		expired := g.expireNext
		g.expireNext = false
		g.mu.Unlock()
		if expired {
			writeJSON(w, 409, map[string]any{"error": map[string]string{"code": "session_expired"}})
			return
		}
		time.Sleep(50 * time.Millisecond)
		writeJSON(w, 200, g.state(beat))
	default:
		g.stream(w, r)
	}
}

func (g *sessionGateway) stream(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	status := g.upgradeStatus
	g.mu.Unlock()
	if status != 0 {
		w.WriteHeader(status)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{sessionSubprotocol}})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	beats := make(chan sessionBeat)
	go func() {
		defer close(beats)
		for {
			var beat sessionBeat
			if wsjson.Read(r.Context(), conn, &beat) != nil {
				return
			}
			beats <- beat
		}
	}()
	var last sessionBeat
	push := time.NewTicker(20 * time.Millisecond)
	defer push.Stop()
	for {
		select {
		case beat, ok := <-beats:
			if !ok {
				return
			}
			last = beat
			g.change(func() {
				g.frames++
				if len(beat.Leases) == 1 {
					g.leased++
				}
			})
		case <-push.C:
		}
		g.mu.Lock()
		code, empty := g.closeCode, g.empty
		g.mu.Unlock()
		if code != 0 {
			_ = conn.Close(websocket.StatusCode(code), "")
			for range beats {
			}
			return
		}
		state := g.state(last)
		if empty {
			state["assignments"] = []any{}
		}
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		err := wsjson.Write(ctx, conn, state)
		cancel()
		if err != nil {
			return
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	resp := response(status, value)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.Copy(w, resp.Body)
}

func stopReason(c *testSession) string {
	c.bridge.mu.Lock()
	defer c.bridge.mu.Unlock()
	return c.bridge.state.StopReason
}

func TestSessionWebSocketCarriesLeaseAndPushesCancellation(t *testing.T) {
	f := &fixture{t: t, queued: true}
	g, cfg := newSessionGateway(t, f)
	c := newTestSession(t, cfg)
	c.checkInAndClaim()
	g.wait(t, "a heartbeat with the claimed lease", func() bool { return g.leased > 0 })

	// A snapshot older than the claim must not stop the work.
	g.change(func() { g.empty = true })
	time.Sleep(200 * time.Millisecond)
	if reason := stopReason(c); reason != "" {
		t.Fatalf("stale snapshot stopped work: %s", reason)
	}
	g.change(func() { g.empty = false })

	f.change(func() { f.cancelReason = "policy_revoked" })
	g.wait(t, "the pushed cancellation", func() bool { return stopReason(c) == "policy_revoked" })
	c.call(finishName, finishCancel).wantValue(t, "status", "cancelled")
	g.wait(t, "the session to close", func() bool { return g.closes == 1 })
	g.change(func() {
		if g.opens != 1 || g.polls != 0 || g.frames == 0 {
			t.Errorf("opens=%d polls=%d frames=%d", g.opens, g.polls, g.frames)
		}
	})
}

func TestSessionFallsBackToLongPollAndReopensExpiredSession(t *testing.T) {
	f := &fixture{t: t, queued: true}
	g, cfg := newSessionGateway(t, f)
	g.upgradeStatus = http.StatusForbidden
	c := newTestSession(t, cfg)
	c.bridge.tuning = sessionTuning{backoffUnit: time.Millisecond}
	c.checkInAndClaim()
	g.wait(t, "a long poll with the lease", func() bool { return g.leased > 0 })
	g.change(func() { g.expireNext = true })
	g.wait(t, "a reopened session", func() bool { return g.opens == 2 })
	f.change(func() { f.cancelReason = "cancelled" })
	g.wait(t, "the cancellation", func() bool { return stopReason(c) == "cancelled" })
	g.change(func() {
		if g.frames != 0 {
			t.Error("used a WebSocket after the upgrade was refused")
		}
	})
}

func TestSessionFallsBackToHeartbeatsAfterGatewayRollback(t *testing.T) {
	f := &fixture{t: t}
	g, cfg := newSessionGateway(t, f)
	g.upgradeStatus = http.StatusForbidden
	c := newTestSession(t, cfg)
	c.bridge.tuning = sessionTuning{backoffUnit: time.Millisecond}
	c.call(checkInName, `{}`).wantValue(t, "status", "ready")
	g.wait(t, "a long poll", func() bool { return g.polls > 0 })
	g.change(func() { g.rolledBack, g.legacyBeats = true, 0 })
	g.wait(t, "timed heartbeats after the rollback", func() bool { return g.legacyBeats > 0 })
	g.change(func() {
		if g.opens != 2 {
			t.Errorf("opens=%d: the reopen 404 must switch to the legacy protocol at once", g.opens)
		}
	})
}

func TestSupersededSessionStopsClaimingWithoutReopening(t *testing.T) {
	f := &fixture{t: t, queued: true}
	g, cfg := newSessionGateway(t, f)
	c := newTestSession(t, cfg)
	c.bridge.tuning = sessionTuning{backoffUnit: time.Millisecond}
	c.call(checkInName, `{}`).wantValue(t, "status", "ready")
	g.wait(t, "the stream", func() bool { return g.frames > 0 })
	g.change(func() { g.closeCode = 4009 })
	g.wait(t, "the bridge to stand down", func() bool {
		c.bridge.mu.Lock()
		defer c.bridge.mu.Unlock()
		return c.bridge.superseded
	})
	c.call(claimName, `{}`).wantCode(t, invalidState)
	c.call(checkInName, `{}`).wantCode(t, invalidState)
	time.Sleep(100 * time.Millisecond)
	g.change(func() {
		if g.opens != 1 || g.closes != 0 {
			t.Errorf("superseded session was reopened or closed: opens=%d closes=%d", g.opens, g.closes)
		}
	})
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.claims) != 0 {
		t.Fatal("claimed after being superseded")
	}
}

func TestStdioProcessEndsWhenSuperseded(t *testing.T) {
	f := &fixture{t: t, queued: true}
	g, cfg := newSessionGateway(t, f)
	cfg.StateDir = shortDir(t)
	inReader, inWriter := io.Pipe()
	defer inWriter.Close()
	done := make(chan fault, 1)
	go func() { done <- runStdio(context.Background(), cfg, inReader, io.Discard) }()
	send := func(line string) { _, _ = io.WriteString(inWriter, line+"\n") }
	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`)
	send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	send(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"corgi_worker_check_in","arguments":{}}}`)
	g.wait(t, "the stream", func() bool { return g.frames > 0 })
	g.change(func() { g.closeCode = 4009 })
	select {
	case code := <-done:
		if code != "session_superseded" {
			t.Fatalf("exit reason %q", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("stdio process kept running after being superseded")
	}
}

func TestBackoffCapDependsOnHeldLease(t *testing.T) {
	var held bool
	link := newSessionLink(gatewayClient{}, sessionTuning{backoffUnit: time.Second}, time.Second, func() (sessionBeat, bool) {
		if held {
			return sessionBeat{Leases: []runtime.Lease{{AttemptID: "a", LeaseVersion: 1}}}, true
		}
		return sessionBeat{}, true
	}, nil)
	link.failures = 10 // far past 2^n reaching either cap
	for i := 0; i < 200; i++ {
		held = true
		if d := link.backoffDelay(0); d > 2*time.Second {
			t.Fatalf("held backoff %s exceeds 2s", d)
		}
		if d := link.backoffDelay(30 * time.Second); d != 2*time.Second {
			t.Fatalf("held Retry-After %s, want capped to 2s", d)
		}
	}
	held = false
	longest := time.Duration(0)
	for i := 0; i < 400; i++ {
		d := link.backoffDelay(0)
		if d > 30*time.Second {
			t.Fatalf("idle backoff %s exceeds 30s", d)
		}
		longest = max(longest, d)
	}
	if longest <= 2*time.Second {
		t.Fatalf("idle backoff never exceeded 2s (%s)", longest)
	}
	if d := link.backoffDelay(10 * time.Second); d < 10*time.Second || d > 30*time.Second {
		t.Fatalf("idle Retry-After %s, want within [10s, 30s]", d)
	}
}
