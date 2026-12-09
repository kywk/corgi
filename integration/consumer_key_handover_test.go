package integration

import (
	"context"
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

const ga11Example = "../examples/embedded/key-handover.json"
const ga11Recipient = "handover-recipient"

type ga11ExampleRequest struct {
	OwnerActorID string `json:"owner_actor_id"`
	Offboard     map[string]string
	Claim        map[string]string
}

type ga11Receipt struct {
	RevokedSessions    int `json:"revoked_sessions"`
	RevokedAssignments int `json:"revoked_assignments"`
	HandoverKeys       int `json:"handover_keys"`
}

func ga11OwnedKey(t *testing.T, ctx context.Context, base string) (gateway.ProjectKey, ga11ExampleRequest) {
	t.Helper()
	var example ga11ExampleRequest
	raw, err := os.ReadFile(ga11Example)
	if err != nil || json.Unmarshal(raw, &example) != nil {
		t.Fatal("load GA11 example requests")
	}
	// The first Key gives the UI a row that the pending filter must hide.
	issueConsumerEventKey(t, ctx, base)
	var issued struct{ Key gateway.ProjectKey }
	ga10API(t, ctx, base, http.MethodPost, "/v1/admin/projects/"+ga10Project+"/keys", object{
		"name": "跨團隊報表與營運資料彙整", "workspace_ids": []string{"reports"},
		"owner_actor_id": example.OwnerActorID, "owning_team": "reporting", "description": "GA11 sample reports",
	}, 201, &issued)
	return issued.Key, example
}

func TestGA11ConsumerKeyHandoverEvent(t *testing.T) {
	cfg := governanceTestConfig(t)
	base := governanceTestGateway(t, cfg, "", "handover-platform")
	peer := governanceTestGateway(t, cfg, "", ga11Recipient)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	key, example := ga11OwnedKey(t, ctx, base)

	var frozen struct{ Events []keyTransitionEvent }
	raw, err := os.ReadFile("../contracts/fixtures/consumer-governance/events.json")
	if err != nil || json.Unmarshal(raw, &frozen) != nil {
		t.Fatal("load the frozen GA11 event")
	}
	position := slices.IndexFunc(frozen.Events, func(event keyTransitionEvent) bool { return event.Type == "key.handover_pending" })
	if position < 0 {
		t.Fatal("missing pending handover fixture")
	}
	want := frozen.Events[position]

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
	subscription := "/v1/admin/event-subscriptions/ga11-receiver"
	ga10API(t, ctx, base, http.MethodPut, subscription, object{
		"url": receiver.URL, "event_types": []string{want.Type}, "project_id": key.ProjectID, "enabled": true,
	}, 200, nil)

	offboard := "/v1/admin/actors/" + example.OwnerActorID + "/offboard"
	var original, replay ga11Receipt
	ga10API(t, ctx, base, http.MethodPost, offboard, example.Offboard, 200, &original)
	var claimed gateway.ProjectKey
	claim := "/v1/admin/projects/" + key.ProjectID + "/keys/" + key.ID + "/claim"
	ga10API(t, ctx, peer, http.MethodPost, claim, example.Claim, 200, &claimed)
	ga10API(t, ctx, peer, http.MethodPost, offboard, example.Offboard, 200, &replay)
	if original != (ga11Receipt{HandoverKeys: 1}) || replay != original ||
		claimed.OwnerActorID == nil || *claimed.OwnerActorID != ga11Recipient ||
		claimed.OwningTeam == nil || *claimed.OwningTeam != example.Claim["owning_team"] || claimed.HandoverState != "none" {
		t.Fatal("the shared database did not preserve the original receipt and claimed owner")
	}

	var settings gateway.GovernanceSettings
	ga10API(t, ctx, base, http.MethodGet, "/v1/admin/governance-settings", nil, 200, &settings)
	select {
	case event := <-events:
		due, err := time.Parse(time.RFC3339Nano, event.Data["due_at"])
		if event.Type != want.Type || event.Version != want.Version || event.ID == "" ||
			event.OccurredAt.IsZero() || event.ProjectID != want.ProjectID ||
			!slices.Equal(event.WorkspaceIDs, want.WorkspaceIDs) || event.Subject.Kind != want.Subject.Kind ||
			event.Subject.ID != key.ID || event.Subject.LineageID != key.LineageID ||
			len(event.Data) != len(want.Data) || event.Data["previous_owner_actor_id"] != example.OwnerActorID ||
			err != nil || !due.Equal(event.OccurredAt.AddDate(0, 0, settings.HandoverSuspendDays)) {
			t.Fatal("the delivered handover event differs from the frozen envelope or configured deadline")
		}
	case <-ctx.Done():
		t.Fatal("did not receive the handover event")
	}
	var deliveries struct{ Deliveries []ga10Delivery }
	ga10API(t, ctx, peer, http.MethodGet, subscription+"/deliveries", nil, 200, &deliveries)
	if len(deliveries.Deliveries) != 1 {
		t.Fatal("an offboarding replay queued a duplicate delivery")
	}
}

func TestGA11ConsumerKeyHandoverBrowser(t *testing.T) {
	adminDir, python := os.Getenv("GATEWAY_TEST_KEY_HANDOVER_ADMIN_DIR"), os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if adminDir == "" || python == "" {
		t.Skip("set GATEWAY_TEST_KEY_HANDOVER_ADMIN_DIR and GATEWAY_TEST_BROWSER_PYTHON")
	}
	base := governanceTestGateway(t, governanceTestConfig(t), adminDir, ga11Recipient)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	key, example := ga11OwnedKey(t, ctx, base)
	ga10API(t, ctx, base, http.MethodPost, "/v1/admin/actors/"+example.OwnerActorID+"/offboard", example.Offboard, 200, nil)
	command := exec.CommandContext(ctx, python, "testdata/consumer-key-handover-browser.py",
		base, key.ProjectID, key.ID, key.Name, ga11Recipient, ga11Example)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("GA11 browser failed: %s", output)
	}
	t.Log(string(output))
}
