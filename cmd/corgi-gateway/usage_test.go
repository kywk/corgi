package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"strings"
	"testing"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/dataplane/a2a"
	"github.com/whippet/corgi/internal/identity"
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

// lastUsage reads a stream to its end and returns the content of the last event.
func lastUsage(t *testing.T, s *corgi.EventStream) corgi.Object {
	t.Helper()
	defer s.Close()
	var last corgi.Object
	for {
		event, err := s.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		last = event
	}
	for _, kind := range []string{"task", "statusUpdate"} {
		if v, ok := last[kind].(map[string]any); ok {
			return v
		}
	}
	return last
}

func TestOutboundUsage(t *testing.T) {
	f := newMountFixture(t)
	node := f.agent(`{"alias":"node","name":"N","connectionMode":"outbound","role":"worker"}`)
	f.publish("upstreamAgent", node)
	w := f.connect(node, "worker")
	c, agent := f.sdk("node")

	id := f.sendAs("node", "m1", "")["id"].(string)
	p, _ := w.request()
	subscribed, err := c.SubscribeToTask(t.Context(), agent, id)
	if err != nil {
		t.Fatal(err)
	}
	w.event(p, "completed", reported)
	checkUsage(t, "SubscribeToTask", lastUsage(t, subscribed))
	f.checkUsageEverywhere("node", id)

	streamed, err := c.StreamMessage(t.Context(), agent, message("m2", ""))
	if err != nil {
		t.Fatal(err)
	}
	p, _ = w.request()
	w.event(p, "completed", reported)
	checkUsage(t, "SendStreamingMessage", lastUsage(t, streamed))

	for name, tc := range map[string]struct {
		state string
		usage any
	}{
		"none":     {"completed", nil},
		"invalid":  {"completed", map[string]any{"estimatedCost": "-1", "currency": "USD"}},
		"rejected": {"completed", map[string]any{"modelProfile": "a\x00b", "estimatedCost": "1", "currency": "USD"}},
		"failed":   {"failed", reported[a2a.UsageURI]},
	} {
		id := f.sendAs("node", "m-"+name, "")["id"].(string)
		p, _ := w.request()
		w.event(p, tc.state, map[string]any{a2a.UsageURI: tc.usage})
		task, err := c.GetTask(t.Context(), agent, id)
		if err != nil {
			t.Fatal(err)
		}
		metadata, _ := task["metadata"].(map[string]any)
		state, _ := task["status"].(map[string]any)
		if _, found := metadata[a2a.UsageURI]; found || state["state"] != "TASK_STATE_"+strings.ToUpper(tc.state) {
			t.Fatalf("%s: %v", name, task)
		}
	}
}

// Each paused state must leave past messages recoverable and nothing else.
func TestRecoverWhilePaused(t *testing.T) {
	f := newMountFixture(t)
	ctx, scope := t.Context(), catalog.Scope{WorkspaceID: "w", ProjectID: projectID}
	node := f.agent(`{"alias":"node","name":"N","connectionMode":"outbound","role":"worker"}`)
	f.publish("upstreamAgent", node)
	w := f.connect(node, "worker")
	c, agent := f.sdk("node")

	first := f.sendAs("node", "first", "")
	id := first["id"].(string)
	p, _ := w.request()
	w.event(p, "input-required", nil)
	f.sendAs("node", "supplement", fmt.Sprintf(`,"taskId":%q,"contextId":%q`, id, first["contextId"]))
	p, _ = w.request()
	w.event(p, "completed", reported)

	found := func(state string) {
		t.Helper()
		for _, key := range []string{"first", "supplement"} {
			task, err := c.RecoverTask(ctx, agent, key)
			if err != nil || task["id"] != id {
				t.Fatalf("%s: %s = %v, %v", state, key, task, err)
			}
			full, err := c.GetTask(ctx, agent, id)
			if err != nil {
				t.Fatal(state, err)
			}
			checkUsage(t, state, full)
		}
	}
	unknown := func(state string, resolves bool) {
		t.Helper()
		if task, err := c.RecoverTask(ctx, agent, "never sent"); task != nil || (err == nil) != resolves {
			t.Fatalf("%s: unknown = %v, %v", state, task, err)
		}
	}
	found("available")
	unknown("available", true)

	if err := f.g.catalog.SetAgentEnabled(ctx, scope, node, false); err != nil {
		t.Fatal(err)
	}
	found("member disabled")
	unknown("member disabled", true)
	if _, err := c.GetCard(ctx, agent); err == nil {
		t.Fatal("a paused alias serves its card")
	}
	if _, err := c.SendMessage(ctx, agent, message("new", "")); err == nil {
		t.Fatal("a paused alias accepted a message")
	}
	if task, err := c.GetTaskByMessageID(ctx, agent, "first"); err == nil {
		t.Fatalf("lookup without a card = %v", task)
	}
	if err := f.g.catalog.SetAgentEnabled(ctx, scope, node, true); err != nil {
		t.Fatal(err)
	}

	set := func(sql string) {
		t.Helper()
		if tag, err := f.g.pool.Exec(ctx, sql); err != nil || tag.RowsAffected() == 0 {
			t.Fatal(sql, tag, err)
		}
	}
	set(`UPDATE scheduler_agent_credentials SET revoked_at=clock_timestamp()`)
	found("credential revoked")
	unknown("credential revoked", true)

	set(`UPDATE catalog_published_targets SET enabled=false`)
	found("target disabled")
	unknown("target disabled", false)
	set(`UPDATE catalog_published_targets SET enabled=true`)

	f.author.call("PUT", mountProject+"/upstream-agents/"+node, `{"capacity":3,"expectedRevision":1}`, 200)
	made := f.author.call("POST", mountProject+"/reviews", `{"targetType":"upstreamAgent","targetId":"`+node+`","revision":2,"action":"publish","reason":"go"}`, 201)
	f.reviewer.call("POST", mountProject+"/reviews/"+made["reviewId"].(string)+"/approve", `{"reason":"ok"}`, 200)
	found("new version")

	other, err := f.g.ids.IssueKey(ctx, otherClient(t, f))
	if err != nil {
		t.Fatal(err)
	}
	stranger := corgi.NewClient(f.srv.URL, other)
	if task, _ := stranger.RecoverTask(ctx, agent, "first"); task != nil {
		t.Fatalf("another client recovered %v", task)
	}
	set(`UPDATE identity_api_keys SET revoked_at=clock_timestamp() WHERE key_id='key'`)
	if task, err := c.RecoverTask(ctx, agent, "first"); err == nil {
		t.Fatalf("a revoked key recovered %v", task)
	}
}

func TestRecoverPausedGroup(t *testing.T) {
	f := newMountFixture(t)
	ctx, scope := t.Context(), catalog.Scope{WorkspaceID: "w", ProjectID: projectID}
	up := newMountUpstream(t)
	node := f.agent(`{"alias":"node","name":"N","connectionMode":"outbound","role":"worker"}`)
	remote := f.agent(`{"alias":"remote","name":"R","connectionMode":"direct","role":"worker","cardUrl":"` + up.URL + `/card"}`)
	f.publish("upstreamAgent", remote)
	group := f.author.call("POST", mountProject+"/groups", `{"alias":"team","name":"T","agentIds":["`+node+`"]}`, 201)["id"].(string)
	f.publish("group", group)
	f.connect(node, "worker")
	id := f.sendAs("team", "in group", "")["id"]
	f.sendAs("remote", "to direct", "")

	if _, err := f.g.pool.Exec(ctx, `UPDATE catalog_agent_groups SET enabled=false`); err != nil {
		t.Fatal(err)
	}
	c, agent := f.sdk("team")
	for _, memberEnabled := range []bool{true, false} {
		if err := f.g.catalog.SetAgentEnabled(ctx, scope, node, memberEnabled); err != nil {
			t.Fatal(err)
		}
		if task, err := c.RecoverTask(ctx, agent, "in group"); err != nil || task["id"] != id {
			t.Fatal(memberEnabled, task, err)
		}
		if task, err := c.RecoverTask(ctx, agent, "never sent"); err != nil || task != nil {
			t.Fatal(memberEnabled, task, err)
		}
	}
	_, agent = f.sdk("remote")
	for _, enabled := range []bool{true, false} {
		if err := f.g.catalog.SetAgentEnabled(ctx, scope, remote, enabled); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"to direct", "never sent"} {
			if task, err := c.RecoverTask(ctx, agent, key); err == nil {
				t.Fatalf("direct, enabled=%v: %s = %v", enabled, key, task)
			}
		}
	}
}

func otherClient(t *testing.T, f *mountFixture) identity.APIKey {
	t.Helper()
	ref := identity.ClientRef{WorkspaceID: "w", ClientID: "ac_other"}
	if err := f.g.ids.PutClient(t.Context(), identity.AccessClient{WorkspaceID: "w", ClientID: ref.ClientID, Name: "O", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := f.g.ids.ReplaceGrants(t.Context(), ref, []string{projectID}); err != nil {
		t.Fatal(err)
	}
	return identity.APIKey{ClientRef: ref, KeyID: "other", Projects: []string{projectID}}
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

func TestDirectUsage(t *testing.T) {
	f := newMountFixture(t)
	up := newMountUpstream(t)
	up.handler = usageUpstream{up}
	remote := f.agent(`{"alias":"remote","name":"R","connectionMode":"direct","role":"worker","cardUrl":"` + up.URL + `/card"}`)
	f.publish("upstreamAgent", remote)

	task := f.sendAs("remote", "m1", "")
	checkUsage(t, "SendMessage", task)
	f.checkUsageEverywhere("remote", task["id"].(string))

	raw := string(f.consumerWith("POST", projectID+"/agents/remote/http/v1/message:stream", `{"message":{"messageId":"m2","role":"ROLE_USER","parts":[{"data":{}}]}}`, a2a.UsageURI, 200))
	if strings.Contains(raw, "forged") || strings.Count(raw, `"attemptId"`) != 1 || strings.Count(raw, a2a.UsageURI) != 1 {
		t.Fatalf("stream = %s", raw)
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
