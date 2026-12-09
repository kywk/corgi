package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	receiver "github.com/whippet/corgi/examples/event-receiver"
	"github.com/whippet/corgi/internal/gateway"
)

type ga15Alert struct {
	Period        string `json:"period"`
	WarningMicros string `json:"warning_micros"`
}

type ga15Event struct {
	ID          string
	Type        string
	Version     int
	OccurredAt  time.Time `json:"occurred_at"`
	ProjectID   string    `json:"project_id"`
	WorkspaceID string    `json:"workspace_id"`
	Subject     struct {
		Kind, ID  string
		LineageID string `json:"lineage_id"`
	}
	Data map[string]string
}

func TestGA15CostAlerts(t *testing.T) {
	const projectID, nodeID = ga10Project, "alert-worker"
	const subscription = "/v1/admin/event-subscriptions/cost-alerts"
	const projectPath = governanceProjectPath
	cfg := governanceTestConfig(t)
	adminDir := os.Getenv("GATEWAY_TEST_COST_ADMIN_DIR")
	base := governanceTestGateway(t, cfg, adminDir, "ga15-budget-admin")
	peer := api{base: governanceTestGateway(t, cfg, "", "ga15-budget-admin"), client: &http.Client{Timeout: 10 * time.Second}}
	admin := api{base: base, client: peer.client}
	ctx := context.Background()
	issued := setupGovernanceKey(t, ctx, base)
	scope := gateway.Scope{WorkspaceID: governanceWorkspace, ProjectID: projectID}
	db := ga13Database(t, cfg)
	if _, err := db.Exec(`INSERT INTO gateway_providers (id,kind,name,endpoint,enabled)
		VALUES ('fixture-provider','openai_compatible','Fixture Provider','https://example.invalid',true)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO gateway_provider_models (provider_id,model_id,routes)
		VALUES ('fixture-provider','sample-model',ARRAY['node_direct'])`); err != nil {
		t.Fatal(err)
	}
	admin.want(t, 201, "POST", "/v1/admin/nodes", object{
		"id": nodeID, "name": nodeID, "kind": "worker", "mode": "managed", "model_route": "node_direct",
		"pool_id": "shared", "capacity": 1,
		"projects": []gateway.NodeProject{{WorkspaceID: governanceWorkspace, ProjectID: projectID}},
	})
	type key struct {
		ID, Name  string
		LineageID string `json:"lineage_id"`
	}
	keys := readJSON[struct{ Keys []key }](t, admin.want(t, 200, "GET", projectPath+"/keys", nil)).Keys
	if len(keys) != 1 || keys[0].LineageID != keys[0].ID {
		t.Fatal("expected one initial Key and its lineage")
	}
	first := keys[0]
	keyPath := projectPath + "/keys/" + first.ID
	var settings ga15Alert
	readGA15Fixture(t, "../examples/consumer-costs/key-cost-alert.json", &settings)
	if actual := readJSON[ga15Alert](t, admin.want(t, 200, "PUT", keyPath+"/cost-alerts/TWD", settings)); actual != settings {
		t.Fatal("threshold did not round-trip through the frozen HTTP shape")
	}

	var frozen struct{ Events []ga15Event }
	readGA15Fixture(t, "../contracts/fixtures/consumer-governance/events.json", &frozen)
	var signingKey atomic.Value
	verified := make(chan ga15Event, 8)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 16<<10))
		key, _ := signingKey.Load().(string)
		id, valid := receiver.Verify(r.Header, body, time.Now(), [][]byte{[]byte(key)})
		var event ga15Event
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.DisallowUnknownFields()
		if err != nil || key == "" || !valid || decoder.Decode(&event) != nil || event.ID != id {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		select {
		case verified <- event:
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer hook.Close()
	var configured struct{ Secret string }
	ga10API(t, context.Background(), base, "PUT", subscription, object{
		"url": hook.URL + "/events", "enabled": true,
		"event_types": []string{"budget.warning", "budget.exhausted", "key.cost_warning"},
	}, 200, &configured)
	signingKey.Store(configured.Secret)
	admin.want(t, 200, "PUT", projectPath+"/cost-budgets/TWD", object{
		"period": "day", "mode": "hard", "warning_micros": "1200", "limit_micros": "1500",
	})
	reserve := func(keyID, taskID string) string {
		t.Helper()
		seedConsumerGovernanceTask(t, db, taskID, scope, keyID, "succeeded")
		attempt := taskID + "-attempt"
		if _, err := db.Exec(`INSERT INTO gateway_claim_requests (node_id,request_id,requested_task_id)
			VALUES ($1,$2,$2)`, nodeID, taskID); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO gateway_attempts
			(id,task_id,node_id,lease_version,claim_id,expires_at,model_version,model_reserved,pool_id,model_route)
			VALUES ($1,$2,$3,1,$2,clock_timestamp()+interval '1 minute',1,1,'shared','node_direct')`,
			attempt, taskID, nodeID); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO gateway_model_calls (attempt_id,request_id,request_hash,status)
			VALUES ($1,'sample-call','fixture','reserved')`, attempt); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`WITH budget_window AS (
			SELECT CURRENT_TIMESTAMP AS reserved_at, date_trunc('day',CURRENT_TIMESTAMP AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' AS start
		)
		INSERT INTO gateway_model_ledger
			(attempt_id,request_id,route_attempt,route_key,workspace_id,project_id,provider_id,model_id,model_version,model_route,
			reserved_at,period_start,period_end,currency,price_snapshot,reserved_cost_micros,state,reason_code)
		SELECT $1,'sample-call',1,'primary',$2,$3,'fixture-provider','sample-model',1,'node_direct',
			reserved_at,start,start+interval '24 hours','TWD','{}',1200,'reserved','' FROM budget_window`,
			attempt, scope.WorkspaceID, scope.ProjectID); err != nil {
			t.Fatal(err)
		}
		return attempt
	}
	settle := func(attempt string, estimate int64) error {
		_, err := db.Exec(`UPDATE gateway_model_ledger SET state='settled',outcome='succeeded',
			estimated_cost_micros=$2,reconciled_at=clock_timestamp()
			WHERE attempt_id=$1 AND state='reserved'`, attempt, estimate)
		return err
	}
	deliveries := func() []ga10Delivery {
		return readJSON[struct{ Deliveries []ga10Delivery }](t, peer.want(t, 200, "GET", subscription+"/deliveries", nil)).Deliveries
	}

	before := reserve(first.ID, "before-rotation")
	if err := settle(before, 300); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO gateway_task_charges (task_id,amount_minor,currency,charged_at)
		VALUES ('before-rotation',1,'TWD',clock_timestamp())`); err != nil {
		t.Fatal(err)
	}
	if len(deliveries()) != 1 {
		t.Fatal("exact equality must leave the Key warning pending until there is a strict crossing")
	}

	rotated := readJSON[struct {
		Key   key
		Token string
	}](t, peer.want(t, 201, "POST", keyPath+"/rotate", object{"overlap_days": 1}))
	expect(t, "rotated lineage", rotated.Key.LineageID, first.LineageID)
	after := reserve(rotated.Key.ID, "after-rotation")
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- settle(after, 600) }()
	}
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	const otherWorkspace = "other-reports"
	createConsumerGovernanceProject(t, ctx, base, otherWorkspace, projectID, nil)
	reconciliation := object{"attempt_id": after, "request_id": "sample-call", "route_attempt": 1,
		"route_key": "primary", "status": "succeeded"}
	admin.want(t, 404, "POST", "/v1/admin/workspaces/"+otherWorkspace+"/projects/"+projectID+"/cost-reconciliations", reconciliation)
	admin.want(t, 200, "POST", projectPath+"/cost-reconciliations", reconciliation)
	consumer := api{base: base, client: peer.client, token: issued.Token, user: owner}
	consumer.want(t, 200, "GET", trafficTargetList, nil)

	expected := map[string]string{"budget.warning": "1200", "budget.exhausted": "1500", "key.cost_warning": "1000900"}
	ids := map[string]bool{}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for range 3 {
		select {
		case event := <-verified:
			index := slices.IndexFunc(frozen.Events, func(ref ga15Event) bool { return ref.Type == event.Type })
			amount, exists := expected[event.Type]
			if index < 0 || !exists || ids[event.ID] || event.ID == "" || event.ProjectID != projectID || event.OccurredAt.IsZero() {
				t.Fatal("unexpected or repeated signed cost event")
			}
			ref := frozen.Events[index]
			data := maps.Clone(ref.Data)
			data["estimated_micros"] = amount
			data["period_start"] = event.OccurredAt.UTC().Truncate(24 * time.Hour).Format(time.RFC3339)
			if event.Type == "key.cost_warning" {
				data["warning_micros"] = settings.WarningMicros
				if event.Subject.ID != rotated.Key.ID || event.Subject.LineageID != first.LineageID {
					t.Fatal("the Key warning lost the rotated Key or its original lineage")
				}
			} else {
				data["limit_micros"] = "1500"
				if event.Subject.ID != projectID || event.Subject.LineageID != "" {
					t.Fatal("a budget event was not scoped to the Project")
				}
			}
			if event.Version != ref.Version || event.Subject.Kind != ref.Subject.Kind ||
				event.WorkspaceID != governanceWorkspace || !maps.Equal(event.Data, data) {
				t.Fatalf("event %s differs from its frozen v1 shape or expected accounting values", event.Type)
			}
			ids[event.ID] = true
			delete(expected, event.Type)
		case <-ctx.Done():
			t.Fatal("did not receive all three cost events before reading any costs")
		}
	}
	eventually(t, "one delivery per cost event", func() bool {
		records := deliveries()
		if len(records) != len(ids) {
			t.Fatal("multiple Gateways created unexpected cost deliveries")
		}
		for _, record := range records {
			if !ids[record.EventID] || record.Status != "delivered" || record.Attempts != 1 {
				return false
			}
		}
		return true
	})
	t.Log("The signed Key warning, budget warning and budget exhaustion arrived once across both Gateways")

	t.Run("browser", func(t *testing.T) {
		python := os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
		if adminDir == "" || python == "" {
			t.Skip("set GATEWAY_TEST_COST_ADMIN_DIR and GATEWAY_TEST_BROWSER_PYTHON")
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		command := exec.CommandContext(ctx, python, "testdata/consumer-cost-alerts-browser.py",
			base, projectID, first.ID, first.Name, settings.Period, settings.WarningMicros)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("GA15 browser failed: %s", strings.TrimSpace(string(output)))
		}
		t.Log("Cost alert form passed by keyboard at 1440px and 390px")
	})
}

func readGA15Fixture(t *testing.T, path string, target any) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(raw, target) != nil {
		t.Fatalf("load GA15 fixture %s failed", path)
	}
}
