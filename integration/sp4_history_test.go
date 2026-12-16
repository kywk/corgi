package integration

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func sp4HistoryRequest(t *testing.T, a api, path string, body object) *http.Request {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), "POST", a.base+path, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	req.Header.Set("Content-Type", "application/json")
	return req
}

func sp4HistoryMCP(t *testing.T, a api, p project, id string, status int) {
	t.Helper()
	const version = "2026-07-28"
	meta := object{sdk.MetaKeyProtocolVersion: version, sdk.MetaKeyClientInfo: object{"name": "history", "version": "1"}, sdk.MetaKeyClientCapabilities: object{"extensions": object{"io.modelcontextprotocol/tasks": object{}}}}
	req := sp4HistoryRequest(t, a, spRoot(p)+"/mcp", object{"jsonrpc": "2.0", "id": 1, "method": "tasks/get", "params": object{"_meta": meta, "taskId": id}})
	req.Header.Set("Mcp-Protocol-Version", version)
	req.Header.Set("Mcp-Method", "tasks/get")
	req.Header.Set("Accept", "application/json, text/event-stream")
	res, err := a.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	expect(t, "MCP HTTP", res.StatusCode, status)
	data, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if status == 200 {
		if !bytes.Contains(data, []byte(id)) || !bytes.Contains(data, []byte("fixture result")) {
			t.Fatal("missing MCP result")
		}
	} else if bytes.Contains(data, []byte(id)) || bytes.Contains(data, []byte("fixture result")) {
		t.Fatal("leaked MCP result")
	}
}

func sp4ReadResult(t *testing.T, a api, path, id string) string {
	t.Helper()
	result := readJSON[struct {
		ID, ContextID string
		Artifacts     []struct {
			Parts []struct{ Data struct{ Summary string } }
		}
	}](t, a.want(t, 200, "GET", path+"/"+id, nil))
	if result.ID != id || result.ContextID == "" || len(result.Artifacts) != 1 || len(result.Artifacts[0].Parts) != 1 || result.Artifacts[0].Parts[0].Data.Summary != "fixture result" {
		t.Fatal("lost original task, context or result")
	}
	return result.ContextID
}

func TestSP4HistoryAC15Access(t *testing.T) {
	f := newSPExecutionFixture(t)
	foreign := sp4Target(t, f).consumer
	p := f.create(t, "history")
	f.enable(t, p, "writer")
	pin := func() availabilityAgent {
		return f.state(t, p, "PARTIALLY_AVAILABLE", 1, 1, "writer", "reviewer")["writer"]
	}
	id := f.send(t, p, pin(), "history-a")
	f.finish(t, p, id)
	path := p.httpPath("writer") + "/tasks"
	task := path + "/" + id
	original := sp4ReadResult(t, f.caller, path, id)
	sp4Move(t, f, p, workspace, otherWorkspace)
	expect(t, "A1 context in B2", sp4ReadResult(t, f.caller, path, id), original)
	sp4HistoryMCP(t, f.caller, p, id, 200)
	sp4HistoryMCP(t, foreign, p, id, 404)
	foreign.want(t, 404, "GET", task, nil)
	target := f.h.admin
	target.actor = "fixture-target"
	target.want(t, 404, "GET", "/v1/admin/tasks/"+id, nil)
	f.caller.want(t, 404, "POST", task+":cancel", object{})
	push := f.caller.want(t, 400, "GET", task+"/pushNotificationConfigs", nil)
	if !bytes.Contains(bytes.ToLower(push.body), []byte("push")) {
		t.Fatal("unexpected subscription rejection")
	}
	worker := sp4Prepare(t, f, p, otherWorkspace)
	second := f.send(t, p, pin(), "history-b")
	node := sp4Worker(p, 2)
	finishFixtureTask(t, worker, node, claimFixtureTask(t, worker, node, second), "succeeded")
	sp4Move(t, f, p, otherWorkspace, workspace)
	expect(t, "A1 context in A3", sp4ReadResult(t, f.caller, path, id), original)
	sp4ReadResult(t, f.caller, path, second)
	page := readJSON[struct{ Tasks []struct{ ID string } }](t, f.caller.want(t, 200, "GET", path, nil))
	if len(page.Tasks) != 2 || page.Tasks[0].ID != second || page.Tasks[1].ID != id {
		t.Fatal("missing cross-epoch history")
	}
	sp4Prepare(t, f, p, workspace)
	msg := spMessage(pin(), "old-context")
	msg["contextId"] = original
	f.caller.want(t, 404, "POST", spRoot(p)+"/messages:send", msg)
	msg["taskId"] = id
	f.caller.want(t, 404, "POST", spRoot(p)+"/messages:send", msg)
	sp4ReadResult(t, f.caller, path, id)

	admin := f.h.admin
	peer := f.caller
	body := admin.keyBody(t, "same-client", f.parent)
	body["accessClient"] = spSource
	peer.token = readJSON[consumerEventKey](t, admin.want(t, 201, "POST", workspaceKeys(workspace), body)).Token
	peer.want(t, 200, "GET", spRoot(p), nil)
	peer.want(t, 404, "GET", task, nil)
	empty := readJSON[struct{ Tasks []object }](t, peer.want(t, 200, "GET", path, nil))
	if len(empty.Tasks) != 0 {
		t.Fatal("another lineage listed historical data")
	}
	grant := f.creatorGrant(t, p)
	grant = f.changeGrant(t, p, grant, spGrantChange(grant, false, true, false, false))
	f.caller.want(t, 404, "GET", task, nil)
	sp4HistoryMCP(t, f.caller, p, id, 404)
	f.changeGrant(t, p, grant, spGrantChange(grant, false, false, false, false))
	sp4ReadResult(t, f.caller, path, id)
	update := func(gs []object) {
		t.Helper()
		admin.want(t, 200, "PATCH", workspaceKeys(workspace)+"/"+f.lineage, object{"revision": admin.revision(t, workspace), "grants": gs})
		f.caller.want(t, 404, "GET", task, nil)
	}
	gs := grants(f.parent.id)
	gs[0]["targets"] = []string{"reviewer"}
	update(gs)
	gs = grants(f.parent.id)
	gs[0]["actions"] = []string{"discover", "invoke"}
	update(gs)
	update([]object{})
}

func TestSP4HistoryAC16Stream(t *testing.T) {
	f := newSPExecutionFixture(t)
	sp4Target(t, f)
	p := f.create(t, "stream")
	sp4Price(t, f, 1000)
	f.enable(t, p, "writer")
	pin := f.state(t, p, "PARTIALLY_AVAILABLE", 1, 1, "writer", "reviewer")["writer"]
	req := sp4HistoryRequest(t, f.caller, spRoot(p)+"/messages:stream", spMessage(pin, "in-flight"))
	client := *f.caller.client
	client.Timeout = 15 * time.Second
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	expect(t, "stream status", res.StatusCode, 200)
	scanner := bufio.NewScanner(res.Body)
	next := func() object {
		t.Helper()
		for scanner.Scan() {
			if data, ok := bytes.CutPrefix(scanner.Bytes(), []byte("data: ")); ok {
				var event object
				if err := json.Unmarshal(data, &event); err != nil {
					t.Fatal(err)
				}
				return event
			}
		}
		t.Fatalf("stream ended early: %v", scanner.Err())
		return nil
	}
	id, _ := next()["taskId"].(string)
	if id == "" {
		t.Fatal("missing stream task ID")
	}
	node := f.workers[p.id]
	job := sp4Job{workspace, 1, 1000, pin, id, node}
	work := claimFixtureTask(t, node, spWorker(p), id)
	job.check(t, f, p, "running")
	sp4Totals(t, f, 1, 1, 1, 0, 0)
	sp4Move(t, f, p, workspace, otherWorkspace)
	job.check(t, f, p, "running")
	sp4Totals(t, f, 1, 1, 1, 0, 0)
	finishFixtureTask(t, node, spWorker(p), work, "succeeded")
	job.check(t, f, p, "succeeded")
	sp4Totals(t, f, 1, 1, 0, 1, 1000)
	for {
		e := next()
		if e["taskId"] != id {
			t.Fatal("stream changed task")
		}
		if e["status"] == "completed" {
			output, _ := e["output"].(object)
			if output["summary"] != "fixture result" {
				t.Fatal("lost output")
			}
			break
		}
	}
}
