package gateway

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"
)

const statusFixtureDir = "../../contracts/fixtures/consumer-governance/"

func TestPostgresGA7ProjectStatus(t *testing.T) {
	var frozen struct {
		ProjectStatuses []projectStatusFields `json:"project_statuses"`
		Errors          []struct {
			Case   string
			Status int
			Error  apiError
		}
	}
	readProjectStatusFixture(t, "http.json", &frozen)
	wantStatus := func(status string) projectStatusFields {
		t.Helper()
		for _, state := range frozen.ProjectStatuses {
			if state.Status == status {
				return state
			}
		}
		t.Fatalf("missing Project status fixture %q", status)
		return projectStatusFields{}
	}

	f, app, clock := keyGovernanceGateway(t)
	peer, _ := startConsumerLineageFixture(f, AdminConfig{Identity: testAdminIdentity}, clock.now)
	policy := basicPolicy()
	policy.MaxConcurrency = 4
	const projectPath = "/admin/workspaces/alpha/projects/qa"
	const statusPath = "/v1" + projectPath + "/status"
	f.want(200, "PUT", projectPath+"/policy", testAdmin, "", map[string]any{
		"expected_version": 1, "policy": policy, "limits": policy,
	})
	f.project("beta", policy, policy, "qa")
	f.addAgent(testAgent, "work", routeNone, 0)
	seedGovernanceAgent(t, app.db, "alpha", "qa", testAgent)
	seedGovernanceAgent(t, app.db, "beta", "qa", testAgent)
	primary := f.key("alpha", "qa")
	secondary := f.key("alpha", "qa")
	scopedAdmin := f.workspaceAdmin("alpha")
	other := f.key("beta", "qa")
	worker := f.node("worker", "self_managed", "alpha")
	f.node("external", "self_managed", "alpha")
	const leases = "/resources/leases"
	leaseRequest := map[string]string{"workspace_id": "alpha", "node_id": "external", "idempotency_key": "before-pause"}
	lease := unpack[ResourceLease](t, f.want(201, "POST", leases, secondary.Token, "alice", leaseRequest))
	first := seedGovernedTask(t, app, primary.Key, governedTask("before-pause"), nil)
	work := f.claim(200, "worker", worker, "before-pause")
	if work.TaskID != first {
		t.Fatal("worker did not claim the task before suspension")
	}

	readProject := func() Project {
		return unpack[Project](t, peer.want(200, "GET", projectPath, testAdmin, "", nil))
	}
	if initial := readProject(); initial.projectStatusFields != wantStatus(projectActive) {
		t.Fatal("new Project status differs from the frozen default")
	}
	suspend := map[string]string{"status": projectSuspended, "reason": *wantStatus(projectSuspended).StatusReason}
	checkFault(t, f.want(404, "PUT", projectPath+"/status", f.workspaceAdmin("beta"), "", suspend), "not_found")
	governanceRequest(t, app, 404, "platform", "PUT", "/v1"+projectPath+"-missing/status", suspend)
	for _, invalidBody := range []map[string]string{
		{"status": projectSuspended}, {"status": projectSuspended, "reason": " \t "}, {"status": "deleted", "reason": "example"},
	} {
		governanceFault(t, governanceRequest(t, app, 400, "platform", "PUT", statusPath, invalidBody), "invalid_request")
	}
	setStatus := func(body map[string]string) {
		t.Helper()
		saved := governanceResult[Project](t, governanceRequest(t, app, 200, "platform", "PUT", statusPath, body))
		if saved.Status != body["status"] || saved.StatusReason == nil || *saved.StatusReason != body["reason"] ||
			saved.StatusChangedAt == nil || !saved.StatusChangedAt.Equal(clock.now()) {
			t.Fatal("Project response does not record the state change")
		}
	}
	checkConsumerFault := func(name, path string, key issuedKey, body any) {
		t.Helper()
		for _, sample := range frozen.Errors {
			if sample.Case == name {
				checkFault(t, peer.want(sample.Status, "POST", path, key.Token, "alice", body), sample.Error.Code)
				return
			}
		}
		t.Fatalf("missing error fixture %q", name)
	}
	setStatus(suspend)
	if got := peer.task(primary.Token, first); got.Status != "running" {
		t.Fatal("suspending the Project interrupted a running task")
	}
	peer.want(200, "GET", leases+"/"+lease.ID, secondary.Token, "alice", nil)
	checkFault(t, peer.want(404, "GET", "/tasks/"+first, other.Token, "alice", nil), "not_found")
	checkFault(t, peer.want(404, "GET", "/tasks/"+first, primary.Token, "bob", nil), "not_found")
	checkConsumerFault("project-suspended-task", "/tasks", primary, governedTask("while-paused"))
	checkConsumerFault("project-suspended-lease", leases, secondary, map[string]string{
		"workspace_id": "alpha", "node_id": "external", "idempotency_key": "while-paused",
	})
	f.finish(200, "worker", worker, work, "succeeded", "result/before-pause")
	otherInput := governedTask("other-project")
	otherInput.WorkspaceID = "beta"
	otherTask := seedGovernedTask(t, app, other.Key, otherInput, nil)
	clock.advance(time.Minute)
	setStatus(map[string]string{"status": projectActive, "reason": "Maintenance completed"})
	running := seedGovernedTask(t, app, secondary.Key, governedTask("before-archive"), nil)
	work = peer.claim(200, "worker", worker, "before-archive")
	if work.TaskID != running {
		t.Fatal("resuming the Project did not allow the next task to run")
	}
	keyless := seedGovernedTask(t, app, ProjectKey{WorkspaceID: "alpha", ProjectID: "qa"}, governedTask("embedded-before-archive"), nil)
	keyReason := map[string]string{"reason": "Test Key state before and after archive"}
	f.want(200, "POST", projectPath+"/keys/"+primary.Key.ID+"/suspend", testAdmin, "", keyReason)
	checkConsumerFault("key-suspended", "/tasks", primary, governedTask("key-paused-before-archive"))

	archive := map[string]string{"status": projectArchived, "reason": *wantStatus(projectArchived).StatusReason}
	setStatus(archive)
	for _, key := range []issuedKey{primary, secondary} {
		checkConsumerFault("archived-project-key-revoked", "/tasks", key, governedTask("after-archive"))
	}
	peer.want(200, "GET", projectPath, scopedAdmin, "", nil)
	peer.want(403, "POST", "/tasks", "", "", governedTask("embedded-after-archive"))
	if got := peer.task("", keyless); got.Status != "cancelled" {
		t.Fatal("archive did not cancel the embedded host's queued task")
	}
	if got := peer.task(other.Token, otherTask); got.Status != "queued" {
		t.Fatal("archive changed a different Project's task")
	}
	keys := unpack[struct{ Keys []ProjectKey }](t, peer.want(200, "GET", projectPath+"/keys", testAdmin, "", nil)).Keys
	if len(keys) != 2 || slices.ContainsFunc(keys, func(key ProjectKey) bool { return key.RevokedAt == nil || key.Status != "revoked" }) {
		t.Fatal("archive did not revoke every Project Key")
	}
	for _, action := range []string{"/suspend", "/resume"} {
		checkFault(t, peer.want(403, "POST", projectPath+"/keys/"+primary.Key.ID+action, testAdmin, "", keyReason), "forbidden")
		checkFault(t, peer.want(404, "POST", projectPath+"/keys/"+other.Key.ID+action, testAdmin, "", keyReason), "not_found")
	}
	if archived := readProject(); archived.Status != projectArchived || archived.StatusReason == nil || *archived.StatusReason != archive["reason"] {
		t.Fatal("archive did not persist across Gateway instances")
	}
	peer.want(403, "PATCH", projectPath, testAdmin, "", map[string]string{"name": "Read only"})
	issue, err := peer.exchange("POST", projectPath+"/keys", testAdmin, "", map[string]any{
		"name": "after-archive", "environment": keyEnvironmentNonProd, "owner_actor_id": "fixture-owner", "owning_team": "fixture-team",
	})
	if err != nil || issue.code != 403 {
		t.Fatal("archived Project allowed Key issuance")
	}
	for _, sample := range frozen.Errors {
		if sample.Case == "restore-archived-project" {
			for _, status := range []string{projectActive, projectSuspended, projectArchived} {
				body := map[string]string{"status": status, "reason": "Attempt to change an archived Project"}
				governanceFault(t, governanceRequest(t, app, sample.Status, "platform", "PUT", statusPath, body), sample.Error.Code)
			}
		}
	}
	stopped := unpack[Task](t, peer.want(200, "GET", "/admin/tasks/"+running, testAdmin, "", nil))
	if stopped.Status != "cancelling" || stopped.ReasonCode != "policy_revoked" {
		t.Fatal("archive did not request cancellation with the standard revocation reason")
	}
	checkFault(t, f.finish(409, "worker", worker, work, "succeeded", "result/late"), "stale_lease")
	f.finish(200, "worker", worker, work, "cancelled", "")
	if got := unpack[Task](t, peer.want(200, "GET", "/admin/tasks/"+running, testAdmin, "", nil)); got.Status != "cancelled" {
		t.Fatal("worker reclamation did not finish the archived task's cancellation")
	}
	assertProjectStatusAudit(t, app, keys, []map[string]string{suspend, {"status": projectActive, "reason": "Maintenance completed"}, archive})
	assertProjectArchiveEvents(t, app, keys, archive["reason"])
}

func TestPostgresProjectGovernanceScope(t *testing.T) {
	f := postgresFixture(t)
	limits := basicPolicy()
	f.project("alpha", limits, limits, "qa", "ops")
	f.project("beta", limits, limits, "qa")

	const alpha = "/admin/workspaces/alpha/projects/qa"
	const beta = "/admin/workspaces/beta/projects/qa"
	const ops = "/admin/workspaces/alpha/projects/ops"
	admin := testAdminPrefix + workbenchSuperadmin + "|"
	scoped := f.workspaceAdmin("alpha")

	policy := limits
	policy.MaxConcurrency = 0
	input := map[string]any{"expected_version": 1, "policy": policy}
	checkFault(t, f.want(404, "PUT", beta+"/policy", scoped, "", input), "not_found")
	f.want(200, "PUT", alpha+"/policy", scoped, "", input)
	for _, path := range []string{beta, ops} {
		p := unpack[Project](t, f.want(200, "GET", path, admin, "", nil))
		if p.PolicyVersion != 1 || p.Policy.MaxConcurrency != limits.MaxConcurrency {
			t.Fatalf("updating policy changed the Project at %s", path)
		}
	}

	release := map[string]bool{"enabled": true}
	checkFault(t, f.want(403, "PUT", alpha+"/release-governance", scoped, "", release), "forbidden")
	f.want(200, "PUT", alpha+"/release-governance", admin, "", release)
	for _, path := range []string{alpha, beta, ops} {
		got := unpack[releaseGovernance](t, f.want(200, "GET", path+"/release-governance", admin, "", nil))
		if got.GlobalEnabled || got.ProjectEnabled != (path == alpha) || got.Enabled != got.ProjectEnabled {
			t.Fatalf("unexpected release governance at %s: %+v", path, got)
		}
	}
}

func readProjectStatusFixture(t *testing.T, file string, out any) {
	t.Helper()
	raw, err := os.ReadFile(statusFixtureDir + file)
	if err != nil || json.Unmarshal(raw, out) != nil {
		t.Fatalf("read governance fixture %s", file)
	}
}

func assertProjectStatusAudit(t *testing.T, app *Gateway, keys []ProjectKey, transitions []map[string]string) {
	t.Helper()
	rows, err := app.db.Query(`SELECT action,reason_code,reason,actor_id,actor_role,credential_id FROM gateway_audit
		WHERE workspace_id='alpha' AND project_id='qa' AND outcome='ok' AND action IN ('project.status.update','key.revoke')`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	states := make(map[string]string)
	revoked := make(map[string]int)
	for rows.Next() {
		var action, code, reason, actor, role, credential string
		if err := rows.Scan(&action, &code, &reason, &actor, &role, &credential); err != nil {
			t.Fatal(err)
		}
		if action == "project.status.update" {
			if actor != "platform" || role != workbenchSuperadmin {
				t.Fatal("Project status audit is missing the responsible platform administrator")
			}
			states[code] = reason
		}
		if action == "key.revoke" && code == archiveReason {
			revoked[credential]++
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, transition := range transitions {
		if states[transition["status"]] != transition["reason"] {
			t.Fatalf("missing audit reason for state %s", transition["status"])
		}
	}
	for _, key := range keys {
		if revoked[key.ID] != 1 {
			t.Fatal("expected one archive revocation audit entry for each Key")
		}
	}
}

func assertProjectArchiveEvents(t *testing.T, app *Gateway, keys []ProjectKey, reason string) {
	t.Helper()
	type envelope struct {
		Type        string
		Version     int
		ProjectID   string `json:"project_id"`
		WorkspaceID string `json:"workspace_id"`
		Subject     eventSubject
		Data        map[string]string
	}
	var fixture struct{ Events []envelope }
	readProjectStatusFixture(t, "events.json", &fixture)
	samples := make(map[string]envelope)
	for _, event := range fixture.Events {
		samples[event.Type] = event
	}
	rows, err := app.db.Query(`SELECT body FROM gateway_event_outbox
		WHERE workspace_id='alpha' AND project_id='qa' AND event_type IN ('project.status_changed','key.revoked')`)
	if err != nil {
		t.Fatal("read Project status events")
	}
	defer rows.Close()
	states := make(map[string]int)
	revoked := make(map[string]envelope)
	for rows.Next() {
		var body []byte
		var event envelope
		if rows.Scan(&body) != nil || json.Unmarshal(body, &event) != nil {
			t.Fatal("decode Project status event")
		}
		sample := samples[event.Type]
		if event.WorkspaceID != "alpha" || event.ProjectID != "qa" || event.Version != sample.Version || event.Subject.Kind != sample.Subject.Kind || len(event.Data) != len(sample.Data) {
			t.Fatal("Project status event differs from its frozen envelope")
		}
		if event.Type == "project.status_changed" {
			status := event.Data["status"]
			if event.Subject.ID != "qa" || event.Data["reason"] == "" ||
				status == projectArchived && event.Data["reason"] != reason {
				t.Fatal("invalid Project status event data")
			}
			states[status]++
		} else {
			if _, exists := revoked[event.Subject.ID]; exists || event.Data["reason_code"] != archiveReason {
				t.Fatal("duplicate or invalid Key revocation event")
			}
			revoked[event.Subject.ID] = event
		}
	}
	if rows.Err() != nil || len(revoked) != len(keys) || states[projectActive] != 1 || states[projectSuspended] != 1 || states[projectArchived] != 1 {
		t.Fatal("expected one event for each transition and revoked Key")
	}
	for _, key := range keys {
		event := revoked[key.ID]
		if event.Subject.LineageID != key.LineageID || event.WorkspaceID != key.WorkspaceID {
			t.Fatal("Key revocation event scope does not match the revoked Key")
		}
	}
}
