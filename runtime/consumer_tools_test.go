package runtime

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestConsumerToolWorker(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/nodes/worker/claim":
			w.Write([]byte(`{"assignment":{"attemptId":"attempt","version":1,"consumer_tools":[{"name":"lookup","execution":"consumer"}]}}`))
		case "/v1/nodes/worker/attempts/attempt/finish":
			var body struct {
				Status string
				Output struct {
					Call ConsumerToolCall `json:"toolCall"`
				}
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || body.Status != "input-required" || body.Output.Call.Name != "lookup" || body.Output.Call.ToolCallID != "call" || body.Output.Call.Arguments["id"] != "item" {
				t.Error("missing tool call")
			}
			w.Write([]byte("{}"))
		default:
			t.Error(r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	client, err := NewNodeClient(server.URL, "worker", "fixture", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	a, err := client.claim(t.Context(), "request")
	if err != nil || a == nil {
		t.Fatal(err)
	}
	call := &ConsumerToolCall{ToolCallID: "call", Name: "lookup", Arguments: map[string]any{"id": "item"}}
	out := Outcome{Status: WaitingInput, ToolCall: call}
	if !a.validOutcome(out) || (Assignment{}).validOutcome(out) || a.validOutcome(Outcome{Status: Failed, ToolCall: call}) {
		t.Fatal("wrong tool boundary")
	}
	if err := client.finish(t.Context(), a.Lease, out, false); err != nil {
		t.Fatal(err)
	}
}
