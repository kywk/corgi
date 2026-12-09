package runtime

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestMCPCallFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name      string
		workspace string
		status    int
		body      string
		wantCalls int
		wantError string
	}{
		{name: "bad-receipt", workspace: "ops", wantError: "consumed grant does not match"},
		{name: "redirect", status: 307, wantCalls: 1, wantError: "HTTP 307"},
		{name: "lost-response", wantCalls: 1, wantError: "MCP HTTP request failed"},
		{name: "wrong-response-id", status: 200, body: `{"jsonrpc":"2.0","id":9,"result":{"content":[]}}`, wantCalls: 1, wantError: "does not match its request"},
		{name: "rpc-error", status: 200, body: `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"Invalid params"}}`, wantCalls: 1, wantError: "MCP JSON-RPC error -32602"},
		{name: "tool-error", status: 200, body: `{"jsonrpc":"2.0","id":1,"result":{"content":[],"isError":true}}`, wantCalls: 1, wantError: "MCP tool reported an error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			grant := ToolGrant{ID: "grant-1", ProjectID: "notes", WorkspaceID: "qa", UserID: "reader", TaskID: "task-1",
				AttemptID: "attempt-1", ToolID: "notes.read", ExpiresAt: time.Now().Add(time.Minute)}
			consumes := 0
			node := testNode(t, func(req *http.Request) (*http.Response, error) {
				consumes++
				if req.URL.Path != "/v1/tool-grants/grant-1/consume" || req.Header.Get("Authorization") != "Bearer project-key" ||
					req.Header.Get("X-Gateway-User-ID") != "reader" {
					t.Error("MCP consumed grant outside its configured Gateway identity")
				}
				consumed := grant
				if tc.workspace != "" {
					consumed.WorkspaceID = tc.workspace
				}
				return respond(http.StatusOK, consumed)
			})
			calls := 0
			server := &mcpServer{
				endpoint: "https://mcp.test/tools", token: "mcp-key", project: ProjectKey{WorkspaceID: "qa", ProjectID: "notes"}, projectKey: "project-key", gateway: node,
				tools: map[string]MCPToolBinding{"notes.read": {Name: "read_note"}},
				client: noRedirectClient(&http.Client{Transport: testTransport(func(req *http.Request) (*http.Response, error) {
					calls++
					if req.URL.String() != "https://mcp.test/tools" || req.Header.Get("Authorization") != "Bearer mcp-key" || req.GetBody != nil || consumes != 1 {
						t.Error("MCP invocation did not use its configured endpoint, credentials, and consumed grant")
					}
					if tc.status == 0 {
						return nil, io.ErrUnexpectedEOF
					}
					return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body)), Header: http.Header{
						"Content-Type": {"application/json"}, "Location": {"https://elsewhere.test/mcp"},
					}}, nil
				})}),
			}
			session := mcpSession{server: server}
			result, err := session.execute(context.Background(), grant, json.RawMessage(`{"note_id":"welcome"}`))
			if err == nil || !strings.Contains(err.Error(), tc.wantError) || result != nil || calls != tc.wantCalls || consumes != 1 {
				t.Fatalf("unexpected failed call, result %s, error %v, consumes %d, calls %d", result, err, consumes, calls)
			}
		})
	}
}

func TestMCPParameterHeaders(t *testing.T) {
	for _, schema := range []string{
		`{"type":"object","properties":{"field":{"type":"number","x-mcp-header":"Field"}}}`,
		`{"type":"object","properties":{"field":{"type":"string","x-mcp-header":"Bad Name"}}}`,
		`{"type":"object","properties":{"field":{"type":"string","x-mcp-header":"Field"},"other":{"type":"boolean","x-mcp-header":"field"}}}`,
		`{"type":"object","allOf":[{"properties":{"field":{"type":"string","x-mcp-header":"Field"}}}]}`,
		`{"type":"object","properties":{"array":{"items":{"type":"string","x-mcp-header":"Field"}}}}`,
	} {
		if _, err := parseMCPHeaderBindings(json.RawMessage(schema)); err == nil {
			t.Errorf("accepted invalid annotated schema %s", schema)
		}
	}
	bindings, err := parseMCPHeaderBindings(json.RawMessage(`{"type":"object","properties":{"count":{"type":"integer","x-mcp-header":"Count"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, number := range []json.Number{"9007199254740992", "1.000000000000000001"} {
		if _, err := bindings.argumentHeaders(map[string]any{"count": number}); err == nil {
			t.Errorf("reflected invalid header integer %s", number)
		}
	}
	if encoded := encodeMCPHeader("=?base64?test?="); encoded != "=?base64?PT9iYXNlNjQ/dGVzdD89?=" {
		t.Errorf("sentinel must be encoded again, got %q", encoded)
	}
}
