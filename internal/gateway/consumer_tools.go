package gateway

import (
	"bytes"
	"database/sql"
	"encoding/json"

	"github.com/whippet/corgi/internal/protocol"
)

var (
	errConsumerToolDenied   = &apiError{403, "tool_not_allowed", "Consumer tool not declared"}
	errConsumerToolConflict = &apiError{409, "tool_result_conflict", "Tool result conflicts with the task"}
)

// The attempt and task are locked by finish. Never turn consumer declarations
// into node permissions or gateway grants.
func (op *operation) recordConsumerToolCall(taskID, attemptID string, raw json.RawMessage) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	tree, err := jsonTree(d, 0)
	call, _ := tree.(crObject)
	id, name := regString(call, "toolCallId"), regString(call, "name")
	if _, ok := call["arguments"].(crObject); err != nil || !ok || len(call) != 3 || !validID(id) || !validID(name) || !validJSONStringUnicode(raw) {
		return invalid("Invalid tool call")
	}
	var allowed, used bool
	err = op.row(`SELECT EXISTS(SELECT FROM gateway_task_binding_pins WHERE task_id=$1
 AND authorization_snapshot->'consumerTools' @> jsonb_build_array(jsonb_build_object('name',$2::text,'execution','consumer'))),
 EXISTS(SELECT FROM gateway_attempts WHERE task_id=$1 AND consumer_tool_call->>'toolCallId'=$3)`, taskID, name, id).Scan(&allowed, &used)
	if err != nil {
		return err
	}
	if !allowed {
		return errConsumerToolDenied
	}
	if used {
		return errConsumerToolConflict
	}
	_, err = op.exec("UPDATE gateway_attempts SET consumer_tool_call=$2 WHERE id=$1", attemptID, string(raw))
	return err
}

func (op *operation) nativeToolCall(t protocol.Task) (crObject, error) {
	if t.Status != "waiting_input" || op.actor.parentProjectID == "" || !op.actor.allows("read", t.Alias) {
		return nil, nil
	}
	return op.childToolCall(t.ID)
}

// Caller has authorized the task in this transaction.
func (op *operation) childToolCall(taskID string) (crObject, error) {
	var raw []byte
	err := op.row(`SELECT a.consumer_tool_call FROM gateway_tasks t JOIN gateway_attempts a ON a.id=t.attempt_id
 WHERE t.id=$1 AND t.status='waiting_input' AND a.consumer_tool_call IS NOT NULL`, taskID).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var call crObject
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	err = d.Decode(&call)
	return call, err
}

// Reuse message serialization and admission. An exact retry always returns
// the original queued acknowledgement, even after the next attempt finishes.
func (op *operation) submitChildToolResult(taskID string) (crObject, error) {
	result, err := nativeObject(op.request)
	if err != nil {
		return nil, err
	}
	m := invocationMessage{TaskID: taskID, Action: "input", Source: "discover", MessageID: regString(result, "messageId"), ToolCallID: regString(result, "toolCallId")}
	status := regString(result, "status")
	if len(result) != 4 || !validID(m.MessageID) || !validID(m.ToolCallID) || status != "completed" && status != "failed" {
		return nil, invalid("Invalid tool result")
	}
	switch result["output"].(type) {
	case string, crObject:
	default:
		return nil, invalid("Invalid tool output")
	}
	if op.actor.parentProjectID == "" {
		return nil, errConsumerToolDenied
	}
	err = op.row(`SELECT t.a2a_context_id,b.binding_id,b.binding_revision,coalesce(b.authorization_snapshot->>'consumerRequirement','')
 FROM gateway_tasks t JOIN gateway_task_binding_pins b ON b.task_id=t.id WHERE t.id=$1`, taskID).Scan(&m.ContextID, &m.Binding.ID, &m.Binding.Revision, &m.Name)
	if err != nil {
		return nil, err
	}
	if m.Name == "" {
		return nil, errConsumerToolDenied
	}
	m.Input, err = json.Marshal(crObject{"toolResult": result})
	if err != nil {
		return nil, err
	}
	_, err = op.invokePublished(m)
	if err == errState || err == errConflict {
		return nil, errConsumerToolConflict
	}
	if err != nil {
		return nil, err
	}
	return crObject{"taskId": taskID, "contextId": m.ContextID, "status": "queued"}, nil
}
