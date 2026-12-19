package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
)

type testTransport func(*http.Request) (*http.Response, error)

func (transport testTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		defer req.Body.Close()
	}
	return transport(req)
}

func respond(status int, data any) (*http.Response, error) {
	body, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(body))}, nil
}

func testNode(t *testing.T, fn testTransport) *NodeClient {
	t.Helper()
	client, err := NewNodeClient("http://gateway.test", "node-1", "node-test-token", &http.Client{Transport: sessionShim(fn)})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func awaitSignal(t *testing.T, signal <-chan struct{}, message string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(4 * time.Second):
		t.Fatal(message)
	}
}

func TestExpiredLeaseOmitsWorkbenchNonDelivery(t *testing.T) {
	var body map[string]json.RawMessage
	node := testNode(t, func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/v1/nodes/node-1/attempts/attempt-1/finish" {
			t.Fatalf("unexpected request %s", req.URL.Path)
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		return respond(409, map[string]any{"status": 409})
	})
	session := nodeSession{manager: &Manager{client: node}, attempts: map[Lease]*localAttempt{
		{AttemptID: "attempt-1", LeaseVersion: 1}: {outcome: Outcome{Status: Failed}, expires: time.Now().Add(-time.Second), dispatchNotSent: true},
	}}
	if err := session.finish(context.Background()); err != nil {
		t.Fatal(err)
	}
	var output map[string]json.RawMessage
	if len(session.attempts) != 0 || json.Unmarshal(body["output"], &output) != nil || string(body["status"]) != `"failed"` || output["dispatchOutcome"] != nil {
		t.Fatalf("expired lease finish = %v", body)
	}
}

func TestManagerVerifiesRegisteredRole(t *testing.T) {
	node := testNode(t, func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/v1/nodes/node-1/register" {
			t.Fatalf("node used %q with the wrong registered role", req.URL.Path)
		}
		return respond(200, heartbeat{Agent: nodeHeartbeatAgent{nodeIdentity: nodeIdentity{"node-1", "manager", ModelRouteGateway}}, HeartbeatIntervalSeconds: 1})
	})
	manager, err := NewManager(node, func(context.Context, Assignment) (Outcome, error) {
		t.Fatal("worker ran with the wrong registered role")
		return Outcome{}, nil
	}, ManagerConfig{Capacity: 1, Kind: "worker", ModelRoute: ModelRouteNodeDirect})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := manager.Run(ctx); !errors.Is(err, errNodeIdentity) {
		t.Fatalf("register = %v", err)
	}
}

func TestManagerReconcilesOrphansBeforeUsingFreeCapacity(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	orphan := leaseStatus{Lease: Lease{"orphan", 1}, ExpiresAt: time.Now().Add(time.Minute)}
	finishes, claims := 0, 0
	node := testNode(t, func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/v1/nodes/node-1/register":
			return respond(200, heartbeat{Assignments: []leaseStatus{orphan}, HeartbeatIntervalSeconds: 1})
		case "/v1/nodes/node-1/attempts/orphan/finish":
			finishes++
			if finishes == 1 {
				return nil, io.ErrUnexpectedEOF
			}
			return respond(200, nil)
		case "/v1/nodes/node-1/claim":
			claims++
			if finishes != 2 {
				t.Error("node claimed before confirming the orphan was reclaimed")
			}
			stop()
			return respond(204, nil)
		case "/v1/nodes/node-1/heartbeat":
			return respond(200, heartbeat{HeartbeatIntervalSeconds: 1})
		default:
			t.Fatalf("unexpected endpoint %q", req.URL.Path)
			return nil, io.ErrUnexpectedEOF
		}
	})
	manager, err := NewManager(node, func(context.Context, Assignment) (Outcome, error) {
		t.Error("restarted node ran the old assignment")
		return Outcome{}, nil
	}, ManagerConfig{Capacity: 2, PollInterval: 10 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Run(ctx); err != nil || finishes != 2 || claims != 1 {
		t.Fatalf("restart = %v, finishes = %d, claims = %d", err, finishes, claims)
	}
}

func TestManagerOffersResourcesBeforeFirstClaim(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		config := ManagerConfig{Capacity: 1}
		if enabled {
			config.RuntimeCapabilities = []string{agentresources.LayeredLoad}
		}
		var got nodeReadiness
		client := testNode(t, func(req *http.Request) (*http.Response, error) {
			if req.URL.Path != "/v1/nodes/node-1/register" {
				t.Fatalf("unexpected %s", req.URL.Path)
			}
			if err := json.NewDecoder(req.Body).Decode(&got); err != nil {
				t.Fatal(err)
			}
			return respond(401, map[string]string{"error": "unauthorized"})
		})
		manager, err := NewManager(client, func(context.Context, Assignment) (Outcome, error) { return Outcome{}, nil }, config)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		err = manager.Run(ctx)
		cancel()
		if !registrationRejected(err) {
			t.Fatalf("expected registration rejection, got %v", err)
		}
		caps := got.AgentResourceCapabilities
		if (caps != nil) != enabled || enabled && IntersectResourceCapabilities(caps, caps) == nil {
			t.Fatalf("enabled=%t, registration capabilities=%+v", enabled, caps)
		}
	}
}
