package gateway

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/whippet/corgi/runtime"
)

func TestPostgresManagedMCPTool(t *testing.T) {
	f := newPostgresFixture(t)
	scope := Scope{WorkspaceID: "alpha", ProjectID: "qa"}
	snapshot := consumerFixtureSnapshot(testAgent, "work", 2)
	snapshot.Tools = []string{"records.read"}
	f = pw06Start(f.withResourceHosts(routeGateway, []Scope{scope}, "mcp-worker"), consumerFixturePublication{scope: {snapshot}})
	policy := basicPolicy()
	policy.ModelRequestBudget = 40
	f.project("alpha", policy, policy, "qa", "ops")
	f.project("beta", policy, policy, "qa", "ops")
	qaKey := f.key("alpha", "qa").Token
	opsKey := f.key("alpha", "ops").Token
	betaKey := f.key("beta", "qa").Token

	const (
		args       = `{"note_id":"welcome","revision":9007199254740993,"route":{"count":4.2e1,"label":" 城市 ","ready":false,"unset":null}}`
		schema     = `{"additionalProperties":false,"properties":{"note_id":{"type":"string"},"revision":{"type":"integer"},"route":{"properties":{"count":{"type":"integer","x-mcp-header":"Count"},"label":{"type":"string","x-mcp-header":"Label"},"ready":{"type":"boolean","x-mcp-header":"Ready"},"unset":{"type":"string","x-mcp-header":"Unset"}},"type":"object"}},"required":["note_id","revision"],"type":"object"}`
		output     = "Welcome from the domain"
		mcpToken   = "fixture-mcp-token"
		current    = "2026-07-28"
		legacy     = "2025-06-18"
		mcpSession = "fixture-session"
	)
	var calls, closed atomic.Int32
	mcp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		isLegacy := strings.HasPrefix(r.URL.Path, "/legacy")
		if r.Header.Get("Authorization") != "Bearer "+mcpToken || r.Header.Get("X-Gateway-User-ID") != "" ||
			r.Header.Get("Accept") != "application/json, text/event-stream" {
			t.Error("unexpected MCP endpoint, credentials, or media types")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var req struct {
			Version string `json:"jsonrpc"`
			ID      int    `json:"id"`
			Method  string `json:"method"`
			Params  struct {
				Name      string                     `json:"name"`
				Cursor    string                     `json:"cursor"`
				Arguments json.RawMessage            `json:"arguments"`
				Meta      map[string]json.RawMessage `json:"_meta"`
				Offer     string                     `json:"protocolVersion"`
			} `json:"params"`
		}
		if r.Method == http.MethodPost && (json.NewDecoder(r.Body).Decode(&req) != nil || req.Version != "2.0") {
			t.Error("invalid MCP request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if !isLegacy || req.Method == "server/discover" {
			if r.Method != http.MethodPost || r.Header.Get("MCP-Session-Id") != "" || r.Header.Get("MCP-Protocol-Version") != current ||
				r.Header.Get("Mcp-Method") != req.Method || r.Header.Get("Mcp-Name") != req.Params.Name ||
				string(req.Params.Meta["io.modelcontextprotocol/protocolVersion"]) != `"`+current+`"` ||
				string(req.Params.Meta["io.modelcontextprotocol/clientInfo"]) != `{"name":"corgi-runtime","version":"1"}` ||
				string(req.Params.Meta["io.modelcontextprotocol/clientCapabilities"]) != `{}` {
				t.Error("MCP request lacks matching per-request metadata and headers")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
		} else {
			if r.Header.Get("Mcp-Method") != "" || r.Header.Get("Mcp-Name") != "" {
				t.Error("legacy MCP request used modern headers")
			}
			if req.Method != "initialize" && (r.Header.Get("MCP-Session-Id") != mcpSession || r.Header.Get("MCP-Protocol-Version") != legacy) {
				t.Error("MCP request did not use the negotiated legacy session and version")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
		}
		if r.Method == http.MethodDelete {
			closed.Add(1)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		var result string
		resultType := `"resultType":"complete",`
		if isLegacy {
			resultType = ""
		}
		switch req.Method {
		case "server/discover":
			switch r.URL.Path {
			case "/legacy":
				http.Error(w, "initialize first", http.StatusBadRequest)
				return
			case "/legacy-explicit":
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprintf(w, `{"jsonrpc":"2.0","error":{"code":-32022,"message":"Unsupported protocol version","data":{"supported":[%q]}}}`, legacy)
				return
			case "/modern-error":
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"jsonrpc":"2.0","error":{"code":-32020,"message":"Header mismatch"}}`)
				return
			}
			result = `{"resultType":"complete","supportedVersions":["` + current + `"],"capabilities":{"tools":{}}}`
		case "initialize":
			if !isLegacy || r.URL.Path == "/legacy-explicit" && req.Params.Offer != legacy {
				t.Error("MCP selected the wrong initialization protocol")
			}
			w.Header().Set("MCP-Session-Id", mcpSession)
			result = `{"protocolVersion":"` + legacy + `","capabilities":{"tools":{}},"serverInfo":{"name":"records","version":"1"}}`
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
			return
		case "tools/list":
			if req.Params.Cursor == "" {
				result = `{` + resultType + `"tools":[{"name":"records.hidden","inputSchema":{"type":"object"}}],"nextCursor":"page-2"}`
			} else if req.Params.Cursor == "page-2" {
				result = `{` + resultType + `"tools":[{"name":"records.lookup","description":"Look up a note","inputSchema":` + schema + `}]}`
			} else {
				t.Errorf("unexpected list cursor %q", req.Params.Cursor)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
		case "tools/call":
			calls.Add(1)
			var grant runtime.ToolGrant
			if json.Unmarshal(req.Params.Meta[runtime.MCPGrantMetaKey], &grant) != nil || req.Params.Name != "records.lookup" || string(req.Params.Arguments) != args ||
				grant.ID == "" || grant.TaskID == "" || grant.AttemptID == "" ||
				grant.ProjectID != scope.ProjectID || grant.WorkspaceID != scope.WorkspaceID || grant.UserID != "alice" || grant.ToolID != "records.read" {
				t.Error("MCP invocation did not retain the authorized tool, arguments, and scope")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if isLegacy {
				if r.Header.Get("Mcp-Param-Label") != "" {
					t.Error("legacy tool call mirrored annotated parameters")
				}
			} else if r.Header.Get("Mcp-Param-Label") != "=?base64?"+base64.StdEncoding.EncodeToString([]byte(" 城市 "))+"?=" ||
				r.Header.Get("Mcp-Param-Count") != "42" || r.Header.Get("Mcp-Param-Ready") != "false" || r.Header.Values("Mcp-Param-Unset") != nil {
				t.Error("MCP tool arguments were not mirrored according to their schema")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			replay, err := f.exchange("POST", "/tool-grants/"+grant.ID+"/consume", qaKey, "alice", map[string]any{"arguments": req.Params.Arguments})
			if err != nil || replay.code != http.StatusConflict || !strings.Contains(string(replay.body), `"invalid_state"`) {
				t.Errorf("grant was not consumed before tools/call, status %d, error %v", replay.code, err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			structured := fmt.Sprintf(`{"text":%q}`, output)
			if !isLegacy {
				structured = fmt.Sprintf(`[%q]`, output)
			}
			fmt.Fprint(w, ": keep-alive\r\nid: primed\r\ndata:\r\n\r\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/message\"}\r\n\r\n")
			fmt.Fprintf(w, "event: message\r\ndata: {\"jsonrpc\":\"2.0\",\r\ndata: \"id\":%d,\"result\":{%s\"content\":[],\"structuredContent\":%s,\"_meta\":{\"server_only\":true}}}\r\n\r\n", req.ID, resultType, structured)
			return
		default:
			t.Errorf("unexpected MCP method %q", req.Method)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":%s}`, req.ID, result)
	}))
	defer mcp.Close()

	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			fmt.Fprint(w, `{"data":[{"id":"assist"}]}`)
			return
		}
		var req struct {
			Tools []struct {
				Function runtime.ToolDefinition `json:"function"`
			} `json:"tools"`
			Messages []struct {
				Content    string `json:"content"`
				ToolCallID string `json:"tool_call_id"`
			} `json:"messages"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Tools) != 1 || req.Tools[0].Function.Name != "lookup_record" ||
			req.Tools[0].Function.Description != "Look up a note" || string(req.Tools[0].Function.Parameters) != schema || len(req.Messages) < 2 {
			t.Error("model did not receive the discovered schema for just the assigned MCP tool")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		last := req.Messages[len(req.Messages)-1]
		if last.ToolCallID == "first-call" {
			structured := fmt.Sprintf(`[%q]`, output)
			if strings.Contains(req.Messages[1].Content, "legacy") {
				structured = fmt.Sprintf(`{"text":%q}`, output)
			}
			if last.Content != `{"content":[],"structuredContent":`+structured+`}` {
				t.Errorf("unexpected model tool result %q", last.Content)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%q},"finish_reason":"stop"}]}`, output)
			return
		}
		name := "lookup_record"
		if strings.Contains(last.Content, "outside-snapshot") {
			name = "hidden"
		}
		fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"first-call","type":"function","function":{"name":%q,"arguments":%q}}]},"finish_reason":"tool_calls"}]}`, name, args)
	}))
	defer model.Close()
	provider := ea5SetupOpenAIModel(t, f, snapshot.ProviderID, model.URL, "fixture-model-key", snapshot.ModelID, []string{routeGateway}, nil)
	f.want(200, "PUT", "/admin/workspaces/"+scope.WorkspaceID+"/provider-grants/"+provider.ProviderID, testAdmin, "", map[string]bool{"enabled": true})
	const nodeID = "mcp-worker"
	f.addConsumerAgent(snapshot)
	seedConsumerAgent(t, f.releaseDB(), scope, testAgent)
	nodeToken := f.node(nodeID, "managed", "alpha")
	for _, tc := range []struct {
		name           string
		key            string
		path           string
		fault          string
		arguments      string
		user           string
		discoveryError string
	}{
		{name: "allowed-with-replay", key: qaKey},
		{name: "legacy-fallback", key: qaKey, path: "/legacy"},
		{name: "advertised-legacy", key: qaKey, path: "/legacy-explicit"},
		{name: "modern-error", key: qaKey, path: "/modern-error", discoveryError: "MCP JSON-RPC error -32020"},
		{name: "outside-snapshot", key: qaKey},
		{name: "wrong-workspace", key: opsKey, fault: "not_found"},
		{name: "wrong-project", key: betaKey, fault: "not_found"},
		{name: "wrong-user", key: qaKey, fault: "not_found", user: "mallory"},
		{name: "changed-arguments", key: qaKey, fault: "idempotency_conflict", arguments: `{"note_id":"changed"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := f
			f.t = t
			input := taskInput(tc.name)
			input.Input = json.RawMessage(fmt.Sprintf(`{"case":%q}`, tc.name))
			taskID := f.submit(qaKey, input)
			var gatewayHTTP *http.Client
			if tc.arguments != "" || tc.user != "" {
				gatewayHTTP = &http.Client{Transport: alterMCPConsume{arguments: tc.arguments, user: tc.user}}
			}
			node, err := runtime.NewNodeClient(f.base, nodeID, nodeToken, gatewayHTTP)
			if err != nil {
				t.Fatal(err)
			}
			stored := ""
			path := tc.path
			if path == "" {
				path = "/mcp"
			}
			worker, err := runtime.NewMCPChatWorker(node, nil, nil, func(_ context.Context, _ runtime.Assignment, text string) (string, error) {
				stored = text
				return "ref:mcp", nil
			}, map[runtime.ProjectKey]runtime.MCPConfig{{WorkspaceID: "alpha", ProjectID: "qa"}: {
				Endpoint: mcp.URL + path, ProjectKey: tc.key, Token: mcpToken,
				Tools: map[string]runtime.MCPToolBinding{
					"records.read": {Name: "records.lookup", FunctionName: "lookup_record"},
					"hidden":       {Name: "records.hidden", FunctionName: "hidden"},
				},
			}})
			if err != nil {
				t.Fatal(err)
			}
			received := startFixtureRuntime(t, node, runtime.ManagerConfig{
				Kind: "worker", ModelRoute: runtime.ModelRouteGateway, ReadyModelIDs: []string{testModel},
			})
			work := f.awaitRuntimeWork(received, taskID)
			before := calls.Load()
			outcome, err := worker(work.ctx, work.assignment)
			var api *runtime.APIError
			status, ref := "failed", ""
			switch {
			case tc.discoveryError != "":
				if err == nil || !strings.Contains(err.Error(), tc.discoveryError) || calls.Load() != before || stored != "" {
					t.Fatalf("expected discovery to fail without legacy fallback, calls %d, result %q, error %v", calls.Load()-before, stored, err)
				}
			case tc.fault != "":
				if !errors.As(err, &api) || api.Code != tc.fault || calls.Load() != before || stored != "" {
					t.Fatalf("invalid grant was not fenced, calls %d, result %q, error %v", calls.Load()-before, stored, err)
				}
			case tc.name == "outside-snapshot":
				if err == nil || calls.Load() != before || stored != "" {
					t.Fatalf("model used a tool outside the assignment, calls %d, result %q, error %v", calls.Load()-before, stored, err)
				}
			default:
				if err != nil || outcome.Status != runtime.Succeeded || stored != output || calls.Load() != before+1 {
					t.Fatalf("task did not complete through MCP: %+v, result %q, error %v", outcome, stored, err)
				}
				if tc.name == "allowed-with-replay" {
					stored = ""
					_, err = worker(work.ctx, work.assignment)
					if !errors.As(err, &api) || api.Code != "invalid_state" || calls.Load() != before+1 || stored != "" {
						t.Fatalf("grant replay was not fenced, calls %d, result %q, error %v", calls.Load()-before, stored, err)
					}
				}
				status, ref = string(outcome.Status), outcome.ResultRef
			}
			work.finish <- runtime.Outcome{Status: runtime.Status(status), ResultRef: ref}
			f.awaitTaskStatus(taskID, status)
			if task := f.task(qaKey, taskID); task.Status != status || task.ResultRef != ref {
				t.Fatalf("unexpected finished task: %+v", task)
			}
		})
	}
	if closed.Load() != 2 {
		t.Errorf("MCP sessions closed: got %d, want 2", closed.Load())
	}
}

type alterMCPConsume struct {
	arguments string
	user      string
}

func (change alterMCPConsume) RoundTrip(req *http.Request) (*http.Response, error) {
	if strings.HasSuffix(req.URL.Path, "/consume") {
		req = req.Clone(req.Context())
		if change.arguments != "" {
			_ = req.Body.Close()
			body := strings.NewReader(`{"arguments":` + change.arguments + `}`)
			req.Body, req.ContentLength, req.GetBody = io.NopCloser(body), int64(body.Len()), nil
		}
		if change.user != "" {
			req.Header.Set("X-Gateway-User-ID", change.user)
		}
	}
	return http.DefaultTransport.RoundTrip(req)
}
