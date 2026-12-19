package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestChatWorkerRequiresSnapshotAndCurrentToolAuthorization(t *testing.T) {
	for _, name := range []string{"delete_note", "read_note"} {
		t.Run(name, func(t *testing.T) {
			grants := 0
			node := testNode(t, func(req *http.Request) (*http.Response, error) {
				if strings.HasSuffix(req.URL.Path, "/tool-grants") {
					grants++
					return respond(403, json.RawMessage(`{"error":{"code":"policy_denied"}}`))
				}
				var body struct {
					Request chatRequest `json:"request"`
				}
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil || len(body.Request.Tools) != 1 || body.Request.Tools[0].Function.Name != "read_note" {
					t.Errorf("model did not receive only its permitted tools: %v", err)
				}
				messages := body.Request.Messages
				if len(messages) != 2 || messages[0].Role != "system" || messages[0].Content == nil ||
					!strings.Contains(*messages[0].Content, "Use the platform workflow.") || messages[1].Role != "user" || messages[1].Content == nil {
					t.Fatalf("model did not receive the task harness: %+v", messages)
				}
				var context struct {
					DomainInstructions string   `json:"domain_instructions"`
					Skills             []string `json:"skills"`
				}
				if json.Unmarshal([]byte(*messages[1].Content), &context) != nil ||
					context.DomainInstructions != "Use the local terminology." || len(context.Skills) != 1 || context.Skills[0] != "summarize" {
					t.Errorf("model did not receive the task customization: %+v", context)
				}
				return respond(200, map[string]any{"choices": []any{map[string]any{
					"finish_reason": "tool_calls", "message": map[string]any{
						"role": "assistant", "tool_calls": []any{map[string]any{
							"type": "function", "id": "the-call", "function": map[string]string{"name": name, "arguments": `{"id":"note"}`},
						}},
					},
				}}})
			})
			worker, err := NewChatWorker(node, []ToolDefinition{
				{ID: "notes.read", Name: "read_note", Parameters: json.RawMessage(`{"type":"object"}`)},
				{ID: "notes.delete", Name: "delete_note", Parameters: json.RawMessage(`{"type":"object"}`)},
			}, func(context.Context, ToolGrant, json.RawMessage) (json.RawMessage, error) {
				t.Error("executed a tool without an authorized grant")
				return nil, nil
			}, func(context.Context, Assignment, string) (string, error) {
				t.Error("stored a result from a denied task")
				return "", nil
			})
			if err != nil {
				t.Fatal(err)
			}
			_, err = worker(context.Background(), Assignment{
				Lease: Lease{AttemptID: "attempt", LeaseVersion: 2}, Input: json.RawMessage(`{"task":"read"}`),
				Tools: []string{"notes.read"}, ModelID: "model", ModelRequests: 2,
				Harness: "Use the platform workflow.", DomainInstructions: "Use the local terminology.", Skills: []string{"summarize"},
			})
			if err == nil || name == "read_note" && (grants != 1 || !hasCode(err, "policy_denied")) || name != "read_note" && grants != 0 {
				t.Fatalf("unexpected authorization outcome: %d grants, error %v", grants, err)
			}
		})
	}
}

func TestPublicationWorkerOutput(t *testing.T) {
	const result = `{"count":9007199254740993}`
	node := testNode(t, func(req *http.Request) (*http.Response, error) {
		return respond(200, map[string]any{"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]string{"role": "assistant", "content": result}}}})
	})
	worker, err := NewChatWorker(node, nil, nil, func(context.Context, Assignment, string) (string, error) {
		t.Fatal("unexpected host store")
		return "", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	a := Assignment{Lease: Lease{AttemptID: "attempt", LeaseVersion: 1}, OutputRequired: true, Input: json.RawMessage(`{}`), ModelID: "model", ModelRequests: 1}
	out, err := worker(context.Background(), a)
	if err != nil || !a.validOutcome(out) || out.Output == nil || *out.Output != result {
		t.Fatalf("output %+v: %v", out, err)
	}
	if a.validOutcome(Outcome{Status: Succeeded, ResultRef: "private/ref"}) {
		t.Fatal("accepted reference-only success")
	}
}

func TestManagedWorkerReportsWorkbenchNonDelivery(t *testing.T) {
	for _, tc := range []struct {
		code, evidence string
	}{{"workbench_model_not_sent", `"not_sent"`}, {"model_provider_failed", ""}} {
		t.Run(tc.code, func(t *testing.T) {
			reports := make(chan map[string]json.RawMessage, 1)
			lease := Lease{AttemptID: "attempt-1", LeaseVersion: 1}
			claimed := false
			node := testNode(t, func(req *http.Request) (*http.Response, error) {
				switch strings.TrimPrefix(req.URL.Path, "/v1/nodes/node-1") {
				case "/register", "/heartbeat":
					return respond(200, heartbeat{HeartbeatIntervalSeconds: 30})
				case "/claim":
					if claimed {
						return respond(204, nil)
					}
					claimed = true
					return respond(200, map[string]Assignment{"assignment": {
						Lease: lease, TaskID: "task-1", ExpiresAt: time.Now().Add(time.Minute),
						Input: json.RawMessage(`{"text":"fixture"}`), ModelID: "model", ModelRequests: 1,
					}})
				case "/attempts/attempt-1/model":
					return respond(502, map[string]any{"error": map[string]string{"code": tc.code}})
				case "/attempts/attempt-1/finish":
					var fields map[string]json.RawMessage
					if err := json.NewDecoder(req.Body).Decode(&fields); err != nil {
						t.Error(err)
					}
					reports <- fields
					return respond(200, nil)
				default:
					t.Errorf("unexpected request %s", req.URL.Path)
					return respond(404, nil)
				}
			})
			worker, err := NewChatWorker(node, nil, nil, func(context.Context, Assignment, string) (string, error) {
				t.Error("stored an output after the provider failed")
				return "", nil
			})
			if err != nil {
				t.Fatal(err)
			}
			m, err := NewManager(node, worker, ManagerConfig{
				Capacity: 1, PollInterval: time.Millisecond, ShutdownTimeout: time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- m.Run(ctx) }()
			select {
			case fields := <-reports:
				var output map[string]json.RawMessage
				if json.Unmarshal(fields["output"], &output) != nil || string(fields["status"]) != `"failed"` || len(fields["version"]) == 0 ||
					string(output["dispatchOutcome"]) != tc.evidence {
					t.Errorf("unexpected finish fields: %+v", fields)
				}
			case <-ctx.Done():
				t.Error("Gateway did not receive a finish report")
			}
			cancel()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}
