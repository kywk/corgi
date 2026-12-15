package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/runtime"
)

const (
	wantAssignment = "attempt-test"
	wantTool       = "notes.read"
	callArguments  = `{"attempt_id":"attempt-test","call_id":"read-1","tool_id":"notes.read","arguments":{"n":9007199254740993,"note_id":"welcome"}}`
	finishSuccess  = `{"attempt_id":"attempt-test","status":"succeeded","output":"note summary"}`
	finishCancel   = `{"attempt_id":"attempt-test","status":"cancelled"}`
	statusArgs     = `{"attempt_id":"attempt-test"}`
)

func TestStdioOneAttemptAndLostResponses(t *testing.T) {
	f := &fixture{t: t, queued: true, loseClaim: true, loseResult: true, loseFinish: true}
	cfg := testConfig(t, f, false)
	c := newTestSession(t, cfg)
	if names := c.tools(); !reflect.DeepEqual(names, []string{checkInName, claimName, statusName, callToolName, finishName, resourcesLoadedName}) {
		t.Fatalf("tools/list = %v", names)
	}
	c.rpc("tools/call", map[string]string{"name": "not-a-tool"}).wantRPCError(t, -32602)
	c.rpc("tools/call", []int{1}).wantRPCError(t, -32602)
	c.call(claimName, `{}`).wantCode(t, invalidState)
	c.call(checkInName, `{"node_id":"override"}`).wantCode(t, invalidRequest)
	c.call(checkInName, `{}`).wantValue(t, "status", "ready")
	c.call(checkInName, `{}`).wantValue(t, "contract_version", float64(1))
	c.call(claimName, `{}`).wantCode(t, gatewayUnavailable)
	claim := c.call(claimName, `{}`).wantValue(t, "status", "assigned")
	a := claim["assignment"].(map[string]any)
	if len(a) != 11 || a["attempt_id"] != wantAssignment || a["resume_input"] != "resume" || a["input"].(map[string]any)["note_id"] != "welcome" {
		t.Fatalf("assignment = %v", a)
	}
	tools := a["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["tool_id"] != wantTool {
		t.Fatalf("unexpected tools %v", tools)
	}
	c.call(claimName, `{}`).wantValue(t, "status", "assigned")
	c.call(statusName, statusArgs).wantValue(t, "status", "running")
	c.call(statusName, `{"attempt_id":"attempt-other"}`).wantCode(t, notFound)
	c.call(statusName, `{"attempt_id":"attempt-test","attempt_id":"attempt-test"}`).wantCode(t, invalidRequest)
	c.call(finishName, `{"attempt_id":"attempt-test","status":"succeeded","output":null}`).wantCode(t, invalidRequest)
	c.call(finishName, `{"attempt_id":"attempt-test","status":"failed","output":"x"}`).wantCode(t, invalidRequest)
	c.call(callToolName, strings.Replace(callArguments, wantTool, "notes.delete", 1)).wantCode(t, policyDenied)
	c.call(callToolName, strings.Replace(callArguments, wantTool, "notes.unbound", 1)).wantCode(t, policyDenied)
	c.call(callToolName, strings.Replace(callArguments, `"call_id":`, `"user_id":"other","call_id":`, 1)).wantCode(t, invalidRequest)
	c.call(callToolName, callArguments).wantValue(t, "output", "read welcome")
	c.call(callToolName, strings.Replace(callArguments, `"n":9007199254740993,"note_id":"welcome"`, `"note_id":"welcome", "n":9007199254740993`, 1)).wantValue(t, "output", "read welcome")
	c.call(callToolName, strings.Replace(callArguments, "welcome", "different", 1)).wantCode(t, idempotencyConflict)
	c.call(finishName, finishSuccess).wantCode(t, resultStoreUnavailable)
	c.call(finishName, strings.Replace(finishSuccess, "note summary", "changed", 1)).wantCode(t, idempotencyConflict)
	c.call(finishName, finishSuccess).wantCode(t, gatewayUnavailable)
	c.call(finishName, finishSuccess).wantValue(t, "status", "succeeded")
	c.call(finishName, finishSuccess).wantValue(t, "status", "succeeded")
	c.call(finishName, finishCancel).wantCode(t, idempotencyConflict)
	c.call(statusName, statusArgs).wantValue(t, "status", "succeeded")
	c.call(claimName, `{}`).wantCode(t, invalidState)

	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.claims) != 2 || f.claims[0] != f.claims[1] || !identifier.MatchString(f.claims[0]) ||
		f.grants != 1 || f.domainCalls != 1 || f.resultCalls != 2 || f.resultWrites != 1 || f.finishCalls != 2 || f.final != "succeeded" {
		t.Fatalf("unexpected requests, claims %v, grants %d, tool calls %d, result calls/writes %d/%d, finishes %d, final %s",
			f.claims, f.grants, f.domainCalls, f.resultCalls, f.resultWrites, f.finishCalls, f.final)
	}
}

func TestPublicationOutputReplay(t *testing.T) {
	f := &fixture{t: t, queued: true, outputRequired: true, loseFinish: true}
	c := newTestSession(t, testConfig(t, f, false))
	c.call(checkInName, `{}`).wantValue(t, "status", "ready")
	claim := c.call(claimName, `{}`).wantValue(t, "status", "assigned")
	if claim["assignment"].(map[string]any)["output_required"] != true {
		t.Fatal("missing output requirement")
	}
	c.call(finishName, finishSuccess).wantCode(t, invalidRequest)
	const success = `{"attempt_id":"attempt-test","status":"succeeded","output":"{\"count\":2}"}`
	c.call(finishName, success).wantCode(t, gatewayUnavailable)
	c.call(finishName, success).wantValue(t, "status", "succeeded")
	f.mu.Lock()
	defer f.mu.Unlock()
	var fields map[string]any
	if json.Unmarshal([]byte(f.finishBody), &fields) != nil || fields["output"] != `{"count":2}` || fields["result_ref"] != nil || f.resultCalls != 0 || f.finishCalls != 2 {
		t.Fatalf("unexpected delivery %s, callback calls %d", f.finishBody, f.resultCalls)
	}
}

func TestEmptyEndsSessionAndWrongIdentityFails(t *testing.T) {
	f := &fixture{t: t, wrongIdentity: true}
	c := newTestSession(t, testConfig(t, f, false))
	c.call(checkInName, `{}`).wantCode(t, invalidState)
	f.change(func() { f.wrongIdentity = false })
	c.call(checkInName, `{}`).wantValue(t, "status", "ready")
	c.call(claimName, `{}`).wantValue(t, "status", "empty")
	f.change(func() { f.queued = true })
	c.call(checkInName, `{}`).wantValue(t, "status", "ready")
	c.call(claimName, `{}`).wantValue(t, "status", "empty")
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.claims) != 1 {
		t.Fatalf("repeat claim polled after empty: %v", f.claims)
	}
}

func TestCancellationAndLateOutput(t *testing.T) {
	f := &fixture{t: t, queued: true}
	c := newTestSession(t, testConfig(t, f, false))
	c.checkInAndClaim()
	f.change(func() { f.cancelReason = "policy_revoked" })
	status := c.call(statusName, statusArgs).wantValue(t, "status", "cancelling")
	if status["reason_code"] != "policy_revoked" || status["expires_at"] == nil {
		t.Fatalf("status omitted safe cancellation information: %v", status)
	}
	c.call(callToolName, callArguments).wantCode(t, staleLease)
	c.call(finishName, finishSuccess).wantCode(t, staleLease)
	c.call(finishName, finishCancel).wantValue(t, "status", "cancelled")
	c.call(finishName, finishCancel).wantValue(t, "status", "cancelled")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.finishCalls != 1 || f.resultCalls != 0 || f.grants != 0 {
		t.Fatal("late work reached Gateway grants or result storage")
	}
}

func TestExpiryCancelsToolAndKeepsSeatAcrossRestart(t *testing.T) {
	f := &fixture{t: t, queued: true, ttl: 900 * time.Millisecond, freezeExpiry: true, toolStarted: make(chan struct{})}
	cfg := testConfig(t, f, false)
	c := newTestSession(t, cfg)
	c.checkInAndClaim()
	callID := c.send("tools/call", map[string]any{"name": callToolName, "arguments": json.RawMessage(callArguments)})
	select {
	case <-f.toolStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("tool never started")
	}
	f.change(func() { f.offline = true })
	c.receive(callID).wantCode(t, toolOutcomeUnknown)
	status := c.call(statusName, statusArgs).wantValue(t, "status", "cancelling")
	if status["reason_code"] != "lease_expired" {
		t.Fatalf("status = %v", status)
	}
	c.call(finishName, finishSuccess).wantCode(t, staleLease)
	f.change(func() { f.offline = false })
	c.call(finishName, finishCancel).wantCode(t, reclaimPending)
	c.close()
	newTestSession(t, cfg).call(checkInName, `{}`).wantCode(t, reclaimPending)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.finishCalls != 0 || f.resultCalls != 0 || len(f.claims) != 1 || !f.assigned {
		t.Fatal("expired in-flight tool caused premature reclamation or a second claim")
	}
}

func TestResultUnknownCannotDispatchAgain(t *testing.T) {
	f := &fixture{t: t, queued: true, loseTool: true}
	c := newTestSession(t, testConfig(t, f, false))
	c.checkInAndClaim()
	c.call(callToolName, callArguments).wantCode(t, toolOutcomeUnknown)
	c.call(callToolName, callArguments).wantCode(t, toolOutcomeUnknown)
	c.call(callToolName, strings.Replace(callArguments, "read-1", "read-2", 1)).wantCode(t, toolOutcomeUnknown)
	c.call(finishName, finishCancel).wantCode(t, reclaimPending)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.grants != 1 || f.domainCalls != 1 || f.finishCalls != 0 {
		t.Fatal("unknown operation was retried or reclaimed")
	}
}

func TestRestartReplaysOnlyUndeliveredClaimOrRecordedFinish(t *testing.T) {
	t.Run("undelivered claim", func(t *testing.T) {
		f := &fixture{t: t, queued: true, loseClaim: true}
		cfg := testConfig(t, f, false)
		c := newTestSession(t, cfg)
		c.call(checkInName, `{}`).wantValue(t, "status", "ready")
		c.call(claimName, `{}`).wantCode(t, gatewayUnavailable)
		c.close()
		c = newTestSession(t, cfg)
		c.call(checkInName, `{}`).wantValue(t, "status", "ready")
		c.call(statusName, statusArgs).wantCode(t, notFound)
		c.call(claimName, `{}`).wantValue(t, "status", "empty")

		f.mu.Lock()
		defer f.mu.Unlock()
		if len(f.claims) != 3 || f.claims[0] != f.claims[1] || f.claims[1] == f.claims[2] ||
			f.finishCalls != 1 || f.final != "cancelled" || f.activeClaimsWhileDraining != 0 {
			t.Fatal("undelivered claim was rerun or failed to reconcile while draining")
		}
	})
	t.Run("acknowledgement lost", func(t *testing.T) {
		f := &fixture{t: t, queued: true, loseFinish: true}
		cfg := testConfig(t, f, false)
		c := newTestSession(t, cfg)
		c.checkInAndClaim()
		c.call(finishName, finishSuccess).wantCode(t, gatewayUnavailable)
		c.close()
		c = newTestSession(t, cfg)
		c.call(checkInName, `{}`).wantValue(t, "status", "ready")
		c.call(statusName, statusArgs).wantCode(t, notFound)

		f.mu.Lock()
		defer f.mu.Unlock()
		if f.finishCalls != 2 || f.resultCalls != 1 || f.resultWrites != 1 || f.final != "succeeded" {
			t.Fatal("recovery did not replay only the original finish")
		}
	})
	t.Run("assignment exposed", func(t *testing.T) {
		f := &fixture{t: t, queued: true}
		cfg := testConfig(t, f, false)
		c := newTestSession(t, cfg)
		c.checkInAndClaim()
		c.close()
		newTestSession(t, cfg).call(checkInName, `{}`).wantCode(t, reclaimPending)

		f.mu.Lock()
		defer f.mu.Unlock()
		if f.finishCalls != 0 || !f.assigned {
			t.Fatal("disconnect reclaimed work without Agent acknowledgement")
		}
	})
}

func TestDomainMCPConsumesGrantAndUsesBoundName(t *testing.T) {
	f := &fixture{t: t, queued: true}
	c := newTestSession(t, testConfig(t, f, true))
	c.checkInAndClaim()
	result := c.call(callToolName, callArguments).body(t)
	content, _ := result["output"].(map[string]any)
	if !reflect.DeepEqual(content["structuredContent"], map[string]any{"text": "read welcome"}) {
		t.Fatalf("MCP result = %v", result)
	}
	c.call(callToolName, callArguments).wantValue(t, "output", content)
	c.call(finishName, finishSuccess).wantValue(t, "status", "succeeded")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.grants != 1 || f.consumes != 1 || f.domainCalls != 1 {
		t.Fatal("MCP executed without exactly one grant consumption")
	}
}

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

// fixture implements each deployment endpoint in process so the contract can be
// tested in a sandbox without permission to bind a TCP listener.
type fixture struct {
	outputRequired                                                        bool
	reviewedBinding                                                       string
	t                                                                     *testing.T
	mu                                                                    sync.Mutex
	queued, assigned, draining, wrongIdentity, offline                    bool
	loseClaim, loseResult, loseFinish, loseTool, freezeExpiry             bool
	ttl                                                                   time.Duration
	expiry                                                                time.Time
	cancelReason                                                          string
	claims                                                                []string
	activeClaimsWhileDraining                                             int
	grants, consumes, domainCalls, resultCalls, resultWrites, finishCalls int
	toolStarted                                                           chan struct{}
	grantExpiry                                                           time.Time
	stored, finishBody, final                                             string
	resources                                                             *fixtureResources
	seatPool                                                              string // the seat named by the last claim
	seatSlot                                                              int
}

func (f *fixture) change(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

func (f *fixture) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Body != nil {
		defer r.Body.Close()
	}
	if r.URL.Host == "gateway.test" {
		return f.control(r)
	}
	if r.URL.Host != "domain.test" {
		return nil, fmt.Errorf("unbound fixture host %s", r.URL.Host)
	}
	switch r.URL.Path {
	case "/tool":
		f.domainCalls++
		f.requireHeader(r, "Authorization", "Bearer CALLBACK_TOKEN")
		var body struct {
			Grant     runtime.ToolGrant
			Arguments json.RawMessage
		}
		f.decode(r, &body)
		if body.Grant.UserID != "user-test" || body.Grant.WorkspaceID != "workspace-test" || !strings.Contains(string(body.Arguments), "9007199254740993") {
			f.t.Errorf("bad callback scope or arguments: %+v", body)
		}
		if f.toolStarted != nil {
			close(f.toolStarted)
			f.mu.Unlock()
			<-r.Context().Done()
			f.mu.Lock()
			return nil, r.Context().Err()
		}
		if f.loseTool {
			return nil, io.ErrUnexpectedEOF
		}
		return response(200, "read welcome"), nil
	case "/result":
		return f.result(r)
	case "/mcp":
		return f.mcp(r)
	default:
		return nil, fmt.Errorf("unexpected domain request %s", r.URL.Path)
	}
}

func (f *fixture) control(r *http.Request) (*http.Response, error) {
	const nodePath = "/corgi/v1/nodes/node-test"
	if r.URL.Path == "/corgi/v1/projects/project-test/tool-grants/grant-test/consume" {
		f.consumes++
		f.requireHeader(r, "Authorization", "Bearer PROJECT_KEY")
		var body map[string]json.RawMessage
		f.decode(r, &body)
		if string(body["binding_sha256"]) != `"`+f.reviewedBinding+`"` || string(body["arguments"]) != `{"n":9007199254740993,"note_id":"welcome"}` {
			f.t.Errorf("unexpected grant consumption: %s", body)
		}
		return response(200, f.grant()), nil
	}
	f.requireHeader(r, "Authorization", "Bearer GATEWAY_NODE_TOKEN")
	if f.offline {
		return nil, io.ErrUnexpectedEOF
	}
	if f.assigned && f.cancelReason == "" && !f.expiry.After(time.Now()) {
		f.cancelReason = "lease_expired"
	}
	switch r.URL.Path {
	case nodePath + "/sessions":
		return response(200, map[string]any{
			"session_id": "sess-1", "epoch": 1, "heartbeat_interval_seconds": 1, "lease_ttl_seconds": 10,
			"poll_wait_max_seconds": 1,
			"transports": map[string]string{
				"websocket": "/v1/nodes/node-test/sessions/sess-1/stream",
				"long_poll": "/v1/nodes/node-test/sessions/sess-1/poll",
			},
		}), nil
	case nodePath + "/sessions/sess-1":
		if r.Method == http.MethodDelete {
			return response(204, nil), nil
		}
		return nil, fmt.Errorf("unexpected Gateway request %s %s", r.Method, r.URL.Path)
	case nodePath + "/sessions/sess-1/stream":
		return backendError(400, invalidRequest), nil
	case nodePath + "/register":
		var body struct {
			Kind      string          `json:"kind"`
			Route     string          `json:"model_route"`
			Draining  bool            `json:"draining"`
			Resources json.RawMessage `json:"agent_resource_capabilities"`
		}
		f.decode(r, &body)
		if body.Kind != "worker" && body.Kind != "manager" || body.Route != "external" || !body.Draining {
			f.t.Errorf("invalid register request %+v", body)
		}
		if f.resources != nil {
			f.resources.accepted = nil
		}
		if body.Resources != nil {
			var offer agentresources.Capabilities
			if f.resources == nil || json.Unmarshal(body.Resources, &offer) != nil || !reflect.DeepEqual(offer.ManifestVersions, []int{2}) {
				f.t.Error("invalid resource offer")
				return backendError(400, invalidRequest), nil
			}
			f.resources.offers++
			if f.resources.limit != 0 {
				offer.MaxResolvedTextBytes = min(offer.MaxResolvedTextBytes, f.resources.limit)
			}
			f.resources.accepted = &offer
		}
		f.draining = body.Draining
		return response(200, f.beat()), nil
	case nodePath + "/sessions/sess-1/poll":
		var body struct {
			sessionBeat
			WaitSeconds int64 `json:"wait_seconds"`
		}
		f.decode(r, &body)
		f.draining = body.Draining
		if len(body.Leases) > 0 && f.assigned && f.cancelReason == "" {
			if len(body.Leases) != 1 || body.Leases[0] != f.work().Lease {
				f.t.Errorf("heartbeat changed lease: %v", body.Leases)
			}
			if !f.freezeExpiry {
				f.expiry = time.Now().UTC().Add(f.leaseTTL())
			}
		}
		state := f.beat()
		state["session"] = map[string]any{"session_id": "sess-1", "epoch": 1, "transport": "long_poll", "wake_reason": "heartbeat"}
		return response(200, state), nil
	case nodePath + "/claim":
		var body struct {
			RequestID  string `json:"request_id"`
			WorkerPool string `json:"worker_pool"`
			WorkerSlot int    `json:"worker_slot"`
		}
		f.decode(r, &body)
		f.seatPool, f.seatSlot = body.WorkerPool, body.WorkerSlot
		return f.claim(body.RequestID)
	case nodePath + "/attempts/attempt-test/tool-grants":
		f.grants++
		var body struct {
			Version   int             `json:"lease_version"`
			ToolID    string          `json:"tool_id"`
			Arguments json.RawMessage `json:"arguments"`
		}
		f.decode(r, &body)
		if body.Version != 41 || body.ToolID != wantTool || string(body.Arguments) != `{"n":9007199254740993,"note_id":"welcome"}` {
			f.t.Errorf("incorrect grant request: %+v", body)
		}
		if f.grantExpiry.IsZero() {
			f.grantExpiry = f.expiry
		}
		return response(200, f.grant()), nil
	case nodePath + "/attempts/attempt-test/finish":
		return f.finish(r)
	case nodePath + "/attempts/attempt-test/agent-resources/loaded":
		return f.loaded(r)
	case nodePath + "/attempts/attempt-test/agent-resources/attachments/asset-attempt-package-1":
		return f.downloadPackageAttachment(r)
	default:
		return nil, fmt.Errorf("unexpected Gateway request %s", r.URL.Path)
	}
}

func (f *fixture) work() assignment {
	a := assignment{Assignment: runtime.Assignment{
		OutputRequired: f.outputRequired,
		Lease:          runtime.Lease{AttemptID: wantAssignment, LeaseVersion: 41},
		TaskID:         "task-test", ProjectID: "project-test", WorkspaceID: "workspace-test", UserID: "user-test",
		Capability: "notes.summarize", ExpiresAt: f.expiry, Input: json.RawMessage(`{"note_id":"welcome"}`), ModelRoute: "external",
		Background: "notes", Tools: []string{wantTool, "notes.unbound"},
		ResumeInput: json.RawMessage(`"resume"`), PriorResultRef: "results/prior",
	}}
	if f.resources != nil {
		a.PolicyResources = f.resources.manifest
		a.Skills = []string{"notes.format"}
	}
	return a
}

func (f *fixture) grant() runtime.ToolGrant {
	a := f.work()
	expiry := f.grantExpiry
	if expiry.IsZero() {
		expiry = f.expiry
	}
	return runtime.ToolGrant{ID: "grant-test", TaskID: a.TaskID, AttemptID: a.AttemptID, ToolID: wantTool,
		ProjectID: a.ProjectID, WorkspaceID: a.WorkspaceID, UserID: a.UserID, ExpiresAt: expiry}
}

func (f *fixture) beat() map[string]any {
	route := "external"
	if f.wrongIdentity {
		route = "gateway"
	}
	assignments := []any{}
	if f.assigned {
		a := f.work()
		if f.cancelReason == "" {
			assignments = append(assignments, a)
		} else {
			assignments = append(assignments, map[string]any{"attempt_id": a.AttemptID, "task_id": a.TaskID,
				"lease_version": a.LeaseVersion, "expires_at": a.ExpiresAt, "cancel_requested": true, "reason_code": f.cancelReason})
		}
	}
	agent := map[string]any{"node_id": "node-test", "kind": "worker", "mode": "self_managed", "model_route": route}
	if f.resources != nil && f.resources.accepted != nil {
		agent["agent_resource_capabilities"] = f.resources.accepted
	}
	return map[string]any{"agent": agent,
		"assignments": assignments, "heartbeat_interval_seconds": 1, "lease_ttl_seconds": 10}
}

func (f *fixture) claim(id string) (*http.Response, error) {
	f.claims = append(f.claims, id)
	if f.assigned && id == f.claims[0] {
		if f.cancelReason != "" {
			return backendError(409, staleLease), nil
		}
		return f.assignmentResponse(), nil
	}
	if !f.queued || f.draining {
		return response(204, nil), nil
	}
	if f.draining {
		f.activeClaimsWhileDraining++
	}
	f.queued, f.assigned = false, true
	f.expiry = time.Now().UTC().Add(f.leaseTTL())
	if f.loseClaim {
		f.loseClaim = false
		return nil, io.ErrUnexpectedEOF
	}
	return f.assignmentResponse(), nil
}

func (f *fixture) leaseTTL() time.Duration {
	if f.ttl != 0 {
		return f.ttl
	}
	return 10 * time.Second
}

func (f *fixture) result(r *http.Request) (*http.Response, error) {
	f.requireHeader(r, "Authorization", "Bearer CALLBACK_TOKEN")
	f.resultCalls++
	var body map[string]string
	f.decode(r, &body)
	if !reflect.DeepEqual(body, map[string]string{"project_id": "project-test", "workspace_id": "workspace-test",
		"user_id": "user-test", "task_id": "task-test", "attempt_id": wantAssignment, "output": "note summary"}) {
		f.t.Errorf("result payload changed scope or content: %v", body)
	}
	if f.resultWrites == 0 || f.stored != body["output"] {
		f.resultWrites++
		f.stored = body["output"]
	}
	if f.loseResult {
		f.loseResult = false
		return nil, io.ErrUnexpectedEOF
	}
	return response(200, map[string]string{"result_ref": "results/attempt-test"}), nil
}

func (f *fixture) finish(r *http.Request) (*http.Response, error) {
	f.finishCalls++
	data, _ := io.ReadAll(r.Body)
	var body struct {
		Version   int    `json:"lease_version"`
		Status    string `json:"status"`
		Reclaimed bool   `json:"reclaimed"`
		Ref       string `json:"result_ref"`
	}
	if json.Unmarshal(data, &body) != nil || !body.Reclaimed || body.Version != 41 ||
		body.Status == "succeeded" && !f.outputRequired && body.Ref != "results/attempt-test" || body.Status == "cancelled" && body.Ref != "" {
		f.t.Errorf("changed finish identity or result reference: %s", data)
	}
	if f.final != "" && f.finishBody != string(data) || f.cancelReason != "" && body.Status != "cancelled" {
		return backendError(409, staleLease), nil
	}
	f.assigned, f.final, f.finishBody = false, body.Status, string(data)
	if f.loseFinish {
		f.loseFinish = false
		return nil, io.ErrUnexpectedEOF
	}
	return response(200, map[string]string{"task_id": "task-test", "status": body.Status}), nil
}

func (f *fixture) mcp(r *http.Request) (*http.Response, error) {
	f.requireHeader(r, "Authorization", "Bearer MCP_TOKEN")
	f.requireHeader(r, "MCP-Protocol-Version", "2026-07-28")
	var request struct {
		ID     json.RawMessage
		Method string
		Params map[string]any
	}
	f.decode(r, &request)
	f.requireHeader(r, "Mcp-Method", request.Method)
	result := map[string]any{"resultType": "complete"}
	switch request.Method {
	case "server/discover":
		result["supportedVersions"] = []string{"2026-07-28"}
		result["capabilities"] = map[string]any{"tools": struct{}{}}
	case "tools/list":
		result["tools"] = json.RawMessage(`[{"name":"domain.read_note","description":"Read a note","inputSchema":{"type":"object","properties":{"note_id":{"type":"string","x-mcp-header":"Note-Id"}}}}]`)
	case "tools/call":
		f.domainCalls++
		f.requireHeader(r, "Mcp-Name", "domain.read_note")
		f.requireHeader(r, "Mcp-Param-Note-Id", "welcome")
		meta := request.Params["_meta"].(map[string]any)
		grant := meta[runtime.MCPGrantMetaKey].(map[string]any)
		if f.consumes != 1 || grant["grant_id"] != "grant-test" || grant["user_id"] != "user-test" || grant["workspace_id"] != "workspace-test" {
			f.t.Errorf("bad MCP grant metadata %v", grant)
		}
		result["content"] = []any{}
		result["structuredContent"] = map[string]string{"text": "read welcome"}
	default:
		return nil, fmt.Errorf("unexpected MCP request %s", request.Method)
	}
	return response(200, map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result}), nil
}

func (f *fixture) decode(r *http.Request, target any) {
	if err := json.NewDecoder(r.Body).Decode(target); err != nil {
		f.t.Errorf("invalid payload for %s: %v", r.URL.Path, err)
	}
}

func (f *fixture) requireHeader(r *http.Request, name, value string) {
	if r.Header.Get(name) != value {
		f.t.Errorf("incorrect %s sent to %s", name, r.URL.Path)
	}
}

func response(status int, value any) *http.Response {
	var data []byte
	if status != 204 {
		data, _ = json.Marshal(value)
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(data))}
}

func backendError(status int, code fault) *http.Response {
	return response(status, map[string]any{"error": map[string]any{"code": code, "message": "backend diagnostic containing internal information"}})
}

func TestResultClientUsesPrivateCAOnlyOnGatewayOrigin(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	cfg := config{GatewayURL: server.URL + "/corgi", GatewayCA: "gateway-ca.pem",
		gatewayHTTP: server.Client(), domainHTTP: httpClient(30 * time.Second)}
	callback := server.URL + "/classroom/results"
	client := cfg.resultClient(callback)
	if client.Timeout != cfg.domainHTTP.Timeout {
		t.Fatal("callback timeout changed")
	}
	resp, err := client.Get(callback)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	cfg.GatewayURL = "https://gateway.example/corgi"
	if cfg.resultClient("https://GATEWAY.example:443/results").Transport != cfg.gatewayHTTP.Transport {
		t.Fatal("explicit default port should use the configured CA")
	}
	for _, other := range []string{"https://other.example/results", "https://gateway.example:8443/results", "http://gateway.example/results"} {
		if cfg.resultClient(other) != cfg.domainHTTP {
			t.Fatalf("unexpected private CA for %s", other)
		}
	}
}
