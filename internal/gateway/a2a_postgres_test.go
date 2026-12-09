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
	scope := Scope{WorkspaceID: "alpha", ProjectID: "qa"}
	f := newPostgresFixture(t).withResourceHosts(routeGateway, []Scope{scope}, "private-worker")
	f.config.LeaseTTL = 30 * time.Second
	f.base = f.start()
	if res, err := f.exchangeAt("GET", "/.well-known/agent-card.json", "", "", nil); err != nil || res.code != 404 {
		t.Fatalf("A2A discovery must be opt-in: %+v %v", res, err)
	}
	policy := basicPolicy()
	policy.ModelRequestBudget = 20
	f.project("alpha", policy, policy, "qa", "other")
	f.project("beta", policy, policy, "qa")
	db := f.releaseDB()
	const httpAgent = "published-http-agent"
	seedConsumerModel(t, db, scope.WorkspaceID, ProviderModelRef{ProviderID: "fixture-provider", ModelID: "assist"})
	a2aSnapshot := consumerFixtureSnapshot(testAgent, "work", 1)
	a2aSnapshot.Tools = []string{"records.read"}
	f.addConsumerAgent(a2aSnapshot)
	f.addConsumerAgent(consumerFixtureSnapshot(httpAgent, "work", 1))
	seedConsumerAgent(t, db, scope, httpAgent)
	seedConsumerAgent(t, db, scope, testAgent)
	ownerKey := seedConsumerKey(t, db, scope, "")
	alice := ownerKey.Token
	otherProject := seedConsumerKey(t, db, Scope{WorkspaceID: "alpha", ProjectID: "other"}, "").Token
	otherWorkspace := seedConsumerKey(t, db, Scope{WorkspaceID: "beta", ProjectID: "qa"}, "").Token
	otherLineage := seedConsumerKey(t, db, scope, "").Token
	rotatedKey := seedConsumerKey(t, db, scope, ownerKey.Key.LineageID).Token
	const node = "private-worker"
	worker := f.node(node, "managed", "alpha")
	f.config.A2A = &A2AConfig{
		PublicURL: "https://agent.example.test/a2a", ProjectID: scope.ProjectID, WorkspaceID: scope.WorkspaceID, AgentID: testAgent,
		Description: "Runs the fixture capability",
	}
	f = pw06Start(f, consumerFixturePublication{scope: {consumerFixtureSnapshot(httpAgent, "work", 1)}})
	type targetList struct {
		Revision int64                  `json:"publication_revision"`
		Targets  []workbenchTargetRoute `json:"targets"`
	}
	if found := unpack[targetList](t, f.want(200, "GET", "/targets", alice, "alice", nil)); found.Revision != 1 ||
		len(found.Targets) != 1 || found.Targets[0].ID != httpAgent {
		t.Fatalf("unexpected published targets: %+v", found)
	}
	if found := unpack[targetList](t, f.want(200, "GET", "/targets", otherProject, "alice", nil)); found.Revision != 0 || len(found.Targets) != 0 {
		t.Fatalf("another Project's publication appeared in the target list: %+v", found)
	}
	const firstKey = "first"
	nativeRequest := taskInput(firstKey)
	nativeRequest.Target.ID = httpAgent
	nativeID := f.submit(alice, nativeRequest)
	if replay := f.submit(rotatedKey, nativeRequest); replay != nativeID {
		t.Fatalf("rotated Key returned task %s, want %s", replay, nativeID)
	}
	if separate := f.submit(otherLineage, nativeRequest); separate == nativeID {
		t.Fatal("an independent Key lineage reused a task")
	}
	if separate := unpack[map[string]string](t, f.want(202, "POST", "/tasks", alice, "bob", nativeRequest))["task_id"]; separate == nativeID {
		t.Fatal("another user reused a task")
	}
	f.want(404, "GET", "/tasks/"+nativeID, otherLineage, "alice", nil)
	f.want(404, "GET", "/tasks/"+nativeID, otherProject, "alice", nil)
	f.want(404, "GET", "/tasks/"+nativeID, otherWorkspace, "alice", nil)
	f.want(404, "GET", "/agents", alice, "alice", nil)
	f.want(404, "GET", "/workbench/targets", alice, "alice", nil)
	f.want(404, "POST", "/workbench/tasks", alice, "alice", nativeRequest)
	f.want(400, "POST", "/tasks", alice, "alice", map[string]any{
		"target": WorkbenchTaskTarget{Type: "agent", ID: testAgent}, "input": struct{}{}, "idempotency_key": "scope-override", "workspace_id": "other",
	})
	checkFault(t, f.want(404, "POST", "/tasks", otherProject, "alice", nativeRequest), "not_found")
	const leases = "/resources/leases"
	leaseBody := map[string]string{"node_id": node, "idempotency_key": "a2a-resource"}
	lease := unpack[ResourceLease](t, f.want(201, "POST", leases, alice, "alice", leaseBody))
	if again := unpack[ResourceLease](t, f.want(201, "POST", leases, rotatedKey, "alice", leaseBody)); again.ID != lease.ID {
		t.Fatalf("rotated Key returned lease %s, want %s", again.ID, lease.ID)
	}
	leasePath := leases + "/" + lease.ID
	f.want(404, "GET", leasePath, otherLineage, "alice", nil)
	f.want(404, "GET", leasePath, otherProject, "alice", nil)
	f.want(404, "GET", leasePath, otherWorkspace, "alice", nil)
	f.want(404, "GET", leasePath, alice, "bob", nil)
	f.want(400, "POST", leases, alice, "alice", map[string]string{"node_id": node, "idempotency_key": "override", "workspace_id": "beta"})
	f.want(200, "POST", leasePath+"/release", rotatedKey, "alice", map[string]any{"lease_version": lease.LeaseVersion, "reclaimed": true})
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
	native := unpack[a2aTask](t, f.a2aResult(200, 0, alice, "alice", "GetTask", get(nativeID)))
	if native.ID != nativeID || native.ContextID != nativeID {
		t.Fatalf("HTTP task missing from A2A: %+v", native)
	}
	nativeList := unpack[a2aListResponse](t, f.a2aResult(200, 0, rotatedKey, "alice", "ListTasks", map[string]string{"contextId": native.ContextID}))
	if len(nativeList.Tasks) != 1 || nativeList.Tasks[0].ID != nativeID {
		t.Fatalf("HTTP task missing from the A2A conversation: %+v", nativeList)
	}
	f.a2aResult(200, -32001, otherLineage, "alice", "GetTask", get(nativeID))
	f.a2aResult(401, -32000, "", "", "GetTask", get(nativeID))
	if cancelled := unpack[a2aTask](t, f.a2aResult(200, 0, rotatedKey, "alice", "CancelTask", get(nativeID))); cancelled.Status.State != "TASK_STATE_CANCELED" {
		t.Fatalf("A2A did not cancel the HTTP task: %+v", cancelled)
	}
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
	replay := unpack[sendResult](t, f.a2aResult(200, 0, rotatedKey, "alice", "SendMessage", replayMessage)).Task
	if replay.ID != first.ID || replay.ContextID != first.ContextID {
		t.Fatalf("A2A replay through a rotated Key changed task or context: %+v", replay)
	}
	if fromHTTP := f.task(alice, first.ID); fromHTTP.ID != first.ID || fromHTTP.ProjectID != scope.ProjectID || fromHTTP.WorkspaceID != scope.WorkspaceID {
		t.Fatalf("A2A task missing from HTTP: %+v", fromHTTP)
	}
	f.want(404, "GET", "/tasks/"+first.ID, otherProject, "alice", nil)
	f.a2aResult(200, -32602, alice, "alice", "SendMessage", a2aTestMessage("first", "", "", `[{"text":"different"}]`))
	for _, requester := range [][2]string{{alice, "bob"}, {otherProject, "alice"}, {otherWorkspace, "alice"}, {otherLineage, "alice"}} {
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
		a := unpack[map[string]assignment](t, f.want(200, "POST", "/nodes/"+node+"/claim", worker, "",
			map[string]string{"task_id": id, "request_id": request}))["assignment"]
		f.loadTaskResources(node, worker, a)
		return a
	}
	initial := claim(first.ID, "initial")
	if initial.TaskID != first.ID || initial.AgentID != testAgent || initial.Capability != "work" || len(initial.Tools) != 1 || initial.Tools[0] != "records.read" ||
		string(initial.Input) != `{"parts":`+parts+`}` {
		t.Fatalf("unexpected assignment input: %+v %s", initial, initial.Input)
	}
	args := map[string]any{"arguments": map[string]string{"record": "example"}}
	grant := unpack[ToolGrant](t, f.want(200, "POST", "/nodes/"+node+"/attempts/"+initial.AttemptID+"/tool-grants", worker, "", map[string]any{
		"lease_version": initial.LeaseVersion, "call_id": "read-record", "tool_id": "records.read", "arguments": args["arguments"],
	}))
	grantPath := "/tool-grants/" + grant.ID + "/consume"
	f.want(404, "POST", grantPath, otherLineage, "alice", args)
	f.want(404, "POST", grantPath, otherProject, "alice", args)
	f.want(404, "POST", grantPath, otherWorkspace, "alice", args)
	f.want(404, "POST", grantPath, alice, "bob", args)
	f.want(200, "POST", grantPath, rotatedKey, "alice", args)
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
	beat := unpack[nodeHeartbeat](t, f.beat("/nodes/"+node, worker, nil))
	if len(beat.Assignments) != 1 || !beat.Assignments[0].CancelRequested {
		t.Fatalf("worker did not receive cancellation: %+v", beat.Assignments)
	}
	checkFault(t, f.finish(409, node, worker, running, "succeeded", "ref:late"), "stale_lease")
	f.finish(200, node, worker, running, "cancelled", "")
	if view := unpack[a2aTask](t, f.a2aResult(200, 0, alice, "alice", "GetTask", get(second.ID))); view.Status.State != "TASK_STATE_CANCELED" {
		t.Fatalf("task never reached canceled: %+v", view)
	}
	ready := unpack[sendResult](t, f.a2aResult(200, 0, alice, "alice", "SendMessage",
		a2aTestMessage("after-reclaim", "", "", `[{"text":"next"}]`))).Task
	if next := claim(ready.ID, "seat-reclaimed"); next.TaskID != ready.ID {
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
	releaseExec(t, db, `DELETE FROM gateway_project_agents WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3`, scope.WorkspaceID, scope.ProjectID, testAgent)
	cardResponse(404, alice, "alice")
	f.a2aResult(200, -32001, alice, "alice", "SendMessage", newMessage, func(r *http.Request) { r.URL.Path += "/" })
	releaseExec(t, db, `UPDATE gateway_keys SET revoked_at=clock_timestamp() WHERE id=$1`, ownerKey.Key.ID)
	f.a2aResult(401, -32000, alice, "alice", "GetTask", get(first.ID))
}
