package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
	"time"
)

const keyReviewsPath = "/admin/key-reviews"

type keyReviewList struct {
	Reviews []keyReview `json:"reviews"`
}

type keyReviewEnvelope struct {
	ID         string    `json:"id"`
	Version    int       `json:"version"`
	OccurredAt time.Time `json:"occurred_at"`
	Type       string    `json:"type"`
	ProjectID  string    `json:"project_id"`
	Workspaces []string  `json:"workspace_ids"`
	Subject    eventSubject
	Data       map[string]string
}

func reviewAttestationPath(review keyReview) string {
	return "/admin/projects/" + review.ProjectID + "/key-reviews/" + review.ID + "/attest"
}

func readKeyReviews(f fixture, query string) []keyReview {
	f.t.Helper()
	return unpack[keyReviewList](f.t, rotationRequest(f, 200, "GET", keyReviewsPath+query, testAdmin, nil)).Reviews
}

func sweepReviewsTogether(t *testing.T, apps ...*Gateway) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := make(chan struct{})
	results := make(chan error, len(apps))
	for _, app := range apps {
		go func() {
			<-start
			results <- app.sweepKeyReviews(ctx)
		}()
	}
	close(start)
	for range apps {
		if err := <-results; err != nil {
			t.Errorf("review sweep failed: %v", err)
		}
	}
	if t.Failed() {
		t.FailNow()
	}
}

func TestPostgresGA12KeyReviews(t *testing.T) {
	f, app, clock, start := keyRotationFixture(t)
	peer, second := startConsumerLineageFixture(f, AdminConfig{Identity: func(*http.Request) (AdminIdentity, error) {
		return AdminIdentity{Actor: Actor{Kind: "human", ID: "review-auditor"}, Grants: []Grant{{
			Role: RoleAuditor, Scope: Scope{"alpha", "qa"}, Permissions: []string{PermissionAuditExport},
		}}}, nil
	}}, func() time.Time { return time.Unix(clock.Load(), 0) })
	legacy := f.key("alpha", RoleProject, "qa")
	prod := f.key("alpha", RoleProject, "qa")
	nonProd := f.key("alpha", RoleProject, "qa")
	f.key("alpha", RoleProjectAdmin)
	metadata := loadKeyGovernanceFixture(t)
	defaults := metadata.Settings
	rotationRequest(f, 200, "PATCH", rotationKeysPath+"/"+prod.Key.ID, testAdmin, metadata.Backfill.Prod)
	rotationRequest(f, 200, "PATCH", rotationKeysPath+"/"+nonProd.Key.ID, testAdmin, metadata.Backfill.NonProd)
	advance := func(days int, seconds int64) {
		clock.Store(start.AddDate(0, 0, days).Unix() + seconds)
	}
	advance(defaults.ReviewProdDays-15, 0)
	sweepReviewsTogether(t, app, second)
	byLineage := make(map[string]keyReview)
	for _, review := range readKeyReviews(f, "?project_id=alpha&workspace_id=qa&status=due") {
		byLineage[review.LineageID] = review
		if review.AttestedAt != nil || review.AttestedBy != nil || review.Outcome != nil || review.Note != nil {
			t.Fatal("pending review returned attestation details")
		}
	}
	if len(byLineage) != 3 {
		t.Fatal("expected one review per consumer lineage")
	}
	for _, key := range []issuedKey{legacy, prod, nonProd} {
		days := defaults.ReviewProdDays
		if key.Key.ID == nonProd.Key.ID {
			days = defaults.ReviewNonProdDays
		}
		if review := byLineage[key.Key.ID]; !review.DueAt.Equal(start.AddDate(0, 0, days)) || review.Status != "due" {
			t.Fatalf("expected %d days before first review", days)
		}
	}
	assertKeyReviewEvents(t, app, "review.due", start, nil)
	advance(defaults.ReviewProdDays-14, 0)
	sweepReviewsTogether(t, app, second)
	legacyReview, prodReview := byLineage[legacy.Key.ID], byLineage[prod.Key.ID]
	reminderTime := start.AddDate(0, 0, defaults.ReviewProdDays-14)
	assertKeyReviewEvents(t, app, "review.due", reminderTime, []keyReview{legacyReview, prodReview})

	settings := unpack[GovernanceSettings](t, rotationRequest(f, 200, "GET", "/admin/governance-settings", testAdmin, nil))
	settings.ReviewProdDays += 11
	settings.ReviewGraceDays -= 2
	rotationRequest(f, 200, "PUT", "/admin/governance-settings", testAdmin, settings)
	keep := keyReviewAttestation{"keep", "確認服務仍在使用"}
	kept := unpack[keyReview](t, rotationRequest(f, 200, "POST", reviewAttestationPath(prodReview), testAdmin, keep))
	if kept.Status != "done" || kept.Outcome == nil || *kept.Outcome != keep.Outcome || kept.Note == nil || *kept.Note != keep.Note ||
		kept.AttestedAt == nil || !kept.AttestedAt.Equal(reminderTime) || kept.AttestedBy == nil || *kept.AttestedBy == "" {
		t.Fatal("keep did not complete the current review")
	}
	checkFault(t, rotationRequest(f, 409, "POST", reviewAttestationPath(prodReview), testAdmin, keep), "invalid_state")
	for _, pending := range readKeyReviews(f, "?status=due") {
		if pending.LineageID == prod.Key.ID {
			if pending.ID == prodReview.ID || !pending.DueAt.Equal(reminderTime.AddDate(0, 0, settings.ReviewProdDays)) {
				t.Fatal("keep did not use the configured interval and attestation time")
			}
			delete(byLineage, prod.Key.ID)
		}
	}
	if _, exists := byLineage[prod.Key.ID]; exists {
		t.Fatal("kept lineage has no next review")
	}

	advance(defaults.ReviewProdDays, 0)
	sweepReviewsTogether(t, app, second)
	if overdue := readKeyReviews(f, "?status=overdue"); len(overdue) != 1 || overdue[0].ID != legacyReview.ID {
		t.Fatal("due review did not move to overdue during grace")
	}
	assertKeyReviewEvents(t, app, "review.overdue", start, nil)
	advance(defaults.ReviewProdDays+settings.ReviewGraceDays, -1)
	rotationRequest(f, 200, "PATCH", rotationKeysPath+"/"+legacy.Key.ID, testAdmin, metadata.Backfill.Prod)
	next := unpack[issuedKey](t, rotationRequest(f, 201, "POST", rotationKeysPath+"/"+legacy.Key.ID+"/rotate", testAdmin, nil))
	sweepReviewsTogether(t, app, second)
	assertKeyReviewEvents(t, app, "review.overdue", start, nil)
	for _, key := range []issuedKey{legacy, next} {
		expectSuspensionView(t, listedRotationKey(f, key.Key.ID), "active", "")
	}
	worker := f.node("review-worker", "self_managed", "alpha")
	taskID := f.submit(legacy.Token, taskInput("review-in-progress"))
	work := f.claim(200, "review-worker", worker, "review-in-progress")
	queued := f.submit(next.Token, taskInput("review-queued"))

	advance(defaults.ReviewProdDays+settings.ReviewGraceDays, 0)
	// An outbox failure must leave the review, Key status and audit unchanged.
	if _, err := app.db.Exec(`ALTER TABLE gateway_event_outbox ADD CONSTRAINT fixture_review_failure CHECK (event_type<>'review.overdue')`); err != nil {
		t.Fatal("set review outbox failure fixture")
	}
	if err := app.sweepKeyReviews(context.Background()); err == nil {
		t.Fatal("expected review sweep to roll back")
	}
	expectSuspensionView(t, listedRotationKey(f, next.Key.ID), "active", "")
	if _, err := app.db.Exec(`ALTER TABLE gateway_event_outbox DROP CONSTRAINT fixture_review_failure`); err != nil {
		t.Fatal("remove review outbox failure fixture")
	}
	sweepReviewsTogether(t, app, second)
	overdueTime := start.AddDate(0, 0, defaults.ReviewProdDays+settings.ReviewGraceDays)
	assertKeyReviewEvents(t, app, "review.overdue", overdueTime, []keyReview{legacyReview})
	for _, key := range []issuedKey{legacy, next} {
		expectSuspensionView(t, listedRotationKey(f, key.Key.ID), "suspended", keyReviewOverdue)
		checkFault(t, f.want(401, "POST", "/tasks", key.Token, "alice", taskInput("review-blocked")), "credential_suspended")
	}
	f.finish(200, "review-worker", worker, work, "succeeded", "result/review")
	if got := f.task("", taskID); got.Status != "succeeded" {
		t.Fatal("periodic review suspension stopped the running task")
	}

	revoke := keyReviewAttestation{"revoke", "服務已停止使用"}
	revoked := unpack[keyReview](t, rotationRequest(f, 200, "POST", reviewAttestationPath(legacyReview), testAdmin, revoke))
	if revoked.Status != "done" || revoked.Outcome == nil || *revoked.Outcome != revoke.Outcome {
		t.Fatal("revoke did not complete the current review")
	}
	for _, key := range []issuedKey{legacy, next} {
		if got := listedRotationKey(f, key.Key.ID); got.RevokedAt == nil || !got.RevokedAt.Equal(overdueTime) {
			t.Fatal("revoke did not revoke both members of the lineage")
		}
	}
	if got := f.task("", queued); got.Status != "cancelled" || got.ReasonCode != "policy_revoked" {
		t.Fatal("revocation did not cancel outstanding work")
	}
	sweepReviewsTogether(t, app, second)
	if got := readKeyReviews(f, "?status=done"); len(got) != 2 || len(readKeyReviews(f, "?status=overdue")) != 0 {
		t.Fatal("completed history or pending reviews changed after a replay")
	}

	checkpoint := unpack[auditCheckpoint](t, rotationRequest(peer, 201, "POST", "/admin/audit/exports", "", map[string]any{
		"scope": Scope{"alpha", "qa"}, "query": eventFilters{Action: auditKeyReview, Outcome: "ok"}, "snapshot": true,
	}))
	delivery := rotationRequest(peer, 200, "GET", "/admin/audit/exports/"+checkpoint.ID, "", nil)
	wantAudit := map[string]string{
		legacyReview.ID + "/review_due": legacy.Key.ID, prodReview.ID + "/review_due": prod.Key.ID,
		legacyReview.ID + "/review_overdue": legacy.Key.ID, prodReview.ID + "/review_kept": prod.Key.ID,
		legacyReview.ID + "/review_revoked": legacy.Key.ID,
	}
	for _, event := range unpack[auditDelivery](t, delivery).Events {
		id := event.ResourceID + "/" + event.ReasonCode
		if event.CredentialID == "" || wantAudit[id] != event.CredentialID || event.Scope != (Scope{"alpha", "qa"}) || event.Actor == nil {
			t.Fatal("unexpected or duplicate exported review record")
		}
		delete(wantAudit, id)
	}
	if len(wantAudit) != 0 {
		t.Fatal("audit export did not include every review transition")
	}
}

func assertKeyReviewEvents(t *testing.T, app *Gateway, kind string, at time.Time, reviews []keyReview) {
	t.Helper()
	raw, err := os.ReadFile("../../contracts/fixtures/consumer-governance/events.json")
	var frozen struct{ Events []keyReviewEnvelope }
	if err != nil || json.Unmarshal(raw, &frozen) != nil {
		t.Fatal("read frozen consumer events")
	}
	want := make(map[string]keyReviewEnvelope)
	for _, event := range frozen.Events {
		if event.Type == kind {
			for _, review := range reviews {
				normalized := event
				normalized.OccurredAt, normalized.ProjectID, normalized.Workspaces = at, review.ProjectID, []string{"qa"}
				normalized.Subject.ID, normalized.Subject.LineageID = review.ID, review.LineageID
				normalized.Data = map[string]string{"review_id": review.ID, "due_at": review.DueAt.Format(time.RFC3339)}
				want[review.ID] = normalized
			}
		}
	}
	if len(want) != len(reviews) {
		t.Fatal("missing frozen review event")
	}
	rows, err := app.db.Query(`SELECT body FROM gateway_event_outbox WHERE event_type=$1`, kind)
	if err != nil {
		t.Fatal("read review event outbox")
	}
	defer rows.Close()
	for rows.Next() {
		var body []byte
		var actual keyReviewEnvelope
		if rows.Scan(&body) != nil || json.Unmarshal(body, &actual) != nil || actual.ID == "" {
			t.Fatal("invalid review event envelope")
		}
		expected := want[actual.Subject.ID]
		actual.ID = expected.ID
		if !reflect.DeepEqual(actual, expected) {
			t.Fatalf("%s differs from its fixture or was emitted more than once", kind)
		}
		delete(want, actual.Subject.ID)
	}
	if rows.Err() != nil || len(want) != 0 {
		t.Fatalf("missing expected %s events", kind)
	}
}

func TestPostgresGA12KeyReviewScope(t *testing.T) {
	f := newPostgresFixture(t)
	f.config.HeartbeatInterval, f.config.LeaseTTL = time.Hour, 3*time.Hour
	mux := http.NewServeMux()
	server := httptest.NewUnstartedServer(mux)
	t.Cleanup(server.Close)
	base := "http://" + server.Listener.Addr().String()
	idp := newEnterpriseOIDCProvider(t, base+oidcCallbackPath)
	app := openEnterprise(t, f.config, AdminConfig{OIDC: &OIDCConfig{
		Issuer: idp.issuer.String(), ClientID: testOIDCClient, ClientSecret: testOIDCSecret, RedirectURL: idp.callback,
	}})
	mux.Handle("/v1/", app)
	server.Start()
	f.base = base
	policy := basicPolicy("qa", "ops")
	f.project("alpha", policy, policy)
	f.project("beta", policy, policy)
	qa := f.key("alpha", RoleProject, "qa").Key.ID
	multi := f.key("alpha", RoleProject, "qa", "ops").Key.ID
	other := f.key("beta", RoleProject, "qa").Key.ID
	if _, err := app.db.Exec(`INSERT INTO gateway_workbench_workspaces (id) VALUES ('review-team');
		INSERT INTO gateway_workbench_projects (id,workspace_id) VALUES ('review-qa','review-team');
		INSERT INTO gateway_workbench_scope_mappings
		(legacy_project_id,legacy_workspace_id,project_id,workspace_id,source,confirmed_by)
		VALUES ('alpha','qa','review-qa','review-team','fixture','validation')`); err != nil {
		t.Fatal("seed review Workspace mapping")
	}
	sweepReviewsTogether(t, app)
	reviews := make(map[string]keyReview)
	for _, review := range readKeyReviews(f, "") {
		reviews[review.LineageID] = review
	}
	if len(reviews) != 3 {
		t.Fatal("missing review scope fixtures")
	}
	login := func(subject, role string) *http.Client {
		t.Helper()
		rotationRequest(f, 201, "PUT", "/admin/workbench/role-assignments/"+subject, testAdmin, map[string]any{
			"subject": subject, "role": role, "scope": workbenchScope{WorkspaceID: "review-team"}, "reason": " review fixture ",
		})
		idp.workbenchIdentity(subject, nil)
		client := enterpriseBrowserClient(t)
		enterpriseRequest(t, client, "GET", beginTestOIDC(t, client, base), nil, 303)
		return client
	}
	manager := login("review-manager", workbenchWorkspaceAdmin)
	auditor := login("review-reader", workbenchAudit)
	request := func(client *http.Client, status int, method, path string, body any) wireResponse {
		t.Helper()
		_, response := enterpriseRequest(t, client, method, base+"/v1"+path, body, status)
		return response
	}
	for _, client := range []*http.Client{manager, auditor} {
		visible := unpack[keyReviewList](t, request(client, 200, "GET", keyReviewsPath+"?project_id=alpha&workspace_id=qa", nil)).Reviews
		if len(visible) != 1 || visible[0].LineageID != qa {
			t.Fatal("review list exposes a lineage outside the caller's Workspace")
		}
		checkFault(t, request(client, 404, "GET", keyReviewsPath+"?project_id=alpha&workspace_id=ops", nil), "not_found")
	}
	attest := keyReviewAttestation{"keep", "範圍驗收"}
	checkFault(t, request(auditor, 403, "POST", reviewAttestationPath(reviews[qa]), attest), "forbidden")
	checkFault(t, request(manager, 404, "POST", reviewAttestationPath(reviews[multi]), attest), "not_found")
	frozen := governanceLineageFixture(t)["attest-outside-project"]
	if got := unpack[map[string]apiError](t, request(manager, frozen.Status, "POST", reviewAttestationPath(reviews[other]), attest))["error"]; got != frozen.Error {
		t.Fatal("cross-Project review denial differs from the frozen fixture")
	}
	checkFault(t, request(manager, 400, "POST", reviewAttestationPath(reviews[qa]), keyReviewAttestation{"keep", " "}), "invalid_request")
	request(manager, 200, "POST", reviewAttestationPath(reviews[qa]), attest)
	legacyAdmin := f.key("alpha", RoleProjectAdmin)
	rotationRequest(f, 200, "GET", keyReviewsPath+"?project_id=alpha", legacyAdmin.Token, nil)
	checkFault(t, rotationRequest(f, 403, "POST", reviewAttestationPath(reviews[multi]), legacyAdmin.Token, attest), "forbidden")
}

func TestPostgresKeyReviewMigration058(t *testing.T) {
	f, app, _, _ := keyRotationFixture(t)
	f.key("alpha", RoleProject, "qa")
	migration, err := migrations.ReadFile("migrations/058.sql")
	if err != nil {
		t.Fatal("read review migration")
	}
	if _, err := app.db.Exec(`DROP TABLE gateway_key_reviews; DROP INDEX gateway_keys_review_lineage`); err != nil {
		t.Fatal("prepare pre-058 schema")
	}
	if _, err := app.db.Exec(string(migration)); err != nil {
		t.Fatal("apply migration 058")
	}
	sweepReviewsTogether(t, app)
	before := readKeyReviews(f, "?status=due")
	if len(before) != 1 {
		t.Fatal("migration did not support review of an existing lineage")
	}
	rotationRequest(f, 200, "POST", reviewAttestationPath(before[0]), testAdmin, keyReviewAttestation{"keep", "保留"})
	before = readKeyReviews(f, "")
	if _, err := app.db.Exec(string(migration)); err != nil {
		t.Fatal("replay migration 058")
	}
	sweepReviewsTogether(t, app)
	if after := readKeyReviews(f, ""); len(before) != 2 || !reflect.DeepEqual(before, after) {
		t.Fatal("migration replay changed review history or the next review")
	}
}
