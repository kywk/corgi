package integration

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// A publication, a valid Agent Card, and invoke on every target must still
// leave this client with no execution rights until a binding is enabled.
func TestBindingRequiredAcrossProtocols(t *testing.T) {
	cfg := governanceTestConfig(t)
	h := openHarness(t, cfg, "")
	h.createWorkspace(t, workspace)
	p := h.createProject(t, workspace, "binding-required", "default", []string{modelID}, nil)
	const agent = "billing"
	h.configureGatewayModel(t, workspace)
	h.createAgent(t, agent, "gateway", gatewayProviderID, modelID, nil, fixedPrice(priceMinor))
	h.assignAgent(t, p, agent)
	h.publish(t, p, agent)
	raw := h.admin.want(t, 201, "POST", workspaceKeys(workspace), h.admin.keyBody(t, "unassigned", p))
	client := h.serviceKey(readJSON[consumerEventKey](t, raw).Token)
	client.want(t, 200, "GET", p.cardPath(agent), nil)
	root := "/v1/projects/" + p.id
	for _, op := range []string{"messages:send", "messages:stream"} {
		msg := object{"name": agent, "messageId": "missing-pin", "input": object{"note_id": "welcome"}}
		client.want(t, 400, "POST", root+"/"+op, msg)
		msg["bindingId"] = "bind_foreign"
		msg["bindingRevision"] = 1
		client.want(t, 404, "POST", root+"/"+op, msg)
	}
	client.want(t, 403, "POST", p.httpPath(agent)+"/message:send", noteMessage("unassigned-http"))
	rpc := readJSON[struct {
		Error  *struct{ Code int }
		Result any
	}](t, client.want(t, 200, "POST", p.agentPath(agent)+"/a2a", object{"jsonrpc": "2.0", "id": 1, "method": "SendMessage", "params": noteMessage("unassigned-rpc")}))
	if rpc.Error == nil || rpc.Result != nil {
		t.Error("A2A did not reject unassigned client")
	}
	const version = "2026-07-28"
	meta := object{sdk.MetaKeyProtocolVersion: version, sdk.MetaKeyClientInfo: object{"name": "fixture", "version": "1"}, sdk.MetaKeyClientCapabilities: object{"extensions": object{"io.modelcontextprotocol/tasks": object{}}}}
	body, err := json.Marshal(object{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": object{"_meta": meta, "name": agent, "arguments": object{"note_id": "welcome"}}})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), "POST", client.base+root+"/mcp", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+client.token)
	req.Header.Set("Mcp-Protocol-Version", version)
	req.Header.Set("Mcp-Method", "tools/call")
	req.Header.Set("Mcp-Name", agent)
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var tool struct {
		Error  struct{ Code int }
		Result any
	}
	if err = json.NewDecoder(resp.Body).Decode(&tool); err != nil || tool.Error.Code != -32602 || tool.Result != nil {
		t.Errorf("MCP unassigned call: %d %+v %v", resp.StatusCode, tool, err)
	}
	db, err := sql.Open("postgres", cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err = db.QueryRow("SELECT count(*) FROM gateway_tasks WHERE workspace_id=$1 AND project_id=$2", workspace, p.id).Scan(&count); err != nil || count != 0 {
		t.Fatalf("tasks created without a binding: %d (%v)", count, err)
	}
}
