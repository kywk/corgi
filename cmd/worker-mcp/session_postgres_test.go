package main

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/lib/pq"

	gateway "github.com/whippet/corgi"
)

// A real worker-mcp process against a real Gateway and PostgreSQL.
type liveGateway struct {
	t       *testing.T
	url     string
	binary  string
	results string
	key     string
	admin   string

	mu     sync.Mutex
	seen   map[string]int // "METHOD last-path-segment"
	refuse map[string]int // last path segment -> status
}

func newLiveGateway(t *testing.T) *liveGateway {
	t.Helper()
	raw := os.Getenv("GATEWAY_TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("set GATEWAY_TEST_DATABASE_URL to a PostgreSQL test database")
	}
	dsn, err := url.Parse(raw)
	if err != nil {
		t.Fatal("GATEWAY_TEST_DATABASE_URL must be a PostgreSQL URL")
	}
	db, err := sql.Open("postgres", raw)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("worker_mcp_test_%d", time.Now().UnixNano())
	if _, err := db.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal("create test schema")
	}
	t.Cleanup(func() {
		_, _ = db.Exec("DROP SCHEMA " + schema + " CASCADE")
		db.Close()
	})
	query := dsn.Query()
	query.Set("search_path", schema)
	dsn.RawQuery = query.Encode()

	g := &liveGateway{t: t, admin: "fixture-admin", seen: map[string]int{}, refuse: map[string]int{}}
	app, err := gateway.OpenWithAdmin(context.Background(), gateway.Config{
		DatabaseURL: dsn.String(), AdminToken: g.admin, EncryptionKey: bytes.Repeat([]byte{7}, 32),
		HeartbeatInterval: time.Second, LeaseTTL: 3 * time.Second,
	}, gateway.AdminConfig{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	handler := app.Handler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		last := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		if r.Method == http.MethodDelete {
			last = "session"
		}
		g.mu.Lock()
		g.seen[r.Method+" "+last]++
		status := g.refuse[last]
		g.mu.Unlock()
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	g.url = server.URL
	results := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]string{"result_ref": "results/live"})
	}))
	t.Cleanup(results.Close)
	g.results = results.URL

	g.binary = filepath.Join(t.TempDir(), "worker-mcp")
	if out, err := exec.Command("go", "build", "-o", g.binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build worker-mcp: %s", out)
	}

	policy := map[string]any{"workspace_ids": []string{"qa"}, "capabilities": []string{"notes.summarize"},
		"resource_pools": []string{"local"}, "model_ids": []string{"m"}, "max_concurrency": 10, "model_request_budget": 20}
	g.api(201, "POST", "/v1/admin/projects", g.admin, map[string]any{"id": "alpha", "name": "alpha", "limits": policy, "policy": policy})
	g.api(200, "PUT", "/v1/admin/projects/alpha/workspaces/qa", g.admin, map[string]any{"name": "qa", "enabled": true})
	g.api(201, "POST", "/v1/admin/company-agents", g.admin, map[string]any{"id": "summary", "name": "summary", "enabled": true,
		"capability": "notes.summarize", "model_id": "", "model_route": "external", "model_requests": 0, "tools": []string{},
		"harness": "", "skills": []string{}, "pricing": map[string]any{"kind": "free", "amount_minor": 0, "currency": ""}})
	g.api(200, "PUT", "/v1/admin/projects/alpha/workspaces/qa/agents/summary", g.admin, map[string]any{"allow_project_customization": false})
	g.key, _ = g.api(201, "POST", "/v1/admin/projects/alpha/keys", g.admin,
		map[string]any{"name": "live", "workspace_ids": []string{"qa"}})["token"].(string)
	return g
}

func (g *liveGateway) api(want int, method, path, token string, body any) map[string]any {
	g.t.Helper()
	data, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, g.url+path, bytes.NewReader(data))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	if token != g.admin {
		req.Header.Set("X-Gateway-User-ID", "alice")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		g.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != want {
		g.t.Fatalf("%s %s: status %d, error %v", method, path, resp.StatusCode, out["error"])
	}
	return out
}

func (g *liveGateway) count(key string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.seen[key]
}

func (g *liveGateway) submit(key string) string {
	g.t.Helper()
	id, _ := g.api(202, "POST", "/v1/tasks", g.key, map[string]any{"workspace_id": "qa", "agent_id": "summary",
		"input": map[string]string{"note_id": "welcome"}, "idempotency_key": key})["task_id"].(string)
	return id
}

func (g *liveGateway) taskStatus(id string) string {
	g.t.Helper()
	status, _ := g.api(200, "GET", "/v1/tasks/"+id, g.key, nil)["status"].(string)
	return status
}

// node issues an external worker node and returns its process configuration.
func (g *liveGateway) node(id string) (token string, cfg map[string]any) {
	g.t.Helper()
	token, _ = g.api(201, "POST", "/v1/admin/nodes", g.admin, map[string]any{"id": id, "name": id, "kind": "worker",
		"mode": "self_managed", "model_route": "external", "capacity": 1, "pool_id": "local",
		"project_ids": []string{"alpha"}, "workspace_ids": []string{"qa"}})["token"].(string)
	return token, map[string]any{"gateway_url": g.url, "node_id": id, "kind": "worker", "model_route": "external",
		"capacity": 1, "capabilities": []string{"notes.summarize"},
		"projects": map[string]any{"alpha": map[string]any{"result_url": g.results}}}
}

type liveWorker struct {
	t        *testing.T
	in       io.WriteCloser
	out      *bufio.Scanner
	cmd      *exec.Cmd
	stateDir string
	id       int
}

func (g *liveGateway) start(token string, cfg map[string]any) *liveWorker {
	t := g.t
	t.Helper()
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	cfg["state_dir"] = stateDir
	data, _ := json.Marshal(cfg)
	path := filepath.Join(dir, "node.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(g.binary, "-config", path)
	cmd.Env = []string{"GATEWAY_NODE_TOKEN=" + token}
	cmd.Stderr = os.Stderr
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	w := &liveWorker{t: t, in: in, out: bufio.NewScanner(out), cmd: cmd, stateDir: stateDir}
	w.out.Buffer(make([]byte, 4096), 16<<20)
	t.Cleanup(w.stop)
	w.rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": struct{}{},
		"clientInfo": map[string]string{"name": "test", "version": "1"}})
	_, _ = io.WriteString(in, "{\"jsonrpc\":\"2.0\",\"method\":\"notifications/initialized\"}\n")
	return w
}

func (w *liveWorker) stop() {
	if w.cmd.ProcessState != nil {
		return
	}
	w.in.Close()
	kill := time.AfterFunc(5*time.Second, func() { _ = w.cmd.Process.Kill() })
	defer kill.Stop()
	if err := w.cmd.Wait(); err != nil {
		w.t.Error("worker-mcp did not exit cleanly")
	}
}

func (w *liveWorker) rpc(method string, params any) testReply {
	w.t.Helper()
	w.id++
	data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": w.id, "method": method, "params": params})
	if _, err := w.in.Write(append(data, '\n')); err != nil {
		w.t.Fatal(err)
	}
	var reply testReply
	if !w.out.Scan() || json.Unmarshal(w.out.Bytes(), &reply) != nil {
		w.t.Fatal("worker-mcp gave no reply")
	}
	return reply
}

func (w *liveWorker) call(name, arguments string) testReply {
	w.t.Helper()
	return w.rpc("tools/call", map[string]any{"name": name, "arguments": json.RawMessage(arguments)})
}

func (w *liveWorker) claim() (attempt string) {
	w.t.Helper()
	w.call(checkInName, `{}`).wantValue(w.t, "status", "ready")
	assigned := w.call(claimName, `{}`).wantValue(w.t, "status", "assigned")
	attempt, _ = assigned["assignment"].(map[string]any)["attempt_id"].(string)
	return attempt
}

func (w *liveWorker) journalHas(text string) bool {
	found := false
	_ = filepath.WalkDir(w.stateDir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			data, _ := os.ReadFile(path)
			found = found || bytes.Contains(data, []byte(text))
		}
		return nil
	})
	return found
}

func eventuallyLive(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for " + what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// hold keeps the attempt idle for longer than the lease and checks that only
// the transport under test renewed it.
func (g *liveGateway) hold(task, renewal string, timed bool) {
	g.t.Helper()
	time.Sleep(time.Second) // let the check-in and claim heartbeats finish
	before, renewals := g.count("POST heartbeat"), g.count(renewal)
	time.Sleep(4 * time.Second)
	if status := g.taskStatus(task); status != "running" {
		g.t.Fatalf("task is %s after one lease period", status)
	}
	if after := g.count("POST heartbeat"); (after != before) != timed {
		g.t.Fatalf("timed heartbeats during the hold: %d", after-before)
	}
	if g.count(renewal) == renewals {
		g.t.Fatalf("no %s during the hold", renewal)
	}
}

func TestLiveGatewayNodeSessions(t *testing.T) {
	g := newLiveGateway(t)
	succeed := func(w *liveWorker, task, attempt string) {
		t.Helper()
		w.call(finishName, `{"attempt_id":"`+attempt+`","status":"succeeded","output":"done"}`).wantValue(t, "status", "succeeded")
		if status := g.taskStatus(task); status != "succeeded" {
			t.Fatalf("task = %s", status)
		}
		w.stop()
	}

	t.Run("websocket", func(t *testing.T) {
		g.t = t
		task := g.submit("websocket")
		w := g.start(g.node("ws-node"))
		attempt := w.claim()
		// A heartbeat frame is not an HTTP request; the stream stays open.
		time.Sleep(time.Second)
		heartbeats := g.count("POST heartbeat")
		time.Sleep(4 * time.Second)
		if g.taskStatus(task) != "running" || g.count("POST heartbeat") != heartbeats || g.count("GET stream") != 1 ||
			g.count("POST poll") != 0 {
			t.Fatalf("session did not hold the lease alone: heartbeats +%d, streams %d, polls %d",
				g.count("POST heartbeat")-heartbeats, g.count("GET stream"), g.count("POST poll"))
		}
		g.api(200, "POST", "/v1/tasks/"+task+"/cancel", g.key, map[string]any{})
		started := time.Now()
		eventuallyLive(t, "the pushed cancellation", func() bool { return w.journalHas(`"cancelled"`) })
		t.Logf("cancellation reached the worker after %s", time.Since(started).Round(time.Millisecond))
		w.call(statusName, `{"attempt_id":"`+attempt+`"}`).wantValue(t, "status", "cancelling")
		w.call(finishName, `{"attempt_id":"`+attempt+`","status":"cancelled"}`).wantValue(t, "status", "cancelled")
		eventuallyLive(t, "the session to close", func() bool { return g.count("DELETE session") == 1 })
		w.stop()
	})

	t.Run("long_poll", func(t *testing.T) {
		g.t = t
		g.mu.Lock()
		g.refuse["stream"] = http.StatusForbidden
		g.mu.Unlock()
		task := g.submit("long-poll")
		w := g.start(g.node("poll-node"))
		attempt := w.claim()
		g.hold(task, "POST poll", false)
		succeed(w, task, attempt)
		g.mu.Lock()
		delete(g.refuse, "stream")
		g.mu.Unlock()
	})

	t.Run("gateway_without_sessions", func(t *testing.T) {
		g.t = t
		g.mu.Lock()
		g.refuse["sessions"] = http.StatusNotFound
		g.mu.Unlock()
		task := g.submit("legacy")
		opens := g.count("POST sessions")
		w := g.start(g.node("legacy-node"))
		attempt := w.claim()
		g.hold(task, "POST heartbeat", true)
		if g.count("POST sessions") != opens+1 {
			t.Fatal("retried sessions on a Gateway without them")
		}
		succeed(w, task, attempt)
		g.mu.Lock()
		delete(g.refuse, "sessions")
		g.mu.Unlock()
	})

	t.Run("superseded", func(t *testing.T) {
		g.t = t
		token, cfg := g.node("twin-node")
		first := g.start(token, cfg)
		first.call(checkInName, `{}`).wantValue(t, "status", "ready")
		streams := g.count("GET stream")
		eventuallyLive(t, "the first stream", func() bool { return g.count("GET stream") > streams })
		second := g.start(token, cfg)
		second.call(checkInName, `{}`).wantValue(t, "status", "ready")
		time.Sleep(2 * time.Second)
		g.submit("twin")
		// The superseded process stops claiming and ends instead of staying half alive.
		exited := make(chan error, 1)
		go func() { exited <- first.cmd.Wait() }()
		select {
		case err := <-exited:
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 {
				t.Fatalf("superseded process exit = %v, want status 1", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("superseded process kept running")
		}
		second.call(claimName, `{}`).wantValue(t, "status", "assigned")
		if g.count("GET stream") != streams+2 {
			t.Fatalf("superseded process reconnected: %d streams", g.count("GET stream")-streams)
		}
	})
}
