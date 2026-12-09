package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestHostProcess is the fake agent host the daemon launches (HELPER_MODE selects its behavior).
func TestHostProcess(t *testing.T) {
	mode := os.Getenv("HELPER_MODE")
	if mode == "" {
		t.Skip("helper only")
	}
	if out := os.Getenv("HELPER_OUT"); out != "" {
		env := strings.Join(os.Environ(), "\n")
		_ = os.WriteFile(out, []byte(env), 0600)
	}
	if mode == "stubborn" {
		signal.Ignore(syscall.SIGTERM)
		time.Sleep(time.Minute)
		return
	}
	if mode == "exit" {
		return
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
	if !strings.Contains(tool(checkInName, map[string]any{}), "ready") || !strings.Contains(tool(claimName, map[string]any{}), "assigned") {
		os.Exit(3)
	}
	switch mode {
	case "complete":
		tool(finishName, map[string]any{"attempt_id": wantAssignment, "status": "succeeded", "output": "note summary"})
	case "wrong_attempt":
		if !strings.Contains(tool(statusName, map[string]any{"attempt_id": "other"}), "not_found") {
			os.Exit(4)
		}
		time.Sleep(time.Minute)
	default:
		time.Sleep(time.Minute)
	}
}

func shortDir(t *testing.T) string {
	dir, err := os.MkdirTemp("", "w")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func serveConfig(t *testing.T, f *fixture, mode string, runtime, grace int) (config, string) {
	cfg := testConfig(t, f, false)
	cfg.StateDir = filepath.Join(shortDir(t), "s")
	out := filepath.Join(shortDir(t), "env")
	cfg.WorkerPools = []poolConfig{{PoolID: "p", Capacity: 1, Host: hostConfig{
		Type: "test", Command: []string{os.Args[0], "-test.run=^TestHostProcess$"},
		WorkingDir: shortDir(t), EnvAllowlist: []string{"HELPER_MODE", "HELPER_OUT", "PATH"},
		MaxRuntimeSeconds: runtime, StopGraceSeconds: grace}}}
	if !cfg.preparePools() {
		t.Fatal("pool configuration rejected")
	}
	t.Setenv("HELPER_MODE", mode)
	t.Setenv("HELPER_OUT", out)
	t.Setenv("GATEWAY_NODE_TOKEN", "secret-node")
	return cfg, out
}

func startServe(t *testing.T, cfg config) (stop func() fault) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan fault, 1)
	go func() {
		done <- runServe(ctx, cfg, serveOptions{claimEvery: 100 * time.Millisecond, retry: 50 * time.Millisecond,
			watch: 20 * time.Millisecond, tuning: sessionTuning{backoffUnit: time.Millisecond, minPollGap: 20 * time.Millisecond}})
	}()
	var once bool
	stop = func() fault {
		if once {
			return ""
		}
		once = true
		cancel()
		select {
		case code := <-done:
			return code
		case <-time.After(15 * time.Second):
			t.Error("serve did not stop")
			return ""
		}
	}
	t.Cleanup(func() { stop() })
	return stop
}

func waitFinal(t *testing.T, f *fixture, want string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		got := f.final
		f.mu.Unlock()
		if got == want {
			return
		}
		if got != "" {
			t.Fatalf("final status %s, want %s", got, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no final status, want %s", want)
}

func archived(t *testing.T, cfg config) []string {
	matches, _ := filepath.Glob(filepath.Join(cfg.StateDir, "slots", "p-0", "attempts", "*.json"))
	return matches
}

func TestServeHostCompletesAndSeatIsReused(t *testing.T) {
	f := &fixture{t: t, queued: true}
	cfg, envFile := serveConfig(t, f, "complete", 60, 5)
	stop := startServe(t, cfg)
	waitFinal(t, f, "succeeded")
	deadline := time.Now().Add(5 * time.Second)
	for len(archived(t, cfg)) == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if len(archived(t, cfg)) == 0 {
		t.Fatal("attempt journal was not archived")
	}
	env, _ := os.ReadFile(envFile)
	for _, line := range strings.Split(string(env), "\n") {
		name, _, _ := strings.Cut(line, "=")
		switch name {
		case "HELPER_MODE", "HELPER_OUT", "PATH", attachEnv, "":
		case "GATEWAY_NODE_TOKEN", "CALLBACK_TOKEN":
			t.Fatalf("host inherited %s", name)
		}
	}
	if strings.Contains(string(env), "secret-node") {
		t.Fatal("node token reached the host environment")
	}
	if code := stop(); code != "" {
		t.Fatalf("serve stopped with %s", code)
	}
	if socks, _ := filepath.Glob(filepath.Join(cfg.StateDir, "attach", "*")); len(socks) != 0 {
		t.Fatalf("attach sockets left behind: %v", socks)
	}
}

func TestServeHostExitsWithoutFinishFails(t *testing.T) {
	f := &fixture{t: t, queued: true}
	cfg, _ := serveConfig(t, f, "exit", 60, 5)
	startServe(t, cfg)
	waitFinal(t, f, "failed")
}

func TestServeCancellationKillsStubbornGroup(t *testing.T) {
	f := &fixture{t: t, queued: true}
	cfg, _ := serveConfig(t, f, "stubborn", 60, 1)
	startServe(t, cfg)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, ok := readChild(filepath.Join(cfg.StateDir, "slots", "p-0")); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("host never started")
		}
		time.Sleep(20 * time.Millisecond)
	}
	record, _ := readChild(filepath.Join(cfg.StateDir, "slots", "p-0"))
	f.change(func() { f.cancelReason = "cancelled" })
	waitFinal(t, f, "cancelled")
	if groupAlive(record.PGID) {
		t.Fatal("host group survived the cancellation")
	}
}

func TestServeRuntimeLimitFails(t *testing.T) {
	f := &fixture{t: t, queued: true}
	cfg, _ := serveConfig(t, f, "stubborn", 1, 1)
	startServe(t, cfg)
	waitFinal(t, f, "failed")
}

func TestServeAttachRejectsOtherAttempt(t *testing.T) {
	f := &fixture{t: t, queued: true}
	cfg, _ := serveConfig(t, f, "wrong_attempt", 2, 1)
	startServe(t, cfg)
	waitFinal(t, f, "failed") // exit code 4 would have left no finish either; the limit ends it
}

func TestReapOrphanStopsRecordedGroup(t *testing.T) {
	dir := shortDir(t)
	cmd := exec.Command("sleep", "60")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go cmd.Wait()
	if !writeChild(dir, childRecord{PID: cmd.Process.Pid, PGID: cmd.Process.Pid, AttemptID: "a"}) {
		t.Fatal("write record")
	}
	if !reapOrphan(context.Background(), dir, time.Second) {
		t.Fatal("orphan was not reaped")
	}
	time.Sleep(50 * time.Millisecond)
	if groupAlive(cmd.Process.Pid) {
		t.Fatal("orphan group still running")
	}
	if _, err := os.Stat(recordPath(dir)); !os.IsNotExist(err) {
		t.Fatal("record kept after reaping")
	}
}

func TestPoolConfigRejectsSecretsAndWrongShape(t *testing.T) {
	f := &fixture{t: t}
	good := func() config {
		cfg := testConfig(t, f, false)
		cfg.WorkerPools = []poolConfig{{PoolID: "p", Capacity: 1, Host: hostConfig{Command: []string{"x"}, WorkingDir: "/tmp", EnvAllowlist: []string{"PATH"}}}}
		return cfg
	}
	cfg := good()
	if !cfg.preparePools() || cfg.WorkerPools[0].Host.StopGraceSeconds != 30 {
		t.Fatal("valid pool rejected")
	}
	for name, edit := range map[string]func(*config){
		"node token":  func(c *config) { c.WorkerPools[0].Host.EnvAllowlist = []string{"GATEWAY_NODE_TOKEN"} },
		"callback":    func(c *config) { c.WorkerPools[0].Host.EnvAllowlist = []string{"CALLBACK_TOKEN"} },
		"attach env":  func(c *config) { c.WorkerPools[0].Host.EnvAllowlist = []string{attachEnv} },
		"two pools":   func(c *config) { c.WorkerPools = append(c.WorkerPools, c.WorkerPools[0]) },
		"capacity":    func(c *config) { c.WorkerPools[0].Capacity = 2 },
		"no command":  func(c *config) { c.WorkerPools[0].Host.Command = nil },
		"relative":    func(c *config) { c.WorkerPools[0].Host.WorkingDir = "work" },
		"bad runtime": func(c *config) { c.WorkerPools[0].Host.MaxRuntimeSeconds = -1 },
	} {
		cfg := good()
		edit(&cfg)
		if cfg.preparePools() {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestAttachForwardsStdio(t *testing.T) {
	dir := shortDir(t)
	server, err := listenAttach(dir, "attempt-1")
	if err != nil {
		t.Fatal(err)
	}
	defer server.close()
	if info, _ := os.Stat(server.path); info.Mode().Perm() != 0600 {
		t.Fatalf("socket mode %v", info.Mode())
	}
	server.serve(context.Background(), echoHost{})
	in, inW := io.Pipe()
	var out strings.Builder
	done := make(chan fault, 1)
	go func() { done <- runAttach(context.Background(), server.path, in, &out) }()
	inW.Write([]byte("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"ping\"}\n"))
	time.Sleep(200 * time.Millisecond)
	inW.Close()
	if code := <-done; code != "" || !strings.Contains(out.String(), `"id":1`) {
		t.Fatalf("attach: %q %s", out.String(), code)
	}
	if runAttach(context.Background(), "", nil, nil) == "" {
		t.Fatal("attach without a socket succeeded")
	}
}

type echoHost struct{}

func (echoHost) invoke(context.Context, string, json.RawMessage) (any, fault) { return nil, "" }

func TestManagerConfigShapeAndSeatCounts(t *testing.T) {
	f := &fixture{t: t}
	good := func() config {
		cfg := testConfig(t, f, false)
		cfg.Kind, cfg.Capacity = "manager", 5
		host := hostConfig{Type: "claude_code", Command: []string{"x"}, WorkingDir: "/tmp", EnvAllowlist: []string{"PATH"}}
		cfg.WorkerPools = []poolConfig{{PoolID: "claude", ProviderID: "manager-1", Model: "m1", Capacity: 3, Host: host},
			{PoolID: "codex", ProviderID: "manager-2", Model: "m1", Capacity: 2, Host: host}}
		return cfg
	}
	cfg := good()
	if !cfg.validShape() || !cfg.preparePools() {
		t.Fatal("valid Manager configuration rejected")
	}
	for name, edit := range map[string]func(*config){
		"seats above node capacity": func(c *config) { c.WorkerPools[0].Capacity = 4 },
		"duplicate group":           func(c *config) { c.WorkerPools[1].PoolID = "claude" },
		"no groups":                 func(c *config) { c.WorkerPools = nil },
		"capacity above 64":         func(c *config) { c.Capacity = 65 },
		"zero seats":                func(c *config) { c.WorkerPools[1].Capacity = 0 },
		"model without provider":    func(c *config) { c.WorkerPools[0].ProviderID = "" },
		"provider without model":    func(c *config) { c.WorkerPools[0].Model = "" },
		"invalid provider ID":       func(c *config) { c.WorkerPools[0].ProviderID = "bad id" },
		"seventeen groups": func(c *config) {
			c.Capacity = 64
			c.WorkerPools = nil
			for i := 0; i < 17; i++ {
				c.WorkerPools = append(c.WorkerPools, poolConfig{PoolID: "g" + strconv.Itoa(i), Capacity: 1, Host: hostConfig{Command: []string{"x"}, WorkingDir: "/tmp"}})
			}
		},
	} {
		cfg := good()
		edit(&cfg)
		if cfg.validShape() && cfg.preparePools() {
			t.Errorf("%s accepted", name)
		}
	}
	worker := testConfig(t, f, false)
	worker.WorkerPools = []poolConfig{{PoolID: "a", Capacity: 1, Host: hostConfig{Command: []string{"x"}, WorkingDir: "/tmp"}}}
	worker.WorkerPools = append(worker.WorkerPools, poolConfig{PoolID: "b", Capacity: 1, Host: hostConfig{Command: []string{"x"}, WorkingDir: "/tmp"}})
	if worker.preparePools() {
		t.Error("Worker mode accepted two groups")
	}
}

func TestClaimNamesSeatAndRegisterDeclaresGroups(t *testing.T) {
	var claim, register map[string]any
	server := &captureGateway{handle: func(path string, body map[string]any) (int, any) {
		switch {
		case strings.HasSuffix(path, "/claim"):
			claim = body
			return 409, map[string]any{"error": map[string]string{"code": "capacity_exhausted", "message": "x"}}
		default:
			register = body
			return 200, map[string]any{}
		}
	}}
	g := gatewayClient{client: &http.Client{Transport: server}, baseURL: "http://gateway.test/v1", nodePath: "/nodes/n", token: "t"}
	if _, code := g.claim(context.Background(), "claim-1", "claude", 2); code != capacityExhausted {
		t.Fatalf("claim fault = %q", code)
	}
	if claim["worker_pool"] != "claude" || claim["worker_slot"] != float64(2) || claim["request_id"] != "claim-1" {
		t.Fatalf("claim body %v", claim)
	}
	_, _ = g.claim(context.Background(), "claim-2", "", 0)
	if _, ok := claim["worker_pool"]; ok || claim["worker_slot"] != nil {
		t.Fatalf("legacy claim named a seat: %v", claim)
	}
	pool := poolConfig{PoolID: "claude", Host: hostConfig{Type: "claude_code"}, ProviderID: "manager-1", Model: "m", Capacity: 3}
	cfg := config{WorkerPools: []poolConfig{pool}}
	node := newNodeLink(context.Background(), cfg, sessionTuning{}, time.Second, nil)
	defer node.close()
	_, _ = g.register(context.Background(), "manager", []string{"c"}, node.pools, nil)
	pools, _ := register["worker_pools"].([]any)
	if register["kind"] != "manager" || len(pools) != 1 {
		t.Fatalf("register body %v", register)
	}
	declared := pools[0].(map[string]any)
	if declared["provider_id"] != pool.ProviderID || declared["model"] != pool.Model || declared["capacity"] != float64(3) {
		t.Fatalf("register body %v", register)
	}
}

type captureGateway struct {
	handle func(path string, body map[string]any) (int, any)
}

func (c *captureGateway) RoundTrip(r *http.Request) (*http.Response, error) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	status, value := c.handle(r.URL.Path, body)
	return response(status, value), nil
}
