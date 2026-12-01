package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type testTransport func(*http.Request) (*http.Response, error)

func (transport testTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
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
	client, err := NewNodeClient("http://gateway.test", "node-1", "node-test-token", &http.Client{Transport: fn})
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

func TestManagerReconcilesLostClaimAndCancelsAfterCleanup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started, renewed, cancelled := make(chan struct{}), make(chan struct{}), make(chan struct{})
	cleanup, finished := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-cleanup:
		default:
			close(cleanup)
		}
	}()
	orphan := leaseStatus{Lease: Lease{AttemptID: "orphan", LeaseVersion: 3}, ExpiresAt: time.Now().Add(5 * time.Second)}
	a := Assignment{Lease: Lease{AttemptID: "attempt-1", LeaseVersion: 1}, TaskID: "task-1", ExpiresAt: time.Now().Add(10 * time.Second)}
	var shouldCancel atomic.Bool
	var runs atomic.Int32
	var claimID string
	var orphanReclaimed, active bool
	var finishCount int
	node := testNode(t, func(req *http.Request) (*http.Response, error) {
		path := strings.TrimPrefix(req.URL.Path, "/v1/nodes/node-1")
		switch path {
		case "/register":
			var report map[string]json.RawMessage
			if err := json.NewDecoder(req.Body).Decode(&report); err != nil || string(report["ready_model_ids"]) != "[]" ||
				report["kind"] != nil || report["model_route"] != nil || report["ready_models"] != nil || report["agent_resource_capabilities"] != nil {
				t.Error("legacy node registration changed its wire format")
			}
			return respond(200, heartbeat{Assignments: []leaseStatus{orphan}, HeartbeatIntervalSeconds: 1})
		case "/claim":
			if !orphanReclaimed {
				t.Error("node tried to claim with an unreclaimed orphan")
			}
			if finishCount == 2 {
				return respond(204, nil)
			}
			var body struct {
				RequestID string `json:"request_id"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.RequestID == "" {
				t.Errorf("invalid claim: %v", err)
			}
			if !active {
				active, claimID = true, body.RequestID
				// The heartbeat sees the lease before the claim is retried.
				time.Sleep(1050 * time.Millisecond)
				return nil, io.ErrUnexpectedEOF
			}
			if claimID != body.RequestID {
				t.Error("node changed the request ID after losing the claim response")
			}
			return respond(200, map[string]Assignment{"assignment": a})
		case "/heartbeat":
			h := heartbeat{HeartbeatIntervalSeconds: 1}
			if active {
				var body struct {
					Leases    []Lease         `json:"leases"`
					Resources json.RawMessage `json:"agent_resource_capabilities"`
				}
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					t.Errorf("invalid heartbeat: %v", err)
				}
				if body.Resources != nil {
					t.Error("advertised resources without the Gateway support header")
				}
				if runs.Load() > 0 && !shouldCancel.Load() {
					if len(body.Leases) != 1 || body.Leases[0] != a.Lease {
						t.Error("active attempt lease was not renewed")
					}
					a.ExpiresAt = a.ExpiresAt.Add(time.Second)
					select {
					case <-renewed:
					default:
						close(renewed)
					}
				}
				h.Assignments = []leaseStatus{{Lease: a.Lease, ExpiresAt: a.ExpiresAt, CancelRequested: shouldCancel.Load()}}
			}
			return respond(200, h)
		case "/attempts/orphan/finish", "/attempts/attempt-1/finish":
			var body struct {
				Version   int64  `json:"lease_version"`
				Status    Status `json:"status"`
				Reclaimed bool   `json:"reclaimed"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.Status != Cancelled || !body.Reclaimed {
				t.Errorf("invalid reclamation: %+v (%v)", body, err)
			}
			if path == "/attempts/orphan/finish" {
				orphanReclaimed = body.Version == orphan.LeaseVersion
				return respond(200, nil)
			}
			if body.Version != a.LeaseVersion {
				t.Error("reclamation used a different lease version")
			}
			select {
			case <-cleanup:
			default:
				t.Error("node confirmed reclamation before worker cleanup")
			}
			finishCount++
			if finishCount == 1 {
				return nil, io.ErrUnexpectedEOF
			}
			active = false
			close(finished)
			return respond(200, nil)
		default:
			return nil, fmt.Errorf("unexpected endpoint %s", path)
		}
	})
	manager, err := NewManager(node, func(ctx context.Context, got Assignment) (Outcome, error) {
		if got.Lease != a.Lease || runs.Add(1) != 1 {
			t.Error("worker executed an orphan or a duplicate assignment")
			return Outcome{}, fmt.Errorf("unexpected assignment")
		}
		close(started)
		<-ctx.Done()
		close(cancelled)
		<-cleanup
		return Outcome{Status: Succeeded, ResultRef: "result/1"}, nil
	}, ManagerConfig{Capacity: 1, Capabilities: []string{"summarize"}, PollInterval: 10 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- manager.Run(ctx) }()
	awaitSignal(t, started, "worker did not start after replaying the claim")
	awaitSignal(t, renewed, "worker lease was not renewed")
	shouldCancel.Store(true)
	awaitSignal(t, cancelled, "worker never received cancellation")
	select {
	case <-finished:
		t.Fatal("node released the slot while worker cleanup was blocked")
	case <-time.After(40 * time.Millisecond):
	}
	close(cleanup)
	awaitSignal(t, finished, "node did not retry its reclamation confirmation")
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("node did not drain")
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

func TestManagerExpiresWorkerWhileHeartbeatIsBlocked(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	blocked, cancelled := make(chan struct{}), make(chan struct{})
	a := Assignment{Lease: Lease{AttemptID: "attempt-1", LeaseVersion: 1}, TaskID: "task-1"}
	var claimed, reclaimed bool
	node := testNode(t, func(req *http.Request) (*http.Response, error) {
		path := strings.TrimPrefix(req.URL.Path, "/v1/nodes/node-1")
		switch path {
		case "/register":
			return respond(200, heartbeat{HeartbeatIntervalSeconds: 1})
		case "/claim":
			if claimed {
				return respond(204, nil)
			}
			claimed = true
			a.ExpiresAt = time.Now().Add(1250 * time.Millisecond)
			return respond(200, map[string]Assignment{"assignment": a})
		case "/heartbeat":
			var body struct {
				Draining bool `json:"draining"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				return nil, err
			}
			if !body.Draining {
				close(blocked)
				<-req.Context().Done()
				return nil, req.Context().Err()
			}
			h := heartbeat{HeartbeatIntervalSeconds: 1}
			if !reclaimed {
				h.Assignments = []leaseStatus{{Lease: a.Lease, ExpiresAt: a.ExpiresAt, CancelRequested: true}}
			}
			return respond(200, h)
		case "/attempts/attempt-1/finish":
			reclaimed = true
			return respond(200, nil)
		default:
			return nil, fmt.Errorf("unexpected endpoint %s", path)
		}
	})
	manager, err := NewManager(node, func(ctx context.Context, _ Assignment) (Outcome, error) {
		<-ctx.Done()
		close(cancelled)
		return Outcome{}, ctx.Err()
	}, ManagerConfig{Capacity: 1, PollInterval: 10 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- manager.Run(ctx) }()
	awaitSignal(t, blocked, "heartbeat did not start")
	awaitSignal(t, cancelled, "lease expiry did not cancel the worker independently of heartbeat")
	cancel()
	select {
	case err := <-done:
		if err != nil || !reclaimed {
			t.Fatalf("node did not reclaim expired worker: %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("node did not drain")
	}
}
