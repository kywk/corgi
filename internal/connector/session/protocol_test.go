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

func TestConnectorHealth(t *testing.T) {
	const base = "https://agent.invalid"
	targets := Targets{
		"http":  {Kind: "rest", URL: base + "/api/"},
		"rpc":   {Kind: "rpc", URL: base + "/rpc"},
		"card":  {Kind: "card", URL: base + "/card"},
		"push":  {Kind: "push", URL: base + "/push"},
		"tools": {Kind: "mcp", URL: base + "/tools", Tools: []string{"echo"}},
	}
	nonce := strings.Repeat("A", 43)
	head := func(path string) *http.Request {
		r, err := http.NewRequest(http.MethodHead, base+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set(healthNonce, nonce)
		return r
	}
	reject := func(r *http.Request) {
		t.Helper()
		if _, err := targets.Prepare(r); err != ErrDenied {
			t.Fatal("accepted", r.URL.Path)
		}
	}
	for _, path := range []string{"/api", "/api/tasks", "/rpc/", "/rpc?x=y", "/rpc?", "/rpc#fragment", "/card", "/push", "/tools"} {
		reject(head(path))
	}
	r := head("/rpc")
	r.Header.Del(healthNonce)
	reject(r)
	r.Header.Set(healthNonce, "invalid")
	reject(r)
	r.Header.Set(healthNonce, nonce)
	r.Header.Add(healthNonce, nonce)
	reject(r)
	r = head("/rpc")
	r.Body = io.NopCloser(strings.NewReader("private"))
	reject(r)

	r = head("/rpc")
	r.Header.Set("Authorization", "Bearer consumer")
	r.Header.Set("Cookie", "private")
	r.Header.Set("Mcp-Session-Id", "private")
	c, err := targets.Prepare(r)
	if err != nil || len(c.Header) != 1 || c.Target != "rpc" {
		t.Fatal("health frame", err)
	}
	c.Deadline = time.Now().Add(time.Second)
	endpoint := targets[c.Target]
	for _, mutate := range []func(*Call){
		func(x *Call) { x.Body = []byte("private") },
		func(x *Call) { x.Query = "pageSize=1" },
		func(x *Call) { x.Suffix = "/tasks" },
		func(x *Call) { x.Header = nil },
	} {
		bad := c
		mutate(&bad)
		if endpoint.allows(bad) || targets["http"].allows(bad) {
			t.Fatal("accepted forged health call")
		}
	}
	client := &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != endpoint.URL || req.Method != "HEAD" || req.Body != nil ||
			len(req.Header) != 2 || req.Header.Get(healthNonce) != nonce || req.Header.Get("Cache-Control") != "no-store" {
			t.Error("unexpected upstream request")
		}
		w := httptest.NewRecorder()
		w.Header().Set(healthNonce, nonce)
		w.Header().Set("Corgi-Health", "ready")
		w.Header().Set("Corgi-Health-Ttl", "10")
		w.Header().Set("Mcp-Session-Id", "private")
		w.Header().Set("Set-Cookie", "private")
		io.WriteString(w, "private")
		return w.Result(), nil
	})}
	result := endpoint.execute(t.Context(), client, "", c)
	if len(result.Header) != 3 || len(result.Body) != 0 {
		t.Fatal("unexpected result frame")
	}
	result.Header.Set("Content-Type", "private")
	result.Header.Add("Corgi-Health", "offline")
	resp, err := result.Response(r)
	if err != nil || len(resp.Header) != 2 || resp.Header.Get("Corgi-Health") != "" || resp.Body != http.NoBody {
		t.Fatal("ambiguous or private response")
	}
	r.Method = "GET"
	r.URL.Path = "/card"
	card, err := targets.Prepare(r)
	if err != nil || card.Header.Get(healthNonce) != "" {
		t.Fatal("nonce on discovery")
	}
	resp, err = result.Response(r)
	if err != nil || resp.Header.Get(healthNonce) != "" {
		t.Fatal("health headers on discovery")
	}
	resp.Body.Close()
}
