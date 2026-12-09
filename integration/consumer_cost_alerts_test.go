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
	"github.com/whippet/corgi/internal/modelmeter"
)

type ga15Alert struct {
	Period        string `json:"period"`
	WarningMicros string `json:"warning_micros"`
}

type ga15Event struct {
	ID           string
	Type         string
	Version      int
	OccurredAt   time.Time `json:"occurred_at"`
	ProjectID    string    `json:"project_id"`
	WorkspaceIDs []string  `json:"workspace_ids"`
	Subject      struct {
		Kind, ID  string
		LineageID string `json:"lineage_id"`
	}
	Data map[string]string
}

func TestGA15CostAlerts(t *testing.T) {
	const projectID, scope, nodeID, agentID = "sample-project", "reports", "alert-worker", "sample-agent"
	const subscription = "/v1/admin/event-subscriptions/cost-alerts"
	const projectPath = "/v1/admin/projects/" + projectID
	cfg := governanceTestConfig(t)
	cfg.LeaseTTL = time.Minute
	adminDir := os.Getenv("GATEWAY_TEST_COST_ADMIN_DIR")
	base := governanceTestGateway(t, cfg, adminDir, "ga15-budget-admin")
	peer := api{base: governanceTestGateway(t, cfg, "", "ga15-budget-admin"), client: &http.Client{Timeout: 10 * time.Second}}
	h := harness{admin: api{base: base, client: peer.client}}
	p := h.setUpProject(t, projectID, "alert-pool", []string{scope}, nil)
	h.configureDirectModel(t, projectID)
	h.createAgent(t, agentID, "node_direct", modelID, nil, object{"kind": "fixed", "amount_minor": 1, "currency": "TWD"})
	h.assignAgent(t, p, scope, agentID)
	consumer := p.consumers[scope]
	type key struct {
		ID, Name  string
		LineageID string `json:"lineage_id"`
	}
	keys := readJSON[struct{ Keys []key }](t, h.admin.want(t, 200, "GET", projectPath+"/keys", nil)).Keys
	if len(keys) != 1 || keys[0].LineageID != keys[0].ID {
		t.Fatal("expected one initial Key and its lineage")
	}
	first := keys[0]
	keyPath := projectPath + "/keys/" + first.ID
	var settings ga15Alert
	readGA15Fixture(t, "../examples/consumer-costs/key-cost-alert.json", &settings)
	if actual := readJSON[ga15Alert](t, h.admin.want(t, 200, "PUT", keyPath+"/cost-alerts/TWD", settings)); actual != settings {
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
		"url": hook.URL + "/events", "project_id": projectID, "enabled": true,
		"event_types": []string{"budget.warning", "budget.exhausted", "key.cost_warning"},
	}, 200, &configured)
	signingKey.Store(configured.Secret)
	h.admin.want(t, 200, "PUT", projectPath+"/cost-budgets/TWD", object{
		"period": "day", "mode": "hard", "warning_micros": "1200", "limit_micros": "1500",
	})
	worker := h.admin
	worker.token = h.issueNode(t, nodeID, p.pool, "managed", "node_direct", []string{projectID}, nil)
	binding := modelmeter.BindingDigest("https://example.invalid/chat/completions", "sample-model")
	worker.headers = map[string]string{modelmeter.AccountingHeader: "1", modelmeter.BindingHeader: binding}
	workerPeer := worker
	workerPeer.base = peer.base
	h.admin.want(t, 200, "POST", projectPath+"/models/"+modelID+"/prices", object{
		"model_version": 1, "model_route": "node_direct", "version": 1, "effective_at": time.Now().UTC().Add(-time.Hour),
		"currency": "TWD", "input_micros_per_token": "100", "output_micros_per_token": "40",
		"input_token_limit": 10, "output_token_limit": 5, "output_limit_field": "max_completion_tokens", "binding_sha256": binding,
	})
	const nodePath = "/v1/nodes/" + nodeID
	worker.want(t, 200, "POST", nodePath+"/register", object{
		"kind": "worker", "model_route": "node_direct", "capabilities": []string{capability},
		"ready_models": map[string][]string{projectID: {modelID}},
	})
	claim := func(consumer, node api, id string) ptWork {
		t.Helper()
		submitted := readJSON[task](t, consumer.want(t, 202, "POST", "/v1/tasks", taskRequest(id, scope, agentID)))
		return readJSON[struct{ Assignment ptWork }](t, node.want(t, 200, "POST", nodePath+"/claim", object{
			"request_id": id, "task_id": submitted.ID,
		})).Assignment
	}
	modelPath := func(work ptWork) string { return nodePath + "/attempts/" + work.AttemptID + "/model/" }
	start := func(node api, work ptWork) {
		t.Helper()
		body := object{"lease_version": work.LeaseVersion, "request_id": "sample-call", "request_sha256": strings.Repeat("a", 64)}
		node.want(t, 200, "POST", modelPath(work)+"reserve", body)
		body["route_attempt"] = 1
		if dispatch := readJSON[struct{ Dispatch bool }](t, node.want(t, 200, "POST", modelPath(work)+"start", body)); !dispatch.Dispatch {
			t.Fatal("model dispatch was not granted")
		}
	}
	settlement := func(work ptWork, input int) object {
		return object{"lease_version": work.LeaseVersion, "request_id": "sample-call", "route_attempt": 1, "status": "succeeded",
			"usage": object{"input_tokens": input, "output_tokens": 0}}
	}
	finish := func(node api, work ptWork) {
		t.Helper()
		end := node.want(t, 200, "POST", nodePath+"/attempts/"+work.AttemptID+"/finish", ptCompletion(work, "succeeded", "sample/result"))
		expect(t, "task status", readJSON[task](t, end).Status, "succeeded")
	}
	deliveries := func() []ga10Delivery {
		return readJSON[struct{ Deliveries []ga10Delivery }](t, peer.want(t, 200, "GET", subscription+"/deliveries", nil)).Deliveries
	}
	before := claim(consumer, worker, "before-rotation")
	start(worker, before)
	workerPeer.want(t, 200, "POST", modelPath(before)+"settle", settlement(before, 3))
	finish(worker, before)
	if len(deliveries()) != 1 {
		t.Fatal("exact equality must leave the Key warning pending until there is a strict crossing")
	}

	// Ticket 05 requires complete metadata before rotation; backfill the legacy Key first.
	peer.want(t, 200, "PATCH", keyPath, object{"environment": "prod", "owner_actor_id": "oidc:reporter",
		"owning_team": "reporting", "description": "Report summary"})
	rotated := readJSON[struct {
		Key   key
		Token string
	}](t, peer.want(t, 201, "POST", keyPath+"/rotate", object{"overlap_days": 1}))
	expect(t, "rotated lineage", rotated.Key.LineageID, first.LineageID)
	next := consumer
	next.base, next.token = peer.base, rotated.Token
	after := claim(next, workerPeer, "after-rotation")
	start(workerPeer, after)
	statuses := make(chan int, 2)
	startTogether := make(chan struct{})
	for _, node := range []api{worker, workerPeer} {
		go func() {
			<-startTogether
			result, _ := node.request(context.Background(), "POST", modelPath(after)+"settle", settlement(after, 6))
			statuses <- result.status
		}()
	}
	close(startTogether)
	for range 2 {
		expect(t, "concurrent settlement", <-statuses, 200)
	}
	finish(worker, after)
	finish(workerPeer, after)
	continued := claim(consumer, workerPeer, "above-soft-threshold")
	finish(workerPeer, continued)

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
			if event.Version != ref.Version || event.Subject.Kind != ref.Subject.Kind || event.WorkspaceIDs == nil ||
				!slices.Equal(event.WorkspaceIDs, ref.WorkspaceIDs) || !maps.Equal(event.Data, data) {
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
