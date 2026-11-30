package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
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
