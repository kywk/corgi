package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"
)

type keyTransitionEvent struct {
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

func TestGA7ConsumerKeySuspensionEvents(t *testing.T) {
	cfg := governanceTestConfig(t)
	base := governanceTestGateway(t, cfg, "", "ga7-operator")
	peer := governanceTestGateway(t, cfg, "", "ga7-peer")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	key := setupGovernanceKey(t, ctx, base).Key

	var frozen struct{ Events []keyTransitionEvent }
	raw, err := os.ReadFile("../contracts/fixtures/consumer-governance/events.json")
	if err != nil || json.Unmarshal(raw, &frozen) != nil {
		t.Fatal("load the consumer event fixture")
	}
	want := make(map[string]keyTransitionEvent)
	for _, event := range frozen.Events {
		if event.Type == "key.suspended" || event.Type == "key.resumed" {
			want[event.Type] = event
		}
	}
	if len(want) != 2 {
		t.Fatal("missing Key transition fixture events")
	}

	events := make(chan keyTransitionEvent, 4)
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var event keyTransitionEvent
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
	subscription := "/v1/admin/event-subscriptions/ga7-receiver"
	ga10API(t, ctx, base, http.MethodPut, subscription, object{
		"url": receiver.URL, "event_types": []string{"key.suspended", "key.resumed"},
		"enabled": true,
	}, 200, nil)

	path := governanceKeys + "/" + key.LineageID
	ga10API(t, ctx, base, http.MethodPost, path+"/suspend", object{"revision": key.Revision, "reason": "Suspend fixture Key"}, 200, nil)
	ga10API(t, ctx, peer, http.MethodPost, path+"/suspend", object{"revision": key.Revision, "reason": "Duplicate fixture request"}, 409, nil)
	ga10API(t, ctx, peer, http.MethodPost, path+"/resume", object{"revision": governanceRevision(t, peer), "reason": "Resume fixture Key"}, 200, nil)
	for len(want) != 0 {
		select {
		case got := <-events:
			example, ok := want[got.Type]
			if !ok || got.ID == "" || got.OccurredAt.IsZero() || got.Version != example.Version ||
				got.ProjectID != "" || got.WorkspaceID != governanceWorkspace ||
				got.Subject.Kind != example.Subject.Kind || got.Subject.ID != key.ID || got.Subject.LineageID != key.LineageID {
				t.Fatal("unexpected Key transition event envelope")
			}
			reason := example.Data["reason_code"]
			if got.Type == "key.suspended" {
				reason = "operator_suspended"
			}
			if len(got.Data) != 1 || got.Data["reason_code"] != reason {
				t.Fatal("unexpected Key transition event data")
			}
			delete(want, got.Type)
		case <-ctx.Done():
			t.Fatal("did not receive both Key transition events")
		}
	}
	var deliveries struct{ Deliveries []ga10Delivery }
	ga10API(t, ctx, base, http.MethodGet, subscription+"/deliveries", nil, 200, &deliveries)
	if len(deliveries.Deliveries) != 2 {
		t.Fatal("a repeated suspension created an extra event")
	}
}

func TestGA7ConsumerKeySuspensionBrowser(t *testing.T) {
	adminDir, python := os.Getenv("GATEWAY_TEST_KEY_SUSPEND_ADMIN_DIR"), os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if adminDir == "" || python == "" {
		t.Skip("set GATEWAY_TEST_KEY_SUSPEND_ADMIN_DIR and GATEWAY_TEST_BROWSER_PYTHON")
	}
	base := governanceTestGateway(t, governanceTestConfig(t), adminDir, "ga7-operator")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	key := setupGovernanceKey(t, ctx, base).Key
	command := exec.CommandContext(ctx, python, "testdata/consumer-key-suspend-browser.py", base, key.WorkspaceID, key.Grants[0].ProjectID, key.ID, key.LineageID)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("GA7 browser failed: %s", output)
	}
	t.Log(string(output))
}
