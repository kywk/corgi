package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	receiver "github.com/whippet/corgi/examples/event-receiver"
)

const governanceWorkspace = "reports"
const governanceProjectPath = "/v1/admin/workspaces/" + governanceWorkspace + "/projects/" + ga10Project
const ga8RequestPath = governanceProjectPath + "/key-requests"
const ga8RequestExample = "../examples/embedded/prod-key-request.json"

func ga8Project(t *testing.T, ctx context.Context, base string) {
	t.Helper()
	createConsumerGovernanceProject(t, ctx, base, governanceWorkspace, ga10Project, nil)
}

func createConsumerGovernanceProject(t *testing.T, ctx context.Context, base, workspaceID, projectID string, policy object) {
	t.Helper()
	ga10API(t, ctx, base, http.MethodPost, "/v1/admin/workspaces", object{"id": workspaceID, "name": workspaceID}, 201, nil)
	ga10API(t, ctx, base, http.MethodPost, "/v1/admin/workspaces/"+workspaceID+"/projects",
		object{"id": projectID, "name": projectID, "limits": policy, "policy": policy}, 201, nil)
}

func setupGovernanceKey(t *testing.T, ctx context.Context, base string) consumerEventKey {
	t.Helper()
	ga8Project(t, ctx, base)
	var issued consumerEventKey
	ga10API(t, ctx, base, http.MethodPost, governanceProjectPath+"/keys", governanceKeyBody("fixture-key"), 201, &issued)
	return issued
}

func governanceKeyBody(name string) object {
	return object{"name": name, "environment": "non_prod", "owner_actor_id": "fixture-owner", "owning_team": "reporting"}
}

type ga8Event struct {
	ID, Type    string
	Version     int
	OccurredAt  time.Time `json:"occurred_at"`
	ProjectID   string    `json:"project_id"`
	WorkspaceID string    `json:"workspace_id"`
	Subject     map[string]string
	Data        map[string]string
}

func TestGA8KeyRequestDelivery(t *testing.T) {
	cfg := governanceTestConfig(t)
	requester := governanceTestGateway(t, cfg, "", "ga8-requester")
	reviewer := governanceTestGateway(t, cfg, "", "ga8-reviewer")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ga8Project(t, ctx, requester)
	raw, err := os.ReadFile(ga8RequestExample)
	if err != nil || !json.Valid(raw) {
		t.Fatal("read example request")
	}
	var fixture struct{ Events []ga8Event }
	rawFixture, err := os.ReadFile("../contracts/fixtures/consumer-governance/events.json")
	if err != nil || json.Unmarshal(rawFixture, &fixture) != nil {
		t.Fatal("read frozen event fixture")
	}
	frozen := make(map[string]ga8Event)
	for _, event := range fixture.Events {
		frozen[event.Type] = event
	}
	types := []string{"key.pending_approval", "key.request_decided"}

	var signingKey atomic.Pointer[[]byte]
	received := make(chan []byte, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := signingKey.Load()
		if key == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if _, valid := receiver.Verify(r.Header, body, time.Now(), [][]byte{*key}); !valid {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		select {
		case received <- body:
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()

	var subscription struct{ Secret string }
	subscriptionPath := "/v1/admin/event-subscriptions/ga8-receiver"
	ga10API(t, ctx, reviewer, http.MethodPut, subscriptionPath, map[string]any{
		"url": server.URL + "/events", "event_types": types, "enabled": true,
	}, 200, &subscription)
	key := []byte(subscription.Secret)
	if len(key) == 0 {
		t.Fatal("subscription did not provide a verification key")
	}
	signingKey.Store(&key)
	var request struct{ ID string }
	ga10API(t, ctx, requester, http.MethodPost, ga8RequestPath, json.RawMessage(raw), 201, &request)
	ga10API(t, ctx, reviewer, http.MethodPost, ga8RequestPath+"/"+request.ID+"/approve", nil, 200, nil)
	var issued consumerEventKey
	ga10API(t, ctx, requester, http.MethodPost, ga8RequestPath+"/"+request.ID+"/issue", nil, 201, &issued)
	if issued.Token == "" || issued.Key.ID == "" {
		t.Fatal("approved example request did not issue a Key")
	}
	seenIDs, seenTypes := make(map[string]bool), make(map[string]bool)
	for range types {
		select {
		case body := <-received:
			var event ga8Event
			var envelope map[string]json.RawMessage
			if json.Unmarshal(body, &event) != nil || json.Unmarshal(body, &envelope) != nil || len(envelope) != 8 ||
				bytes.Contains(body, []byte(issued.Token)) || bytes.Contains(body, key) {
				t.Fatal("invalid or sensitive event envelope")
			}
			example, found := frozen[event.Type]
			if !found || !slices.Contains(types, event.Type) || event.ID == "" || event.OccurredAt.IsZero() ||
				event.Version != example.Version || event.ProjectID != ga10Project || event.WorkspaceID != governanceWorkspace ||
				!reflect.DeepEqual(event.Subject, map[string]string{"kind": example.Subject["kind"], "id": request.ID}) ||
				!reflect.DeepEqual(event.Data, map[string]string{"status": example.Data["status"], "request_id": request.ID}) {
				t.Fatal("signed event did not match the frozen request envelope")
			}
			if seenIDs[event.ID] || seenTypes[event.Type] {
				t.Fatal("expected a distinct event for each request state transition")
			}
			seenIDs[event.ID], seenTypes[event.Type] = true, true
		case <-ctx.Done():
			t.Fatal("request events were not delivered to the signed receiver")
		}
	}
}

func TestGA8KeyRequestBrowser(t *testing.T) {
	adminDir, python := os.Getenv("GATEWAY_TEST_KEY_REQUEST_ADMIN_DIR"), os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if adminDir == "" || python == "" {
		t.Skip("set GATEWAY_TEST_KEY_REQUEST_ADMIN_DIR and GATEWAY_TEST_BROWSER_PYTHON")
	}
	cfg := governanceTestConfig(t)
	requester := governanceTestGateway(t, cfg, adminDir, "ga8-requester")
	reviewer := governanceTestGateway(t, cfg, adminDir, "ga8-reviewer")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	ga8Project(t, ctx, requester)
	command := exec.CommandContext(ctx, python, "testdata/consumer-key-requests-browser.py", requester, reviewer, ga10Project, ga8RequestExample)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("GA8 browser failed: %s", output)
	}
}
