package workermcp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/whippet/corgi/runtime"
)

func testConfig(t *testing.T, f *fixture, useMCP bool) config {
	t.Helper()
	schema := json.RawMessage(`{"type":"object"}`)
	project := projectConfig{
		ProjectKey: runtime.ProjectKey{WorkspaceID: "workspace-test", ProjectID: "project-test"},
		ResultURL:  "https://domain.test/result", TokenEnv: "CALLBACK_TOKEN",
		ToolURLs: map[string]string{wantTool: "https://domain.test/tool"},
	}
	if useMCP {
		project.ToolURLs = nil
		project.MCP = &mcpConfig{Endpoint: "https://domain.test/mcp", ProjectKeyEnv: "PROJECT_KEY", TokenEnv: "MCP_TOKEN",
			Tools: map[string]runtime.MCPToolBinding{wantTool: {Name: "domain.read_note", FunctionName: "read_note"}}}
		defs, err := runtime.ReviewMCPTools(t.Context(), project.ProjectKey, runtime.MCPConfig{
			Endpoint: project.MCP.Endpoint, Token: "MCP_TOKEN", Tools: project.MCP.Tools, HTTPClient: &http.Client{Transport: f},
		})
		if err != nil {
			t.Fatal(err)
		}
		binding := project.MCP.Tools[wantTool]
		f.reviewedBinding = defs[wantTool].SHA256
		binding.SHA256 = f.reviewedBinding
		project.MCP.Tools[wantTool] = binding
	}
	cfg := config{
		GatewayURL: "https://gateway.test/corgi/", NodeID: "node-test", Kind: "worker", ModelRoute: "external", Capacity: 1,
		StateDir: filepath.Join(t.TempDir(), "state"), Capabilities: []string{"notes.summarize"},
		Tools:    []runtime.ToolDefinition{{ID: wantTool, Name: "read_note", Description: "Read", Parameters: schema}},
		Projects: []projectConfig{project},
	}
	if !cfg.prepare(func(key string) string { return key }) {
		t.Fatal("invalid fixture configuration")
	}
	cfg.gatewayHTTP.Transport, cfg.domainHTTP.Transport = f, f
	return cfg
}

type testSession struct {
	t      *testing.T
	in     *io.PipeWriter
	lines  <-chan testReply
	done   chan fault
	bridge *bridge
	store  *journalStore
	id     int
	closed bool
}

func newTestSession(t *testing.T, cfg config) *testSession {
	t.Helper()
	s, state, ok := openJournal(cfg.StateDir, cfg.journalScope())
	if !ok {
		t.Fatal("open state directory")
	}
	if second, _, opened := openJournal(cfg.StateDir, cfg.journalScope()); opened {
		second.close()
		t.Fatal("state directory allowed two process locks")
	}
	b := newBridge(context.Background(), cfg, s, state)
	b.tuning = sessionTuning{backoffUnit: time.Millisecond, minPollGap: 20 * time.Millisecond}
	inReader, inWriter := io.Pipe()
	outReader, outWriter := io.Pipe()
	lines := make(chan testReply)
	done := make(chan fault, 1)
	go func() {
		defer outWriter.Close()
		done <- serveStdio(context.Background(), inReader, outWriter, b)
	}()
	go func() {
		defer close(lines)
		scan := bufio.NewScanner(outReader)
		// The stdio reply carries both the structured result and its JSON text.
		scan.Buffer(make([]byte, 4096), 16<<20)
		for scan.Scan() {
			var reply testReply
			if err := json.Unmarshal(scan.Bytes(), &reply); err != nil {
				t.Error("stdout contained a non-JSON message")
				return
			}
			lines <- reply
		}
	}()
	c := &testSession{t: t, in: inWriter, lines: lines, done: done, bridge: b, store: s}
	t.Cleanup(c.close)
	init := c.rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": struct{}{},
		"clientInfo": map[string]string{"name": "test", "version": "1"}})
	if init.Result["protocolVersion"] == nil || string(init.Result["protocolVersion"]) != `"2025-11-25"` {
		t.Fatalf("initialize reply = %+v", init)
	}
	if _, err := io.WriteString(c.in, "{\"jsonrpc\":\"2.0\",\"method\":\"notifications/initialized\"}\n"); err != nil {
		t.Fatal(err)
	}
	return c
}

func (c *testSession) close() {
	if c.closed {
		return
	}
	c.closed = true
	c.in.Close()
	select {
	case code := <-c.done:
		if code != "" {
			c.t.Errorf("stdio stopped with %s", code)
		}
	case <-time.After(3 * time.Second):
		c.t.Error("stdio did not stop after EOF")
	}
	c.bridge.close()
	c.store.close()
}

func (c *testSession) send(method string, params any) int {
	c.t.Helper()
	c.id++
	if err := json.NewEncoder(c.in).Encode(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params}); err != nil {
		c.t.Fatal(err)
	}
	return c.id
}

func (c *testSession) receive(id int) testReply {
	c.t.Helper()
	select {
	case reply, ok := <-c.lines:
		if !ok || reply.Version != "2.0" || reply.ID != id {
			c.t.Fatalf("unexpected reply for %d: %+v", id, reply)
		}
		return reply
	case <-time.After(5 * time.Second):
		c.t.Fatalf("missing reply for %d", id)
		return testReply{}
	}
}

func (c *testSession) rpc(method string, params any) testReply {
	c.t.Helper()
	return c.receive(c.send(method, params))
}

func (c *testSession) call(name, arguments string) testReply {
	c.t.Helper()
	return c.rpc("tools/call", map[string]any{"name": name, "arguments": json.RawMessage(arguments)})
}

func (c *testSession) tools() []string {
	c.t.Helper()
	reply := c.rpc("tools/list", struct{}{})
	var tools []toolDefinition
	if json.Unmarshal(reply.Result["tools"], &tools) != nil {
		c.t.Fatal("invalid tools list")
	}
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		if tool.InputSchema["type"] != "object" || tool.InputSchema["additionalProperties"] != false {
			c.t.Fatalf("invalid schema for %s", tool.Name)
		}
		names = append(names, tool.Name)
	}
	return names
}

func (c *testSession) checkInAndClaim() {
	c.t.Helper()
	c.call(checkInName, `{}`).wantValue(c.t, "status", "ready")
	c.call(claimName, `{}`).wantValue(c.t, "status", "assigned")
}

type testReply struct {
	Version string                     `json:"jsonrpc"`
	ID      int                        `json:"id"`
	Result  map[string]json.RawMessage `json:"result"`
	Error   *rpcFault                  `json:"error"`
}

func (r testReply) wantRPCError(t *testing.T, code int) {
	t.Helper()
	if r.Error == nil || r.Error.Code != code || r.Result != nil {
		t.Fatalf("expected protocol error %d, reply %+v", code, r)
	}
}

func (r testReply) body(t *testing.T) map[string]any {
	t.Helper()
	structured := r.Result["structuredContent"]
	var body map[string]any
	var content []struct{ Type, Text string }
	if r.Error != nil || json.Unmarshal(structured, &body) != nil || json.Unmarshal(r.Result["content"], &content) != nil ||
		len(content) != 1 || content[0].Type != "text" || content[0].Text != string(structured) {
		t.Fatalf("invalid worker result %+v", r)
	}
	return body
}

func (r testReply) wantValue(t *testing.T, key string, value any) map[string]any {
	t.Helper()
	body := r.body(t)
	if string(r.Result["isError"]) != "false" || !reflect.DeepEqual(body[key], value) {
		t.Fatalf("want %s=%v, got %v", key, value, body)
	}
	return body
}

func (r testReply) wantCode(t *testing.T, code fault) {
	t.Helper()
	body := r.body(t)
	if string(r.Result["isError"]) != "true" || len(body) != 2 || body["code"] != string(code) || body["retryable"] != code.retryable() {
		t.Fatalf("want fault %s, got %v", code, body)
	}
}

func TestRunModeBoundaries(t *testing.T) {
	t.Setenv(attachEnv, "")
	path := filepath.Join(t.TempDir(), "missing.json")
	for _, tc := range []struct {
		mode string
		want fault
	}{
		{"", "invalid_configuration"},
		{"serve", "invalid_configuration"},
		{"attach", "attach_unavailable"},
		{"unknown", invalidRequest},
	} {
		if err := Run(t.Context(), tc.mode, path, http.NoBody, io.Discard); err != tc.want {
			t.Errorf("Run(%q) = %v, want %v", tc.mode, err, tc.want)
		}
	}
}

func TestMCPHTTPTimeout(t *testing.T) {
	cfg := testConfig(t, &fixture{t: t}, true)
	if cfg.domainHTTP.Timeout != 30*time.Second {
		t.Fatalf("domain HTTP timeout = %v", cfg.domainHTTP.Timeout)
	}
}
