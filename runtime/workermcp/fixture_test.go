package workermcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/runtime"
)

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
