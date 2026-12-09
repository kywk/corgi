package gateway

import (
	"context"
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
	peer, _ := startConsumerLineageFixture(f, AdminConfig{}, clock.now)
	policy := basicPolicy("qa")
	policy.MaxConcurrency = 4
	const projectPath = "/admin/projects/alpha"
	const statusPath = "/v1" + projectPath + "/status"
	f.want(200, "PUT", projectPath+"/policy", testAdmin, "", map[string]any{
		"expected_version": 1, "policy": policy, "limits": policy,
	})
	f.project("beta", policy, policy)
	f.addAgent(testAgent, "work", routeNone, 0)
	f.assignAgent("alpha", "qa", testAgent)
	f.assignAgent("beta", "qa", testAgent)
	primary := f.key("alpha", RoleProject, "qa")
	secondary := f.key("alpha", RoleProject, "qa")
	scopedAdmin := f.key("alpha", RoleProjectAdmin)
	other := f.key("beta", RoleProject, "qa")
	worker := f.node("worker", "self_managed", "alpha")
	f.node("external", "self_managed", "alpha")
	const leases = "/resources/leases"
	leaseRequest := map[string]string{"workspace_id": "qa", "node_id": "external", "idempotency_key": "before-pause"}
	lease := unpack[ResourceLease](t, f.want(201, "POST", leases, secondary.Token, "alice", leaseRequest))
	first := f.submit(primary.Token, taskInput("before-pause"))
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
	checkFault(t, f.want(403, "PUT", projectPath+"/status", scopedAdmin.Token, "", suspend), "forbidden")
	governanceRequest(t, app, 404, "platform", "PUT", "/v1/admin/projects/missing/status", suspend)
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
	checkConsumerFault("project-suspended-task", "/tasks", primary, taskInput("while-paused"))
	checkConsumerFault("project-suspended-lease", leases, secondary, map[string]string{
		"workspace_id": "qa", "node_id": "external", "idempotency_key": "while-paused",
	})
	f.finish(200, "worker", worker, work, "succeeded", "result/before-pause")
	otherTask := peer.submit(other.Token, taskInput("other-project"))
	clock.advance(time.Minute)
	setStatus(map[string]string{"status": projectActive, "reason": "Maintenance completed"})
	running := peer.submit(secondary.Token, taskInput("before-archive"))
	work = peer.claim(200, "worker", worker, "before-archive")
	if work.TaskID != running {
		t.Fatal("resuming the Project did not allow the next task to run")
	}
	keyless := f.submit("", taskInput("embedded-before-archive"))
	keyReason := map[string]string{"reason": "Test Key state before and after archive"}
	f.want(200, "POST", projectPath+"/keys/"+primary.Key.ID+"/suspend", testAdmin, "", keyReason)
	checkConsumerFault("key-suspended", "/tasks", primary, taskInput("key-paused-before-archive"))

	archive := map[string]string{"status": projectArchived, "reason": *wantStatus(projectArchived).StatusReason}
	setStatus(archive)
	for _, key := range []issuedKey{primary, secondary} {
		checkConsumerFault("archived-project-key-revoked", "/tasks", key, taskInput("after-archive"))
	}
	peer.want(401, "GET", projectPath, scopedAdmin.Token, "", nil)
	peer.want(403, "POST", "/tasks", "", "", taskInput("embedded-after-archive"))
	if got := peer.task("", keyless); got.Status != "cancelled" {
		t.Fatal("archive did not cancel the embedded host's queued task")
	}
	if got := peer.task(other.Token, otherTask); got.Status != "queued" {
		t.Fatal("archive changed a different Project's task")
	}
	keys := unpack[struct{ Keys []ProjectKey }](t, peer.want(200, "GET", projectPath+"/keys", testAdmin, "", nil)).Keys
	if len(keys) != 3 || slices.ContainsFunc(keys, func(key ProjectKey) bool { return key.RevokedAt == nil || key.Status != "revoked" }) {
		t.Fatal("archive did not revoke every Project Key")
	}
	for _, action := range []string{"/suspend", "/resume"} {
		checkFault(t, peer.want(409, "POST", projectPath+"/keys/"+primary.Key.ID+action, testAdmin, "", keyReason), "invalid_state")
		checkFault(t, peer.want(404, "POST", projectPath+"/keys/"+other.Key.ID+action, testAdmin, "", keyReason), "not_found")
	}
	if archived := readProject(); archived.Status != projectArchived || archived.StatusReason == nil || *archived.StatusReason != archive["reason"] {
		t.Fatal("archive did not persist across Gateway instances")
	}
	peer.want(403, "PATCH", projectPath, testAdmin, "", map[string]string{"name": "Read only"})
	issue, err := peer.exchange("POST", projectPath+"/keys", testAdmin, "", map[string]any{"name": "after-archive", "workspace_ids": []string{"qa"}})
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
	assertProjectStatusAudit(t, f, keys, []map[string]string{suspend, {"status": projectActive, "reason": "Maintenance completed"}, archive})
	assertProjectArchiveEvents(t, app, keys, archive["reason"])
}

func readProjectStatusFixture(t *testing.T, file string, out any) {
	t.Helper()
	raw, err := os.ReadFile(statusFixtureDir + file)
	if err != nil || json.Unmarshal(raw, out) != nil {
		t.Fatalf("read governance fixture %s", file)
	}
}

func assertProjectStatusAudit(t *testing.T, f fixture, keys []ProjectKey, transitions []map[string]string) {
	t.Helper()
	audit := unpack[struct{ Events []AuditEvent }](t, f.want(200, "GET", "/admin/audit?project_id=alpha&limit=200", testAdmin, "", nil))
	states := make(map[string]string)
	revoked := make(map[string]int)
	for _, event := range audit.Events {
		if event.Outcome == "ok" && event.Action == "project.status.update" {
			if event.Actor == nil || event.Actor.ID != "platform" || event.Actor.Role != RolePlatformAdmin {
				t.Fatal("Project status audit is missing the responsible platform administrator")
			}
			states[event.ReasonCode] = event.Reason
		}
		if event.Action == "key.revoke" && event.ReasonCode == archiveReason && event.Outcome == "ok" {
			revoked[event.CredentialID]++
		}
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
		Type         string
		Version      int
		ProjectID    string   `json:"project_id"`
		WorkspaceIDs []string `json:"workspace_ids"`
		Subject      eventSubject
		Data         map[string]string
	}
	var fixture struct{ Events []envelope }
	readProjectStatusFixture(t, "events.json", &fixture)
	samples := make(map[string]envelope)
	for _, event := range fixture.Events {
		samples[event.Type] = event
	}
	rows, err := app.db.Query(`SELECT body FROM gateway_event_outbox
		WHERE project_id='alpha' AND event_type IN ('project.status_changed','key.revoked')`)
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
		if event.ProjectID != "alpha" || event.Version != sample.Version || event.Subject.Kind != sample.Subject.Kind || len(event.Data) != len(sample.Data) {
			t.Fatal("Project status event differs from its frozen envelope")
		}
		if event.Type == "project.status_changed" {
			status := event.Data["status"]
			if event.Subject.ID != "alpha" || event.WorkspaceIDs == nil || len(event.WorkspaceIDs) != 0 || event.Data["reason"] == "" ||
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
		if event.Subject.LineageID != key.LineageID || !slices.Equal(event.WorkspaceIDs, key.WorkspaceIDs) {
			t.Fatal("Key revocation event scope does not match the revoked Key")
		}
	}
}

func TestPostgresProjectStatusMigration054(t *testing.T) {
	_, app, _ := keyGovernanceGateway(t)
	if _, err := app.db.Exec(`ALTER TABLE gateway_projects DROP COLUMN status,DROP COLUMN status_reason,DROP COLUMN status_changed_at;
		DELETE FROM gateway_schema_migrations WHERE version=54`); err != nil {
		t.Fatal("prepare pre-054 Project data")
	}
	if err := app.migrate(context.Background()); err != nil {
		t.Fatal("apply migration 054 to existing Project data")
	}
	const path = "/v1/admin/projects/alpha"
	before := governanceResult[Project](t, governanceRequest(t, app, 200, "platform", "GET", path, nil))
	if before.Status != projectActive || before.StatusReason != nil || before.StatusChangedAt != nil {
		t.Fatal("migration did not default the existing Project to active")
	}
	suspended := governanceResult[Project](t, governanceRequest(t, app, 200, "platform", "PUT", path+"/status",
		map[string]string{"status": projectSuspended, "reason": "Migration rerun"}))
	migration, err := migrations.ReadFile("migrations/054.sql")
	if err != nil {
		t.Fatal("read migration 054")
	}
	if _, err := app.db.Exec(string(migration)); err != nil {
		t.Fatal("rerun migration 054")
	}
	replayed := governanceResult[Project](t, governanceRequest(t, app, 200, "platform", "GET", path, nil))
	if replayed.Status != projectSuspended || replayed.StatusReason == nil || *replayed.StatusReason != *suspended.StatusReason ||
		replayed.StatusChangedAt == nil || !replayed.StatusChangedAt.Equal(*suspended.StatusChangedAt) {
		t.Fatal("rerun changed persisted Project status data")
	}
}
