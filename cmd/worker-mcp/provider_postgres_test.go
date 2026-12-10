package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestLiveManagerProviderSession(t *testing.T) {
	g := newLiveGatewayWithProviderSession(t, false)
	providerPath := "/v1/admin/providers/" + liveProvider
	issued := g.api(201, "POST", providerPath+"/credentials", g.admin, map[string]any{})
	credential := issued["token"].(string)
	credentialID := issued["credential_id"].(string)
	manager := &managerRun{t: t, g: g, dir: shortDir(t), state: filepath.Join(shortDir(t), "s")}
	nodeToken, cfg := g.managerNode("mgr", 3, []map[string]any{
		hostPool("claude", liveClaude, "claude_code", 1, "gate", manager.dir, 300, 2),
		hostPool("codex", liveCodex, "codex", 2, "gate", manager.dir, 300, 2),
	})
	providerConfig := map[string]string{"provider_id": liveProvider, "token_env": "FIXTURE_PROVIDER_KEY"}
	start := func() func() {
		cmd := exec.Command(g.binary, "serve", "-config", manager.writeConfig(cfg))
		cmd.Env = []string{"GATEWAY_NODE_TOKEN=" + nodeToken, "FIXTURE_PROVIDER_KEY=" + credential,
			"MGR_MODE=gate", "MGR_DIR=" + manager.dir, "PATH=" + os.Getenv("PATH")}
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		t.Cleanup(func() { _ = cmd.Process.Kill() })
		return func() {
			if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(20 * time.Second):
				t.Fatal("serve did not stop after SIGTERM")
			}
		}
	}
	providerState := func() map[string]any {
		for _, item := range g.api(200, "GET", "/v1/admin/providers", g.admin, nil)["providers"].([]any) {
			if provider := item.(map[string]any); provider["id"] == liveProvider {
				return provider
			}
		}
		t.Fatal("fixture Provider is missing")
		return nil
	}
	connected := func() bool { return providerState()["connection_state"] == "connected" }

	if connected() {
		t.Fatal("Provider was connected before the Manager started")
	}
	cfg["model_provider"] = providerConfig
	stop := start()
	eventuallyFor(t, 12*time.Second, "Manager Provider to connect", connected)
	first := g.submitTo("summary-codex", "provider-first", liveCodex)
	eventuallyFor(t, 12*time.Second, "Provider to report occupied and free seats", func() bool {
		var max, busy, free int
		if err := g.db.QueryRow(`SELECT max_workers,busy_workers,free_slots FROM gateway_model_provider_sessions
			WHERE provider_id=$1 AND closed_at IS NULL`, liveProvider).Scan(&max, &busy, &free); err != nil {
			t.Fatal(err)
		}
		return max == 3 && busy == 1 && free == 2
	})
	if seat := g.taskSeat(first); !strings.HasPrefix(seat, "worker_pool=codex ") || !strings.HasSuffix(seat, "worker_model="+liveCodex) {
		t.Fatalf("task assigned to %s", seat)
	}
	manager.release(1)
	eventuallyFor(t, 12*time.Second, "first external task to succeed", func() bool { return g.taskStatus(first) == "succeeded" })
	stop()
	var active int
	if err := g.db.QueryRow(`SELECT count(*) FROM (
		SELECT session_id FROM gateway_model_provider_sessions WHERE provider_id=$1 AND closed_at IS NULL
		UNION ALL SELECT session_id FROM gateway_node_sessions WHERE node_id='mgr' AND closed_at IS NULL
	) sessions`, liveProvider).Scan(&active); err != nil || active != 0 {
		t.Fatalf("SIGTERM left %d active sessions (%v)", active, err)
	}

	stop = start()
	eventuallyFor(t, 12*time.Second, "Manager Provider to reconnect with saved revision", func() bool {
		return connected() && providerState()["manager_revision"] == float64(1)
	})
	second := g.submitTo("summary-codex", "provider-reconnected", liveCodex)
	manager.release(1)
	eventuallyFor(t, 12*time.Second, "external task to succeed after reconnection", func() bool {
		return g.taskStatus(second) == "succeeded"
	})

	// Revoking the Provider identity leaves the same node session delivering heartbeats.
	readNode := func() (int64, time.Time) {
		var epoch int64
		var seen time.Time
		if err := g.db.QueryRow(`SELECT epoch,last_seen_at FROM gateway_node_sessions
			WHERE node_id='mgr' AND closed_at IS NULL`).Scan(&epoch, &seen); err != nil {
			t.Fatal(err)
		}
		return epoch, seen
	}
	epoch, lastSeen := readNode()
	g.api(204, "DELETE", providerPath+"/credentials/"+credentialID, g.admin, nil)
	eventuallyFor(t, 12*time.Second, "same node session to heartbeat after Provider revocation", func() bool {
		currentEpoch, seen := readNode()
		return !connected() && currentEpoch == epoch && seen.Sub(lastSeen) >= 2*time.Second
	})
	stop()
}
