package integration

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"
)

func wantChildTaskError(t *testing.T, caller api, status int, code, method, url string, body any) {
	t.Helper()
	out := readJSON[struct {
		Error struct{ Code, TraceID string }
	}](t, caller.want(t, status, method, url, body))
	expect(t, method+" "+url+" error code", out.Error.Code, code)
	if out.Error.TraceID == "" {
		t.Errorf("%s %d %s missing traceId", method, status, code)
	}
}

func TestSP7AliasTaskAccess(t *testing.T) {
	f := newSPExecutionFixture(t)
	sp4Target(t, f)
	b := f.create(t, "team-b")
	f.prepare(t, b, "alternate")
	f.configure(t, b, "writer", "alternate", true)
	pin := f.state(t, b, "PARTIALLY_AVAILABLE", 1, 1, "writer", "reviewer")["writer"]
	path := spRoot(b) + "/requirements/writer/tasks/"
	id := f.send(t, b, pin, "m-1")
	check := func(id, method, status string) {
		t.Helper()
		url := path + id
		var body any
		if method == "POST" {
			url += ":cancel"
			body = object{}
		}
		r := readJSON[struct {
			TaskID, ContextID, Status string
			Output                    struct{ Summary string }
		}](t, f.caller.want(t, 200, method, url, body))
		if r.TaskID != id || r.ContextID == "" || r.Status != status || status == "completed" && r.Output.Summary != "fixture result" {
			t.Fatalf("unexpected task %+v", r)
		}
	}
	wantChildTaskError(t, f.caller, 404, "task_not_found", "POST", path+id, object{})
	wantChildTaskError(t, f.caller, 400, "invalid_request", "POST", path+id+":cancel", object{"alias": "alternate"})
	check(id, "GET", "queued")
	for _, name := range []string{"alternate", "reviewer"} {
		wantChildTaskError(t, f.caller, 404, "task_not_found", "GET", spRoot(b)+"/requirements/"+name+"/tasks/"+id, nil)
	}
	check(id, "POST", "canceled")
	check(id, "POST", "canceled")
	check(id, "GET", "canceled")
	done := f.send(t, b, pin, "m-2")
	f.finish(t, b, done)
	before := f.counts(t, b)
	check(done, "GET", "completed")
	check(done, "POST", "completed")
	f.checkCounts(t, b, before)
	other := f.create(t, "team-c")
	wantChildTaskError(t, f.caller, 404, "task_not_found", "GET", spRoot(other)+"/requirements/writer/tasks/"+done, nil)
	peer := f.caller
	body := f.h.admin.keyBody(t, "peer", f.parent)
	body["accessClient"] = spSource
	peer.token = readJSON[consumerEventKey](t, f.h.admin.want(t, 201, "POST", workspaceKeys(workspace), body)).Token
	wantChildTaskError(t, peer, 404, "task_not_found", "GET", path+done, nil)
	grant := f.creatorGrant(t, b)
	grant = f.changeGrant(t, b, grant, spGrantChange(grant, false, true, false, false))
	wantChildTaskError(t, f.caller, 403, "project_inaccessible", "GET", path+done, nil)
	f.changeGrant(t, b, grant, spGrantChange(grant, false, false, false, false))
	f.prepare(t, b, "writer")
	f.configure(t, b, "writer", "writer", true)
	conflict := func(reason string) {
		t.Helper()
		wantChildTaskError(t, f.caller, 409, reason, "GET", path+done, nil)
		wantChildTaskError(t, f.caller, 409, reason, "POST", path+done+":cancel", object{})
	}
	conflict("task_binding_changed")
	sp4Move(t, f, b, workspace, otherWorkspace)
	conflict("task_project_transferred")
}

// Each SDK starts after completion with no in-memory binding or task state.
func TestSP7RestartAC20(t *testing.T) {
	if os.Getenv("CORGI_TEST_LIVE_SDK") != "1" {
		t.Skip("set CORGI_TEST_LIVE_SDK=1 to run the SP7 examples")
	}
	for _, lang := range []string{"go", "java", "node"} {
		t.Run(lang, func(t *testing.T) {
			f := newSPExecutionFixture(t)
			external := "restart-" + lang
			p := f.create(t, external)
			f.prepare(t, p, "alternate")
			f.configure(t, p, "writer", "alternate", true)
			pin := f.state(t, p, "PARTIALLY_AVAILABLE", 1, 1, "writer", "reviewer")["writer"]
			done := f.send(t, p, pin, "finished")
			f.finish(t, p, done)
			queued := f.send(t, p, pin, "queued")
			before := f.counts(t, p)
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			cmd := subprojectExample(ctx, lang, f.h.proxy.base, f.token, external, "0")
			cmd.Env = append(cmd.Env, "CORGI_SP7_TASK_ID="+done, "CORGI_SP7_CANCEL_ID="+queued)
			out, err := cmd.CombinedOutput()
			if err != nil || !bytes.Contains(out, []byte("SP7_OK")) || bytes.Contains(out, []byte(f.token)) {
				t.Fatalf("restart %v: %s", err, bytes.ReplaceAll(out, []byte(f.token), []byte("[redacted]")))
			}
			path := spRoot(p) + "/requirements/writer/tasks/"
			for _, suffix := range []string{done, done + "/receipt:verify", queued + ":cancel"} {
				if f.h.proxy.count(path+suffix, 200) == 0 {
					t.Fatalf("missing successful request %s", suffix)
				}
			}
			f.checkCounts(t, p, before)
		})
	}
}

// A terminal cancel may return status without granting read access. Read-only
// keys cannot cancel or resume even if they know the exact task selector.
func TestSP7TaskActionBoundaries(t *testing.T) {
	f := newSPExecutionFixture(t)
	p := f.create(t, "limited")
	f.enable(t, p, "writer")
	id := f.send(t, p, sp6Pin(t, f, p), "limited")
	f.finish(t, p, id)
	path := spRoot(p) + "/requirements/writer/tasks/" + id
	receipt := readJSON[object](t, f.caller.want(t, 200, "GET", path, nil))["executionReceipt"]
	if receipt == nil {
		t.Fatal("missing completion evidence")
	}
	before := f.counts(t, p)
	set := func(actions ...string) {
		t.Helper()
		gs := grants(f.parent.id)
		gs[0]["actions"] = actions
		admin := f.h.admin
		admin.want(t, 200, "PATCH", workspaceKeys(workspace)+"/"+f.lineage, object{"revision": admin.revision(t, workspace), "grants": gs})
	}
	set("discover", "read")
	wantChildTaskError(t, f.caller, 403, "task_action_denied", "POST", path+":cancel", object{})
	wantChildTaskError(t, f.caller, 403, "task_action_denied", "POST", path+"/tool-results", object{})
	set("discover", "invoke", "cancel")
	wantChildTaskError(t, f.caller, 403, "task_action_denied", "GET", path, nil)
	wantChildTaskError(t, f.caller, 403, "task_action_denied", "GET", path+"/resources", nil)
	wantChildTaskError(t, f.caller, 403, "task_action_denied", "POST", path+"/receipt:verify", receipt)
	got := readJSON[object](t, f.caller.want(t, 200, "POST", path+":cancel", object{}))
	if len(got) != 3 || got["status"] != "completed" || got["taskId"] != id || got["contextId"] == nil {
		t.Fatal("cancel leaked data or changed the task")
	}
	for _, suffix := range []string{"/tool-grants/parent-grant/consume", "/resources/leases", "/registrations", "/workflow-runs"} {
		wantError(t, f.caller, 404, "project_inaccessible", "POST", spRoot(p)+suffix, object{})
	}
	f.checkCounts(t, p, before)
}
