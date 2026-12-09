package gateway

import (
	"context"
	"testing"
	"time"
)

func TestPostgresKeySuspensionGA7(t *testing.T) {
	f, app, clock, start := lineageFixture(t)
	key := f.scopeKey("alpha", "qa")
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
	taskID := seedGovernedTask(t, app, key.Key, governedTask("before-suspension"), nil)
	work := f.claim(200, workerID, worker, "claim-before-suspension")
	f.task(key.Token, taskID)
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
	denied := f.want(frozen.Status, "POST", "/tasks", key.Token, "alice", governedTask("while-suspended"))
	if err := unpack[map[string]apiError](t, denied)["error"]; err != frozen.Error {
		t.Fatal("suspended submission differs from the HTTP fixture")
	}
	checkFault(t, f.want(401, "GET", "/tasks/"+taskID, key.Token, "alice", nil), "credential_suspended")
	got := listedRotationKey(f, key.Key.ID)
	if got.LastUsedAt == nil || !got.LastUsedAt.Equal(*lastUse) {
		t.Fatal("a rejected request changed the Key's last-used time")
	}
	f.finish(200, workerID, worker, work, "succeeded", "result/suspension")
	if task := f.adminTask(taskID); task.Status != "succeeded" {
		t.Fatal("Key suspension interrupted the leased task")
	}

	const resumeReason = "維護結束"
	resumed := unpack[ProjectKey](t, admin(200, "POST", "/resume", map[string]string{"reason": resumeReason}))
	expectSuspensionView(t, resumed, "active", "")
	expectSuspensionView(t, listedRotationKey(f, key.Key.ID), "active", "")
	f.submit(key.Token, governedTask("before-suspension"))
	if task := f.task(key.Token, taskID); task.Status != "succeeded" || task.ResultRef != "result/suspension" {
		t.Fatal("the resumed Key could not read its original task")
	}

	var auditCount int
	if err := app.db.QueryRow(`SELECT count(*) FROM gateway_audit WHERE workspace_id='alpha' AND project_id='qa'
		AND outcome='ok' AND credential_id=$1 AND actor_id<>'' AND
		((action='key.suspend' AND reason=$2) OR (action='key.resume' AND reason=$3))`,
		key.Key.ID, reason, resumeReason).Scan(&auditCount); err != nil || auditCount != 2 {
		t.Fatalf("suspend or resume audit entry is missing (%d entries, %v)", auditCount, err)
	}
}

func TestPostgresKeySuspensionStatusPrecedence(t *testing.T) {
	f, _, clock, start := keyRotationFixture(t)
	expires := start.Add(time.Minute)
	key := f.scopeKey("alpha", "qa", func(m map[string]any) {
		m["name"] = "Expiring fixture"
		m["expires_at"] = expires
	})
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
		checkFault(t, f.want(401, "POST", "/tasks", key.Token, "alice", governedTask("terminal-key")), "unauthenticated")
		checkFault(t, rotationRequest(f, 409, "POST", path+"/resume", testAdmin, body), "invalid_state")
	}
	check("expired")
	rotationRequest(f, 204, "DELETE", path, testAdmin, nil)
	check("revoked")
}

func TestPostgresKeySuspensionHandoverGuard(t *testing.T) {
	f, app, _, _ := keyRotationFixture(t)
	key := f.scopeKey("alpha", "qa").Key
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx, now, err := app.transaction(ctx)
	if err != nil {
		t.Fatal("start handover fixture transaction")
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, gateway: app}
	if _, _, err := op.suspendProjectKey(key.WorkspaceID, key.ProjectID, key.ID, keyHandoverOverdue, ""); err != nil {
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
