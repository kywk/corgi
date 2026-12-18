package integration

import (
	"bytes"
	"testing"
	"time"

	"github.com/whippet/corgi/runtime"
)

func TestSP72ConsumerTools(t *testing.T) {
	f := newSPExecutionFixture(t)
	p := f.create(t, "consumer-tools")
	f.enable(t, p, "writer")
	pin := f.state(t, p, "PARTIALLY_AVAILABLE", 1, 1, "writer", "reviewer")["writer"]
	msg := spMessage(pin, "tool-start")
	msg["consumerTools"] = []object{{"name": "lookup", "execution": "consumer"}}
	send := spRoot(p) + "/messages:send"
	invalid := spMessage(pin, "invalid")
	invalid["consumerTools"] = []object{{"name": "lookup", "execution": "gateway"}}
	f.caller.want(t, 400, "POST", send, invalid)
	invalid["consumerTools"] = []object{{"name": "lookup", "execution": "consumer"}, {"name": "lookup", "execution": "consumer"}}
	f.caller.want(t, 400, "POST", send, invalid)
	task := readJSON[struct{ TaskID, ContextID string }](t, f.caller.want(t, 200, "POST", send, msg))
	node, id := f.workers[p.id], spWorker(p)
	base := "/v1/nodes/" + id
	claim := func(request string) runtime.Assignment {
		work := readJSON[struct {
			Assignment runtime.Assignment
		}](t, node.want(t, 200, "POST", base+"/claim", object{"request_id": request, "task_id": task.TaskID})).Assignment
		expect(t, "declarations", len(work.ConsumerTools), 1)
		expect(t, "name", work.ConsumerTools[0].Name, "lookup")
		expect(t, "execution", work.ConsumerTools[0].Execution, "consumer")
		expect(t, "node tools", len(work.Tools), 0)
		if manifest := work.PolicyResources; manifest != nil {
			node.want(t, 200, "POST", base+"/attempts/"+work.AttemptID+"/agent-resources/loaded", object{"lease_version": work.LeaseVersion, "event_id": "fixture-loaded", "status": "loaded", "manifest_sha256": manifest.ManifestSHA256, "policy_snapshot_digest": manifest.PolicySnapshotDigest})
		}
		return work
	}
	work := claim("first")
	finish := base + "/attempts/" + work.AttemptID + "/finish"
	call := object{"toolCallId": "lookup-1", "name": "undeclared", "arguments": object{"id": "one"}}
	body := object{"lease_version": work.LeaseVersion, "reclaimed": true, "status": "waiting_input", "tool_call": call}
	wantError(t, node, 403, "tool_not_allowed", "POST", finish, body)
	call["name"] = "lookup"
	node.want(t, 200, "POST", finish, body)
	snapshot := readJSON[struct {
		Status   string
		ToolCall struct {
			ToolCallID, Name string
			Arguments        struct{ ID string }
		}
	}](t, f.caller.want(t, 200, "POST", send, msg))
	expect(t, "status", snapshot.Status, "input_required")
	expect(t, "call", snapshot.ToolCall.ToolCallID, "lookup-1")
	expect(t, "tool", snapshot.ToolCall.Name, "lookup")
	expect(t, "arguments", snapshot.ToolCall.Arguments.ID, "one")
	getPath := spRoot(p) + "/requirements/writer/tasks/" + task.TaskID
	observed := readJSON[object](t, f.caller.want(t, 200, "GET", getPath, nil))
	spCheckFields(t, observed, object{"status": "input_required", "toolCall": call})
	stream := f.caller.want(t, 200, "POST", spRoot(p)+"/messages:stream", msg)
	if !bytes.Contains(stream.body, []byte(`"toolCallId":"lookup-1"`)) {
		t.Fatal("stream omitted tool call")
	}
	bypass := spMessage(pin, "bypass")
	bypass["taskId"], bypass["contextId"] = task.TaskID, task.ContextID
	wantError(t, f.caller, 409, "tool_result_conflict", "POST", send, bypass)
	path := spRoot(p) + "/requirements/writer/tasks/" + task.TaskID + "/tool-results"
	result := object{"toolCallId": "wrong", "messageId": "reply", "status": "completed", "output": object{"value": "safe"}}
	wantError(t, f.caller, 409, "tool_result_conflict", "POST", path, result)
	result["toolCallId"] = "lookup-1"
	result["output"] = true
	wantError(t, f.caller, 400, "invalid_request", "POST", path, result)
	result["output"] = object{"value": "safe"}
	submit := func() {
		ack := readJSON[struct{ TaskID, ContextID, Status string }](t, f.caller.want(t, 200, "POST", path, result))
		expect(t, "task", ack.TaskID, task.TaskID)
		expect(t, "context", ack.ContextID, task.ContextID)
		expect(t, "ack", ack.Status, "queued")
	}
	submit()
	submit()
	result["status"] = "failed"
	wantError(t, f.caller, 409, "tool_result_conflict", "POST", path, result)
	result["status"] = "completed"
	next := claim("second")
	expect(t, "resume", string(next.ResumeInput), `{"toolResult":{"messageId":"reply","output":{"value":"safe"},"status":"completed","toolCallId":"lookup-1"}}`)
	finish = base + "/attempts/" + next.AttemptID + "/finish"
	body["lease_version"] = next.LeaseVersion
	wantError(t, node, 409, "tool_result_conflict", "POST", finish, body)
	call["toolCallId"] = "lookup-2"
	node.want(t, 200, "POST", finish, body)
	submit() // A replay cannot consume the second call.
	result["toolCallId"], result["messageId"], result["status"] = "lookup-2", "reply-2", "failed"
	submit()
	last := claim("third")
	expect(t, "failure", string(last.ResumeInput), `{"toolResult":{"messageId":"reply-2","output":{"value":"safe"},"status":"failed","toolCallId":"lookup-2"}}`)
	finishFixtureTask(t, node, id, last, "succeeded")
	submit()
	result["messageId"] = "duplicate"
	wantError(t, f.caller, 409, "tool_result_conflict", "POST", path, result)

	// Tool arguments and the reply follow the same retention as task input.
	old := time.Now().UTC().Add(-48 * time.Hour)
	f.mutate(t, "UPDATE gateway_tasks SET updated_at=$1 WHERE id=$2", old, task.TaskID)
	for _, attempt := range []string{work.AttemptID, next.AttemptID, last.AttemptID} {
		f.mutate(t, "UPDATE gateway_attempts SET reclaimed_at=$1 WHERE id=$2", old, attempt)
	}
	f.h.admin.want(t, 200, "POST", "/v1/admin/retention/purge", object{
		"scope":               object{"workspace_id": workspace, "project_id": p.id},
		"task_payload_before": old.Add(time.Hour), "task_replay_before": old.Add(time.Hour),
	})
	var purged bool
	err := f.db.QueryRowContext(t.Context(), `SELECT t.payload_purged_at IS NOT NULL AND t.resume_input IS NULL
 AND NOT EXISTS(SELECT FROM gateway_attempts a WHERE a.task_id=t.id AND a.consumer_tool_call IS NOT NULL)
 FROM gateway_tasks t WHERE t.id=$1`, task.TaskID).Scan(&purged)
	if err != nil || !purged {
		t.Fatalf("retained consumer tool payload: %v", err)
	}
}
