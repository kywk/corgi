package integration

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestGA7ProjectStatusBrowser(t *testing.T) {
	adminDir, python := os.Getenv("GATEWAY_TEST_PROJECT_STATUS_ADMIN_DIR"), os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if adminDir == "" || python == "" {
		t.Skip("set GATEWAY_TEST_PROJECT_STATUS_ADMIN_DIR and GATEWAY_TEST_BROWSER_PYTHON")
	}
	base := governanceTestGateway(t, governanceTestConfig(t), adminDir, "ga7-operator")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	target := ga8Project(t, ctx, base)
	other := governanceProject(t, ctx, base, "other-project")
	issued := target.admin.issueKey(t, "fixture-key", target, other)
	consumer := target.admin
	consumer.token = issued.Token
	availability := func(p project, status int) {
		t.Helper()
		consumer.want(t, status, "GET", "/v1/projects/"+p.id+"/availability", nil)
	}
	availability(target, 200)
	availability(other, 200)
	command := exec.CommandContext(ctx, python, "testdata/project-status-browser.py", base,
		target.id, governanceSlug, other.id, issued.Key.LineageID,
		"../examples/embedded/project-status.json")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("GA7 browser failed: %s", output)
	}
	availability(target, 404)
	availability(other, 200)
	t.Log(string(output))
}

// The admin and execution Gateways share only the database. Keep using the
// original consumer and URLs after each change to exercise stale callers.
func TestWorkbenchAvailability(t *testing.T) {
	const x, y, group = "notes-x", "notes-y", "notes-group"
	cfg := governanceTestConfig(t)
	// The two synthetic workers do not send periodic heartbeats during the toggle cycles.
	cfg.HeartbeatInterval, cfg.LeaseTTL = time.Minute, 3*time.Minute
	setup := bootstrapHarness(t, cfg, workspace)
	create := func(slug string) project {
		return setup.createProject(t, workspace, slug, "default", []string{modelID}, nil)
	}
	a, b, c := create("alpha"), create("bravo"), create("hidden")
	setup.createWorkspace(t, otherWorkspace)
	foreign := setup.createProject(t, otherWorkspace, "alpha", "default", []string{modelID}, nil)
	h := openHarness(t, cfg, "", fixtureResourceHost(a, "worker-a", "gateway"), fixtureResourceHost(b, "worker-b", "gateway"))
	h.configureGatewayModel(t, workspace)
	for _, id := range []string{x, y} {
		h.createAgent(t, id, "gateway", gatewayProviderID, modelID, nil, nil)
		h.assignAgent(t, a, id)
	}
	h.assignAgent(t, b, x)
	h.publishTargets(t, a, object{group: object{"strategy": "ordered", "agent_ids": []string{x, y}}}, x, y)
	h.publish(t, b, x)
	nodes := map[string]api{"worker-a": registerGatewayFixtureNode(t, h, a, "worker-a"), "worker-b": registerGatewayFixtureNode(t, h, b, "worker-b")}
	admin := setup.admin
	keys := workspaceKeys(workspace)
	admin.want(t, 404, "POST", keys, admin.keyBody(t, "invalid-workspace", a, foreign))
	shared := h.applicant(t, "shared", a, b)
	keyPath := keys + "/" + shared.Key.LineageID
	for _, path := range []string{keys, keyPath} {
		if bytes.Contains(admin.want(t, 200, "GET", path, nil).body, []byte(shared.Token)) {
			t.Fatal("workspace API exposed a previously issued token")
		}
	}
	a.consumer = h.serviceKey(shared.Token)
	b.consumer = a.consumer
	for _, target := range []string{x, y, "group:" + group} {
		h.assignDefault(t, a, target)
	}
	h.assignDefault(t, b, x)
	for ref, id := range map[string]string{"alpha": a.id, b.id: b.id, c.id: "", foreign.id: ""} {
		result := readJSON[struct {
			Projects []struct {
				ID    string
				Index int
			}
			Errors []struct {
				Index int
				Code  string
			}
		}](t, a.consumer.want(t, 200, "POST", "/v1/handshake", object{"protocolVersion": "1.0", "capabilities": object{"required": []string{"agent_bindings"}, "optional": []string{"incremental_sync"}}, "projects": []object{{"ref": ref, "manifestVersion": "1.0", "source": "discover"}}}))
		if id == "" {
			if len(result.Projects) != 0 || len(result.Errors) != 1 || result.Errors[0].Index != 0 || result.Errors[0].Code != "project_inaccessible" {
				t.Fatal("inaccessible handshake revealed a project or missed the item error")
			}
		} else if len(result.Errors) != 0 || len(result.Projects) != 1 || result.Projects[0].ID != id || result.Projects[0].Index != 0 {
			t.Fatal("handshake did not resolve the requested project")
		}
	}
	check := func(p project, alias, kind string, enabled, available bool, reason string) {
		t.Helper()
		snapshot := readJSON[struct {
			ProjectID string `json:"projectId"`
			Project   struct{ Enabled, Available bool }
			Targets   []struct {
				Kind, Alias, Reason string
				Enabled, Available  bool
			}
		}](t, p.consumer.want(t, 200, "GET", "/v1/projects/"+p.id+"/availability", nil))
		expect(t, "snapshot project", snapshot.ProjectID, p.id)
		active := reason != "project_suspended"
		expect(t, "project enabled", snapshot.Project.Enabled, active)
		expect(t, "project available", snapshot.Project.Available, active)
		for _, target := range snapshot.Targets {
			if target.Alias != alias {
				continue
			}
			expect(t, alias+" kind", target.Kind, kind)
			expect(t, alias+" enabled", target.Enabled, enabled)
			expect(t, alias+" available", target.Available, available)
			expect(t, alias+" reason", target.Reason, reason)
			return
		}
		t.Fatalf("snapshot missing %s", alias)
	}
	toggle := func(alias string, enabled bool) {
		t.Helper()
		path := projectPath(workspace, a.id)
		if alias != "" {
			path += "/publications/" + alias
		}
		path += "/availability"
		type change struct {
			Revision int64
			Enabled  bool
		}
		state := readJSON[change](t, admin.want(t, 200, "GET", path, nil))
		next := readJSON[change](t, admin.want(t, 200, "PUT", path, object{"enabled": enabled, "revision": state.Revision}))
		if next.Enabled != enabled || next.Revision <= state.Revision {
			t.Fatal("availability change did not advance revision")
		}
		admin.want(t, 409, "PUT", path, object{"enabled": !enabled, "revision": state.Revision})
	}
	accepted := map[string]int{}
	run := func(p project, alias, msg string) string {
		t.Helper()
		id := p.submit(t, msg, alias)
		expect(t, "actual execution project", p.task(t, id).Project, p.id)
		worker := "worker-a"
		if p.id == b.id {
			worker = "worker-b"
		}
		work := claimFixtureTask(t, nodes[worker], worker, id)
		expect(t, "assigned project", work.ProjectID, p.id)
		if alias == group {
			expect(t, "only eligible group member", work.AgentID, y)
		}
		accepted[p.id]++
		finishFixtureTask(t, nodes[worker], worker, work, "succeeded")
		return id
	}
	deny := func(alias, msg string, status int) {
		t.Helper()
		a.consumer.want(t, status, "POST", a.httpPath(alias)+"/message:send", noteMessage(msg))
	}
	id := run(a, x, "same")
	if run(b, x, "same") == id {
		t.Fatal("cross-project idempotency collision")
	}
	// The same key can read and download A's completed result only through A.
	result := readJSON[struct {
		ContextID string
		Artifacts []struct {
			Parts []struct{ Data struct{ Summary string } }
		}
	}](t, a.consumer.want(t, 200, "GET", a.httpPath(x)+"/tasks/"+id, nil))
	if result.ContextID == "" || len(result.Artifacts) != 1 || len(result.Artifacts[0].Parts) != 1 || result.Artifacts[0].Parts[0].Data.Summary != "fixture result" {
		t.Fatal("expected the original task context and verified output")
	}
	b.consumer.want(t, 404, "GET", b.httpPath(x)+"/tasks/"+id, nil)
	b.consumer.want(t, 404, "POST", b.httpPath(x)+"/tasks/"+id+":cancel", object{})
	resume := noteMessage("cross-project-resume")
	msg := resume["message"].(object)
	msg["taskId"], msg["contextId"] = id, result.ContextID
	b.consumer.want(t, 404, "POST", b.httpPath(x)+"/message:send", resume)
	for _, cycle := range []string{"first", "second"} {
		toggle(x, false)
		deny(x, cycle+"-disabled", 403)
		check(a, x, "agent", false, false, "target_disabled")
		run(a, y, cycle+"-sibling")
		run(b, x, cycle+"-other")
		toggle("", false)
		check(a, y, "agent", true, false, "project_suspended")
		deny(y, cycle+"-paused", 403)
		run(b, x, cycle+"-unaffected")
		toggle("", true)
		check(a, x, "agent", false, false, "target_disabled")
		deny(x, cycle+"-still-disabled", 403)
		run(a, y, cycle+"-resumed")
		toggle(x, true)
		check(a, x, "agent", true, true, "")
		run(a, x, cycle+"-restored")
	}
	toggle(group, false)
	check(a, group, "group", false, false, "target_disabled")
	deny(group, "group-off", 403)
	run(a, x, "direct")
	toggle(group, true)
	toggle(x, false)
	run(a, group, "fallback")
	toggle(y, false)
	check(a, group, "group", true, false, "no_eligible_member")
	toggle(y, true)
	check(a, group, "group", true, true, "")
	run(a, group, "recovered")
	independent := h.applicant(t, "independent", a, b)
	admin.want(t, 200, "PATCH", keyPath, object{"revision": admin.revision(t, workspace), "grants": grants(b.id)})
	deny(y, "lost-grant", 404)
	run(b, x, "retained")
	admin.want(t, 200, "POST", keyPath+"/revoke", object{"revision": admin.revision(t, workspace)})
	deny(y, "revoked-a", 401)
	b.consumer.want(t, 401, "POST", b.httpPath(x)+"/message:send", noteMessage("revoked-b"))
	a.consumer = h.serviceKey(independent.Token)
	b.consumer = a.consumer
	h.assignDefault(t, a, y)
	h.assignDefault(t, b, x)
	run(a, y, "new-lineage")
	admin.want(t, 200, "PUT", projectPath(workspace, a.id)+"/status", object{"status": "archived", "reason": "fixture complete"})
	deny(y, "archived", 404)
	run(b, x, "after-archive")
	for _, p := range []project{a, b} {
		created := 0
		for _, event := range h.audit(t, workspace, p.id) {
			if event.Action == "task.create" && event.TaskID != "" {
				created++
			}
		}
		expect(t, "only accepted sends created tasks", created, accepted[p.id])
	}
}
