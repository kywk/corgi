package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Manager mode against a real Gateway and PostgreSQL. The hosts are this test
// binary (TestManagerHost), steered by files in MGR_DIR, so no model is called.

var attemptInReply = regexp.MustCompile(`attempt_id\\?":\\?"([A-Za-z0-9._:-]+)`)

// TestManagerHost is the host the daemon launches. Its working directory name
// is the seat (<pool>-<slot>); it records that and waits for the test to steer it.
func TestManagerHost(t *testing.T) {
	mode, dir := os.Getenv("MGR_MODE"), os.Getenv("MGR_DIR")
	if mode == "" || dir == "" {
		t.Skip("helper only")
	}
	if mode == "stubborn" {
		signal.Ignore(syscall.SIGTERM)
	}
	conn, err := net.Dial("unix", os.Getenv(attachEnv))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	reader := bufio.NewReader(conn)
	id := 0
	call := func(method string, params any) string {
		id++
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
		_, _ = conn.Write(append(body, '\n'))
		line, _ := reader.ReadString('\n')
		return line
	}
	call("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": struct{}{},
		"clientInfo": map[string]string{"name": "h", "version": "1"}})
	_, _ = conn.Write([]byte("{\"jsonrpc\":\"2.0\",\"method\":\"notifications/initialized\"}\n"))
	tool := func(name string, args any) string {
		return call("tools/call", map[string]any{"name": name, "arguments": args})
	}
	if !strings.Contains(tool(checkInName, map[string]any{}), "ready") {
		os.Exit(3)
	}
	claimed := tool(claimName, map[string]any{})
	match := attemptInReply.FindStringSubmatch(claimed)
	if match == nil {
		os.Exit(4)
	}
	attempt := match[1]
	cwd, _ := os.Getwd()
	_ = os.WriteFile(filepath.Join(dir, attempt+".started"), []byte(filepath.Base(cwd)), 0600)
	finish := func() {
		tool(finishName, map[string]any{"attempt_id": attempt, "status": "succeeded", "output": "ok"})
		_ = os.WriteFile(filepath.Join(dir, attempt+".done"), nil, 0600)
	}
	switch mode {
	case "gate": // finish once the test hands out a token
		for end := time.Now().Add(3 * time.Minute); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			tokens, _ := filepath.Glob(filepath.Join(dir, "release-*"))
			for _, token := range tokens {
				if os.Remove(token) == nil {
					finish()
					return
				}
			}
		}
	case "kill_first": // the first host dies without finishing
		if f, err := os.OpenFile(filepath.Join(dir, "killed"), os.O_CREATE|os.O_EXCL, 0600); err == nil {
			f.Close()
			_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
		}
		finish()
	default: // hang, stubborn
		time.Sleep(3 * time.Minute)
	}
}

type managerRun struct {
	t      *testing.T
	g      *liveGateway
	dir    string // MGR_DIR
	state  string
	token  string
	config string
	cancel context.CancelFunc
	done   chan fault
}

// managerNode issues a Manager node and returns the process configuration.
func (g *liveGateway) managerNode(id string, capacity int, pools []map[string]any) (token string, cfg map[string]any) {
	g.t.Helper()
	token, _ = g.api(201, "POST", "/v1/admin/nodes", g.admin, map[string]any{"id": id, "name": id, "kind": "manager",
		"mode": "self_managed", "model_route": "external", "capacity": capacity, "pool_id": "local",
		"projects": []map[string]any{{"workspace_id": "qa", "project_id": "qa"}}})["token"].(string)
	return token, map[string]any{"gateway_url": g.url, "node_id": id, "kind": "manager", "model_route": "external",
		"capacity": capacity, "capabilities": []string{"notes.summarize"}, "worker_pools": pools,
		"projects": []map[string]any{{"workspace_id": "qa", "project_id": "qa", "result_url": g.results}}}
}

func (g *liveGateway) agent(id string, models []string) {
	g.t.Helper()
	g.api(201, "POST", "/v1/admin/company-agents", g.admin, map[string]any{"id": id, "name": id, "enabled": true,
		"capability": "notes.summarize", "model_id": "", "model_route": "external", "model_requests": 0, "tools": []string{},
		"harness": "", "skills": []string{}, "external_models": models,
		"pricing": map[string]any{"kind": "free", "amount_minor": 0, "currency": ""}})
	g.api(200, "PUT", "/v1/admin/projects/qa/workspaces/qa/agents/"+id, g.admin, map[string]any{"allow_project_customization": false})
}

func (g *liveGateway) submitTo(agent, key string) string {
	g.t.Helper()
	id, _ := g.api(202, "POST", "/v1/tasks", g.key, map[string]any{"workspace_id": "qa", "agent_id": agent,
		"input": map[string]string{"note_id": "welcome"}, "idempotency_key": key})["task_id"].(string)
	return id
}

func (g *liveGateway) cancelTask(id string) {
	g.api(200, "POST", "/v1/tasks/"+id+"/cancel", g.key, map[string]any{})
}

func hostPool(id, model, hostType string, capacity int, mode, dir string, runtimeSeconds, grace int) map[string]any {
	return map[string]any{"pool_id": id, "model": model, "capacity": capacity, "host": map[string]any{
		"type": hostType, "command": []string{os.Args[0], "-test.run=^TestManagerHost$"},
		"working_dir": dir, "env_allowlist": []string{"MGR_MODE", "MGR_DIR", "PATH"},
		"max_runtime_seconds": runtimeSeconds, "stop_grace_seconds": grace}}
}

func (m *managerRun) writeConfig(cfg map[string]any) string {
	cfg["state_dir"] = m.state
	data, _ := json.Marshal(cfg)
	path := filepath.Join(shortDir(m.t), "node.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		m.t.Fatal(err)
	}
	return path
}

// startInProcess runs the daemon inside the test.
func (g *liveGateway) startInProcess(token string, cfg map[string]any, mode string) *managerRun {
	t := g.t
	m := &managerRun{t: t, g: g, dir: shortDir(t), state: filepath.Join(shortDir(t), "s"), token: token}
	t.Setenv("MGR_MODE", mode)
	t.Setenv("MGR_DIR", m.dir)
	t.Setenv("GATEWAY_NODE_TOKEN", token)
	path := m.writeConfig(cfg)
	loaded, ok := loadConfig(path, os.Getenv)
	if !ok {
		t.Fatal("invalid configuration")
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel, m.done = cancel, make(chan fault, 1)
	go func() { m.done <- runServe(ctx, loaded, serveOptions{claimEvery: 2 * time.Second}) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-m.done:
		case <-time.After(20 * time.Second):
			t.Error("serve did not stop")
		}
	})
	return m
}

func (m *managerRun) started() map[string]string { // attempt -> seat
	out := map[string]string{}
	files, _ := filepath.Glob(filepath.Join(m.dir, "*.started"))
	for _, f := range files {
		seat, _ := os.ReadFile(f)
		out[strings.TrimSuffix(filepath.Base(f), ".started")] = string(seat)
	}
	return out
}

func (m *managerRun) seatsByPool() map[string]int {
	counts := map[string]int{}
	for _, seat := range m.started() {
		pool, _, _ := strings.Cut(seat, "-")
		counts[pool]++
	}
	return counts
}

func (m *managerRun) release(n int) {
	for i := 0; i < n; i++ {
		name := filepath.Join(m.dir, fmt.Sprintf("release-%d-%d", time.Now().UnixNano(), i))
		if err := os.WriteFile(name, nil, 0600); err != nil {
			m.t.Fatal(err)
		}
	}
}

func eventuallyFor(t *testing.T, limit time.Duration, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(limit); !ok(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timed out waiting for " + what)
		}
	}
}

func (g *liveGateway) taskSeat(id string) string {
	g.t.Helper()
	task := g.api(200, "GET", "/v1/admin/tasks/"+id, g.admin, nil)
	var found []string
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for _, key := range []string{"worker_pool", "worker_slot", "worker_model"} {
				if value, ok := x[key]; ok && value != nil {
					found = append(found, fmt.Sprintf("%s=%v", key, value))
				}
			}
			for _, child := range x {
				walk(child)
			}
		case []any:
			for _, child := range x {
				walk(child)
			}
		}
	}
	walk(task)
	return strings.Join(found, " ")
}

// SA8: claude 3 + codex 2 seats; six tasks of any model run 5 and queue 1;
// a finished seat takes the queued one; codex-only tasks never reach claude seats.
func TestLiveManagerSeatsAndModelRouting(t *testing.T) {
	g := newLiveGateway(t)
	g.agent("any-model", nil)
	g.agent("codex-only", []string{"m-codex"})
	dir := shortDir(t)
	token, cfg := g.managerNode("mgr", 5, []map[string]any{
		hostPool("claude", "m-claude", "claude_code", 3, "gate", dir, 300, 5),
		hostPool("codex", "m-codex", "codex", 2, "gate", dir, 300, 5)})
	m := g.startInProcess(token, cfg, "gate")

	var tasks []string
	for i := 0; i < 6; i++ {
		tasks = append(tasks, g.submitTo("any-model", fmt.Sprintf("any-%d", i)))
	}
	eventuallyFor(t, 30*time.Second, "five seats running", func() bool { return len(m.started()) == 5 })
	time.Sleep(3 * time.Second) // the sixth must not start anywhere
	by := m.seatsByPool()
	queued := 0
	for _, id := range tasks {
		if g.taskStatus(id) == "queued" {
			queued++
		}
	}
	if len(m.started()) != 5 || by["claude"] != 3 || by["codex"] != 2 || queued != 1 {
		t.Fatalf("running %d by pool %v, queued %d", len(m.started()), by, queued)
	}
	t.Logf("six any-model tasks: running=%d by_pool=%v queued=%d", len(m.started()), by, queued)

	m.release(1)
	eventuallyFor(t, 30*time.Second, "the queued task to be taken", func() bool { return len(m.started()) == 6 })
	m.release(5)
	for _, id := range tasks {
		id := id
		eventuallyFor(t, 30*time.Second, "task "+id+" to succeed", func() bool { return g.taskStatus(id) == "succeeded" })
		t.Logf("task=%s %s", id, g.taskSeat(id))
	}

	leftover, _ := filepath.Glob(filepath.Join(m.dir, "release-*"))
	for _, token := range leftover {
		_ = os.Remove(token) // a token no host used must not finish the next batch
	}
	before := len(m.started())
	var codex []string
	for i := 0; i < 3; i++ {
		codex = append(codex, g.submitTo("codex-only", fmt.Sprintf("codex-%d", i)))
	}
	eventuallyFor(t, 30*time.Second, "codex seats running", func() bool { return len(m.started()) == before+2 })
	time.Sleep(3 * time.Second)
	if len(m.started()) != before+2 {
		for attempt, seat := range m.started() {
			_, done := os.Stat(filepath.Join(m.dir, attempt+".done"))
			t.Logf("attempt=%s seat=%s finished=%v", attempt, seat, done == nil)
		}
		for _, id := range codex {
			t.Logf("task=%s status=%s", id, g.taskStatus(id))
		}
		t.Fatalf("a third codex-only task started: %d", len(m.started())-before)
	}
	claudeNow, codexNow := m.seatsByPool()["claude"], m.seatsByPool()["codex"]
	t.Logf("codex-only tasks: started=%d claude_total=%d codex_total=%d", len(m.started())-before, claudeNow, codexNow)
	if claudeNow != by["claude"]+1 /* the sixth any-model task may have run on claude */ && claudeNow != by["claude"] {
		t.Fatalf("a codex-only task reached a claude seat: claude seats started %d", claudeNow)
	}
	m.release(3)
	for _, id := range codex {
		id := id
		eventuallyFor(t, 30*time.Second, "codex task "+id+" to succeed", func() bool { return g.taskStatus(id) == "succeeded" })
		seat := g.taskSeat(id)
		t.Logf("task=%s %s", id, seat)
		if !strings.Contains(seat, "worker_pool=codex") {
			t.Fatalf("codex-only task placed on %q", seat)
		}
	}
}

// SA6: a host killed mid-task fails its attempt; the next task is claimed normally.
func TestLiveManagerHostKilledThenNextTaskRuns(t *testing.T) {
	g := newLiveGateway(t)
	dir := shortDir(t)
	token, cfg := g.managerNode("mgr-kill", 1, []map[string]any{hostPool("claude", "m-claude", "claude_code", 1, "kill_first", dir, 120, 5)})
	m := g.startInProcess(token, cfg, "kill_first")
	first := g.submit("kill-1")
	eventuallyFor(t, 30*time.Second, "the killed attempt to fail", func() bool { return g.taskStatus(first) == "failed" })
	second := g.submit("kill-2")
	eventuallyFor(t, 30*time.Second, "the next task", func() bool { return g.taskStatus(second) == "succeeded" })
	select {
	case code := <-m.done:
		t.Fatalf("daemon stopped with %s", code)
	default:
	}
	t.Logf("killed host: first=failed second=succeeded, seats=%v", m.started())
}

// SA6: cancellation ends the stubborn process group within stop_grace_seconds.
func TestLiveManagerCancelReclaimsGroup(t *testing.T) {
	g := newLiveGateway(t)
	dir := shortDir(t)
	token, cfg := g.managerNode("mgr-cancel", 1, []map[string]any{hostPool("claude", "m-claude", "claude_code", 1, "stubborn", dir, 300, 2)})
	m := g.startInProcess(token, cfg, "stubborn")
	id := g.submit("cancel-1")
	var record childRecord
	eventuallyFor(t, 30*time.Second, "the host to start", func() bool {
		r, ok := readChild(filepath.Join(m.state, "slots", "claude-0"))
		record = r
		return ok && len(m.started()) == 1
	})
	started := time.Now()
	g.cancelTask(id)
	eventuallyFor(t, 30*time.Second, "the task to be cancelled", func() bool { return g.taskStatus(id) == "cancelled" })
	took := time.Since(started)
	if groupAlive(record.PGID) {
		t.Fatal("the host group survived the cancellation")
	}
	if took > 12*time.Second {
		t.Fatalf("cancellation took %s with a 2s grace", took)
	}
	t.Logf("cancelled and group %d gone after %s (stop_grace_seconds=2)", record.PGID, took.Round(time.Millisecond))
}

// SA7: kill -9 of the daemon mid-task. The restarted daemon ends the old host
// group, does not run the old attempt again, accounts for the lease, and claims on.
func TestLiveManagerDaemonKilledAndRestarted(t *testing.T) {
	g := newLiveGateway(t)
	dir, state := shortDir(t), filepath.Join(shortDir(t), "s")
	token, cfg := g.managerNode("mgr-restart", 1, []map[string]any{hostPool("claude", "m-claude", "claude_code", 1, "gate", dir, 300, 2)})
	cfg["state_dir"] = state
	data, _ := json.Marshal(cfg)
	path := filepath.Join(shortDir(t), "node.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	start := func() *exec.Cmd {
		cmd := exec.Command(g.binary, "serve", "-config", path)
		cmd.Env = []string{"GATEWAY_NODE_TOKEN=" + token, "MGR_MODE=gate", "MGR_DIR=" + dir, "PATH=" + os.Getenv("PATH")}
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		return cmd
	}
	started := func() []string {
		files, _ := filepath.Glob(filepath.Join(dir, "*.started"))
		return files
	}
	first := start()
	old := g.submit("restart-old")
	var record childRecord
	eventuallyFor(t, 30*time.Second, "the host to start", func() bool {
		r, ok := readChild(filepath.Join(state, "slots", "claude-0"))
		record = r
		return ok && len(started()) == 1
	})
	// Only the owner may reach the attach socket (SA6).
	socks, _ := filepath.Glob(filepath.Join(state, "attach", "*.sock"))
	if len(socks) != 1 {
		t.Fatalf("attach sockets: %v", socks)
	}
	for path, want := range map[string]os.FileMode{filepath.Join(state, "attach"): 0700, socks[0]: 0600} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != want {
			t.Fatalf("%s: mode %v err %v, want %v", filepath.Base(path), info, err, want)
		}
	}
	if err := first.Process.Kill(); err != nil { // kill -9
		t.Fatal(err)
	}
	_ = first.Wait()
	if !groupAlive(record.PGID) {
		t.Skip("the host group ended with the daemon; nothing to reap")
	}
	g.t.Logf("daemon killed with host group %d alive", record.PGID)
	start()
	eventuallyFor(t, 30*time.Second, "the old host group to be stopped", func() bool { return !groupAlive(record.PGID) })
	newTask := g.submit("restart-new")
	m := &managerRun{t: t, dir: dir}
	m.release(3)
	eventuallyFor(t, 60*time.Second, "the new task to succeed", func() bool { return g.taskStatus(newTask) == "succeeded" })
	oldStarts := 0
	for _, f := range started() {
		if strings.TrimSuffix(filepath.Base(f), ".started") == record.AttemptID {
			oldStarts++
		}
	}
	if oldStarts != 1 {
		t.Fatalf("the old attempt ran %d times", oldStarts)
	}
	t.Logf("old task=%s status=%s attempt started once; group %d reaped; new task=%s succeeded",
		old, g.taskStatus(old), record.PGID, newTask)
}
