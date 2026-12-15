package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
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

func governanceFault(t *testing.T, response *httptest.ResponseRecorder, code string) {
	t.Helper()
	if got := governanceResult[struct{ Error apiError }](t, response).Error.Code; got != code {
		t.Fatalf("error code %q, want %q", got, code)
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
	app := keyFixture(t)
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
