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

func keyGovernanceGateway(t *testing.T) (fixture, *Gateway, *eventTestClock) {
	t.Helper()
	f := newPostgresFixture(t)
	f.config.HeartbeatInterval = time.Hour
	f.config.LeaseTTL = 3 * time.Hour
	clock := newEventTestClock()
	f, app := startConsumerLineageFixture(f, AdminConfig{Identity: func(r *http.Request) (AdminIdentity, error) {
		var grant RoleAssignment
		switch r.Header.Get("X-Fixture-Actor") {
		case "platform":
			grant.Role = workbenchSuperadmin
		case "project":
			grant = RoleAssignment{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "alpha"}}
		case "other":
			grant = RoleAssignment{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "beta"}}
		default:
			return testAdminIdentity(r)
		}
		return AdminIdentity{Actor: Actor{Kind: "human", ID: r.Header.Get("X-Fixture-Actor")}, Assignments: []RoleAssignment{grant}}, nil
	}}, clock.now)
	p := basicPolicy()
	f.project("alpha", p, p, "qa")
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
		t.Fatalf("%s %s returned %d, want %d (%s)", method, path, out.Code, status, out.Body.String())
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

	for _, missing := range []map[string]any{
		{"name": "Missing env", "owner_actor_id": "ldap:owner", "owning_team": "reports"},
		{"name": "Missing owner", "environment": "non_prod", "owning_team": "reports"},
		{"name": "Missing team", "environment": "non_prod", "owner_actor_id": "ldap:owner"},
		{"name": "Null env", "environment": nil, "owner_actor_id": "ldap:owner", "owning_team": "reports"},
		{"name": "Bad description", "environment": "non_prod", "owner_actor_id": "ldap:owner", "owning_team": "reports", "description": ""},
	} {
		governanceFault(t, governanceRequest(t, app, 400, "project", "POST", route, missing), "invalid_request")
	}

	nonProd := map[string]any{
		"name":           "Test reports",
		"environment":    keyEnvironmentNonProd,
		"owner_actor_id": "ldap:reporter",
		"owning_team":    "reporting",
		"description":    "Report summary",
	}
	response := governanceRequest(t, app, 201, "project", "POST", route, nonProd)
	key := governanceKeyResult(t, response)
	maxExpiry := clock.now().AddDate(0, 0, frozen.Settings.NonProdMaxDays)
	if key.WorkspaceID != "alpha" || key.ProjectID != "qa" || key.Environment != keyEnvironmentNonProd ||
		key.OwnerActorID != "ldap:reporter" || key.OwningTeam != "reporting" || key.Description == nil ||
		*key.Description != "Report summary" || key.ExpiresAt == nil || !key.ExpiresAt.Equal(maxExpiry) ||
		response.Header().Get("Deprecation") != "" || response.Header().Get("Warning") != "" {
		t.Fatalf("issued non-production key has unexpected metadata, expiry or headers: %+v", key)
	}

	// Description is optional (omitted or null).
	noDesc := map[string]any{
		"name":           "Without description",
		"environment":    keyEnvironmentNonProd,
		"owner_actor_id": "ldap:reporter",
		"owning_team":    "reporting",
	}
	if got := governanceKeyResult(t, governanceRequest(t, app, 201, "project", "POST", route, noDesc)); got.Description != nil {
		t.Fatal("omitted description must project as null")
	}

	nonProd["expires_at"] = maxExpiry.Add(time.Second)
	governanceFault(t, governanceRequest(t, app, 400, "project", "POST", route, nonProd), "invalid_request")
	nonProd["expires_at"] = maxExpiry
	governanceRequest(t, app, 201, "project", "POST", route, nonProd)
	nonProd["environment"] = keyEnvironmentProd
	governanceFault(t, governanceRequest(t, app, 403, "project", "POST", route, nonProd), "approval_required")

	path := route + "/" + key.ID
	governanceFault(t, governanceRequest(t, app, 404, "other", "PATCH", path, map[string]string{"owning_team": "analytics"}), "not_found")
	governanceFault(t, governanceRequest(t, app, 400, "project", "PATCH", path, map[string]string{"environment": "prod"}), "invalid_request")

	updated := governanceResult[ProjectKey](t, governanceRequest(t, app, 200, "project", "PATCH", path, map[string]string{
		"owner_actor_id": "ldap:lead",
		"owning_team":    "analytics",
		"description":    "Updated report summary",
	}))
	if updated.OwnerActorID != "ldap:lead" || updated.OwningTeam != "analytics" || updated.Description == nil ||
		*updated.Description != "Updated report summary" || updated.Environment != keyEnvironmentNonProd {
		t.Fatalf("metadata update did not persist cleanly: %+v", updated)
	}
	next := governanceKeyResult(t, governanceRequest(t, app, 201, "project", "POST", path+"/rotate", nil))
	if next.LineageID != key.LineageID || !reflect.DeepEqual(next.keyMetadata, updated.keyMetadata) {
		t.Fatal("rotation did not retain governance metadata")
	}

	settings := frozen.Settings
	settings.NonProdMaxDays = 12
	settings.RotationOverlapDefaultDays = 92
	settings.RotationOverlapMaxDays = 100
	governanceRequest(t, app, 200, "platform", "PUT", governanceSettingsPath, governanceSettingsUpdate{frozen.Settings, settings})
	delete(nonProd, "expires_at")
	nonProd["environment"] = keyEnvironmentNonProd
	short := governanceKeyResult(t, governanceRequest(t, app, 201, "project", "POST", route, nonProd))
	if short.ExpiresAt == nil || !short.ExpiresAt.Equal(clock.now().AddDate(0, 0, settings.NonProdMaxDays)) {
		t.Fatal("issuance did not read the updated lifetime")
	}
	keyPath := route + "/" + short.ID
	governanceFault(t, governanceRequest(t, app, 400, "project", "POST", keyPath+"/rotate",
		map[string]int{"overlap_days": settings.RotationOverlapMaxDays + 1}), "invalid_request")
	governanceRequest(t, app, 201, "project", "POST", keyPath+"/rotate", nil)
	var scheduled time.Time
	if err := app.db.QueryRow(`SELECT revoke_after FROM gateway_keys WHERE id=$1`, short.ID).Scan(&scheduled); err != nil ||
		!scheduled.Equal(clock.now().AddDate(0, 0, settings.RotationOverlapDefaultDays)) {
		t.Fatal("rotation did not read the updated default overlap")
	}
}

func TestGovernanceSettingsValidation(t *testing.T) {
	settings := loadKeyGovernanceFixture(t).Settings
	settings.RotationOverlapDefaultDays = settings.RotationOverlapMaxDays
	if err := settings.validate(); err != nil {
		t.Fatalf("overlap at the limit: %v", err)
	}
	settings.RotationOverlapDefaultDays++
	if settings.validate() == nil {
		t.Fatal("accepted overlap above the limit")
	}
	settings.RotationOverlapDefaultDays--
	settings.IdleNonProdSuspendDays = 0
	if settings.validate() == nil {
		t.Fatal("accepted incomplete settings")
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
	governanceRequest(t, app, 403, "project", "PUT", governanceSettingsPath, governanceSettingsUpdate{defaults, defaults})
	governanceRequest(t, app, 400, "platform", "PUT", governanceSettingsPath, map[string]int{"non_prod_max_days": 9})
	governanceRequest(t, app, 400, "platform", "PUT", governanceSettingsPath, map[string]GovernanceSettings{"settings": defaults})
	invalidOverlap := defaults
	invalidOverlap.RotationOverlapDefaultDays = defaults.RotationOverlapMaxDays + 1
	governanceRequest(t, app, 400, "platform", "PUT", governanceSettingsPath, governanceSettingsUpdate{defaults, invalidOverlap})
	invalidDays := defaults
	invalidDays.ReviewGraceDays = 0
	governanceRequest(t, app, 400, "platform", "PUT", governanceSettingsPath, governanceSettingsUpdate{defaults, invalidDays})
	next := defaults
	next.ReviewGraceDays = 11
	next.HandoverRevokeDays = 39
	got := governanceResult[GovernanceSettings](t, governanceRequest(t, app, 200, "platform", "PUT", governanceSettingsPath, governanceSettingsUpdate{defaults, next}))
	stale := defaults
	stale.NonProdMaxDays++
	conflict := governanceRequest(t, app, 409, "platform", "PUT", governanceSettingsPath, governanceSettingsUpdate{defaults, stale})
	if !bytes.Contains(conflict.Body.Bytes(), []byte("version_conflict")) {
		t.Fatal("missing settings conflict code")
	}
	if got != next || read() != next {
		t.Fatal("governance settings did not persist")
	}
	var auditCount int
	if err := app.db.QueryRow(`SELECT count(*) FROM gateway_audit WHERE action='governance.settings.write'
		AND outcome='ok' AND actor_id='platform' AND reason_code='settings_updated'`).Scan(&auditCount); err != nil || auditCount != 1 {
		t.Fatal("expected one successful governance settings audit")
	}
}
