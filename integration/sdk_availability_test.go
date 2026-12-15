//go:build at41

package integration

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSDKAvailability(t *testing.T) {
	for _, lang := range []string{"go", "java", "node"} {
		t.Run(lang, func(t *testing.T) { runSDKAvailability(t, lang) })
	}
}

// Observe the actual execution handler. Only snapshot reads can be held
// across a commit; all sends still reach Gateway without interception.
type sdkTraffic struct {
	gate             sync.RWMutex
	mu               sync.Mutex
	hello, snapshots map[string]int
	sends            []string
	denial           string
}

func (m *sdkTraffic) observe(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case r.Method == "POST" && path == "/v1/handshake":
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			var in struct{ Projects []struct{ Ref string } }
			if json.Unmarshal(body, &in) != nil || len(in.Projects) != 1 {
				http.Error(w, "invalid SDK handshake", http.StatusBadRequest)
				return
			}
			m.mu.Lock()
			m.hello[in.Projects[0].Ref]++
			m.mu.Unlock()
		case r.Method == "GET" && strings.HasSuffix(path, "/availability"):
			m.gate.RLock()
			defer m.gate.RUnlock()
			m.mu.Lock()
			m.snapshots[path]++
			m.mu.Unlock()
		default:
			m.mu.Lock()
			m.denial = ""
			m.sends = append(m.sends, r.Method+" "+path)
			m.mu.Unlock()
			response := httptest.NewRecorder()
			next.ServeHTTP(response, r)
			var status struct {
				Error struct {
					Code    any
					Details []struct{ Reason string }
				}
			}
			if response.Code >= 400 {
				if err := json.Unmarshal(response.Body.Bytes(), &status); err != nil {
					http.Error(w, "invalid Gateway error", 500)
					return
				}
				reason := fmt.Sprint(status.Error.Code)
				for _, d := range status.Error.Details {
					if d.Reason != "" {
						reason = d.Reason
						break
					}
				}
				m.mu.Lock()
				m.denial = fmt.Sprint(response.Code, " ", reason)
				m.mu.Unlock()
			}
			for k, v := range response.Header() {
				w.Header()[k] = v
			}
			w.WriteHeader(response.Code)
			w.Write(response.Body.Bytes())
			return
		}
		next.ServeHTTP(w, r)
	})
}

type sdkProbe func(op, ref, alias string) string

func startSDK(t *testing.T, lang, endpoint, token, b string) sdkProbe {
	dir := os.Getenv("AT41_BUILD")
	if dir == "" {
		t.Fatal("run integration/sdk_availability/run.sh")
	}
	args := []string{dir + "/probe"}
	switch lang {
	case "java":
		cp, err := os.ReadFile(dir + "/cp")
		if err != nil {
			t.Fatal(err)
		}
		args = []string{"java", "-cp", dir + "/target/classes:" + strings.TrimSpace(string(cp)), "Probe"}
	case "node":
		args = []string{"node", dir + "/node/probe.mjs"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, args[0], append(args[1:], endpoint, "alpha", b)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		in.Close()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	})
	fmt.Fprintln(in, token)
	scan := bufio.NewScanner(out)
	n := 0
	return func(op, ref, alias string) string {
		t.Helper()
		n++
		fmt.Fprintf(in, "%s %s %s msg-%d\n", op, ref, alias, n)
		if !scan.Scan() {
			t.Fatal("SDK driver stopped")
		}
		return scan.Text()
	}
}

func runSDKAvailability(t *testing.T, lang string) {
	const x, y, g = "notes-x", "notes-y", "notes-group"
	cfg := governanceTestConfig(t)
	// Fixture workers register once and do not have a heartbeat loop.
	cfg.HeartbeatInterval, cfg.LeaseTTL = time.Minute, 3*time.Minute
	db, err := sql.Open("postgres", cfg.DatabaseURL)
	if err != nil {
		t.Fatal("open test database")
	}
	defer db.Close()
	setup := bootstrapHarness(t, cfg, workspace)
	create := func(slug string) project {
		return setup.createProject(t, workspace, slug, "default", []string{modelID}, nil)
	}
	a, b := create("alpha"), create("bravo")
	h := openHarness(t, cfg, "", fixtureResourceHost(a, "worker-a", "gateway"), fixtureResourceHost(b, "worker-b", "gateway"))
	h.configureGatewayModel(t, workspace)
	for _, id := range []string{x, y} {
		h.createAgent(t, id, "gateway", gatewayProviderID, modelID, nil, nil)
		h.assignAgent(t, a, id)
	}
	h.assignAgent(t, b, x)
	revision := h.publishTargets(t, a, object{g: object{"strategy": "ordered", "agent_ids": []string{x, y}}}, x, y)
	h.publish(t, b, x)
	nodes := map[string]api{"worker-a": registerGatewayFixtureNode(t, h, a, "worker-a"), "worker-b": registerGatewayFixtureNode(t, h, b, "worker-b")}
	admin := setup.admin
	shared := admin.issueKey(t, "shared", a, b)
	path := workspaceKeys(workspace) + "/" + shared.Key.LineageID
	m := sdkTraffic{hello: map[string]int{}, snapshots: map[string]int{}}
	server := httptest.NewServer(m.observe(h.public.Config.Handler))
	t.Cleanup(server.Close)
	probe := startSDK(t, lang, server.URL, shared.Token, b.id)
	ref := func(p project) string {
		if p.id == a.id {
			return "alpha"
		}
		return b.id
	}
	wait := func(p project, alias, want string) {
		t.Helper()
		var got string
		for limit := time.Now().Add(8 * time.Second); ; {
			got = probe("status", ref(p), alias)
			if got == want {
				return
			}
			if time.Now().After(limit) {
				t.Fatalf("%s status %q want %q", alias, got, want)
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	changes, accepted, executed, remote, local := 0, 0, 0, 0, 0
	toggle := func(alias string, on bool) {
		t.Helper()
		u := projectPath(workspace, a.id)
		if alias != "" {
			u += "/publications/" + alias
		}
		u += "/availability"
		type flag struct {
			Revision int64
			Enabled  bool
		}
		prev := readJSON[flag](t, admin.want(t, 200, "GET", u, nil))
		next := readJSON[flag](t, admin.want(t, 200, "PUT", u, object{"revision": prev.Revision, "enabled": on}))
		if prev.Enabled == on || next.Enabled != on || next.Revision <= prev.Revision {
			t.Fatal("switch did not commit")
		}
		changes++
	}
	count := func() {
		t.Helper()
		var tasks, attempts int
		if db.QueryRow("SELECT count(*),(SELECT count(*) FROM gateway_attempts) FROM gateway_tasks").Scan(&tasks, &attempts) != nil {
			t.Fatal("task count failed")
		}
		expect(t, "created tasks", tasks, accepted)
		expect(t, "execution attempts", attempts, executed)
	}
	send := func(p project, alias, want string) string {
		t.Helper()
		m.mu.Lock()
		before := len(m.sends)
		m.mu.Unlock()
		result := probe("send", ref(p), alias)
		m.mu.Lock()
		defer m.mu.Unlock()
		if want == "agent" || want == "project" {
			expect(t, "local rejection", result, want)
			expect(t, "local business requests", len(m.sends)-before, 0)
			local++
			return ""
		}
		expect(t, "business request count", len(m.sends)-before, 1)
		expect(t, "business route", m.sends[before], "POST "+p.httpPath(alias)+"/message:send")
		if want != "task" {
			expect(t, "Gateway denial", m.denial, want)
			if result != want {
				t.Errorf("SDK denial = %q, want %q", result, want)
			}
			remote++
			count()
			return ""
		}
		id, ok := strings.CutPrefix(result, "task ")
		if !ok || id == "" {
			t.Fatalf("%s expected task, got %q", alias, result)
		}
		accepted++
		return id
	}
	finish := func(p project, alias, id string) {
		t.Helper()
		worker := "worker-a"
		if p.id == b.id {
			worker = "worker-b"
		}
		work := claimFixtureTask(t, nodes[worker], worker, id)
		expect(t, "execution project", work.ProjectID, p.id)
		expect(t, "execution agent", work.AgentID, alias)
		finishFixtureTask(t, nodes[worker], worker, work, "succeeded")
		executed++
	}
	run := func(p project, alias, member string) {
		t.Helper()
		wait(p, alias, "ready")
		finish(p, member, send(p, alias, "task"))
	}
	stale := func(p project, alias, want string, change func()) {
		t.Helper()
		wait(p, alias, "ready")
		m.gate.Lock()
		defer m.gate.Unlock()
		change()
		expect(t, "old SDK snapshot", probe("status", ref(p), alias), "ready")
		send(p, alias, want)
		// The denial itself must invalidate the cache before any refresh.
		state := "UNAUTHORIZED"
		switch want {
		case "403 target_disabled":
			state = "target_disabled false"
		case "403 project_suspended":
			state = "SUSPENDED"
		}
		if got := probe("status", ref(p), alias); got != state {
			t.Errorf("%s immediately after %s: got %q want %q", alias, want, got, state)
		}
	}
	run(a, x, x)
	run(b, x, x)
	a.consumer = h.serviceKey(shared.Token)
	a.requireAgentTarget(t, revision, x)
	for cycle := 1; cycle <= 2; cycle++ {
		stale(a, x, "403 target_disabled", func() { toggle(x, false) })
		wait(a, x, "target_disabled false")
		send(a, x, "agent")
		a.consumer.want(t, 403, "POST", a.httpPath(x)+"/message:send", noteMessage(fmt.Sprint("direct-", cycle)))
		rpc := a.consumer.want(t, 200, "POST", a.agentPath(x)+"/a2a", object{"jsonrpc": "2.0", "id": 1, "method": "SendMessage", "params": noteMessage(fmt.Sprint("rpc-", cycle))})
		if !bytes.Contains(rpc.body, []byte("target_disabled")) {
			t.Fatal("missing RPC denial")
		}
		count()
		run(a, y, y)
		run(b, x, x)
		stale(a, y, "403 project_suspended", func() { toggle("", false) })
		wait(a, y, "SUSPENDED")
		for _, alias := range []string{x, y, g} {
			send(a, alias, "project")
		}
		run(b, x, x)
		toggle("", true)
		wait(a, x, "target_disabled false")
		send(a, x, "agent")
		run(a, y, y)
		toggle(x, true)
		run(a, x, x)
		t.Logf("cycle=%d switches=%d sends=%d remote=%d local=%d executions=%d", cycle, changes, accepted+remote, remote, local, executed)
	}
	stale(a, g, "403 target_disabled", func() { toggle(g, false) })
	wait(a, g, "target_disabled false")
	send(a, g, "agent")
	run(a, x, x)
	toggle(g, true)
	wait(a, g, "ready")
	toggle(x, false)
	wait(a, x, "target_disabled false")
	run(a, g, y)
	toggle(y, false)
	wait(a, g, "no_eligible_member true")
	for _, alias := range []string{x, y, g} {
		send(a, alias, "agent")
	}
	run(b, x, x)
	toggle(y, true)
	run(a, g, y)
	m.mu.Lock()
	firstA, firstB := m.hello["alpha"], m.hello[b.id]
	m.mu.Unlock()
	expect(t, "shared key A handshakes", firstA, 1)
	expect(t, "shared key B handshakes", firstB, 1)
	independent := admin.issueKey(t, "independent", a, b)
	other := startSDK(t, lang, server.URL, independent.Token, b.id)
	stale(a, y, "404 project_inaccessible", func() {
		admin.want(t, 200, "PATCH", path, object{"revision": admin.revision(t, workspace), "grants": grants(b.id)})
	})
	wait(a, y, "UNAUTHORIZED")
	send(a, y, "project")
	run(b, x, x)
	pending := send(b, x, "task")
	stale(b, x, "401 unauthenticated", func() {
		admin.want(t, 200, "POST", path+"/revoke", object{"revision": admin.revision(t, workspace)})
	})
	wait(b, x, "UNAUTHORIZED")
	send(b, x, "project")
	send(a, y, "project")
	finish(b, x, pending)
	probe = other
	run(a, y, y)
	run(b, x, x)
	stale(a, y, "404 project_inaccessible", func() {
		admin.want(t, 200, "PUT", projectPath(workspace, a.id)+"/status", object{"status": "archived", "reason": "fixture complete"})
	})
	wait(a, y, "UNAUTHORIZED")
	send(a, y, "project")
	run(b, x, x)
	count()
	m.mu.Lock()
	defer m.mu.Unlock()
	expect(t, "handshake refs", len(m.hello), 2)
	expect(t, "snapshot routes", len(m.snapshots), 2)
	for _, p := range []project{a, b} {
		expect(t, "one handshake per key", m.hello[ref(p)], 2)
		if m.snapshots["/v1/projects/"+p.id+"/availability"] < 2 {
			t.Fatal("missing snapshots")
		}
	}
	expect(t, "switches", changes, 13)
	expect(t, "Gateway denials", remote, 8)
	expect(t, "local denials", local, 18)
	expect(t, "completed executions", executed, 21)
	expect(t, "accepted work completed", accepted, executed)
	expect(t, "all SDK sends", len(m.sends), accepted+remote)
	t.Logf("handshake=4 snapshots A=%d B=%d switches=%d grants/revoke/archive=3 directHTTP=2 JSON-RPC=2 SDK sends=%d remote=%d local=%d tasks=%d executions=%d", m.snapshots["/v1/projects/"+a.id+"/availability"], m.snapshots["/v1/projects/"+b.id+"/availability"], changes, len(m.sends), remote, local, accepted, executed)
}
