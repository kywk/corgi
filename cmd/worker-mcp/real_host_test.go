package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestRealHostThreeTasks drives the local Claude Code CLI as the host of serve
// against a real Gateway and the isolated database. It is opt-in because it
// calls a model: set CORGI_REAL_HOST=1.
func TestRealHostThreeTasks(t *testing.T) {
	if os.Getenv("CORGI_REAL_HOST") != "1" {
		t.Skip("set CORGI_REAL_HOST=1 to run the Claude Code host")
	}
	g := newLiveGateway(t)
	token, raw := g.node("real-node")
	plugin, _ := filepath.Abs("../../plugins/worker")
	stateDir := filepath.Join(shortDir(t), "s")
	raw["state_dir"] = stateDir
	raw["worker_pools"] = []map[string]any{{"pool_id": "claude", "capacity": 1, "host": map[string]any{
		"type": "claude_code",
		"command": []string{"claude", "-p", "--model", "sonnet", "--plugin-dir", plugin,
			"--allowedTools", "mcp__plugin_corgi-worker_corgi-worker__*", "--",
			"使用 corgi-worker Skill 處理一件 Corgi 任務。任務沒有領域工具：領到件後直接以 corgi_worker_finish 提交 succeeded，output 寫 ok。"},
		"working_dir":         shortDir(t),
		"env_allowlist":       []string{"PATH", "HOME", "USER", "TMPDIR", "LANG", "ANTHROPIC_API_KEY", "GOPATH", "GOCACHE", "GOFLAGS"},
		"max_runtime_seconds": 300, "stop_grace_seconds": 20,
	}}}
	data, _ := json.Marshal(raw)
	path := filepath.Join(shortDir(t), "node.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GATEWAY_NODE_TOKEN", token)
	cfg, ok := loadConfig(path, os.Getenv)
	if !ok {
		t.Fatal("invalid configuration")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan fault, 1)
	go func() { done <- runServe(ctx, cfg, serveOptions{}) }()
	defer func() {
		cancel()
		<-done
	}()

	online := func() string {
		out := g.api(200, "GET", "/v1/admin/nodes", g.admin, nil)
		list, _ := out["nodes"].([]any)
		for _, item := range list {
			n, _ := item.(map[string]any)
			if n["node_id"] == "real-node" {
				return strings.Join([]string{asString(n["status"]), asString(n["connection_state"]), asString(n["transport"]), asString(n["session_epoch"])}, "/")
			}
		}
		return "missing"
	}
	dir := filepath.Join(stateDir, "slots", "claude-0", "attempts")
	for end := time.Now().Add(30 * time.Second); !strings.HasPrefix(online(), "online/connected"); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("node never came online")
		}
	}
	var states []string
	for i := 1; i <= 3; i++ {
		id := g.submit("real-" + string(rune('0'+i)))
		deadline := time.Now().Add(6 * time.Minute)
		status := ""
		for time.Now().Before(deadline) {
			status = g.taskStatus(id)
			states = append(states, online())
			if status == "succeeded" || status == "failed" || status == "cancelled" {
				break
			}
			time.Sleep(2 * time.Second)
		}
		var attempt, lease string
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
			files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
			for _, f := range files {
				body, _ := os.ReadFile(f)
				var j journal
				if json.Unmarshal(body, &j) == nil && j.Lease != nil && j.Lease.TaskID == id {
					attempt, lease = j.Lease.AttemptID, asString(j.Lease.LeaseVersion)
				}
			}
			if attempt != "" {
				break
			}
		}
		t.Logf("task=%s attempt=%s lease_version=%s status=%s node=%s", id, attempt, lease, status, online())
		if status != "succeeded" {
			t.Fatalf("task %s ended as %s", id, status)
		}
	}
	for _, s := range states {
		if !strings.HasPrefix(s, "online/connected/websocket/1") && !strings.HasPrefix(s, "busy/connected/websocket/1") {
			t.Errorf("node was not online and connected: %s", s)
		}
	}
	counts := map[string]int{}
	for _, s := range states {
		counts[s]++
	}
	t.Logf("node samples=%d by status/connection/transport/epoch: %v", len(states), counts)
}

func asString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// TestRealHostManagerCrossGroup runs a Manager with two groups (2+1 seats) whose
// hosts are the local Claude Code CLI, and completes three tasks at once. Opt-in
// like TestRealHostThreeTasks: set CORGI_REAL_HOST=1.
func TestRealHostManagerCrossGroup(t *testing.T) {
	if os.Getenv("CORGI_REAL_HOST") != "1" {
		t.Skip("set CORGI_REAL_HOST=1 to run the Claude Code host")
	}
	g := newLiveGateway(t)
	plugin, _ := filepath.Abs("../../plugins/worker")
	host := func(name string) map[string]any {
		return map[string]any{
			"type": "claude_code",
			"command": []string{"claude", "-p", "--model", "sonnet", "--plugin-dir", plugin,
				"--allowedTools", "mcp__plugin_corgi-worker_corgi-worker__*", "--",
				"使用 corgi-worker Skill 處理一件 Corgi 任務。任務沒有領域工具：領到件後直接以 corgi_worker_finish 提交 succeeded，output 寫 " + name + "。"},
			"working_dir":         shortDir(t),
			"env_allowlist":       []string{"PATH", "HOME", "USER", "TMPDIR", "LANG", "ANTHROPIC_API_KEY", "GOPATH", "GOCACHE", "GOFLAGS"},
			"max_runtime_seconds": 300, "stop_grace_seconds": 20,
		}
	}
	token, raw := g.managerNode("real-manager", 3, []map[string]any{
		{"pool_id": "alpha", "model": "sonnet-a", "capacity": 2, "host": host("alpha")},
		{"pool_id": "beta", "model": "sonnet-b", "capacity": 1, "host": host("beta")}})
	raw["state_dir"] = filepath.Join(shortDir(t), "s")
	data, _ := json.Marshal(raw)
	path := filepath.Join(shortDir(t), "node.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GATEWAY_NODE_TOKEN", token)
	cfg, ok := loadConfig(path, os.Getenv)
	if !ok {
		t.Fatal("invalid configuration")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan fault, 1)
	go func() { done <- runServe(ctx, cfg, serveOptions{}) }()
	defer func() {
		cancel()
		<-done
	}()
	time.Sleep(5 * time.Second)
	var tasks []string
	for i := 0; i < 3; i++ {
		tasks = append(tasks, g.submit("real-manager-"+string(rune('0'+i))))
	}
	deadline := time.Now().Add(8 * time.Minute)
	for _, id := range tasks {
		status := ""
		for time.Now().Before(deadline) {
			if status = g.taskStatus(id); status == "succeeded" || status == "failed" || status == "cancelled" {
				break
			}
			time.Sleep(2 * time.Second)
		}
		t.Logf("task=%s status=%s %s", id, status, g.taskSeat(id))
		if status != "succeeded" {
			t.Fatalf("task %s ended as %s", id, status)
		}
	}
}
