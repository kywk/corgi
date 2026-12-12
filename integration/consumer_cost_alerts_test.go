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
	p := project{id: projectID, workspace: governanceWorkspace, pool: "default"}
	h := openHarness(t, cfg, adminDir, nil, fixtureResourceHost(p, nodeID, "gateway"))
	admin, base := h.admin, h.admin.base
	peer := api{base: governanceTestGateway(t, cfg, "", "ga15-budget-admin"), client: &http.Client{Timeout: 10 * time.Second}}
	h.createWorkspace(t, p.workspace)
	p = h.createProject(t, p.workspace, p.id, p.pool, []string{modelID}, nil)
	var upstreamCalls atomic.Int64
	h.registerGatewayProvider(t, func(w http.ResponseWriter, _ *http.Request) {
		input := int64(2)
		if upstreamCalls.Add(1) == 2 {
			input = 5
		}
		writeJSON(w, object{"id": "fixture-completion", "model": modelID,
			"choices": []object{{"index": 0, "message": object{"role": "assistant", "content": "Fixture summary"}, "finish_reason": "stop"}},
			"usage":   object{"prompt_tokens": input, "completion_tokens": 1, "total_tokens": input + 1}})
	}, p.workspace)
	modelPath := providersPath + "/" + gatewayProviderID + "/models/" + modelID
	model := readJSON[struct{ Version int64 }](t, admin.want(t, 200, "PUT", modelPath, object{"enabled": true}))
	admin.want(t, 200, "PUT", modelPath+"/prices", object{
		"model_version": model.Version, "model_route": "gateway", "version": 1,
		"effective_at": time.Now().Add(-time.Hour).UTC(), "currency": "TWD",
		"input_micros_per_token": "100", "output_micros_per_token": "100",
		"input_token_limit": 10, "output_token_limit": 2, "output_limit_field": "max_completion_tokens",
	})
	const agent = "cost-alert-agent"
	h.createAgent(t, agent, "gateway", gatewayProviderID, modelID, nil, fixedPrice(1))
	h.assignAgent(t, p, agent)
	h.publish(t, p, agent)
	issued := readJSON[consumerEventKey](t, admin.want(t, 201, "POST", projectPath+"/keys", governanceKeyBody("fixture-key")))
	node := registerGatewayFixtureNode(t, h, p, nodeID)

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
	configured := readJSON[struct{ Secret string }](t, admin.want(t, 200, "PUT", subscription, object{
		"url": hook.URL + "/events", "enabled": true,
		"event_types": []string{"budget.warning", "budget.exhausted", "key.cost_warning"},
	}))
	signingKey.Store(configured.Secret)
	admin.want(t, 200, "PUT", projectPath+"/cost-budgets/TWD", object{
		"expected_version": 0,
		"period":           "day", "mode": "hard", "warning_micros": "1200", "limit_micros": "1500",
	})
	deliveries := func() []ga10Delivery {
		return readJSON[struct{ Deliveries []ga10Delivery }](t, peer.want(t, 200, "GET", subscription+"/deliveries", nil)).Deliveries
	}
	run := func(label, token string) string {
		t.Helper()
		p.consumer = api{base: base, client: admin.client, token: token, user: owner}
		id := p.submit(t, label, agent)
		work := claimFixtureTask(t, node, nodeID, id)
		path := "/v1/nodes/" + nodeID + "/attempts/" + work.AttemptID + "/model"
		body := object{"lease_version": work.LeaseVersion, "request_id": "sample-call",
			"request": object{"messages": []object{{"role": "user", "content": "note"}}, "max_completion_tokens": 2}}
		node.want(t, 200, "POST", path, body)
		node.want(t, 200, "POST", path, body)
		if label == "before-rotation" {
			finishFixtureTask(t, node, nodeID, work, "succeeded")
		}
		return work.AttemptID
	}

	run("before-rotation", issued.Token)
	if len(deliveries()) != 1 {
		t.Fatal("exact equality must leave the Key warning pending until there is a strict crossing")
	}

	rotated := readJSON[struct {
		Key   key
		Token string
	}](t, peer.want(t, 201, "POST", keyPath+"/rotate", object{"overlap_days": 1}))
	expect(t, "rotated lineage", rotated.Key.LineageID, first.LineageID)
	after := run("after-rotation", rotated.Token)
	expect(t, "one upstream call per task", upstreamCalls.Load(), int64(2))
	const otherWorkspace = "other-reports"
	h.createWorkspace(t, otherWorkspace)
	h.createProject(t, otherWorkspace, projectID, p.pool, []string{modelID}, nil)
	reconciliation := object{"attempt_id": after, "request_id": "sample-call", "route_attempt": 1,
		"route_key": "primary", "status": "succeeded"}
	admin.want(t, 404, "POST", "/v1/admin/workspaces/"+otherWorkspace+"/projects/"+projectID+"/cost-reconciliations", reconciliation)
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
