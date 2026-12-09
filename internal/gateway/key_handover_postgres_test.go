package gateway

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestPostgresGA11Offboarding(t *testing.T) {
	oidc := enterpriseOIDCGateway(t, newPostgresFixture(t), "")
	f, app := oidc.fixture, oidc.g
	const project, workspace = "notes-project", "ga11-workspace"
	const departing, sharedGroup = "departing-operator", "ga11-operators"
	p := basicPolicy("qa", "demo")
	f.project(project, p, p)
	f.project("other-project", basicPolicy("qa"), basicPolicy("qa"))
	if _, err := app.db.Exec(`INSERT INTO gateway_workbench_workspaces (id) VALUES ('ga11-workspace');
		INSERT INTO gateway_workbench_projects (id,workspace_id) VALUES ('ga11-canonical','ga11-workspace');
		INSERT INTO gateway_workbench_scope_mappings (legacy_project_id,legacy_workspace_id,project_id,workspace_id,source,confirmed_by)
		VALUES ('notes-project','qa','ga11-canonical','ga11-workspace','fixture','validation');`); err != nil {
		t.Fatal("prepare the GA11 Workbench scope")
	}
	assign := func(id, field, value string) {
		t.Helper()
		f.want(201, "PUT", "/admin/workbench/role-assignments/"+id, testAdmin, "", map[string]any{
			"role": workbenchWorkspaceAdmin, "scope": workbenchScope{WorkspaceID: workspace},
			"reason": "GA11 fixture", field: value,
		})
	}
	assign("ga11-direct", "subject", departing)
	assign("ga11-group", "group_id", sharedGroup)

	login := func(subject string, groups []string, status int) (*http.Client, string) {
		t.Helper()
		oidc.provider.workbenchIdentity(subject, groups)
		client := enterpriseBrowserClient(t)
		enterpriseRequest(t, client, "GET", beginTestOIDC(t, client, f.base), nil, status)
		if status != 303 {
			return client, ""
		}
		_, wire := enterpriseRequest(t, client, "GET", f.base+"/v1/admin/session", nil, 200)
		return client, unpack[adminSessionView](t, wire).Actor.ID
	}
	// The older session carries a legacy role that the latest group observation dropped.
	oldSession, owner := login(departing, []string{sharedGroup, "notes-demo"}, 303)
	recentSession, _ := login(departing, []string{sharedGroup}, 303)
	claimant, claimantID := login("ga11-recipient", []string{sharedGroup}, 303)

	own := func(projectID, workspaceID string) ProjectKey {
		t.Helper()
		key := f.key(projectID, RoleProject, workspaceID).Key
		path := "/admin/projects/" + projectID + "/keys/" + key.ID
		return unpack[ProjectKey](t, rotationRequest(f, 200, "PATCH", path, testAdmin, map[string]string{
			"owner_actor_id": owner, "owning_team": "reporting",
		}))
	}
	owned := own(project, "qa")
	outsideWorkspace := own(project, "demo")
	outsideProject := own("other-project", "qa")
	expired := own(project, "qa")
	if _, err := app.db.Exec(`UPDATE gateway_keys SET expires_at=created_at WHERE id=$1`, expired.ID); err != nil {
		t.Fatal("prepare an expired Key")
	}
	revoked := own(project, "qa")
	rotationRequest(f, 204, "DELETE", "/admin/projects/"+project+"/keys/"+revoked.ID, testAdmin, nil)

	offboard := "/admin/actors/" + owner + "/offboard"
	reason := map[string]string{"reason": "GA11 offboarding"}
	enterpriseRequest(t, claimant, "POST", f.base+"/v1"+offboard, reason, 403)
	checkFault(t, rotationRequest(f, 404, "POST", "/admin/actors/unknown-actor/offboard", testAdmin, reason), "not_found")
	result := unpack[actorOffboarding](t, rotationRequest(f, 200, "POST", offboard, testAdmin, reason))
	if result != (actorOffboarding{RevokedSessions: 2, RevokedAssignments: 3, HandoverKeys: 3}) {
		t.Fatalf("offboarding counts differ: %+v", result)
	}
	for _, client := range []*http.Client{oldSession, recentSession} {
		enterpriseRequest(t, client, "GET", f.base+"/v1/admin/session", nil, 401)
	}
	login(departing, []string{sharedGroup, "notes-demo"}, 403)
	enterpriseRequest(t, claimant, "GET", f.base+"/v1/admin/session", nil, 200)

	claim := func(key ProjectKey, status int, body any) wireResponse {
		t.Helper()
		url := f.base + "/v1/admin/projects/" + key.ProjectID + "/keys/" + key.ID + "/claim"
		_, result := enterpriseRequest(t, claimant, "POST", url, body, status)
		return result
	}
	frozen := governanceLineageFixture(t)["claim-outside-project"]
	for _, key := range []ProjectKey{outsideProject, outsideWorkspace} {
		denied := unpack[map[string]apiError](t, claim(key, frozen.Status, nil))
		if denied["error"] != frozen.Error {
			t.Fatal("claim outside scope differs from the frozen response")
		}
	}
	for _, key := range []ProjectKey{expired, revoked} {
		checkFault(t, claim(key, 409, nil), "invalid_state")
	}
	ownerPath := "/admin/projects/" + project + "/keys/" + owned.ID
	pending := unpack[ProjectKey](t, rotationRequest(f, 200, "PATCH", ownerPath, testAdmin, map[string]string{"description": "GA11 fixture"}))
	if pending.HandoverState != keyHandoverPending || pending.Status != "active" {
		t.Fatal("offboarding must leave active Keys usable while awaiting handover")
	}
	checkFault(t, claim(owned, 400, map[string]any{"owning_team": nil}), "invalid_request")
	claimed := unpack[ProjectKey](t, claim(owned, 200, map[string]string{"owning_team": "operations"}))
	if claimed.OwnerActorID == nil || *claimed.OwnerActorID != claimantID || claimed.OwningTeam == nil ||
		*claimed.OwningTeam != "operations" || claimed.HandoverState != keyHandoverNone || claimed.LineageID != owned.LineageID {
		t.Fatal("claim did not persist the new owner and team while preserving Key identity")
	}
	checkFault(t, claim(owned, 409, nil), "invalid_state")

	retry := unpack[actorOffboarding](t, rotationRequest(f, 200, "POST", offboard, testAdmin, reason))
	if retry != result {
		t.Fatal("replayed offboarding returned different counts")
	}
	var events, offboards, claims int
	if err := app.db.QueryRow(`SELECT
		(SELECT count(*) FROM gateway_event_outbox WHERE event_type='key.handover_pending'),
		(SELECT count(*) FROM gateway_audit WHERE action='auth.offboard' AND target_actor_id=$1 AND outcome='ok'),
		(SELECT count(*) FROM gateway_audit WHERE action='key.claim' AND credential_id=$2 AND actor_id=$3
			AND project_id=$4 AND workspace_id='qa' AND outcome='ok')`, owner, owned.ID, claimantID, project).
		Scan(&events, &offboards, &claims); err != nil || events != 3 || offboards != 1 || claims != 1 {
		t.Fatal("handover events or audit entries were missing or repeated")
	}
}

func TestPostgresGA11HandoverDeadlines(t *testing.T) {
	f, app, clock, start := keyRotationFixture(t)
	settings := loadKeyGovernanceFixture(t).Settings
	settings.HandoverSuspendDays, settings.HandoverRevokeDays = 2, 5
	rotationRequest(f, 200, "PUT", "/admin/governance-settings", testAdmin, settings)
	const owner = "departing-operator"
	claimed, abandoned := f.key("alpha", RoleProject, "qa"), f.key("alpha", RoleProject, "qa")
	keyPath := func(key ProjectKey) string { return rotationKeysPath + "/" + key.ID }
	for _, key := range []ProjectKey{claimed.Key, abandoned.Key} {
		rotationRequest(f, 200, "PATCH", keyPath(key), testAdmin, map[string]string{"owner_actor_id": owner, "owning_team": "reports"})
	}
	reason := map[string]string{"reason": "GA11 deadline fixture"}
	rotationRequest(f, 200, "POST", "/admin/actors/"+owner+"/offboard", testAdmin, reason)
	waitingTask := f.submit(abandoned.Token, taskInput("awaiting-handover"))
	sweepAt := func(at time.Time) {
		t.Helper()
		clock.Store(at.Unix())
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := app.sweepKeyHandovers(ctx); err != nil {
			t.Fatalf("handover sweep failed (%T)", err)
		}
	}

	due := start.AddDate(0, 0, 2)
	sweepAt(due.Add(-time.Second))
	if before := listedRotationKey(f, abandoned.Key.ID); before.Status != "active" || before.HandoverState != keyHandoverPending {
		t.Fatal("Key was suspended before the configured deadline")
	}
	sweepAt(due)
	for _, key := range []ProjectKey{claimed.Key, abandoned.Key} {
		got := listedRotationKey(f, key.ID)
		expectSuspensionView(t, got, "suspended", keyHandoverOverdue)
		if got.HandoverState != keyHandoverSuspendedPending {
			t.Fatal("overdue Key is not suspended pending handover")
		}
	}
	if task := f.task("", waitingTask); task.Status != "queued" {
		t.Fatal("suspension cancelled the existing task")
	}
	frozen := governanceLineageFixture(t)["resume-handover-overdue"]
	denied := rotationRequest(f, frozen.Status, "POST", keyPath(claimed.Key)+"/resume", testAdmin, reason)
	if unpack[map[string]apiError](t, denied)["error"] != frozen.Error {
		t.Fatal("resume before handover differs from the frozen response")
	}
	success := unpack[ProjectKey](t, rotationRequest(f, 200, "POST", keyPath(claimed.Key)+"/claim", testAdmin, nil))
	expectSuspensionView(t, success, "suspended", keyHandoverOverdue)
	if success.HandoverState != keyHandoverNone || success.OwningTeam == nil || *success.OwningTeam != "reports" {
		t.Fatal("claim without a new team did not clear the pending state and preserve the team")
	}
	expectSuspensionView(t, unpack[ProjectKey](t, rotationRequest(f, 200, "POST", keyPath(claimed.Key)+"/resume", testAdmin, reason)), "active", "")

	settings.HandoverRevokeDays = 3
	rotationRequest(f, 200, "PUT", "/admin/governance-settings", testAdmin, settings)
	revokeAt := due.AddDate(0, 0, 3)
	sweepAt(revokeAt.Add(-time.Second))
	expectSuspensionView(t, listedRotationKey(f, abandoned.Key.ID), "suspended", keyHandoverOverdue)
	sweepAt(revokeAt)
	got := listedRotationKey(f, abandoned.Key.ID)
	if got.Status != "revoked" || got.RevokedAt == nil || !got.RevokedAt.Equal(revokeAt) {
		t.Fatal("abandoned Key was not revoked at the configured grace cutoff")
	}
	if task := f.task("", waitingTask); task.Status != "cancelled" || task.ReasonCode != "policy_revoked" {
		t.Fatal("handover revocation did not cancel the existing task")
	}
	expectSuspensionView(t, listedRotationKey(f, claimed.Key.ID), "active", "")
	sweepAt(revokeAt.Add(time.Minute))
	var suspensions, revocations int
	if err := app.db.QueryRow(`SELECT count(*) FILTER (WHERE reason_code='handover_overdue'),
		count(*) FILTER (WHERE reason_code='handover_abandoned')
		FROM gateway_audit WHERE credential_id=$1 AND outcome='ok'`, abandoned.Key.ID).
		Scan(&suspensions, &revocations); err != nil || suspensions != 1 || revocations != 1 {
		t.Fatal("the sweep must audit each handover transition once")
	}
}

func TestPostgresGA11HandoverMigration057(t *testing.T) {
	f, app, _, start := keyRotationFixture(t)
	key := f.key("alpha", RoleProject, "qa").Key
	migration, err := migrations.ReadFile("migrations/057.sql")
	if err != nil {
		t.Fatal("read migration 057")
	}
	if _, err := app.db.Exec(`ALTER TABLE gateway_keys DROP COLUMN handover_state,
		DROP COLUMN handover_due_at,DROP COLUMN handover_suspended_at;
		DROP TABLE gateway_actor_offboardings`); err != nil {
		t.Fatal("prepare pre-057 schema")
	}
	if _, err := app.db.Exec(string(migration)); err != nil {
		t.Fatal("apply migration 057")
	}
	if legacy := listedRotationKey(f, key.ID); legacy.HandoverState != keyHandoverNone || legacy.Status != "active" {
		t.Fatal("migration changed the legacy Key's state")
	}
	const owner = "departing-operator"
	rotationRequest(f, 200, "PATCH", rotationKeysPath+"/"+key.ID, testAdmin, map[string]string{"owner_actor_id": owner})
	path, reason := "/admin/actors/"+owner+"/offboard", map[string]string{"reason": "GA11 migration fixture"}
	initial := unpack[actorOffboarding](t, rotationRequest(f, 200, "POST", path, testAdmin, reason))
	if _, err := app.db.Exec(string(migration)); err != nil {
		t.Fatal("replay migration 057")
	}
	var due time.Time
	days := loadKeyGovernanceFixture(t).Settings.HandoverSuspendDays
	if err := app.db.QueryRow(`SELECT handover_due_at FROM gateway_keys WHERE id=$1`, key.ID).Scan(&due); err != nil ||
		!due.Equal(start.AddDate(0, 0, days)) || listedRotationKey(f, key.ID).HandoverState != keyHandoverPending {
		t.Fatal("replay changed the Key's handover state or deadline")
	}
	if got := unpack[actorOffboarding](t, rotationRequest(f, 200, "POST", path, testAdmin, reason)); got != initial || got.HandoverKeys != 1 {
		t.Fatal("replay changed the original offboarding receipt")
	}
}
