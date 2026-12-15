package integration

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/gateway"
)

func ga13Database(t *testing.T, cfg gateway.Config) *sql.DB {
	t.Helper()
	db, err := sql.Open("postgres", cfg.DatabaseURL)
	if err != nil {
		t.Fatal("open Key lifecycle fixture database")
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func ga13Key(t *testing.T, p project, name string, expires ...time.Time) workspaceKey {
	t.Helper()
	body := p.admin.keyBody(t, name, p)
	if len(expires) != 0 {
		body["expiresAt"] = expires[0].UTC()
	}
	return readJSON[consumerEventKey](t, p.admin.want(t, 201, "POST", governanceKeys, body)).Key
}

type ga13Event struct {
	keyTransitionEvent
	Data map[string]json.RawMessage `json:"data"`
}

func TestGA13KeyLifecycleSweep(t *testing.T) {
	t.Setenv("GATEWAY_KEY_LIFECYCLE_SWEEP", "false")
	cfg := governanceTestConfig(t)
	cfg.HeartbeatInterval, cfg.LeaseTTL = time.Hour, 3*time.Hour
	base := governanceTestGateway(t, cfg, "", "ga13-operator")
	db := ga13Database(t, cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	p := ga8Project(t, ctx, base)
	key := ga13Key(t, p, "閒置與即將到期的 Key", time.Now().Add(24*24*time.Hour))
	var createdAt time.Time
	// The issuance API owns Key creation time. Age the issued fixture for the idle scheduler.
	if err := db.QueryRowContext(ctx, `UPDATE gateway_key_lineages SET created_at=clock_timestamp()-INTERVAL '1104 hours'
		WHERE lineage_id=$1 RETURNING created_at`, key.LineageID).Scan(&createdAt); err != nil {
		t.Fatal("prepare due Key lifecycle fixture")
	}

	var frozen struct{ Events []ga13Event }
	raw, err := os.ReadFile("../contracts/fixtures/consumer-governance/events.json")
	if err != nil || json.Unmarshal(raw, &frozen) != nil {
		t.Fatal("read frozen governance events")
	}
	var subscription object
	raw, err = os.ReadFile("../examples/event-receiver/key-lifecycle-subscription.json")
	if err != nil || json.Unmarshal(raw, &subscription) != nil {
		t.Fatal("read Key lifecycle subscription example")
	}
	events := make(chan ga13Event, 8)
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var event ga13Event
		if json.NewDecoder(r.Body).Decode(&event) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		select {
		case events <- event:
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	t.Cleanup(receiver.Close)
	subscription["url"] = receiver.URL
	if _, scoped := subscription["project_id"]; scoped {
		t.Fatal("lifecycle subscription must cover the workspace")
	}
	ga10API(t, ctx, base, http.MethodPut, "/v1/admin/event-subscriptions/ga13-receiver", subscription, 200, nil)

	command := exec.CommandContext(ctx, "go", "run", "../cmd/consumer-key-idle-report")
	if report := os.Getenv("GATEWAY_TEST_KEY_IDLE_REPORT"); report != "" {
		command = exec.CommandContext(ctx, report)
	}
	command.Env = append(os.Environ(), "GATEWAY_DATABASE_URL="+cfg.DatabaseURL)
	result, err := command.Output()
	type lifecycleAction struct {
		WorkspaceID      string `json:"workspace_id"`
		LineageID        string `json:"lineage_id"`
		KeyID            string `json:"key_id"`
		Action           string `json:"action"`
		DaysBeforeExpiry int    `json:"days_before_expiry"`
	}
	var plan []lifecycleAction
	if err != nil || json.Unmarshal(result, &plan) != nil || !slices.Equal(plan, []lifecycleAction{
		{WorkspaceID: governanceWorkspace, LineageID: key.LineageID, KeyID: key.ID, Action: "key.idle"},
		{WorkspaceID: governanceWorkspace, LineageID: key.LineageID, KeyID: key.ID, Action: "key.expiring", DaysBeforeExpiry: 30},
		{WorkspaceID: governanceWorkspace, LineageID: key.LineageID, KeyID: key.ID, Action: "key.suspended"},
	}) {
		t.Fatal("dry-run did not return the due Key actions")
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM gateway_event_outbox`).Scan(&count); err != nil || count != 0 {
		t.Fatal("dry-run created an outbox entry")
	}

	t.Setenv("GATEWAY_KEY_LIFECYCLE_SWEEP", "true")
	cfg.HeartbeatInterval = time.Second
	primary := governanceTestGateway(t, cfg, "", "ga13-primary")
	peer := governanceTestGateway(t, cfg, "", "ga13-peer")
	want := map[string]ga13Event{}
	for _, event := range frozen.Events {
		if event.Type == "key.idle" || event.Type == "key.expiring" || event.Type == "key.suspended" {
			want[event.Type] = event
		}
	}
	if len(want) != len(plan) {
		t.Fatal("frozen fixtures do not cover all planned events")
	}
	for range plan {
		select {
		case got := <-events:
			example, ok := want[got.Type]
			if !ok || got.ID == "" || got.OccurredAt.IsZero() || got.Version != example.Version ||
				got.ProjectID != "" || got.WorkspaceID != key.WorkspaceID ||
				got.Subject.Kind != example.Subject.Kind || got.Subject.ID != key.ID || got.Subject.LineageID != key.LineageID || len(got.Data) != len(example.Data) {
				t.Fatal("unexpected Key lifecycle event envelope")
			}
			switch got.Type {
			case "key.idle":
				if string(got.Data["last_used_at"]) != "null" || !ga13EventTime(got.Data["suspend_at"], createdAt.UTC().AddDate(0, 0, 45)) {
					t.Fatal("unexpected idle notice")
				}
			case "key.expiring":
				if !ga13EventTime(got.Data["expires_at"], *key.ExpiresAt) {
					t.Fatal("unexpected expiry notice")
				}
			case "key.suspended":
				if string(got.Data["reason_code"]) != string(example.Data["reason_code"]) {
					t.Fatal("unexpected suspension reason")
				}
			}
			delete(want, got.Type)
		case <-ctx.Done():
			t.Fatal("did not receive all three Key lifecycle events")
		}
	}
	for _, instance := range []string{primary, peer} {
		var state struct{ Items []workspaceKey }
		ga10API(t, ctx, instance, http.MethodGet, governanceKeys, nil, 200, &state)
		if len(state.Items) != 1 || state.Items[0].Status != "suspended" {
			t.Fatal("both Gateway instances should read the idle suspension")
		}
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM gateway_event_outbox WHERE workspace_id=$1
		AND event_type IN ('key.idle', 'key.expiring', 'key.suspended')`, governanceWorkspace).Scan(&count); err != nil || count != len(plan) {
		t.Fatal("multiple Gateway instances produced an unexpected number of Key lifecycle events")
	}
}

func ga13EventTime(raw json.RawMessage, want time.Time) bool {
	var got time.Time
	return json.Unmarshal(raw, &got) == nil && got.Equal(want)
}

func TestGA13KeyLifecycleBrowser(t *testing.T) {
	adminDir, python := os.Getenv("GATEWAY_TEST_KEY_LIFECYCLE_ADMIN_DIR"), os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if adminDir == "" || python == "" {
		t.Skip("set GATEWAY_TEST_KEY_LIFECYCLE_ADMIN_DIR and GATEWAY_TEST_BROWSER_PYTHON")
	}
	t.Setenv("GATEWAY_KEY_LIFECYCLE_SWEEP", "false")
	cfg := governanceTestConfig(t)
	base := governanceTestGateway(t, cfg, adminDir, "ga13-operator")
	db := ga13Database(t, cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	p := ga8Project(t, ctx, base)
	const settingsPath = "/v1/admin/governance-settings"
	var settings gateway.GovernanceSettings
	ga10API(t, ctx, base, http.MethodGet, settingsPath, nil, 200, &settings)
	expected := settings
	settings.IdleNonProdNotifyDays = 5
	// Keep the default expiry outside the 30-day browser filter.
	settings.NonProdMaxDays = 60
	ga10API(t, ctx, base, http.MethodPut, settingsPath, map[string]gateway.GovernanceSettings{"expected": expected, "settings": settings}, 200, nil)
	idle := ga13Key(t, p, "閒置報表資料查詢整合")
	expiring := ga13Key(t, p, "即將到期的排程服務", time.Now().Add(6*24*time.Hour))
	active := ga13Key(t, p, "近期有使用的通知服務")
	// The list exposes the current Key's creation time. Age it with its original lineage.
	if _, err := db.ExecContext(ctx, `WITH aged AS (
		UPDATE gateway_key_lineages SET created_at=clock_timestamp()-INTERVAL '144 hours'
		WHERE workspace_id=$1 AND lineage_id=$2 RETURNING created_at
	) UPDATE gateway_keys SET created_at=aged.created_at FROM aged
		WHERE workspace_id=$1 AND lineage_id=$2 AND id=$3`, p.workspace, idle.LineageID, idle.ID); err != nil {
		t.Fatal("prepare idle browser fixture")
	}
	command := exec.CommandContext(ctx, python, "testdata/consumer-key-idle-browser.py", base, p.workspace, idle.LineageID, expiring.LineageID, active.LineageID)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("GA13 lifecycle filters failed: %s", output)
	}
	t.Log(string(output))
}
