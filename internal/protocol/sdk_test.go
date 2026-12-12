package protocol_test

import (
	"context"
	"iter"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2aclient"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
)

// Keep both SDK codecs and HTTP routing in the test without binding a socket.
type loopback struct{ http.Handler }

func (l loopback) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		defer req.Body.Close()
	}
	rec := httptest.NewRecorder()
	l.ServeHTTP(rec, req.Clone(req.Context()))
	return rec.Result(), nil
}

func TestA2A(t *testing.T) {
	handler := a2asrv.NewHandler(a2asrv.AgentExecutorFunc(func(_ context.Context, req *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
		return func(yield func(a2a.Event, error) bool) {
			yield(a2a.NewMessage(a2a.MessageRoleAgent, a2a.NewTextPart("收到："+req.Message.Parts[0].Text())), nil)
		}
	}))
	const base = "/agents/notes/http"
	mux := http.NewServeMux()
	mux.Handle(base+"/", http.StripPrefix(base, a2asrv.NewRESTHandler(handler)))
	mux.Handle("/agents/notes/a2a", a2asrv.NewJSONRPCHandler(handler))
	httpClient := &http.Client{Transport: loopback{mux}}

	for _, endpoint := range []*a2a.AgentInterface{
		a2a.NewAgentInterface("https://example.com"+base, a2a.TransportProtocolHTTPJSON),
		a2a.NewAgentInterface("https://example.com/agents/notes/a2a", a2a.TransportProtocolJSONRPC),
	} {
		t.Run(string(endpoint.ProtocolBinding), func(t *testing.T) {
			if endpoint.ProtocolVersion != "1.0" {
				t.Fatalf("A2A version = %s", endpoint.ProtocolVersion)
			}
			client, err := a2aclient.NewFromEndpoints(t.Context(), []*a2a.AgentInterface{endpoint},
				a2aclient.WithRESTTransport(httpClient), a2aclient.WithJSONRPCTransport(httpClient))
			if err != nil {
				t.Fatal(err)
			}
			defer client.Destroy()
			result, err := client.SendMessage(t.Context(), &a2a.SendMessageRequest{
				Message: a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart("測試")),
			})
			if err != nil {
				t.Fatal(err)
			}
			msg, ok := result.(*a2a.Message)
			if !ok || msg.Role != a2a.MessageRoleAgent || len(msg.Parts) != 1 || msg.Parts[0].Text() != "收到：測試" {
				t.Fatalf("SendMessage = %+v", result)
			}
		})
	}
}
