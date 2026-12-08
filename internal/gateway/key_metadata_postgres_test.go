package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
	"time"
)

const governanceSettingsPath = "/v1/admin/governance-settings"

type keyGovernanceFixture struct {
	Settings GovernanceSettings
	Backfill struct {
		Prod            map[string]string
		NonProd         map[string]string `json:"non_prod"`
		AuditReasonCode string            `json:"audit_reason_code"`
	} `json:"metadata_backfill"`
}

func loadKeyGovernanceFixture(t *testing.T) keyGovernanceFixture {
	t.Helper()
	var fixture keyGovernanceFixture
	raw, err := os.ReadFile("../../contracts/fixtures/consumer-governance/http.json")
	if err != nil || json.Unmarshal(raw, &fixture) != nil {
		t.Fatal("read governance HTTP fixture")
	}
	return fixture
}

func (f fixture) backfillKeyForRotation(path string) {
	f.t.Helper()
	metadata := loadKeyGovernanceFixture(f.t).Backfill.Prod
	rotationRequest(f, 200, "PATCH", path, testAdmin, metadata)
}

func keyGovernanceGateway(t *testing.T) (fixture, *Gateway, *eventTestClock) {
	t.Helper()
	f := newPostgresFixture(t)
	f.config.HeartbeatInterval = time.Hour
	f.config.LeaseTTL = 3 * time.Hour
	clock := newEventTestClock()
	f, app := startConsumerLineageFixture(f, AdminConfig{Identity: func(r *http.Request) (AdminIdentity, error) {
		var grant Grant
		switch r.Header.Get("X-Fixture-Actor") {
		case "platform":
			grant.Role = RolePlatformAdmin
		case "project":
			grant = Grant{Role: RoleProjectAdmin, Scope: Scope{ProjectID: "alpha"}}
		case "other":
			grant = Grant{Role: RoleProjectAdmin, Scope: Scope{ProjectID: "beta"}}
		default:
			return AdminIdentity{}, nil
		}
		return AdminIdentity{Actor: Actor{Kind: "human", ID: r.Header.Get("X-Fixture-Actor")}, Grants: []Grant{grant}}, nil
	}}, clock.now)
	p := basicPolicy("qa")
	f.project("alpha", p, p)
	return f, app, clock
}

func governanceRequest(t *testing.T, app *Gateway, status int, actor, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buffer bytes.Buffer
	if body != nil && json.NewEncoder(&buffer).Encode(body) != nil {
		t.Fatal("encode governance request")
	}
	req := httptest.NewRequest(method, path, &buffer)
	req.Header.Set("X-Fixture-Actor", actor)
	req.Header.Set("Content-Type", "application/json")
	out := httptest.NewRecorder()
	app.ServeHTTP(out, req)
	if out.Code != status {
		t.Fatalf("%s %s returned %d, want %d", method, path, out.Code, status)
	}
	return out
}

func governanceResult[T any](t *testing.T, response *httptest.ResponseRecorder) T {
	t.Helper()
	var value T
	if json.Unmarshal(response.Body.Bytes(), &value) != nil {
		t.Fatal("decode governance response")
	}
	return value
}

func governanceKeyResult(t *testing.T, response *httptest.ResponseRecorder) ProjectKey {
	t.Helper()
	return governanceResult[struct{ Key ProjectKey }](t, response).Key
}

func governanceFault(t *testing.T, response *httptest.ResponseRecorder, code string) {
	t.Helper()
	if got := governanceResult[struct{ Error apiError }](t, response).Error.Code; got != code {
		t.Fatalf("error code %q, want %q", got, code)
	}
}

func TestPostgresKeyMetadataGA6(t *testing.T) {
	_, app, clock := keyGovernanceGateway(t)
	frozen := loadKeyGovernanceFixture(t)
	route := "/v1" + rotationKeysPath
	legacyBody := map[string]any{"name": "Legacy reports", "workspace_ids": []string{"qa"}}
	legacy := governanceRequest(t, app, 201, "project", "POST", route, legacyBody)
	if legacy.Header().Get("Deprecation") != "true" || legacy.Header().Get("Warning") != `299 - "metadata_required"` {
		t.Fatal("legacy issuance warnings are missing")
	}
	old := governanceKeyResult(t, legacy)
	if old.MetadataComplete || old.Environment != nil || old.OwnerActorID != nil || old.OwningTeam != nil || old.Description != nil {
		t.Fatal("legacy issuance projected metadata")
	}
	path := route + "/" + old.ID
	rotate := path + "/rotate"
	governanceFault(t, governanceRequest(t, app, 409, "project", "POST", rotate, nil), "metadata_required")
	governanceFault(t, governanceRequest(t, app, 404, "other", "PATCH", path, frozen.Backfill.Prod), "not_found")
	governanceFault(t, governanceRequest(t, app, 403, "project", "PATCH", path, frozen.Backfill.NonProd), "forbidden")

	partial := governanceResult[ProjectKey](t, governanceRequest(t, app, 200, "project", "PATCH", path,
		map[string]string{"description": frozen.Backfill.Prod["description"]}))
	if partial.MetadataComplete || partial.Environment != nil || partial.RevokeAfter != nil {
		t.Fatal("partial update or rejected rotation changed legacy state")
	}
	updated := governanceResult[ProjectKey](t, governanceRequest(t, app, 200, "project", "PATCH", path, frozen.Backfill.Prod))
	if !updated.MetadataComplete || updated.Environment == nil || *updated.Environment != "prod" || updated.LineageID != old.LineageID {
		t.Fatal("environment backfill did not complete the original Key")
	}
	governanceFault(t, governanceRequest(t, app, 409, "platform", "PATCH", path, frozen.Backfill.NonProd), "invalid_state")
	governanceFault(t, governanceRequest(t, app, 409, "project", "PATCH", path, frozen.Backfill.Prod), "invalid_state")
	next := governanceKeyResult(t, governanceRequest(t, app, 201, "project", "POST", rotate, nil))
	if !next.MetadataComplete || next.LineageID != old.LineageID || !reflect.DeepEqual(next.keyMetadata, updated.keyMetadata) {
		t.Fatal("rotation did not retain governance metadata")
	}
	var audits int
	if err := app.db.QueryRow(`SELECT count(*) FROM gateway_audit WHERE credential_id=$1 AND reason_code=$2
		AND project_id='alpha' AND action='key.metadata.update' AND outcome='ok' AND actor_id='project'`,
		old.ID, frozen.Backfill.AuditReasonCode).Scan(&audits); err != nil || audits != 1 {
		t.Fatal("expected one successful environment backfill audit")
	}

	adminBody := map[string]any{"name": "Legacy administrator", "role": RoleProjectAdmin}
	admin := governanceRequest(t, app, 201, "platform", "POST", route, adminBody)
	if governanceKeyResult(t, admin).MetadataComplete || admin.Header().Get("Deprecation") != "true" {
		t.Fatal("legacy project_admin rule was bypassed")
	}

	nonProd := map[string]any{"name": "Test reports", "workspace_ids": []string{"qa"}}
	for key, value := range frozen.Backfill.NonProd {
		nonProd[key] = value
	}
	response := governanceRequest(t, app, 201, "project", "POST", route, nonProd)
	key := governanceKeyResult(t, response)
	maxExpiry := clock.now().AddDate(0, 0, frozen.Settings.NonProdMaxDays)
	if !key.MetadataComplete || key.ExpiresAt == nil || !key.ExpiresAt.Equal(maxExpiry) || response.Header().Get("Deprecation") != "" {
		t.Fatal("complete non-production key has the wrong expiry or warnings")
	}
	nonProd["expires_at"] = maxExpiry.Add(time.Second)
	governanceFault(t, governanceRequest(t, app, 400, "project", "POST", route, nonProd), "invalid_request")
	nonProd["expires_at"] = maxExpiry
	governanceRequest(t, app, 201, "project", "POST", route, nonProd)
	nonProd["environment"] = "prod"
	governanceFault(t, governanceRequest(t, app, 403, "project", "POST", route, nonProd), "approval_required")
	delete(nonProd, "expires_at")
	nonProd["environment"] = "non_prod"
	delete(nonProd, "description")

	settings := frozen.Settings
	enforce := clock.now().Add(time.Hour)
	settings.MetadataRequiredFrom = &enforce
	settings.NonProdMaxDays = 12
	settings.RotationOverlapDefaultDays = 92
	settings.RotationOverlapMaxDays = 100
	governanceRequest(t, app, 200, "platform", "PUT", governanceSettingsPath, settings)
	governanceRequest(t, app, 201, "project", "POST", route, legacyBody)
	clock.advance(time.Hour)
	required := governanceLineageFixture(t)["metadata-required-date"]
	atCutoff := governanceRequest(t, app, required.Status, "project", "POST", route, legacyBody)
	if governanceResult[struct{ Error apiError }](t, atCutoff).Error != required.Error {
		t.Fatal("enforced metadata error differs from the frozen fixture")
	}
	governanceFault(t, governanceRequest(t, app, 400, "platform", "POST", route, adminBody), "invalid_request")
	governanceFault(t, governanceRequest(t, app, 400, "project", "POST", route, nonProd), "invalid_request")
	nonProd["description"] = frozen.Backfill.NonProd["description"]
	key = governanceKeyResult(t, governanceRequest(t, app, 201, "project", "POST", route, nonProd))
	if key.ExpiresAt == nil || !key.ExpiresAt.Equal(clock.now().AddDate(0, 0, settings.NonProdMaxDays)) {
		t.Fatal("issuance did not read the updated lifetime")
	}
	keyPath := route + "/" + key.ID
	governanceFault(t, governanceRequest(t, app, 400, "project", "POST", keyPath+"/rotate",
		map[string]int{"overlap_days": settings.RotationOverlapMaxDays + 1}), "invalid_request")
	governanceRequest(t, app, 201, "project", "POST", keyPath+"/rotate", nil)
	var scheduled time.Time
	if err := app.db.QueryRow(`SELECT revoke_after FROM gateway_keys WHERE id=$1`, key.ID).Scan(&scheduled); err != nil ||
		!scheduled.Equal(clock.now().AddDate(0, 0, settings.RotationOverlapDefaultDays)) {
		t.Fatal("rotation did not read the updated default overlap")
	}
}

func TestPostgresGovernanceSettings(t *testing.T) {
	_, app, _ := keyGovernanceGateway(t)
	defaults := loadKeyGovernanceFixture(t).Settings
	read := func() GovernanceSettings {
		t.Helper()
		return governanceResult[GovernanceSettings](t, governanceRequest(t, app, 200, "platform", "GET", governanceSettingsPath, nil))
	}
	if got := read(); got != defaults {
		t.Fatal("initial settings differ from the frozen defaults")
	}
	governanceRequest(t, app, 401, "", "GET", governanceSettingsPath, nil)
	governanceRequest(t, app, 403, "project", "GET", governanceSettingsPath, nil)
	governanceRequest(t, app, 403, "project", "PUT", governanceSettingsPath, defaults)
	governanceRequest(t, app, 400, "platform", "PUT", governanceSettingsPath, map[string]int{"non_prod_max_days": 9})
	invalidDays := defaults
	invalidDays.ReviewGraceDays = 0
	governanceRequest(t, app, 400, "platform", "PUT", governanceSettingsPath, invalidDays)
	next := defaults
	next.ReviewGraceDays = 11
	next.HandoverRevokeDays = 39
	got := governanceResult[GovernanceSettings](t, governanceRequest(t, app, 200, "platform", "PUT", governanceSettingsPath, next))
	if got != next || read() != next {
		t.Fatal("governance settings did not persist")
	}
	var auditCount int
	if err := app.db.QueryRow(`SELECT count(*) FROM gateway_audit WHERE action='governance.settings.write'
		AND outcome='ok' AND actor_id='platform' AND reason_code='settings_updated'`).Scan(&auditCount); err != nil || auditCount != 1 {
		t.Fatal("expected one successful governance settings audit")
	}
}

func TestPostgresKeyMetadataMigration051(t *testing.T) {
	_, app, _ := keyGovernanceGateway(t)
	frozen := loadKeyGovernanceFixture(t)
	route := "/v1" + rotationKeysPath
	issue := func(name string) ProjectKey {
		t.Helper()
		return governanceKeyResult(t, governanceRequest(t, app, 201, "project", "POST", route,
			map[string]any{"name": name, "workspace_ids": []string{"qa"}}))
	}
	legacy, edited := issue("Unassigned"), issue("Backfilled")
	governanceRequest(t, app, 200, "platform", "PATCH", route+"/"+edited.ID, frozen.Backfill.NonProd)
	next := frozen.Settings
	next.IdleProdNotifyDays = 79
	governanceRequest(t, app, 200, "platform", "PUT", governanceSettingsPath, next)
	migration, err := migrations.ReadFile("migrations/051.sql")
	if err != nil {
		t.Fatal("read migration 051")
	}
	for range 2 {
		if _, err := app.db.Exec(string(migration)); err != nil {
			t.Fatal("replay migration 051")
		}
	}
	got := governanceResult[GovernanceSettings](t, governanceRequest(t, app, 200, "platform", "GET", governanceSettingsPath, nil))
	if got != next {
		t.Fatal("migration reset governance settings")
	}
	list := governanceResult[struct{ Keys []ProjectKey }](t, governanceRequest(t, app, 200, "project", "GET", route, nil)).Keys
	for _, key := range list {
		switch key.ID {
		case legacy.ID:
			if key.MetadataComplete || key.Environment != nil {
				t.Fatal("migration assigned environment to a legacy Key")
			}
		case edited.ID:
			if !key.MetadataComplete || key.Environment == nil || *key.Environment != "non_prod" {
				t.Fatal("migration changed the existing backfill")
			}
		}
	}
	if len(list) != 2 {
		t.Fatal("migration changed the number of keys")
	}
}
