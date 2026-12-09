package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	wrongAck      bool // reply with a different seq to test sync timeout
	hangPoll      bool // hold the next long poll until context cancellation
	closeCode     int  // close the stream with this application code
	opens, closes int
	streams       int
	frames, polls int
	leased        int     // heartbeats that carried the lease
	seqs          []int64 // seq numbers observed on WebSocket heartbeats
	pollWaits     []int64 // wait_seconds observed on long polls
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

func (g *sessionGateway) state(beat sessionBeat, ack *int64, transport, wake string) map[string]any {
	g.f.mu.Lock()
	defer g.f.mu.Unlock()
	if wake == "heartbeat" {
		g.f.draining = beat.Draining
		if len(beat.Leases) > 0 && g.f.assigned && g.f.cancelReason == "" {
			g.f.expiry = time.Now().UTC().Add(g.f.leaseTTL())
		}
	}
	state := g.f.beat()
	if transport == "websocket" {
		state["type"] = "state"
		if ack == nil {
			state["ack"] = nil
		} else {
			state["ack"] = *ack
		}
	}
	state["session"] = map[string]any{
		"session_id": "sess-1", "epoch": 1, "transport": transport, "wake_reason": wake,
	}
	return state
}

func (g *sessionGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const root = "/corgi/v1/nodes/node-test/sessions"
	if !strings.HasPrefix(r.URL.Path, root) {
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
	switch {
	case r.URL.Path == root:
		g.change(func() { g.opens++ })
		writeJSON(w, 200, map[string]any{
			"session_id": "sess-1", "epoch": 1, "heartbeat_interval_seconds": 1, "lease_ttl_seconds": 10,
			"poll_wait_max_seconds": 25,
			"transports": map[string]string{
				"websocket": "/v1/nodes/node-test/sessions/sess-1/stream",
				"long_poll": "/v1/nodes/node-test/sessions/sess-1/poll",
			},
		})
	case r.Method == http.MethodDelete:
		g.change(func() { g.closes++ })
		w.WriteHeader(204)
	case strings.HasSuffix(r.URL.Path, "/poll"):
		var body struct {
			sessionBeat
			WaitSeconds int64 `json:"wait_seconds"`
		}
		g.f.decode(r, &body)
		g.mu.Lock()
		g.polls++
		g.pollWaits = append(g.pollWaits, body.WaitSeconds)
		if len(body.Leases) == 1 {
			g.leased++
		}
		expired := g.expireNext
		g.expireNext = false
		hang := g.hangPoll && body.WaitSeconds > 1
		g.mu.Unlock()
		if expired {
			writeJSON(w, 409, map[string]any{"error": map[string]string{"code": "session_expired"}})
			return
		}
		if hang {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(5 * time.Second):
			}
		} else {
			time.Sleep(50 * time.Millisecond)
		}
		writeJSON(w, 200, g.state(body.sessionBeat, nil, "long_poll", "heartbeat"))
	default:
		g.stream(w, r)
	}
}

type wireWSBeat struct {
	Type string `json:"type"`
	Seq  int64  `json:"seq"`
	sessionBeat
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
	g.change(func() { g.streams++ })
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	beats := make(chan wireWSBeat)
	go func() {
		defer close(beats)
		var lastSeq int64
		for {
			var beat wireWSBeat
			if wsjson.Read(ctx, conn, &beat) != nil {
				return
			}
			if beat.Type != "heartbeat" || beat.Seq <= lastSeq {
				_ = conn.Close(4400, "invalid_request")
				return
			}
			lastSeq = beat.Seq
			select {
			case beats <- beat:
			case <-ctx.Done():
				return
			}
		}
	}()
	var last sessionBeat
	push := time.NewTicker(20 * time.Millisecond)
	defer push.Stop()
	for {
		var ack *int64
		wake := "work"
		select {
		case beat, ok := <-beats:
			if !ok {
				return
			}
			last = beat.sessionBeat
			seq := beat.Seq
			ack = &seq
			wake = "heartbeat"
			g.change(func() {
				g.frames++
				g.seqs = append(g.seqs, seq)
				if len(beat.Leases) == 1 {
					g.leased++
				}
			})
		case <-push.C:
		}
		g.mu.Lock()
		code, empty, wrongAck := g.closeCode, g.empty, g.wrongAck
		g.mu.Unlock()
		if code != 0 {
			_ = conn.Close(websocket.StatusCode(code), "")
			return
		}
		if ack != nil && wrongAck {
			*ack += 1000
		}
		state := g.state(last, ack, "websocket", wake)
		if ack == nil && empty {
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
	eventuallyLive(t, "the pushed cancellation", func() bool { return stopReason(c) == "policy_revoked" })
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
	eventuallyLive(t, "the cancellation", func() bool { return stopReason(c) == "cancelled" })
	g.change(func() {
		if g.frames != 0 {
			t.Error("used a WebSocket after the upgrade was refused")
		}
	})
}

func TestSyncHeartbeatTimeoutTriggersReconnect(t *testing.T) {
	f := &fixture{t: t, queued: true}
	g, cfg := newSessionGateway(t, f)
	c := newTestSession(t, cfg)
	c.bridge.tuning = sessionTuning{backoffUnit: time.Millisecond, syncTimeout: 120 * time.Millisecond}
	c.checkInAndClaim()
	g.wait(t, "initial stream frames", func() bool { return g.frames > 0 })

	// A push and an ack for a different seq cannot complete a synchronous request.
	g.change(func() { g.wrongAck = true })
	c.call(statusName, statusArgs).wantCode(t, gatewayUnavailable)
	g.change(func() { g.wrongAck = false })
	g.wait(t, "the same session to reconnect after timeout", func() bool { return g.opens == 1 && g.streams == 2 })
	c.call(statusName, statusArgs).wantValue(t, "status", "running")
}

func TestSyncHeartbeatOverLongPollPreemptsIdlePoll(t *testing.T) {
	f := &fixture{t: t, queued: true}
	g, cfg := newSessionGateway(t, f)
	g.upgradeStatus = http.StatusForbidden
	g.hangPoll = true
	c := newTestSession(t, cfg)
	c.bridge.tuning = sessionTuning{backoffUnit: time.Millisecond, minPollGap: time.Millisecond, syncTimeout: 2 * time.Second}
	c.checkInAndClaim()
	g.wait(t, "hanging idle poll", func() bool {
		for _, w := range g.pollWaits {
			if w > 1 {
				return true
			}
		}
		return false
	})
	c.call(statusName, statusArgs).wantValue(t, "status", "running")
	g.change(func() {
		if g.opens != 1 {
			t.Fatalf("opens = %d, want 1 (must reuse existing session)", g.opens)
		}
	})
}

func TestSyncPollPublishesOtherSeatsRenewal(t *testing.T) {
	expires := time.Now().UTC().Add(3 * time.Second)
	f := &fixture{t: t, assigned: true, expiry: expires}
	g, cfg := newSessionGateway(t, f)
	g.upgradeStatus, g.hangPoll = http.StatusForbidden, true
	gateway := newGatewayClient(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	if _, code := gateway.register(ctx, cfg.Kind, cfg.Capabilities, nil, nil); code != "" {
		cancel()
		t.Fatalf("register: %s", code)
	}
	link := newSessionLink(gateway, sessionTuning{}, time.Second, func() (sessionBeat, bool) {
		return sessionBeat{Leases: []runtime.Lease{{AttemptID: wantAssignment, LeaseVersion: 41}}}, true
	})
	go link.run(ctx)
	defer func() {
		cancel()
		<-link.done
	}()
	if _, code := link.sync(ctx); code != "" {
		t.Fatalf("sync poll: %s", code)
	}
	select {
	case state := <-link.states:
		if len(state.Assignments) != 1 || state.Assignments[0].AttemptID != wantAssignment ||
			!state.Assignments[0].ExpiresAt.After(expires) {
			t.Fatal("shared session did not publish the renewed lease")
		}
	case <-ctx.Done():
		t.Fatal("shared session did not publish the sync snapshot")
	}
}

func TestConfigRejectsOldProjectsMapAndValidatesPluginExamples(t *testing.T) {
	f := &fixture{t: t}
	valid := testConfig(t, f, false)
	raw, err := json.Marshal(valid)
	if err != nil {
		t.Fatal(err)
	}
	goodPath := filepath.Join(t.TempDir(), "good.json")
	if err := os.WriteFile(goodPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok := loadConfig(goodPath, func(k string) string { return k }); !ok {
		t.Fatal("valid config rejected")
	}

	// Old map-shaped projects must fail.
	badMapPath := filepath.Join(t.TempDir(), "old-map.json")
	var obj map[string]any
	_ = json.Unmarshal(raw, &obj)
	obj["projects"] = map[string]any{"project-test": map[string]any{"result_url": "https://domain.test/result"}}
	badMapBytes, _ := json.Marshal(obj)
	_ = os.WriteFile(badMapPath, badMapBytes, 0600)
	if _, ok := loadConfig(badMapPath, func(k string) string { return k }); ok {
		t.Fatal("legacy map-shaped projects accepted")
	}

	// Missing workspace_id must fail.
	missingWSPath := filepath.Join(t.TempDir(), "missing-ws.json")
	obj["projects"] = []map[string]any{{"project_id": "project-test", "result_url": "https://domain.test/result"}}
	missingWSBytes, _ := json.Marshal(obj)
	_ = os.WriteFile(missingWSPath, missingWSBytes, 0600)
	if _, ok := loadConfig(missingWSPath, func(k string) string { return k }); ok {
		t.Fatal("projects entry missing workspace_id accepted")
	}

	// All plugin node/manager example configs must load cleanly.
	examples := []string{
		"../../plugins/worker/skills/corgi-worker/assets/node.example.json",
		"../../plugins/worker/skills/corgi-worker/assets/node.serve.example.json",
		"../../plugins/manager/skills/corgi-manager-mode/manager-mode.serve.example.json",
	}
	for _, example := range examples {
		if _, ok := loadConfig(example, func(k string) string { return k }); !ok {
			t.Fatalf("plugin example %s rejected by loadConfig", example)
		}
	}
}

func TestSyncHeartbeatMatchesSeqAndRejectsCrossWorkspace(t *testing.T) {
	f := &fixture{t: t, queued: true}
	g, cfg := newSessionGateway(t, f)
	c := newTestSession(t, cfg)
	c.checkInAndClaim()
	c.call(statusName, statusArgs).wantValue(t, "status", "running")
	g.change(func() {
		if g.opens != 1 || len(g.seqs) < 2 {
			t.Fatalf("expected sync heartbeats over single session: opens=%d seqs=%v", g.opens, g.seqs)
		}
		for i, s := range g.seqs {
			if s <= 0 || (i > 0 && s <= g.seqs[i-1]) {
				t.Fatalf("seqs not strictly increasing positive integers: %v", g.seqs)
			}
		}
	})
	a := f.work()
	if !c.bridge.validWork(a) {
		t.Fatal("matching workspace/project assignment rejected")
	}
	a.WorkspaceID = "other-workspace"
	if c.bridge.validWork(a) {
		t.Fatal("cross-workspace assignment with same project_id accepted")
	}
}

func TestSupersededSessionStopsClaimingWithoutReopening(t *testing.T) {
	f := &fixture{t: t, queued: true}
	g, cfg := newSessionGateway(t, f)
	c := newTestSession(t, cfg)
	c.bridge.tuning = sessionTuning{backoffUnit: time.Millisecond}
	c.call(checkInName, `{}`).wantValue(t, "status", "ready")
	g.wait(t, "the stream", func() bool { return g.frames > 0 })
	g.change(func() { g.closeCode = 4009 })
	select {
	case <-c.bridge.lostSignal:
	case <-time.After(5 * time.Second):
		t.Fatal("the bridge did not stand down")
	}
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
	})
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
