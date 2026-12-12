package session

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/whippet/corgi/internal/connector/a2a"
	"github.com/whippet/corgi/internal/connector/mcp"
	"github.com/whippet/corgi/internal/registry"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestConnectorProtocols(t *testing.T) {
	const base = "https://agent.invalid"
	targets := Targets{
		"card":  {Kind: "card", URL: base + "/card"},
		"http":  {Kind: "rest", URL: base + "/http/team"},
		"rpc":   {Kind: "rpc", URL: base + "/rpc"},
		"push":  {Kind: "push", URL: base + "/events"},
		"tools": {Kind: "mcp", URL: base + "/mcp", Tools: []string{"echo"}},
	}
	if !targets.Valid() {
		t.Fatal("invalid fixture")
	}
	for _, v := range []struct{ method, path, body string }{
		{"GET", "/http/team/tasks/..", ""}, {"GET", "/http/team/tasks/a%2Fb", ""}, {"GET", "/http/team/tasks?token=x", ""},
		{"POST", "/rpc", `{"jsonrpc":"2.0","method":"DeleteTask"}`}, {"POST", "/mcp", `{"jsonrpc":"2.0","method":"tools/call","params":{"name":"other"}}`},
		{"POST", "/events/other", "{}"}, {"GET", "/card/other", ""},
	} {
		req, _ := http.NewRequest(v.method, base+v.path, strings.NewReader(v.body))
		if _, err := targets.Prepare(req); err == nil {
			t.Fatal("unexpected operation", v)
		}
	}
	server := sdk.NewServer(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	type input struct {
		Text string `json:"text"`
	}
	sdk.AddTool(server, &sdk.Tool{Name: "echo"}, func(_ context.Context, _ *sdk.CallToolRequest, in input) (*sdk.CallToolResult, input, error) {
		return nil, in, nil
	})
	mcpHandler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, &sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	upstream := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Body != nil {
			defer r.Body.Close()
		}
		if r.Header.Get("Authorization") != "Bearer local" || r.Header.Get("Cookie") != "" {
			t.Error("credential isolation")
		}
		w := httptest.NewRecorder()
		const task = `{"id":"job","contextId":"chat","status":{"state":"TASK_STATE_WORKING"}}`
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/card":
			io.WriteString(w, `{"name":"Test","description":"Test","version":"1","capabilities":{},"skills":[],"defaultInputModes":["application/json"],"defaultOutputModes":["application/json"],"supportedInterfaces":[{"url":"https://agent.invalid/http","protocolBinding":"HTTP+JSON","protocolVersion":"1.0","tenant":"team"}]}`)
		case "/http/team/message:send":
			io.WriteString(w, `{"task":`+task+"}")
		case "/http/team/tasks/job", "/http/team/tasks/job:cancel":
			io.WriteString(w, task)
		case "/rpc":
			var msg struct{ ID string }
			_ = json.NewDecoder(r.Body).Decode(&msg)
			io.WriteString(w, `{"jsonrpc":"2.0","id":"`+msg.ID+`","result":`+task+"}")
		case "/events":
			w.WriteHeader(204)
		case "/mcp":
			mcpHandler.ServeHTTP(w, r)
		default:
			t.Error(r.URL.Path)
		}
		return w.Result(), nil
	})}
	client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		c, err := targets.Prepare(r)
		if err != nil {
			return nil, err
		}
		if c.Header.Get("Authorization") != "" || c.Header.Get("Cookie") != "" {
			t.Error("consumer credential on wire")
		}
		c.Deadline = time.Now().Add(time.Minute)
		return targets[c.Target].execute(r.Context(), upstream, "local", c).Response(r)
	})}
	ctx := t.Context()
	remote := registry.Remote{CardURL: base + "/card", AllowedEndpoints: []string{base + "/http"}, Timeout: time.Second}
	d, err := remote.Discover(ctx, client, nil)
	if err != nil {
		t.Fatal(err)
	}
	route := d.Candidate.Interfaces[0]
	req := a2a.Request{Operation: "send", MessageID: "m", Input: json.RawMessage(`{"a":1}`)}
	for _, op := range []string{"send", "reconcile", "cancel", "rpc"} {
		req.Operation = op
		if op == "rpc" {
			route.Binding = "JSONRPC"
			route.URL = base + "/rpc"
			req.Operation = "cancel"
		}
		if _, err = a2a.Exchange(ctx, route, client, req); err != nil {
			t.Fatal(op, err)
		}
		req.TaskID = "job"
	}
	push, _ := http.NewRequest("POST", base+"/events", strings.NewReader(`{"statusUpdate":{"taskId":"job"}}`))
	push.Header.Set("Cookie", "private")
	resp, err := client.Do(push)
	if err != nil || resp.StatusCode != 204 {
		t.Fatal(err)
	}
	resp.Body.Close()
	cfg := mcp.Config{WorkspaceID: "w", ProjectID: "p", Endpoint: base + "/mcp", Token: "downstream", HTTPClient: client, Tools: map[string]mcp.Binding{"echo": {Name: "echo"}}}
	review, defs, err := mcp.Discover(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	review.Close()
	cfg.Tools["echo"] = mcp.Binding{Name: "echo", SHA256: defs["echo"].SHA256}
	s, _, err := mcp.Discover(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	g := mcp.Grant{ID: "g", WorkspaceID: "w", ProjectID: "p", TaskID: "task", AttemptID: "a", UserID: "user", ToolID: "echo", ExpiresAt: time.Now().Add(time.Minute)}
	if _, err = s.Call(ctx, g, json.RawMessage(`{"text":"hi"}`), func(context.Context, mcp.Grant, json.RawMessage, string) (mcp.Grant, error) { return g, nil }); err != nil {
		t.Fatal(err)
	}
}
