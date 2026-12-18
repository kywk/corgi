//go:build go1.25

package corgi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"testing/synctest"
)

func TestSubprojectTaskLifecycle(t *testing.T) {
	cases := runtimeCases(t)
	data, err := os.ReadFile("../../integration/testdata/subproject/sp7.json")
	if err != nil {
		t.Fatal(err)
	}
	var sample struct{ Wire map[string]subprojectCase }
	if err := json.Unmarshal(data, &sample); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		const id = "task_example"
		const name = "writer"
		send := cases["send"]
		base := strings.TrimSuffix(send.Path, "/messages:send")
		path := base + "/requirements/writer/tasks/" + id
		digest := strings.Repeat("a", 64)
		receipt := string(sample.Wire["verify"].Body)
		complete := string(sample.Wire["completed"].Response)
		waiting := `{"taskId":"task_example","contextId":"ctx_example","status":"input_required","toolCall":{"toolCallId":"call","name":"lookup","arguments":{"id":"a"}}}`
		send.Body = json.RawMessage(`{"name":"writer","bindingId":"bind_writer","bindingRevision":1,"messageId":"sample-1","input":"測試","consumerTools":[{"name":"lookup","execution":"consumer"}]}`)
		send.Response = json.RawMessage(waiting)
		stream := send
		stream.Path = base + "/messages:stream"
		stream.Response = json.RawMessage("data: " + waiting + "\n\n")
		result := `{"toolCallId":"call","messageId":"m","status":"completed","output":{"found":true}}`
		resources := fmt.Sprintf(`{"skills":[{"name":"report","version":"1.0","manifestSha256":"%s","files":[{"path":"refs/a","sha256":"%s"}],"loaded":true}]}`, digest, digest)
		steps := []subprojectCase{cases["childHello"], cases["partialAvailability"], send, stream, cases["childHello"]}
		add := func(suffix, body, resp string, status int) {
			v := subprojectCase{Path: path + suffix, Method: "GET", HTTP: status, Response: json.RawMessage(resp)}
			if body != "" {
				v.Method = "POST"
				v.Body = json.RawMessage(body)
			}
			steps = append(steps, v)
		}
		add("", "", waiting, 200)
		add("/tool-results", result, complete, 200)
		steps = append(steps, sample.Wire["completed"])
		for range 2 {
			add(":cancel", "{}", complete, 200)
		}
		steps = append(steps, sample.Wire["verify"])
		add("/receipt:verify", receipt, `{"valid":false}`, 200)
		add("/resources", "", resources, 200)
		add("/resources", "", strings.Replace(resources, "refs/a", "../a", 1), 200)
		add("", "", strings.Replace(complete, id, "other", 1), 200)
		opts := subprojectOptions("testing", func(r *http.Request) *http.Response {
			if len(steps) == 0 {
				t.Errorf("extra request %s", r.URL)
				return response(500, "")
			}
			v := steps[0]
			steps = steps[1:]
			return exchangeChild(t, r, v)
		})
		opts.RetryPolicy = nil
		open := func() *Subproject {
			client, err := NewSubprojectClient(ctx, opts)
			if err != nil {
				t.Fatal(err)
			}
			child, err := client.Open(ctx, "WS-001")
			if err != nil {
				t.Fatal(err)
			}
			return child
		}
		h := open()
		if err := h.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
		req := SendMessageRequest{Message: Message{MessageID: "sample-1", Parts: []Part{{Text: "測試"}}}, ConsumerTools: []ConsumerTool{{Name: "lookup", Execution: "consumer"}}}
		task, err := h.Invoke(ctx, name, req)
		if err != nil || task.ToolCall == nil || task.ToolCall.Arguments["id"] != "a" {
			t.Fatal(task, err)
		}
		events, err := h.InvokeStream(ctx, name, req)
		if err != nil {
			t.Fatal(err)
		}
		if !events.Next() || events.Event().Task.ToolCall.Name != "lookup" {
			t.Fatal(events.Err())
		}
		events.Close()
		h.Close()
		if _, err = h.GetTask(ctx, name, id); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		h = open()
		defer h.Close()
		for _, bad := range []string{"", "../other", "x/y"} {
			if _, err = h.GetTask(ctx, name, bad); err == nil {
				t.Fatal(bad)
			}
		}
		task, err = h.GetTask(ctx, name, id)
		if err != nil || !task.Status.State.IsInterrupted() {
			t.Fatal(task, err)
		}
		answer := ToolResult{ToolCallID: task.ToolCall.ToolCallID, MessageID: "m", Status: "completed", Output: map[string]bool{"found": true}}
		task, err = h.SubmitToolResult(ctx, name, id, answer)
		if err != nil || task.ExecutionReceipt == nil {
			t.Fatal(task, err)
		}
		task, err = h.GetTask(ctx, name, id)
		if err != nil || task.Output.(map[string]any)["summary"] != "fixture result" || task.ExecutionReceipt == nil {
			t.Fatal(task, err)
		}
		for range 2 {
			canceled, err := h.CancelTask(ctx, name, id)
			if err != nil || !canceled.Status.State.IsTerminal() || canceled.Status.State != "completed" {
				t.Fatal(canceled, err)
			}
		}
		proof := *task.ExecutionReceipt
		if valid, err := h.VerifyReceipt(ctx, name, id, proof); err != nil || !valid {
			t.Fatal(valid, err)
		}
		if _, err = h.VerifyReceipt(ctx, name, id, proof); err == nil {
			t.Fatal("accepted invalid verification response")
		}
		loaded, err := h.GetTaskResources(ctx, name, id)
		if err != nil || len(loaded.Skills) != 1 || loaded.Skills[0].Files[0].SHA256 != digest {
			t.Fatal(loaded, err)
		}
		if _, err = h.GetTaskResources(ctx, name, id); err == nil {
			t.Fatal("accepted unsafe path")
		}
		if _, err = h.GetTask(ctx, name, id); err == nil {
			t.Fatal("accepted wrong task")
		}
		for _, tc := range []struct {
			code, suffix, body string
			status             int
		}{
			{"project_inaccessible", "", "", 403}, {"task_action_denied", ":cancel", "{}", 403}, {"task_not_found", "", "", 404}, {"task_binding_changed", "", "", 409}, {"task_project_transferred", "", "", 409},
			{"tool_not_allowed", "/tool-results", result, 403}, {"tool_result_conflict", "/tool-results", result, 409}, {"receipt_invalid", "/receipt:verify", receipt, 403}, {"receipt_expired", "/receipt:verify", receipt, 410},
			{"resource_load_unverified", "/resources", "", 409}, {"resource_digest_mismatch", "/resources", "", 409}, {"runtime_unavailable", ":cancel", "{}", 503},
		} {
			add(tc.suffix, tc.body, fmt.Sprintf(`{"error":{"code":%q,"traceId":"trace","retryable":true}}`, tc.code), tc.status)
			switch tc.suffix {
			case ":cancel":
				_, err = h.CancelTask(ctx, name, id)
			case "/tool-results":
				_, err = h.SubmitToolResult(ctx, name, id, answer)
			case "/receipt:verify":
				_, err = h.VerifyReceipt(ctx, name, id, proof)
			case "/resources":
				_, err = h.GetTaskResources(ctx, name, id)
			default:
				_, err = h.GetTask(ctx, name, id)
			}
			var sdk *SDKError
			if !errors.As(err, &sdk) || sdk.HTTPStatus != tc.status || sdk.Code != tc.code || sdk.TraceID != "trace" || sdk.ExternalProjectID != "WS-001" || sdk.AgentName != name || len(steps) != 0 {
				t.Fatal(tc.code, sdk, err)
			}
		}
	})
}
