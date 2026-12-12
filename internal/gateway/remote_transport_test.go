package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2aclient"
)

type a2aRoundTrip func(*http.Request) (*http.Response, error)

func (f a2aRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body != nil {
		defer r.Body.Close()
	}
	return f(r)
}

func upstreamJSON(body string) *http.Response {
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func upstreamRequest(f a2aRoundTrip) RemoteRequest {
	return RemoteRequest{Client: &http.Client{Transport: f}, Endpoint: "https://agent.invalid/api", ProtocolVersion: "1.0", Tenant: "team", Binding: "HTTP+JSON", DispatchID: "dispatch", MessageID: "dispatch-1", Operation: "send", Input: []byte(`{"text":"hello"}`)}
}

func TestA2ATransportLostReceipt(t *testing.T) {
	var calls []string
	const task = `{"id":"job","contextId":"chat","status":{"state":"TASK_STATE_WORKING"}}`
	r := upstreamRequest(func(req *http.Request) (*http.Response, error) {
		calls = append(calls, req.Method+" "+req.URL.Path)
		if req.Header.Get("Authorization") != "" || req.URL.Query().Has("token") {
			t.Fatal("inherited downstream credentials")
		}
		switch req.URL.Path {
		case "/api/team/message:send":
			var body struct {
				Message struct {
					MessageID string
					Parts     []struct{ Data map[string]string }
				}
			}
			if json.NewDecoder(req.Body).Decode(&body) != nil || body.Message.MessageID != "dispatch-1" || len(body.Message.Parts) != 1 || body.Message.Parts[0].Data["text"] != "hello" {
				t.Fatal("invalid message")
			}
			return nil, io.ErrUnexpectedEOF
		case "/api/team/tasks":
			if len(calls) == 2 {
				return upstreamJSON(`{"tasks":[]}`), nil
			}
			return upstreamJSON(`{"tasks":[{"id":"job","contextId":"chat","history":[{"role":"ROLE_USER","messageId":"dispatch-1"}]}]}`), nil
		case "/api/team/tasks/job":
			return upstreamJSON(task), nil
		}
		t.Fatal(req.URL.Path)
		return nil, nil
	})
	ctx := a2aclient.AttachServiceParams(t.Context(), a2aclient.ServiceParams{"Authorization": {"Bearer secret"}})
	ctx = a2aclient.AttachHTTPQueryParams(ctx, map[string][]string{"token": {"secret"}})
	for _, op := range []string{"send", "reconcile", "reconcile"} {
		r.Operation = op
		report, err := (a2aTransport{}).Exchange(ctx, r)
		if len(calls) < 3 {
			if report.Delivery != "unknown" || report.Status != "" {
				t.Fatal(report)
			}
		} else if err != nil || report.Status != "running" || report.RemoteTaskID != "job" || report.RemoteContextID != "chat" || report.Usage != nil {
			t.Fatal(report, err)
		}
	}
	if strings.Join(calls, ",") != "POST /api/team/message:send,GET /api/team/tasks,GET /api/team/tasks,GET /api/team/tasks/job" {
		t.Fatal(calls)
	}
}

func TestA2ATransportContinuation(t *testing.T) {
	var seq int
	steps := []struct{ op, method, state, status string }{
		{"send", "SendMessage", "INPUT_REQUIRED", "waiting_input"},
		{"input", "SendMessage", "AUTH_REQUIRED", "waiting_auth"},
		{"auth", "SendMessage", "WORKING", "running"},
		{"cancel", "CancelTask", "WORKING", "running"},
		{"reconcile", "GetTask", "CANCELED", "cancelled"},
	}
	r := upstreamRequest(func(req *http.Request) (*http.Response, error) {
		var rpc struct {
			ID, Method string
			Params     struct {
				Tenant, ID string
				Message    *struct{ TaskID, ContextID, MessageID string }
			}
		}
		if json.NewDecoder(req.Body).Decode(&rpc) != nil || rpc.Method != steps[seq].method || rpc.Params.Tenant != "team" {
			t.Fatal(rpc)
		}
		if rpc.Method == "SendMessage" {
			m := rpc.Params.Message
			if m == nil || m.MessageID != fmt.Sprintf("dispatch-%d", seq+1) || seq > 0 && (m.TaskID != "job" || m.ContextID != "chat") {
				t.Fatal(m)
			}
		} else if rpc.Params.ID != "job" || rpc.Params.Message != nil {
			t.Fatal(rpc.Params)
		}
		result := fmt.Sprintf(`{"id":"job","contextId":"chat","status":{"state":"TASK_STATE_%s"}}`, steps[seq].state)
		if rpc.Method == "SendMessage" {
			result = `{"task":` + result + "}"
		}
		return upstreamJSON(fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"result":%s}`, rpc.ID, result)), nil
	})
	r.Binding = "JSONRPC"
	for i, step := range steps {
		seq = i
		r.Operation = step.op
		r.MessageID = fmt.Sprintf("dispatch-%d", i+1)
		got, err := (a2aTransport{}).Exchange(t.Context(), r)
		if err != nil || got.Status != step.status || got.Delivery != "delivered" {
			t.Fatal(step, got, err)
		}
		r.RemoteTaskID, r.RemoteContextID = got.RemoteTaskID, got.RemoteContextID
	}
}

func TestA2ATransportOutput(t *testing.T) {
	const parts = `[{"text":"ok"},{"data":{"count":2}},{"raw":"AAEC","mediaType":"image/png"}]`
	for _, body := range []string{
		`{"message":{"messageId":"reply","role":"ROLE_AGENT","parts":` + parts + `}}`,
		`{"task":{"id":"job","contextId":"chat","status":{"state":"TASK_STATE_COMPLETED"},"artifacts":[{"artifactId":"a","parts":` + parts + `}]}}`,
	} {
		r := upstreamRequest(func(*http.Request) (*http.Response, error) { return upstreamJSON(body), nil })
		got, err := (a2aTransport{}).Exchange(t.Context(), r)
		if err != nil || got.Status != "succeeded" || len(got.Parts) != 3 || string(got.Parts[0].Body) != "ok" || string(got.Parts[1].Body) != `{"count":2}` || got.Parts[2].Kind != "file" || got.Parts[2].MediaType != "image/png" || string(got.Parts[2].Body) != "\x00\x01\x02" {
			t.Fatal(got, err)
		}
	}
	calls := 0
	r := upstreamRequest(func(*http.Request) (*http.Response, error) {
		calls++
		return upstreamJSON(`{"message":{"messageId":"reply","role":"ROLE_AGENT","parts":[{"text":"partial"},{"url":"https://other.invalid/private"}]}}`), nil
	})
	got, _ := (a2aTransport{}).Exchange(t.Context(), r)
	if calls != 1 || got.Status != "failed" || !got.Partial || len(got.Parts) != 0 {
		t.Fatal(calls, got)
	}
}

func TestA2ATransportUnrelatedRejection(t *testing.T) {
	r := upstreamRequest(func(*http.Request) (*http.Response, error) {
		return upstreamJSON(`{"jsonrpc":"2.0","id":"other","result":{"task":{"id":"job","contextId":"chat","status":{"state":"TASK_STATE_REJECTED"}}}}`), nil
	})
	r.Binding = "JSONRPC"
	got, _ := (a2aTransport{}).Exchange(t.Context(), r)
	if got.Delivery != "unknown" || got.Status != "" {
		t.Fatal(got)
	}
}
