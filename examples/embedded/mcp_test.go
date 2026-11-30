package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/runtime"
)

func TestNotesMCPStateless(t *testing.T) {
	grant := runtime.ToolGrant{
		ID: "grant-example", TaskID: "task-example", AttemptID: "attempt-example",
		ProjectID: projectID, WorkspaceID: workspaceID, UserID: ownerID, ToolID: toolID,
		ExpiresAt: time.Now().Add(time.Minute),
	}
	for _, tc := range []struct {
		method, name, response string
		status                 int
	}{
		{"server/discover", "", `"supportedVersions":["2026-07-28"]`, http.StatusOK},
		{"tools/list", "", `"inputSchema"`, http.StatusOK},
		{"tools/call", noteName, `"structuredContent":{"text":"The notes stay in the host's local collection."}`, http.StatusOK},
		{"tools/call", "mismatched", `"code":-32020`, http.StatusBadRequest},
	} {
		t.Run(tc.method+tc.name, func(t *testing.T) {
			meta := map[string]any{
				"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
				"io.modelcontextprotocol/clientCapabilities": struct{}{},
			}
			params := map[string]any{"_meta": meta}
			if tc.method == "tools/call" {
				meta[runtime.MCPGrantMetaKey] = grant
				params["name"] = noteName
				params["arguments"] = map[string]string{"note_id": "welcome"}
			}
			body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": tc.method, "params": params})
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Mcp-Method", tc.method)
			req.Header.Set("Mcp-Name", tc.name)
			req.Header.Set("MCP-Protocol-Version", "2026-07-28")
			response := httptest.NewRecorder()
			serveNotesMCP(response, req)
			if response.Code != tc.status || response.Header().Get("Mcp-Session-Id") != "" || !strings.Contains(response.Body.String(), tc.response) {
				t.Fatalf("unexpected MCP response: HTTP %d, %s", response.Code, response.Body)
			}
		})
	}
}
