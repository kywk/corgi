package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/whippet/corgi/internal/artifact"
	"github.com/whippet/corgi/internal/dataplane/a2a"
	"github.com/whippet/corgi/internal/protocol"
)

type service struct {
	protocol.Service
	revoked bool
	sent    []protocol.Message
	task    protocol.Task
}

func (s *service) Discover(context.Context, string) ([]protocol.Publication, error) {
	if s.revoked {
		return nil, nil
	}
	agent := protocol.Publication{Alias: "one", ToolName: "agent", Input: json.RawMessage(`{"type":"object","required":["text"],"properties":{"text":{"type":"string"}}}`), Output: json.RawMessage(`{"type":"object","required":["summary"]}`)}
	group := agent
	group.Alias, group.ToolName, group.InputRequired = "team", "group", true
	return []protocol.Publication{agent, group}, nil
}
func (s *service) Send(_ context.Context, m protocol.Message) (protocol.Task, error) {
	s.sent = append(s.sent, m)
	s.task = protocol.Task{ID: "job", Alias: m.Alias, ContextID: "ctx", Version: 1, UpdatedAt: time.Unix(123, 0), Status: "queued"}
	return s.task, nil
}
func (s *service) Get(_ context.Context, alias, id string, results bool) (protocol.Task, error) {
	if s.revoked {
		return protocol.Task{}, protocol.ErrDenied
	}
	if id != s.task.ID {
		return protocol.Task{}, protocol.ErrMissing
	}
	t := s.task
	if results && t.Status == "succeeded" {
		t.Artifacts = []artifact.Result{{Parts: []artifact.Output{{Info: artifact.Info{Kind: "data"}, Body: []byte(`{"summary":"ok"}`)}}}}
	}
	return t, nil
}
func (s *service) Watch(ctx context.Context, alias, id string, emit func(protocol.Task) error) error {
	if err := emit(s.task); err != nil {
		return err
	}
	s.task.Status = "succeeded"
	task, err := s.Get(ctx, alias, id, true)
	if err != nil {
		return err
	}
	return emit(task)
}
func (s *service) Cancel(ctx context.Context, alias, id string) (protocol.Task, error) {
	if _, err := s.Get(ctx, alias, id, false); err != nil {
		return protocol.Task{}, err
	}
	s.task.Status = "cancelled"
	return s.task, nil
}

type params = map[string]any
type reply struct {
	Error  *jsonrpc.Error
	Result struct {
		Capabilities               sdk.ServerCapabilities
		Tools                      []sdk.Tool
		ResultType, TaskID, Status string
		StructuredContent          params
		IsError                    bool
		InputRequests              sdk.InputRequestMap
		Result                     *sdk.CallToolResult
	}
	progress []string
}

// Inspect the wire because SDK 1.9.1's ClientSession.CallTool only decodes CallToolResult.
func request(t *testing.T, h http.Handler, tasks bool, method string, p params) reply {
	t.Helper()
	caps := params{}
	if tasks {
		caps["extensions"] = params{"io.modelcontextprotocol/tasks": params{}}
	}
	meta := params{sdk.MetaKeyProtocolVersion: version, sdk.MetaKeyClientCapabilities: caps, sdk.MetaKeyClientInfo: params{"name": "test", "version": "1"}}
	if method == "tools/call" {
		meta["progressToken"] = "p"
	}
	p["_meta"] = meta
	body, err := json.Marshal(params{"jsonrpc": "2.0", "id": 1, "method": method, "params": p})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "https://example.com/v1/projects/p/mcp", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Header.Set("Mcp-Protocol-Version", version)
	r.Header.Set("Mcp-Method", method)
	if name, ok := p["name"].(string); ok {
		r.Header.Set("Mcp-Name", name)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	var out reply
	if rec.Header().Get("Content-Type") == "application/json" {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	for line := range bytes.Lines(rec.Body.Bytes()) {
		data, ok := bytes.CutPrefix(line, []byte("data:"))
		if !ok || len(bytes.TrimSpace(data)) == 0 {
			continue
		}
		var msg struct {
			Method string
			ID     int
			Params sdk.ProgressNotificationParams
		}
		if err := json.Unmarshal(data, &msg); err != nil {
			t.Fatal(err)
		}
		if msg.Method == "notifications/progress" && msg.Params.ProgressToken == "p" {
			out.progress = append(out.progress, msg.Params.Message)
		}
		if msg.ID == 1 {
			if err := json.Unmarshal(data, &out); err != nil {
				t.Fatal(err)
			}
			return out
		}
	}
	t.Fatalf("%s HTTP %d %s", method, rec.Code, rec.Body)
	return out
}

func TestProjectTools(t *testing.T) {
	s := new(service)
	h := bound(s)
	list := request(t, h, false, "tools/list", params{}).Result.Tools
	if len(list) != 1 || list[0].Name != "agent" || list[0].InputSchema == nil || list[0].OutputSchema == nil {
		t.Fatalf("catalog %+v", list)
	}
	p := params{"name": list[0].Name, "arguments": params{"text": "hello"}}
	got := request(t, h, false, "tools/call", p)
	if got.Result.ResultType != "complete" || got.Result.StructuredContent["summary"] != "ok" || got.Result.TaskID != "" || len(got.progress) != 2 || len(s.sent) != 1 || s.sent[0].Alias != "one" {
		t.Fatalf("sync %+v %v", got, got.Error)
	}
	bad := request(t, h, false, "tools/call", params{"name": "agent"})
	if !bad.Result.IsError || len(s.sent) != 1 {
		t.Fatalf("bad input %+v", bad)
	}
	s.revoked = true
	if denied := request(t, h, false, "tools/call", p); denied.Error == nil || len(s.sent) != 1 {
		t.Fatalf("revoked %+v", denied)
	}
}

func TestProjectTasks(t *testing.T) {
	s := new(service)
	h := bound(s)
	discovery := request(t, h, true, "server/discover", params{})
	if discovery.Result.Capabilities.Extensions[tasksExtension] == nil {
		t.Fatalf("discover %+v %v", discovery, discovery.Error)
	}
	if len(request(t, h, true, "tools/list", params{}).Result.Tools) != 2 {
		t.Fatal("missing group")
	}
	call := params{"name": "group", "arguments": params{"text": "hello"}}
	created := request(t, h, true, "tools/call", call)
	if created.Result.ResultType != "task" || created.Result.TaskID != "job" || created.Result.Status != "working" || len(created.progress) != 1 || len(s.sent) != 1 || s.sent[0].Alias != "team" {
		t.Fatalf("create %+v %v", created, created.Error)
	}
	p := params{"taskId": created.Result.TaskID}
	if got := request(t, h, false, "tasks/get", p); got.Error == nil || got.Error.Code != -32021 {
		t.Fatalf("missing negotiation %+v", got)
	}
	s.task.Status, s.task.Version = "waiting_input", 2
	wait := request(t, h, true, "tasks/get", p)
	if wait.Result.Status != "input_required" || wait.Result.InputRequests["2"] == nil {
		t.Fatalf("wait %+v %v", wait, wait.Error)
	}
	update := params{"taskId": "job", "inputResponses": params{"2": params{"action": "accept", "content": params{"text": "answer"}}}}
	ack := request(t, h, true, "tasks/update", update)
	if ack.Result.ResultType != "complete" || len(s.sent) != 2 || s.sent[1].TaskID != "job" || s.sent[1].ContextID != "ctx" || string(s.sent[1].Input) != `{"text":"answer"}` {
		t.Fatalf("update %+v %v", ack, ack.Error)
	}
	s.task.Status = "succeeded"
	done := request(t, h, true, "tasks/get", p)
	if done.Result.Status != "completed" || done.Result.Result == nil {
		t.Fatalf("get %+v", done)
	}
	if data, ok := done.Result.Result.StructuredContent.(params); !ok || data["summary"] != "ok" {
		t.Fatalf("get %+v", done)
	}
	// A new authorization turn must not accept a replay or collect credentials.
	s.task.Status, s.task.Version = "waiting_auth", 3
	if request(t, h, true, "tasks/update", update).Result.ResultType != "complete" || len(s.sent) != 2 {
		t.Fatal("stale input replayed")
	}
	update["inputResponses"] = params{"3": params{"action": "accept", "content": params{"text": "unexpected"}}}
	if request(t, h, true, "tasks/update", update).Error == nil || len(s.sent) != 2 {
		t.Fatal("unexpected authorization data accepted")
	}
	if request(t, h, true, "tasks/cancel", p).Result.ResultType != "complete" || request(t, h, true, "tasks/get", p).Result.Status != "cancelled" {
		t.Fatal("cancel")
	}
	s.revoked = true
	if request(t, h, true, "tasks/get", p).Error == nil {
		t.Fatal("revoked task accessible")
	}
}

func (s *service) Resolve(ctx context.Context, q protocol.Target) (protocol.Publication, error) {
	pubs, err := s.Discover(ctx, q.Alias)
	if err != nil {
		return protocol.Publication{}, err
	}
	for _, p := range pubs {
		if q.Alias != "" && p.Alias == q.Alias || q.Tool != "" && p.ToolName == q.Tool {
			return p, nil
		}
	}
	return protocol.Publication{}, protocol.ErrMissing
}

const version = "2026-07-28"
const tasksExtension = "io.modelcontextprotocol/tasks"

func bound(s *service) http.Handler {
	return Handler(func(*http.Request, string) (a2a.Session, error) { return a2a.Session{ProjectID: "p", Service: s}, nil })
}
func TestCrossProject(t *testing.T) {
	s := new(service)
	for _, method := range []string{"tools/list", "tools/call", "tasks/get", "tasks/update", "tasks/cancel"} {
		r := httptest.NewRequest("POST", "/v1/projects/other/mcp", bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":{"name":"agent"}}`))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		bound(s).ServeHTTP(w, r)
		if w.Code != 403 || len(s.sent) != 0 {
			t.Fatal(method, w.Code)
		}
	}
}
