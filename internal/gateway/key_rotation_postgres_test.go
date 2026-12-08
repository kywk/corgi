package gateway

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

const rotationKeysPath = "/admin/projects/alpha/keys"

func keyRotationFixture(t *testing.T) (fixture, *Gateway, *atomic.Int64, time.Time) {
	t.Helper()
	f := newPostgresFixture(t)
	// Trigger the regular sweep explicitly, without waiting for a ticker.
	f.config.HeartbeatInterval = time.Hour
	f.config.LeaseTTL = 3 * time.Hour
	start := time.Now().UTC().Truncate(time.Second)
	clock := new(atomic.Int64)
	clock.Store(start.Unix())
	f, app := startConsumerLineageFixture(f, AdminConfig{}, func() time.Time { return time.Unix(clock.Load(), 0) })
	p := basicPolicy("qa")
	f.project("alpha", p, p)
	f.addAgent(testAgent, "work", routeNone, 0)
	f.assignAgent("alpha", "qa", testAgent)
	return f, app, clock, start
}

func rotationRequest(f fixture, status int, method, path, credential string, body any) wireResponse {
	f.t.Helper()
	response, err := f.exchange(method, path, credential, "", body)
	if err != nil {
		f.t.Fatalf("%s %s failed", method, path)
	}
	if response.code != status {
		f.t.Fatalf("%s %s returned %d, want %d", method, path, response.code, status)
	}
	return response
}

func listedRotationKey(f fixture, id string) ProjectKey {
	f.t.Helper()
	listed := unpack[struct{ Keys []ProjectKey }](f.t, rotationRequest(f, 200, "GET", rotationKeysPath, testAdmin, nil))
	for _, key := range listed.Keys {
		if key.ID == id {
			return key
		}
	}
	f.t.Fatal("Key is missing from the Project list")
	return ProjectKey{}
}

func runKeyRotationSweep(app *Gateway) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx, now, err := app.transaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, gateway: app}
	if err := op.expireWithKeyRotations(); err != nil {
		return err
	}
	return op.commit()
}

func TestPostgresKeyRotationGA3(t *testing.T) {
	f, app, clock, start := keyRotationFixture(t)
	peer, other := startConsumerLineageFixture(f, AdminConfig{}, func() time.Time { return time.Unix(clock.Load(), 0) })
	old := f.key("alpha", RoleProject, "qa")
	path := rotationKeysPath + "/" + old.Key.ID
	f.backfillKeyForRotation(path)
	next := unpack[issuedKey](t, rotationRequest(f, 201, "POST", path+"/rotate", testAdmin, map[string]int{"overlap_days": 1}))
	if next.Key.ID == old.Key.ID || next.Key.SupersedesKeyID == nil || *next.Key.SupersedesKeyID != old.Key.ID ||
		next.Key.LineageID != old.Key.LineageID || next.Key.Role != old.Key.Role || next.Key.RevokeAfter != nil ||
		!slices.Equal(next.Key.WorkspaceIDs, old.Key.WorkspaceIDs) {
		t.Fatal("successor did not retain its lineage and scope with the expected predecessor")
	}
	until := start.Add(24 * time.Hour)
	planned := listedRotationKey(peer, old.Key.ID)
	if planned.RevokeAfter == nil || !planned.RevokeAfter.Equal(until) || planned.RevokedAt != nil ||
		planned.ExpiresAt == nil || old.Key.ExpiresAt == nil || !planned.ExpiresAt.Equal(*old.Key.ExpiresAt) {
		t.Fatal("old Key schedule or existing lifetime differs from the expected values")
	}
	if listed := listedRotationKey(peer, next.Key.ID); listed.SupersedesKeyID == nil || *listed.SupersedesKeyID != old.Key.ID {
		t.Fatal("successor list entry is missing the predecessor")
	}

	clock.Store(until.Add(-time.Second).Unix())
	if err := runKeyRotationSweep(app); err != nil {
		t.Fatal(err)
	}
	workerID := "rotation-worker"
	worker := f.node(workerID, "self_managed", "alpha")
	inFlight := f.submit(old.Token, taskInput("old-during-overlap"))
	attempt := f.claim(200, workerID, worker, "rotation-overlap-claim")
	queued := peer.submit(next.Token, taskInput("new-during-overlap"))
	if inFlight == queued {
		t.Fatal("both Keys did not produce independent submissions")
	}
	clock.Store(until.Unix())
	startSweeps := make(chan struct{})
	results := make(chan error, 2)
	for _, instance := range []*Gateway{app, other} {
		go func() {
			<-startSweeps
			results <- runKeyRotationSweep(instance)
		}()
	}
	close(startSweeps)
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	checkFault(t, f.want(401, "POST", "/tasks", old.Token, "alice", taskInput("after-revocation")), "unauthenticated")
	peer.submit(next.Token, taskInput("next-after-revocation"))
	if got := peer.task(next.Token, inFlight); got.Status != "cancelling" || got.ReasonCode != "policy_revoked" {
		t.Fatal("automatic revocation did not begin cancellation of the old Key's attempt")
	}
	checkFault(t, f.finish(409, workerID, worker, attempt, "succeeded", "result/late"), "stale_lease")
	f.finish(200, workerID, worker, attempt, "cancelled", "")
	if got := peer.task(next.Token, inFlight); got.Status != "cancelled" || got.ReasonCode != "policy_revoked" {
		t.Fatal("the worker did not complete cancellation with the revocation reason")
	}
	if got := peer.task(next.Token, queued); got.Status != "queued" {
		t.Fatal("automatic revocation changed a task submitted by the successor")
	}
	if got := listedRotationKey(peer, old.Key.ID); got.RevokedAt == nil || !got.RevokedAt.Equal(until) {
		t.Fatal("old Key was not revoked at the scheduled boundary")
	}
	var audits int
	for _, event := range unpack[struct{ Events []AuditEvent }](t, f.want(200, "GET", "/admin/audit?project_id=alpha", testAdmin, "", nil)).Events {
		if event.CredentialID != old.Key.ID || event.Action != "key.revoke" || event.Outcome != "ok" {
			continue
		}
		audits++
		if event.ReasonCode != "rotation_completed" || !event.At.Equal(until) || event.Actor == nil || event.Actor.Kind != "system" {
			t.Fatal("automatic revocation has an unexpected audit reason, time or actor")
		}
	}
	var revocations, completions, total int
	err := app.db.QueryRow(`SELECT count(*) FILTER (WHERE event_type='key.revoked' AND envelope->'data'=$3::jsonb),
		count(*) FILTER (WHERE event_type='key.rotation_completed' AND envelope->'data'=jsonb_build_object('successor_key_id',$2::text)),
		count(*) FROM (SELECT event_type,convert_from(body,'UTF8')::jsonb AS envelope FROM gateway_event_outbox) events
		WHERE envelope#>>'{subject,id}'=$1`, old.Key.ID, next.Key.ID,
		`{"reason_code":"rotation_completed"}`).Scan(&revocations, &completions, &total)
	if err != nil {
		t.Fatal(err)
	}
	if audits != 1 || revocations != 1 || completions != 1 || total != 2 {
		t.Fatalf("two sweepers produced %d audit entries and %d revocation, %d completion, %d total events",
			audits, revocations, completions, total)
	}
}

func TestPostgresKeyRotationValidation(t *testing.T) {
	f, _, _, start := keyRotationFixture(t)
	data, err := os.ReadFile("../../contracts/fixtures/consumer-governance/http.json")
	if err != nil {
		t.Fatal(err)
	}
	var frozen struct {
		Errors []struct {
			Case   string
			Status int
			Error  apiError
		}
		Settings struct {
			Default int `json:"rotation_overlap_default_days"`
			Max     int `json:"rotation_overlap_max_days"`
		}
	}
	if err := json.Unmarshal(data, &frozen); err != nil {
		t.Fatal(err)
	}
	old := f.key("alpha", RoleProject, "qa")
	path := rotationKeysPath + "/" + old.Key.ID + "/rotate"
	f.backfillKeyForRotation(rotationKeysPath + "/" + old.Key.ID)
	assertFrozenError := func(name string, body any) {
		t.Helper()
		for _, want := range frozen.Errors {
			if want.Case == name {
				response := rotationRequest(f, want.Status, "POST", path, testAdmin, body)
				if got := unpack[struct{ Error apiError }](t, response).Error; got != want.Error {
					t.Fatalf("HTTP error differs from frozen case %s", name)
				}
				return
			}
		}
		t.Fatalf("missing HTTP fixture %s", name)
	}
	f.project("beta", basicPolicy("qa"), basicPolicy("qa"))
	admin := f.key("beta", RoleProjectAdmin)
	checkFault(t, rotationRequest(f, 404, "POST", path, admin.Token, nil), "not_found")
	for _, days := range []any{0, -1, 1.5, nil, frozen.Settings.Max + 1} {
		assertFrozenError("overlap-exceeds-limit", map[string]any{"overlap_days": days})
	}
	rotationRequest(f, 400, "POST", path, testAdmin, map[string]any{"expires_at": start})
	if got := listedRotationKey(f, old.Key.ID); got.RevokeAfter != nil || got.SupersedesKeyID != nil {
		t.Fatal("a rejected rotation modified the original Key")
	}
	next := unpack[issuedKey](t, rotationRequest(f, 201, "POST", path, testAdmin, nil))
	assertFrozenError("duplicate-rotation", map[string]int{"overlap_days": 1})
	if got := listedRotationKey(f, old.Key.ID); got.RevokeAfter == nil ||
		!got.RevokeAfter.Equal(start.Add(time.Duration(frozen.Settings.Default)*24*time.Hour)) {
		t.Fatal("rotation without overlap_days did not retain the default schedule")
	}
	requestedExpiry := start.Add(120 * 24 * time.Hour)
	last := unpack[issuedKey](t, rotationRequest(f, 201, "POST", rotationKeysPath+"/"+next.Key.ID+"/rotate", testAdmin,
		map[string]any{"expires_at": requestedExpiry, "overlap_days": frozen.Settings.Max}))
	if last.Key.ExpiresAt == nil || !last.Key.ExpiresAt.Equal(requestedExpiry) || last.Key.LineageID != old.Key.LineageID {
		t.Fatal("rotation did not retain the requested expiry and lineage")
	}
	if got := listedRotationKey(f, next.Key.ID); got.RevokeAfter == nil ||
		!got.RevokeAfter.Equal(start.Add(time.Duration(frozen.Settings.Max)*24*time.Hour)) {
		t.Fatal("rotation did not accept the maximum overlap")
	}
}

func TestPostgresKeyRotationMigration047(t *testing.T) {
	f, app, _, start := keyRotationFixture(t)
	// A writer using the old schema can omit both rotation columns.
	if _, err := app.db.Exec(`INSERT INTO gateway_keys(id,project_id,name,role,workspace_ids,token_hash,created_at)
		VALUES ('legacy','alpha','Legacy','project','{qa}',$1,$2)`, tokenHash(t.Name()), start); err != nil {
		t.Fatal(err)
	}
	f.backfillKeyForRotation(rotationKeysPath + "/legacy")
	next := unpack[issuedKey](t, rotationRequest(f, 201, "POST", rotationKeysPath+"/legacy/rotate", testAdmin, nil))
	statement, err := migrations.ReadFile("migrations/047.sql")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := app.db.Exec(string(statement)); err != nil {
			t.Fatal(err)
		}
	}
	old, successor := listedRotationKey(f, "legacy"), listedRotationKey(f, next.Key.ID)
	if old.RevokeAfter == nil || !old.RevokeAfter.Equal(start.Add(14*24*time.Hour)) || old.SupersedesKeyID != nil ||
		old.ExpiresAt != nil || old.RevokedAt != nil || successor.SupersedesKeyID == nil || *successor.SupersedesKeyID != old.ID ||
		successor.LineageID != old.ID || successor.RevokeAfter != nil {
		t.Fatal("replaying migration 047 changed the legacy Key or its rotation")
	}
}
