package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

type a2aTestReply struct {
	Version string          `json:"jsonrpc"`
	ID      string          `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *a2aRPCError    `json:"error"`
}

func a2aTestCall(method string, params any) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": "rpc-1", "method": method, "params": params}
}

func a2aTestMessage(id, task, conversation string, parts string) map[string]any {
	return map[string]any{
		"message": map[string]any{
			"messageId": id, "contextId": conversation, "taskId": task, "role": "ROLE_USER", "parts": json.RawMessage(parts),
		},
		"configuration": map[string]bool{"returnImmediately": true},
	}
}

func (f fixture) a2aExchange(token, user, method string, params any, configure ...func(*http.Request)) (wireResponse, error) {
	version := func(r *http.Request) { r.Header.Set("A2A-Version", "1.0") }
	return f.exchangeAt("POST", "/a2a", token, user, a2aTestCall(method, params), append([]func(*http.Request){version}, configure...)...)
}

func (f fixture) a2aResult(status, code int, token, user, method string, params any, configure ...func(*http.Request)) wireResponse {
	f.t.Helper()
	res, err := f.a2aExchange(token, user, method, params, configure...)
	if err != nil {
		f.t.Fatal(err)
	}
	return checkA2AReply(f.t, res, status, code)
}

func checkA2AReply(t *testing.T, res wireResponse, status, code int) wireResponse {
	t.Helper()
	got := unpack[a2aTestReply](t, res)
	if res.code != status || got.Version != "2.0" || got.ID != "rpc-1" {
		t.Fatalf("unexpected A2A response: %d %s", res.code, res.body)
	}
	if code == 0 {
		if got.Error != nil || got.Result == nil {
			t.Fatalf("expected a result: %s", res.body)
		}
	} else if got.Error == nil || got.Error.Code != code || got.Result != nil {
		t.Fatalf("expected JSON-RPC error %d: %s", code, res.body)
	}
	for _, field := range []string{`"node_id"`, `"attempt_id"`, `"lease_version"`, `"private-worker"`, `"workspace_id"`, `"policy_version"`} {
		if bytes.Contains(res.body, []byte(field)) {
			t.Fatalf("A2A response exposes internal scope or runtime: %s", res.body)
		}
	}
	return wireResponse{status, got.Result}
}

func TestPostgresA2A(t *testing.T) {
	f := postgresFixture(t)
	if res, err := f.exchangeAt("GET", "/.well-known/agent-card.json", "", "", nil); err != nil || res.code != 404 {
		t.Fatalf("A2A discovery must be opt-in: %+v %v", res, err)
	}
	f.project("alpha", basicPolicy("qa", "other"), basicPolicy("qa", "other"))
	f.project("beta", basicPolicy("qa"), basicPolicy("qa"))
	f.addAgent(testAgent, "work", routeNone, 0, "records.read")
	f.assignAgent("alpha", "qa", testAgent)
	ownerKey := f.key("alpha", RoleProject, "qa")
	alice := ownerKey.Token
	otherWorkspace := f.key("alpha", RoleProject, "other").Token
	otherProject := f.key("beta", RoleProject, "qa").Token
	const node = "private-worker"
	worker := f.node(node, "self_managed", "alpha")
	nativeID := f.submit(alice, taskInput("first"))
	f.config.A2A = &A2AConfig{
		PublicURL: "https://agent.example.test/a2a", ProjectID: "alpha", WorkspaceID: "qa", AgentID: testAgent,
		Description: "Runs the fixture capability",
	}
	f.base = f.start()
	cardResponse := func(want int, token, user string) wireResponse {
		t.Helper()
		card, err := f.exchangeAt("GET", A2AAgentCardPath, token, user, nil,
			func(r *http.Request) { r.Header.Del("X-Test-Host-Session"); r.Host = "other.example.test" })
		if err != nil || card.code != want {
			t.Fatalf("Agent Card returned %+v %v, want HTTP %d", card, err, want)
		}
		return card
	}
	cardResponse(401, "", "")
	cardResponse(404, otherWorkspace, "alice")
	cardResponse(404, otherProject, "alice")
	card := cardResponse(200, alice, "alice")
	manifest := unpack[struct {
		Interfaces   []map[string]string        `json:"supportedInterfaces"`
		Skills       []map[string]any           `json:"skills"`
		Capabilities map[string]bool            `json:"capabilities"`
		Requirements []map[string]any           `json:"securityRequirements"`
		Schemes      map[string]json.RawMessage `json:"securitySchemes"`
	}](t, card)
	if len(manifest.Interfaces) != 1 || manifest.Interfaces[0]["protocolVersion"] != "1.0" ||
		manifest.Interfaces[0]["protocolBinding"] != "JSONRPC" || manifest.Interfaces[0]["url"] != f.config.A2A.PublicURL ||
		len(manifest.Skills) != 1 || manifest.Skills[0]["id"] != testAgent || manifest.Capabilities["streaming"] ||
		manifest.Capabilities["pushNotifications"] || manifest.Capabilities["extendedAgentCard"] ||
		len(manifest.Requirements) != 1 || !bytes.Contains(manifest.Schemes["projectBearer"], []byte(`"scheme":"Bearer"`)) ||
		bytes.Contains(card.body, []byte(node)) || bytes.Contains(card.body, []byte(alice)) {
		t.Fatalf("incorrect or sensitive manifest: %s", card.body)
	}
	get := func(id string) map[string]string { return map[string]string{"id": id} }
	f.a2aResult(401, -32000, "", "", "ListTasks", struct{}{}, func(r *http.Request) { r.Header.Del("X-Test-Host-Session") })
	f.a2aResult(401, -32000, alice, "", "ListTasks", struct{}{})
	f.a2aResult(403, -32000, testAdmin, "alice", "ListTasks", struct{}{})
	f.a2aResult(403, -32000, worker, "alice", "ListTasks", struct{}{})
	f.a2aResult(200, -32009, alice, "alice", "ListTasks", struct{}{}, func(r *http.Request) { r.Header.Del("A2A-Version") })
	f.a2aResult(200, -32004, alice, "alice", "SubscribeToTask", get(nativeID))
	f.a2aResult(200, -32001, alice, "alice", "GetTask", get(nativeID))
	f.a2aResult(200, -32005, alice, "alice", "SendMessage", a2aTestMessage("file", "", "", `[{"url":"https://example.test/file"}]`))
	for _, test := range []struct{ method, params string }{
		{"ListTasks", `{"context_id":"ctx-a","contextId":"ctx-b"}`},
		{"ListTasks", `{"page_size":1,"page_size":1}`},
		{"ListTasks", `{"unknown_field":1}`},
		{"SendMessage", `{"message":{"message_id":"dup","messageId":"dup","role":"ROLE_USER","parts":[{"text":"x"}]},"configuration":{"return_immediately":true}}`},
		{"SendMessage", `{"message":{"message_id":"dup-config","role":"ROLE_USER","parts":[{"text":"x"}]},"configuration":{"return_immediately":true,"returnImmediately":true}}`},
		{"SendMessage", `{"message":{"message_id":"dup-part","role":"ROLE_USER","parts":[{"text":"x","media_type":"text/plain","mediaType":"text/plain"}]},"configuration":{"return_immediately":true}}`},
		{"SendMessage", `{"message":{"messageId":"override","role":"ROLE_USER","parts":[{"text":"x"}]},"configuration":{"model_id":"assist","returnImmediately":true}}`},
		{"SendMessage", `{"agent_id":"override","message":{"messageId":"override","role":"ROLE_USER","parts":[{"text":"x"}]}}`},
		{"SendMessage", `{"message":{"messageId":"override","role":"ROLE_USER","parts":[{"text":"x"}]},"metadata":{"modelRoute":"node_direct"}}`},
		{"SendMessage", `{"message":{"messageId":"override","role":"ROLE_USER","metadata":{"tool-s":"custom","pricing":null},"parts":[{"text":"x"}]}}`},
		{"SendMessage", `{"message":{"messageId":"override","role":"ROLE_USER","parts":[{"text":"x","metadata":{"tools":[]}}]}}`},
	} {
		for _, suffix := range []string{"", "/"} {
			f.a2aResult(200, -32602, alice, "alice", test.method, json.RawMessage(test.params),
				func(r *http.Request) { r.URL.Path += suffix })
		}
	}
	f.a2aResult(200, -32602, alice, "alice", "SendMessage", a2aTestMessage("override", "", "", `[{"text":"x"}]`),
		func(r *http.Request) { r.URL.RawQuery = "model_id=assist" })

	const parts = `[{"text":"start"},{"data":{"a":1,"b":2,"contextId":"camel","context_id":"proto"}}]`
	firstMessage := a2aTestMessage("first", "", "", parts)
	type sendResult struct{ Task a2aTask }
	first := unpack[sendResult](t, f.a2aResult(200, 0, alice, "alice", "SendMessage", firstMessage)).Task
	if first.ID == "" || first.ID == nativeID || first.ContextID == "" || first.Status.State != "TASK_STATE_SUBMITTED" {
		t.Fatalf("incorrect submitted task: %+v", first)
	}
	slashReply := f.a2aResult(200, 0, alice, "alice", "GetTask", map[string]any{"id": first.ID, "history_length": 0},
		func(r *http.Request) { r.URL.Path += "/" })
	if task := unpack[a2aTask](t, slashReply); task.ID != first.ID {
		t.Fatalf("trailing slash did not reach the same RPC: %+v", task)
	}
	replayMessage := json.RawMessage(`{
		"message":{"message_id":"first","role":"ROLE_USER","parts":[{"text":"start","media_type":"text/plain"},
			{"data":{"context_id":"proto","contextId":"camel","b":2,"a":1}}]},
		"configuration":{"return_immediately":true,"history_length":0,"accepted_output_modes":["application/json"]}
	}`)
	replay := unpack[sendResult](t, f.a2aResult(200, 0, "", "", "SendMessage", replayMessage)).Task
	if replay.ID != first.ID || replay.ContextID != first.ContextID {
		t.Fatalf("A2A replay through trusted host identity changed task or context: %+v", replay)
	}
	f.a2aResult(200, -32602, alice, "alice", "SendMessage", a2aTestMessage("first", "", "", `[{"text":"different"}]`))
	for _, requester := range [][2]string{{alice, "bob"}, {otherProject, "alice"}, {otherWorkspace, "alice"}} {
		f.a2aResult(200, -32001, requester[0], requester[1], "GetTask", get(first.ID))
		f.a2aResult(200, -32001, requester[0], requester[1], "CancelTask", get(first.ID))
		f.a2aResult(200, -32001, requester[0], requester[1], "SendMessage", a2aTestMessage("reply", first.ID, "", parts))
	}
	f.a2aResult(200, -32602, alice, "bob", "SendMessage", a2aTestMessage("foreign-context", "", first.ContextID, parts))
	bob := unpack[sendResult](t, f.a2aResult(200, 0, alice, "bob", "SendMessage", firstMessage)).Task
	if bob.ID == first.ID || bob.ContextID == first.ContextID {
		t.Fatalf("message identity was shared across users: %+v", bob)
	}
	if canceled := unpack[a2aTask](t, f.a2aResult(200, 0, alice, "bob", "CancelTask", get(bob.ID))); canceled.Status.State != "TASK_STATE_CANCELED" {
		t.Fatalf("queued task was not canceled immediately: %+v", canceled)
	}
	second := unpack[sendResult](t, f.a2aResult(200, 0, alice, "alice", "SendMessage",
		a2aTestMessage("second", "", first.ContextID, `[{"data":null}]`))).Task
	if second.ID == first.ID || second.ContextID != first.ContextID {
		t.Fatalf("new task did not inherit an owned context: %+v", second)
	}
	pageArgs := map[string]any{"contextId": first.ContextID, "pageSize": 1, "status": "TASK_STATE_SUBMITTED"}
	page := unpack[a2aListResponse](t, f.a2aResult(200, 0, alice, "alice", "ListTasks", pageArgs))
	if page.PageSize != 1 || page.TotalSize != 2 || page.NextPageToken == "" || len(page.Tasks) != 1 ||
		page.Tasks[0].ID != second.ID || page.Tasks[0].Artifacts != nil {
		t.Fatalf("incorrect first page: %+v", page)
	}
	protoPage := map[string]any{"context_id": first.ContextID, "page_size": 1, "status": "TASK_STATE_SUBMITTED",
		"page_token": page.NextPageToken, "include_artifacts": true}
	f.a2aResult(200, -32602, alice, "bob", "ListTasks", protoPage)
	pageResult := f.a2aResult(200, 0, alice, "alice", "ListTasks", protoPage)
	if !bytes.Contains(pageResult.body, []byte(`"nextPageToken":""`)) || !bytes.Contains(pageResult.body, []byte(`"contextId":`)) {
		t.Fatalf("A2A response used noncanonical field names: %s", pageResult.body)
	}
	page = unpack[a2aListResponse](t, pageResult)
	if page.TotalSize != 2 || page.NextPageToken != "" || len(page.Tasks) != 1 || page.Tasks[0].ID != first.ID ||
		page.Tasks[0].Artifacts == nil || len(*page.Tasks[0].Artifacts) != 0 {
		t.Fatalf("incorrect final page: %+v", page)
	}
	empty := unpack[a2aListResponse](t, f.a2aResult(200, 0, alice, "bob", "ListTasks", map[string]string{"contextId": first.ContextID}))
	if empty.TotalSize != 0 || empty.Tasks == nil || len(empty.Tasks) != 0 {
		t.Fatalf("list disclosed a foreign context: %+v", empty)
	}
	f.a2aResult(200, -32602, alice, "alice", "ListTasks", map[string]int{"pageSize": 101})

	claim := func(id, request string) assignment {
		t.Helper()
		f.want(200, "POST", "/nodes/"+node+"/heartbeat", worker, "", nil)
		return unpack[map[string]assignment](t, f.want(200, "POST", "/nodes/"+node+"/claim", worker, "",
			map[string]string{"task_id": id, "request_id": request}))["assignment"]
	}
	initial := claim(first.ID, "initial")
	if initial.TaskID != first.ID || initial.AgentID != testAgent || initial.Capability != "work" || len(initial.Tools) != 1 || initial.Tools[0] != "records.read" ||
		string(initial.Input) != `{"parts":`+parts+`}` {
		t.Fatalf("unexpected assignment input: %+v %s", initial, initial.Input)
	}
	f.finish(200, node, worker, initial, "waiting_input", "ref:question")
	checkResult := func(state, ref string, res wireResponse) {
		t.Helper()
		task := unpack[a2aTask](t, res)
		if task.ID != first.ID || task.ContextID != first.ContextID || task.Status.State != state || task.Artifacts == nil ||
			len(*task.Artifacts) != 1 || len((*task.Artifacts)[0].Parts) != 1 ||
			string((*task.Artifacts)[0].Parts[0].Data) != `{"resultRef":"`+ref+`"}` {
			t.Fatalf("unexpected state or result reference: %s", res.body)
		}
	}
	checkResult("TASK_STATE_INPUT_REQUIRED", "ref:question", f.a2aResult(200, 0, alice, "alice", "GetTask", get(first.ID)))
	f.a2aResult(200, -32602, alice, "alice", "SendMessage", a2aTestMessage("reply", first.ID, bob.ContextID, parts))

	followUp := map[string]any{"message": map[string]any{
		"message_id": "reply", "task_id": first.ID, "role": "ROLE_USER", "reference_task_ids": []string{second.ID},
		"parts": json.RawMessage(`[{"data":{"choice":"yes"}}]`),
	}}
	type callResult struct {
		response wireResponse
		err      error
	}
	finished := make(chan callResult, 1)
	go func() {
		res, err := f.a2aExchange(alice, "alice", "SendMessage", followUp)
		finished <- callResult{res, err}
	}()
	for deadline := time.Now().Add(3 * time.Second); ; {
		select {
		case got := <-finished:
			t.Fatalf("default SendMessage returned before the task finished: %+v", got)
		default:
		}
		if f.task(alice, first.ID).Status == "queued" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("follow-up was not queued")
		}
		time.Sleep(20 * time.Millisecond)
	}
	resumed := claim(first.ID, "resume")
	if resumed.AttemptID == initial.AttemptID || resumed.PriorResultRef != "ref:question" ||
		string(resumed.ResumeInput) != `{"parts":[{"data":{"choice":"yes"}}],"referenceTaskIds":["`+second.ID+`"]}` {
		t.Fatalf("follow-up input did not reach the new attempt: %+v %s", resumed, resumed.ResumeInput)
	}
	f.finish(200, node, worker, resumed, "succeeded", "ref:answer")
	got := <-finished
	if got.err != nil {
		t.Fatal(got.err)
	}
	result := unpack[struct{ Task json.RawMessage }](t, checkA2AReply(t, got.response, 200, 0))
	checkResult("TASK_STATE_COMPLETED", "ref:answer", wireResponse{200, result.Task})
	completed := unpack[a2aListResponse](t, f.a2aResult(200, 0, alice, "alice", "ListTasks", map[string]any{
		"status": "TASK_STATE_COMPLETED", "status_timestamp_after": resumed.ExpiresAt.Add(-f.config.LeaseTTL), "includeArtifacts": true,
	}))
	if completed.TotalSize != 1 || len(completed.Tasks) != 1 || completed.Tasks[0].ID != first.ID || completed.Tasks[0].Artifacts == nil {
		t.Fatalf("completed task or artifact missing from filtered list: %+v", completed)
	}
	f.a2aResult(200, -32004, alice, "alice", "SendMessage", a2aTestMessage("late", first.ID, first.ContextID, parts))
	f.a2aResult(200, -32002, alice, "alice", "CancelTask", get(first.ID))
	f.a2aResult(200, -32001, alice, "bob", "GetTask", get(first.ID))

	running := claim(second.ID, "cancel")
	cancelled := unpack[a2aTask](t, f.a2aResult(200, 0, alice, "alice", "CancelTask", get(second.ID)))
	if cancelled.Status.State != "TASK_STATE_WORKING" || f.task(alice, second.ID).Status != "cancelling" {
		t.Fatalf("active cancellation did not wait for reclamation: %+v", cancelled)
	}
	f.claim(204, node, worker, "still-occupied")
	beat := unpack[nodeHeartbeat](t, f.want(200, "POST", "/nodes/"+node+"/heartbeat", worker, "", nil))
	if len(beat.Assignments) != 1 || !beat.Assignments[0].CancelRequested {
		t.Fatalf("worker did not receive cancellation: %+v", beat.Assignments)
	}
	checkFault(t, f.finish(409, node, worker, running, "succeeded", "ref:late"), "stale_lease")
	f.finish(200, node, worker, running, "cancelled", "")
	if view := unpack[a2aTask](t, f.a2aResult(200, 0, alice, "alice", "GetTask", get(second.ID))); view.Status.State != "TASK_STATE_CANCELED" {
		t.Fatalf("task never reached canceled: %+v", view)
	}
	if next := f.claim(200, node, worker, "seat-reclaimed"); next.TaskID != nativeID {
		t.Fatalf("node seat was not reclaimed: %+v", next)
	}
	newMessage := a2aTestMessage("new-send", "", "", `[{"text":"x"}]`)
	catalog := "/admin/company-agents/" + testAgent
	f.want(200, "PATCH", catalog, testAdmin, "", map[string]bool{"enabled": false})
	cardResponse(404, alice, "alice")
	f.a2aResult(200, -32001, alice, "alice", "SendMessage", newMessage)
	f.a2aResult(200, -32001, alice, "alice", "SendMessage", firstMessage)
	checkResult("TASK_STATE_COMPLETED", "ref:answer", f.a2aResult(200, 0, alice, "alice", "GetTask", get(first.ID)))
	f.want(200, "PATCH", catalog, testAdmin, "", map[string]bool{"enabled": true})
	cardResponse(200, alice, "alice")
	f.want(204, "DELETE", "/admin/projects/alpha/workspaces/qa/agents/"+testAgent, testAdmin, "", nil)
	cardResponse(404, alice, "alice")
	f.a2aResult(200, -32001, alice, "alice", "SendMessage", newMessage, func(r *http.Request) { r.URL.Path += "/" })
	f.want(204, "DELETE", "/admin/projects/alpha/keys/"+ownerKey.Key.ID, testAdmin, "", nil)
	f.a2aResult(401, -32000, alice, "alice", "GetTask", get(first.ID))
	f.want(200, "PUT", "/admin/projects/alpha/workspaces/qa", testAdmin, "", map[string]any{"name": "qa", "enabled": false})
	f.a2aResult(200, -32001, "", "", "GetTask", get(first.ID))
}
