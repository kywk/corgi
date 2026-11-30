package gateway

import (
	"context"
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
	f := postgresFixture(t)
	policy := basicPolicy("qa", "ops")
	policy.ModelRequestBudget = 40
	f.project("alpha", policy, policy)
	f.project("beta", policy, policy)
	qaKey := f.key("alpha", RoleProject, "qa").Token
	opsKey := f.key("alpha", RoleProject, "ops").Token
	betaKey := f.key("beta", RoleProject, "qa").Token

	const (
		args       = `{"note_id":"welcome","revision":9007199254740993}`
		schema     = `{"additionalProperties":false,"properties":{"note_id":{"type":"string"},"revision":{"type":"integer"}},"required":["note_id","revision"],"type":"object"}`
		output     = "Welcome from the domain"
		mcpToken   = "fixture-mcp-token"
		protocol   = "2025-06-18"
		mcpSession = "fixture-session"
	)
	var calls, closed atomic.Int32
	mcp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" || r.Header.Get("Authorization") != "Bearer "+mcpToken || r.Header.Get("X-Gateway-User-ID") != "" ||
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
				Name      string                       `json:"name"`
				Cursor    string                       `json:"cursor"`
				Arguments json.RawMessage              `json:"arguments"`
				Meta      map[string]runtime.ToolGrant `json:"_meta"`
			} `json:"params"`
		}
		if r.Method == http.MethodPost && (json.NewDecoder(r.Body).Decode(&req) != nil || req.Version != "2.0") {
			t.Error("invalid MCP request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if req.Method != "initialize" && (r.Header.Get("MCP-Session-Id") != mcpSession || r.Header.Get("MCP-Protocol-Version") != protocol) {
			t.Error("MCP request did not use the negotiated session and version")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.Method == http.MethodDelete {
			closed.Add(1)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		var result string
		switch req.Method {
		case "initialize":
			w.Header().Set("MCP-Session-Id", mcpSession)
			result = `{"protocolVersion":"` + protocol + `","capabilities":{"tools":{}},"serverInfo":{"name":"records","version":"1"}}`
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
			return
		case "tools/list":
			if req.Params.Cursor == "" {
				result = `{"tools":[{"name":"records.hidden","inputSchema":{"type":"object"}}],"nextCursor":"page-2"}`
			} else if req.Params.Cursor == "page-2" {
				result = `{"tools":[{"name":"records.lookup","description":"Look up a note","inputSchema":` + schema + `}]}`
			} else {
				t.Errorf("unexpected list cursor %q", req.Params.Cursor)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
		case "tools/call":
			calls.Add(1)
			grant := req.Params.Meta[runtime.MCPGrantMetaKey]
			if req.Params.Name != "records.lookup" || string(req.Params.Arguments) != args || grant.ID == "" || grant.TaskID == "" || grant.AttemptID == "" ||
				grant.ProjectID != "alpha" || grant.WorkspaceID != "qa" || grant.UserID != "alice" || grant.ToolID != "records.read" {
				t.Error("MCP invocation did not retain the authorized tool, arguments, and scope")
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
			fmt.Fprint(w, ": keep-alive\r\nid: primed\r\ndata:\r\n\r\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/message\"}\r\n\r\n")
			fmt.Fprintf(w, "event: message\r\ndata: {\"jsonrpc\":\"2.0\",\r\ndata: \"id\":%d,\"result\":{\"content\":[],\"structuredContent\":{\"text\":%q},\"_meta\":{\"server_only\":true}}}\r\n\r\n", req.ID, output)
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
			if last.Content != `{"content":[],"structuredContent":{"text":"`+output+`"}}` {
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
	f.want(200, "PUT", "/admin/projects/alpha/models/assist", testAdmin, "", map[string]any{
		"name": "MCP model fixture", "endpoint": model.URL, "model": "fixture", "enabled": true, "credential": "fixture-model-key",
	})
	const nodeID = "mcp-worker"
	nodeToken := f.node(nodeID, "managed", "alpha")
	for _, tc := range []struct {
		name      string
		key       string
		fault     string
		arguments string
		user      string
	}{
		{name: "allowed-with-replay", key: qaKey},
		{name: "outside-snapshot", key: qaKey},
		{name: "wrong-workspace", key: opsKey, fault: "not_found"},
		{name: "wrong-project", key: betaKey, fault: "not_found"},
		{name: "wrong-user", key: qaKey, fault: "not_found", user: "mallory"},
		{name: "changed-arguments", key: qaKey, fault: "idempotency_conflict", arguments: `{"note_id":"changed"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := taskInput(tc.name)
			input.Input = json.RawMessage(fmt.Sprintf(`{"case":%q}`, tc.name))
			input.Tools, input.ModelID, input.ModelRequests = []string{"records.read"}, "assist", 2
			f.submit(qaKey, input)
			a := f.claim(200, nodeID, nodeToken, tc.name)
			var assignment runtime.Assignment
			wire, err := json.Marshal(a)
			if err != nil || json.Unmarshal(wire, &assignment) != nil {
				t.Fatal("could not decode runtime assignment")
			}
			var gatewayHTTP *http.Client
			if tc.arguments != "" || tc.user != "" {
				gatewayHTTP = &http.Client{Transport: alterMCPConsume{arguments: tc.arguments, user: tc.user}}
			}
			node, err := runtime.NewNodeClient(f.base, nodeID, nodeToken, gatewayHTTP)
			if err != nil {
				t.Fatal(err)
			}
			stored := ""
			worker, err := runtime.NewMCPChatWorker(node, nil, nil, func(_ context.Context, _ runtime.Assignment, text string) (string, error) {
				stored = text
				return "ref:mcp", nil
			}, map[string]runtime.MCPConfig{"alpha": {
				Endpoint: mcp.URL + "/mcp", ProjectKey: tc.key, Token: mcpToken,
				Tools: map[string]runtime.MCPToolBinding{
					"records.read": {Name: "records.lookup", FunctionName: "lookup_record"},
					"hidden":       {Name: "records.hidden", FunctionName: "hidden"},
				},
			}})
			if err != nil {
				t.Fatal(err)
			}
			before := calls.Load()
			outcome, err := worker(context.Background(), assignment)
			var api *runtime.APIError
			status, ref := "failed", ""
			switch {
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
				stored = ""
				_, err = worker(context.Background(), assignment)
				if !errors.As(err, &api) || api.Code != "invalid_state" || calls.Load() != before+1 || stored != "" {
					t.Fatalf("grant replay was not fenced, calls %d, result %q, error %v", calls.Load()-before, stored, err)
				}
				status, ref = string(outcome.Status), outcome.ResultRef
			}
			f.finish(200, nodeID, nodeToken, a, status, ref)
			if task := f.task(qaKey, a.TaskID); task.Status != status || task.ResultRef != ref {
				t.Fatalf("unexpected finished task: %+v", task)
			}
		})
	}
	if closed.Load() != 7 {
		t.Errorf("MCP sessions closed: got %d, want 7", closed.Load())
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
