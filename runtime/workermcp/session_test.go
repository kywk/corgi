package workermcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/whippet/corgi/runtime"
)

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
	waitForState(t, "the pushed cancellation", func() bool { return stopReason(c) == "policy_revoked" })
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
	waitForState(t, "the cancellation", func() bool { return stopReason(c) == "cancelled" })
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
	if _, code := gateway.register(ctx, cfg, nil); code != "" {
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
func waitForState(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for " + what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
