package gateway

import (
	"context"
	"testing"
	"time"
)

func TestPostgresKeySuspensionGA7(t *testing.T) {
	f, _, clock, start := lineageFixture(t)
	key := f.key("alpha", RoleProject, "qa")
	path := rotationKeysPath + "/" + key.Key.ID
	admin := func(status int, method, suffix string, body any) wireResponse {
		t.Helper()
		return rotationRequest(f, status, method, path+suffix, testAdmin, body)
	}
	for _, action := range []string{"/suspend", "/resume"} {
		checkFault(t, admin(400, "POST", action, map[string]string{"reason": "   "}), "invalid_request")
	}
	checkFault(t, admin(409, "POST", "/resume", map[string]string{"reason": "尚未暫停"}), "invalid_state")

	const workerID = "suspension-worker"
	worker := f.node(workerID, "self_managed", "alpha")
	taskID := f.submit(key.Token, taskInput("before-suspension"))
	work := f.claim(200, workerID, worker, "claim-before-suspension")
	lastUse := listedRotationKey(f, key.Key.ID).LastUsedAt
	if lastUse == nil {
		t.Fatal("successful submission did not record Key usage")
	}
	clock.Store(start.Add(time.Second).Unix())

	const reason = "維護期間停止新請求"
	suspend := map[string]string{"reason": reason}
	suspended := unpack[ProjectKey](t, admin(200, "POST", "/suspend", suspend))
	expectSuspensionView(t, suspended, "suspended", reason)
	expectSuspensionView(t, listedRotationKey(f, key.Key.ID), "suspended", reason)
	patched := unpack[ProjectKey](t, admin(200, "PATCH", "", map[string]string{"description": "Synthetic fixture"}))
	expectSuspensionView(t, patched, "suspended", reason)
	checkFault(t, admin(409, "POST", "/suspend", suspend), "invalid_state")

	frozen := governanceLineageFixture(t)["key-suspended"]
	denied := f.want(frozen.Status, "POST", "/tasks", key.Token, "alice", taskInput("while-suspended"))
	if err := unpack[map[string]apiError](t, denied)["error"]; err != frozen.Error {
		t.Fatal("suspended submission differs from the HTTP fixture")
	}
	checkFault(t, f.want(401, "GET", "/tasks/"+taskID, key.Token, "alice", nil), "credential_suspended")
	got := listedRotationKey(f, key.Key.ID)
	if got.LastUsedAt == nil || !got.LastUsedAt.Equal(*lastUse) {
		t.Fatal("a rejected request changed the Key's last-used time")
	}
	f.finish(200, workerID, worker, work, "succeeded", "result/suspension")
	if task := f.task("", taskID); task.Status != "succeeded" || task.ResultRef != "result/suspension" {
		t.Fatal("Key suspension interrupted the leased task")
	}

	const resumeReason = "維護結束"
	resumed := unpack[ProjectKey](t, admin(200, "POST", "/resume", map[string]string{"reason": resumeReason}))
	expectSuspensionView(t, resumed, "active", "")
	expectSuspensionView(t, listedRotationKey(f, key.Key.ID), "active", "")
	f.submit(key.Token, taskInput("after-resume"))
	if task := f.task(key.Token, taskID); task.Status != "succeeded" {
		t.Fatal("the resumed Key could not read its original task")
	}

	audit := unpack[struct{ Events []AuditEvent }](t, rotationRequest(f, 200, "GET", "/admin/audit?project_id=alpha", testAdmin, nil))
	want := map[string]string{"key.suspend": reason, "key.resume": resumeReason}
	for _, event := range audit.Events {
		reason, ok := want[event.Action]
		if !ok || event.Outcome != "ok" || event.CredentialID != key.Key.ID {
			continue
		}
		if event.Reason != reason || event.WorkspaceID != "qa" || event.Actor == nil {
			t.Fatal("successful Key transition is missing scoped audit details")
		}
		delete(want, event.Action)
	}
	if len(want) != 0 {
		t.Fatal("suspend or resume audit entry is missing")
	}
}

func TestPostgresKeySuspensionStatusPrecedence(t *testing.T) {
	f, _, clock, start := keyRotationFixture(t)
	expires := start.Add(time.Minute)
	key := unpack[issuedKey](t, rotationRequest(f, 201, "POST", rotationKeysPath, testAdmin,
		map[string]any{"name": "Expiring fixture", "workspace_ids": []string{"qa"}, "expires_at": expires}))
	path := rotationKeysPath + "/" + key.Key.ID
	const reason = "暫停至檢查完成"
	body := map[string]string{"reason": reason}
	rotationRequest(f, 200, "POST", path+"/suspend", testAdmin, body)
	clock.Store(expires.Unix())

	check := func(status string) {
		t.Helper()
		expectSuspensionView(t, listedRotationKey(f, key.Key.ID), status, reason)
		update := rotationRequest(f, 200, "PATCH", path, testAdmin, map[string]string{"description": "Synthetic fixture"})
		expectSuspensionView(t, unpack[ProjectKey](t, update), status, reason)
		checkFault(t, f.want(401, "POST", "/tasks", key.Token, "alice", taskInput("terminal-key")), "unauthenticated")
		checkFault(t, rotationRequest(f, 409, "POST", path+"/resume", testAdmin, body), "invalid_state")
	}
	check("expired")
	rotationRequest(f, 204, "DELETE", path, testAdmin, nil)
	check("revoked")
}

func TestPostgresKeySuspensionMigration053(t *testing.T) {
	f, app, _, _ := keyRotationFixture(t)
	legacy := f.key("alpha", RoleProject, "qa").Key
	migration, err := migrations.ReadFile("migrations/053.sql")
	if err != nil {
		t.Fatal("read migration 053")
	}
	if _, err := app.db.Exec(`ALTER TABLE gateway_keys
		DROP COLUMN suspended_at, DROP COLUMN suspended_reason, DROP COLUMN suspended_reason_code`); err != nil {
		t.Fatal("prepare the pre-053 schema")
	}
	if _, err := app.db.Exec(string(migration)); err != nil {
		t.Fatal("apply migration 053")
	}
	expectSuspensionView(t, listedRotationKey(f, legacy.ID), "active", "")
	path := rotationKeysPath + "/" + legacy.ID
	const reason = "等待確認"
	rotationRequest(f, 200, "POST", path+"/suspend", testAdmin, map[string]string{"reason": reason})
	if _, err := app.db.Exec(string(migration)); err != nil {
		t.Fatal("replay migration 053")
	}
	expectSuspensionView(t, listedRotationKey(f, legacy.ID), "suspended", reason)
}

func TestPostgresKeySuspensionHandoverGuard(t *testing.T) {
	f, app, _, _ := keyRotationFixture(t)
	key := f.key("alpha", RoleProject, "qa").Key
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx, now, err := app.transaction(ctx)
	if err != nil {
		t.Fatal("start handover fixture transaction")
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, gateway: app}
	if _, _, err := op.suspendProjectKey(key.ProjectID, key.ID, keyHandoverOverdue, ""); err != nil {
		t.Fatal("seed the handover suspension")
	}
	if _, err := op.exec(`UPDATE gateway_keys SET handover_state='suspended_pending',
		handover_due_at=$2,handover_suspended_at=$2 WHERE id=$1`, key.ID, op.now); err != nil {
		t.Fatal("record the overdue handover state")
	}
	if err := op.commit(); err != nil {
		t.Fatal("commit the handover suspension")
	}
	frozen := governanceLineageFixture(t)["resume-handover-overdue"]
	path := rotationKeysPath + "/" + key.ID + "/resume"
	denied := rotationRequest(f, frozen.Status, "POST", path, testAdmin, map[string]string{"reason": "嘗試恢復"})
	if fault := unpack[map[string]apiError](t, denied)["error"]; fault != frozen.Error {
		t.Fatal("handover guard differs from the HTTP fixture")
	}
	expectSuspensionView(t, listedRotationKey(f, key.ID), "suspended", keyHandoverOverdue)
}

func expectSuspensionView(t *testing.T, key ProjectKey, status, reason string) {
	t.Helper()
	if key.Status != status {
		t.Fatalf("Key status %s, want %s", key.Status, status)
	}
	if reason == "" && key.SuspendedReason != nil || reason != "" && (key.SuspendedReason == nil || *key.SuspendedReason != reason) {
		t.Fatal("Key response has an unexpected suspension reason")
	}
}
