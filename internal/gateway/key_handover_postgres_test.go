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
	const workspace, otherWorkspace = "ga11-workspace", "other-workspace"
	const departing, sharedGroup = "departing-operator", "ga11-operators"
	p := basicPolicy()
	f.project(workspace, p, p, "qa", "demo")
	f.project(otherWorkspace, basicPolicy(), basicPolicy(), "qa")
	f.project("notes-project", basicPolicy(), basicPolicy(), "qa")
	assign := func(id, field, value string, scope Scope) {
		t.Helper()
		f.want(201, "PUT", "/admin/role-assignments/"+id, testAdmin, "", map[string]any{
			"role": workbenchWorkspaceAdmin, "scope": scope,
			"reason": "GA11 fixture", field: value,
		})
	}
	assign("ga11-direct", "subject", departing, Scope{WorkspaceID: workspace})
	assign("ga11-group", "group_id", sharedGroup, Scope{WorkspaceID: workspace})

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
	oldSession, owner := login(departing, []string{sharedGroup}, 303)
	recentSession, _ := login(departing, []string{sharedGroup}, 303)
	claimant, claimantID := login("ga11-recipient", []string{sharedGroup}, 303)

	own := func(workspaceID, projectID string) ProjectKey {
		t.Helper()
		return f.scopeKey(workspaceID, projectID, func(m map[string]any) {
			m["owner_actor_id"] = owner
			m["owning_team"] = "reporting"
		}).Key
	}
	owned := own(workspace, "qa")
	outsideProject := own(workspace, "demo")
	outsideWorkspace := own(otherWorkspace, "qa")
	expired := own(workspace, "qa")
	if _, err := app.db.Exec(`UPDATE gateway_keys SET expires_at=created_at WHERE id=$1`, expired.ID); err != nil {
		t.Fatal("prepare an expired Key")
	}
	revoked := own(workspace, "qa")
	rotationRequest(f, 204, "DELETE", "/admin/workspaces/"+workspace+"/projects/qa/keys/"+revoked.ID, testAdmin, nil)

	offboard := "/admin/actors/" + owner + "/offboard"
	reason := map[string]string{"reason": "GA11 offboarding"}
	enterpriseRequest(t, claimant, "POST", f.base+"/v1"+offboard, reason, 403)
	checkFault(t, rotationRequest(f, 404, "POST", "/admin/actors/unknown-actor/offboard", testAdmin, reason), "not_found")
	result := unpack[actorOffboarding](t, rotationRequest(f, 200, "POST", offboard, testAdmin, reason))
	if result != (actorOffboarding{RevokedSessions: 2, RevokedAssignments: 2, HandoverKeys: 3}) {
		t.Fatalf("offboarding counts differ: %+v", result)
	}
	for _, client := range []*http.Client{oldSession, recentSession} {
		enterpriseRequest(t, client, "GET", f.base+"/v1/admin/session", nil, 401)
	}
	login(departing, []string{sharedGroup}, 403)
	enterpriseRequest(t, claimant, "GET", f.base+"/v1/admin/session", nil, 200)

	claim := func(key ProjectKey, status int, body any) wireResponse {
		t.Helper()
		url := f.base + "/v1/admin/workspaces/" + key.WorkspaceID + "/projects/" + key.ProjectID + "/keys/" + key.ID + "/claim"
		_, result := enterpriseRequest(t, claimant, "POST", url, body, status)
		return result
	}
	frozen := governanceLineageFixture(t)["claim-outside-project"]
	outsideProject.ProjectID = "qa"
	for _, key := range []ProjectKey{outsideProject, outsideWorkspace} {
		denied := unpack[map[string]apiError](t, claim(key, frozen.Status, nil))
		if denied["error"] != frozen.Error {
			t.Fatal("claim outside scope differs from the frozen response")
		}
	}
	for _, key := range []ProjectKey{expired, revoked} {
		checkFault(t, claim(key, 409, nil), "invalid_state")
	}
	ownerPath := "/admin/workspaces/" + workspace + "/projects/qa/keys/" + owned.ID
	pending := unpack[ProjectKey](t, rotationRequest(f, 200, "PATCH", ownerPath, testAdmin, map[string]string{"description": "GA11 fixture"}))
	if pending.HandoverState != keyHandoverPending || pending.Status != "active" {
		t.Fatal("offboarding must leave active Keys usable while awaiting handover")
	}
	checkFault(t, claim(owned, 400, map[string]any{"owning_team": nil}), "invalid_request")
	claimed := unpack[ProjectKey](t, claim(owned, 200, map[string]string{"owning_team": "operations"}))
	if claimed.OwnerActorID != claimantID || claimed.OwningTeam != "operations" ||
		claimed.HandoverState != keyHandoverNone || claimed.LineageID != owned.LineageID {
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
			AND workspace_id=$4 AND project_id='qa' AND outcome='ok')`, owner, owned.ID, claimantID, workspace).
		Scan(&events, &offboards, &claims); err != nil || events != 3 || offboards != 1 || claims != 1 {
		t.Fatal("handover events or audit entries were missing or repeated")
	}
}

func TestPostgresGA11HandoverDeadlines(t *testing.T) {
	f, app, clock, start := keyRotationFixture(t)
	expected := loadKeyGovernanceFixture(t).Settings
	settings := expected
	settings.HandoverSuspendDays, settings.HandoverRevokeDays = 2, 5
	rotationRequest(f, 200, "PUT", "/admin/governance-settings", testAdmin, governanceSettingsUpdate{expected, settings})
	const owner = "departing-operator"
	issueOwned := func() issuedKey {
		return f.scopeKey("alpha", "qa", func(m map[string]any) {
			m["owner_actor_id"] = owner
			m["owning_team"] = "reports"
		})
	}
	claimed, abandoned := issueOwned(), issueOwned()
	keyPath := func(key ProjectKey) string { return rotationKeysPath + "/" + key.ID }
	reason := map[string]string{"reason": "GA11 deadline fixture"}
	rotationRequest(f, 200, "POST", "/admin/actors/"+owner+"/offboard", testAdmin, reason)
	waitingTask := seedGovernedTask(t, app, abandoned.Key, governedTask("awaiting-handover"), nil)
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
	if task := f.adminTask(waitingTask); task.Status != "queued" {
		t.Fatal("suspension cancelled the existing task")
	}
	frozen := governanceLineageFixture(t)["resume-handover-overdue"]
	denied := rotationRequest(f, frozen.Status, "POST", keyPath(claimed.Key)+"/resume", testAdmin, reason)
	if unpack[map[string]apiError](t, denied)["error"] != frozen.Error {
		t.Fatal("resume before handover differs from the frozen response")
	}
	success := unpack[ProjectKey](t, rotationRequest(f, 200, "POST", keyPath(claimed.Key)+"/claim", testAdmin, nil))
	expectSuspensionView(t, success, "suspended", keyHandoverOverdue)
	if success.HandoverState != keyHandoverNone || success.OwningTeam != "reports" {
		t.Fatal("claim without a new team did not clear the pending state and preserve the team")
	}
	expectSuspensionView(t, unpack[ProjectKey](t, rotationRequest(f, 200, "POST", keyPath(claimed.Key)+"/resume", testAdmin, reason)), "active", "")

	expected = settings
	settings.HandoverRevokeDays = 3
	rotationRequest(f, 200, "PUT", "/admin/governance-settings", testAdmin, governanceSettingsUpdate{expected, settings})
	revokeAt := due.AddDate(0, 0, 3)
	sweepAt(revokeAt.Add(-time.Second))
	expectSuspensionView(t, listedRotationKey(f, abandoned.Key.ID), "suspended", keyHandoverOverdue)
	sweepAt(revokeAt)
	got := listedRotationKey(f, abandoned.Key.ID)
	if got.Status != "revoked" || got.RevokedAt == nil || !got.RevokedAt.Equal(revokeAt) {
		t.Fatal("abandoned Key was not revoked at the configured grace cutoff")
	}
	if task := f.adminTask(waitingTask); task.Status != "cancelled" || task.ReasonCode != "policy_revoked" {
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
