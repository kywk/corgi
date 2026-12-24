package main

import (
	"context"
	"encoding/json"
	"iter"
	"strings"
	"testing"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/dataplane/a2a"
	"github.com/whippet/corgi/internal/scheduler/outbound"
	corgi "github.com/whippet/corgi/sdks/go"
)

// reported leaves the output tokens out and reports zero input tokens.
var reported = map[string]any{a2a.UsageURI: map[string]any{"modelProfile": "model-a", "inputTokens": 0, "estimatedCost": "0.0125", "currency": "USD"}}

func (f *mountFixture) sdk(alias string) (*corgi.Client, corgi.Agent) {
	f.t.Helper()
	c := corgi.NewClient(f.srv.URL, f.apiKey)
	return c, corgi.Agent{Alias: alias, CardURL: f.srv.URL + "/v1/projects/" + projectID + "/agents/" + alias + "/.well-known/agent-card.json"}
}

func message(id, extra string) corgi.Object {
	var out corgi.Object
	raw := `{"configuration":{"returnImmediately":true},"message":{"messageId":"` + id + `","role":"ROLE_USER","parts":[{"data":{"q":1}}]` + extra + `}}`
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		panic(err)
	}
	return out
}

func (f *mountFixture) sendAs(alias, id, extra string) corgi.Object {
	f.t.Helper()
	c, agent := f.sdk(alias)
	out, err := c.SendMessage(f.t.Context(), agent, message(id, extra))
	if err != nil {
		f.t.Fatal(err)
	}
	task, _ := out["task"].(map[string]any)
	return task
}

func checkUsage(t *testing.T, where string, task corgi.Object) {
	t.Helper()
	used := corgi.ReportedUsage(task)
	if used == nil || used.AttemptID == "" || used.ModelProfile != "model-a" || used.EstimatedCost != "0.0125" || used.Currency != "USD" ||
		used.InputTokens == nil || *used.InputTokens != 0 || used.OutputTokens != nil {
		t.Fatalf("%s: usage = %+v in %v", where, used, task)
	}
}

// rpc calls the JSON-RPC interface and returns its result.
func (f *mountFixture) rpc(alias, method string, params any) corgi.Object {
	f.t.Helper()
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	raw := f.consumerWith("POST", projectID+"/agents/"+alias+"/a2a", string(body), a2a.UsageURI, 200)
	var out struct{ Result corgi.Object }
	if err := json.Unmarshal(raw, &out); err != nil || out.Result == nil {
		f.t.Fatalf("%s: %s %v", method, raw, err)
	}
	return out.Result
}

func firstTask(list corgi.Object) corgi.Object {
	tasks, _ := list["tasks"].([]any)
	if len(tasks) == 0 {
		return nil
	}
	task, _ := tasks[0].(map[string]any)
	return task
}

func (f *mountFixture) checkUsageEverywhere(alias, id string) {
	f.t.Helper()
	c, agent := f.sdk(alias)
	task, err := c.GetTask(f.t.Context(), agent, id)
	if err != nil {
		f.t.Fatal(err)
	}
	checkUsage(f.t, "GetTask", task)
	checkUsage(f.t, "JSON-RPC GetTask", f.rpc(alias, "GetTask", map[string]any{"id": id}))
	checkUsage(f.t, "JSON-RPC ListTasks", firstTask(f.rpc(alias, "ListTasks", map[string]any{})))
	path := projectID + "/agents/" + alias + "/http/v1/tasks"
	var list corgi.Object
	if err := json.Unmarshal(f.consumerWith("GET", path, "", a2a.UsageURI, 200), &list); err != nil {
		f.t.Fatal(err)
	}
	checkUsage(f.t, "ListTasks", firstTask(list))
	for _, plain := range []string{string(f.consumer("GET", path+"/"+id, "", 200)), string(f.consumerWith("GET", path, "", "", 200))} {
		if strings.Contains(plain, a2a.UsageURI) {
			f.t.Fatalf("usage without negotiation: %s", plain)
		}
	}
}

// usageUpstream also puts usage where only the Gateway may write it.
type usageUpstream struct{ *mountUpstream }

func (u usageUpstream) result(r *sdk.SendMessageRequest) *sdk.Task {
	part := sdk.NewDataPart(map[string]any{"ok": true})
	part.Metadata = map[string]any{a2a.UsageURI: "forged"}
	return &sdk.Task{ID: "up", ContextID: "up-context", Status: sdk.TaskStatus{State: sdk.TaskStateCompleted},
		Artifacts: []*sdk.Artifact{{ID: "a", Parts: sdk.ContentParts{part}, Metadata: map[string]any{a2a.UsageURI: "forged"}}}, Metadata: reported}
}

func (u usageUpstream) SendMessage(_ context.Context, r *sdk.SendMessageRequest) (sdk.SendMessageResult, error) {
	return u.result(r), nil
}

func (u usageUpstream) SendStreamingMessage(_ context.Context, r *sdk.SendMessageRequest) iter.Seq2[sdk.Event, error] {
	return func(yield func(sdk.Event, error) bool) {
		done := u.result(r)
		working := *done
		working.Status.State, working.Artifacts = sdk.TaskStateWorking, nil
		working.Metadata = map[string]any{a2a.UsageURI: "forged"}
		if yield(&working, nil) && yield(&sdk.TaskArtifactUpdateEvent{TaskID: "up", ContextID: "up-context", Artifact: done.Artifacts[0]}, nil) {
			yield(&sdk.TaskStatusUpdateEvent{TaskID: "up", ContextID: "up-context", Status: done.Status, Metadata: reported}, nil)
		}
	}
}

func TestDelegatedUsage(t *testing.T) {
	f := newMountFixture(t)
	boss := f.agent(`{"alias":"boss","name":"B","connectionMode":"outbound","role":"manager"}`)
	node := f.agent(`{"alias":"node","name":"N","connectionMode":"outbound","role":"worker"}`)
	up := newMountUpstream(t)
	up.handler = usageUpstream{up}
	remote := f.agent(`{"alias":"remote","name":"R","connectionMode":"direct","role":"worker","cardUrl":"` + up.URL + `/card"}`)
	for _, id := range []string{boss, node, remote} {
		f.publish("upstreamAgent", id)
	}
	manager, w := f.connect(boss, "manager"), f.connect(node, "worker")
	w.read(outbound.FrameAck)
	f.sendAs("boss", "m1", "")
	p, _ := manager.request()
	for alias, target := range map[string]string{"node": node, "remote": remote} {
		manager.delegate(p.TaskID, target)
		if alias == "node" {
			work, _ := w.request()
			w.event(work, "completed", reported)
		}
		f.checkUsageEverywhere(alias, manager.child())
	}
	var rows int
	if err := f.g.pool.QueryRow(t.Context(), `SELECT count(*) FROM billing_cost_ledger WHERE source='usage_ext' AND input_tokens=0 AND output_tokens IS NULL`).Scan(&rows); err != nil || rows != 2 {
		t.Fatal(rows, err)
	}
}
