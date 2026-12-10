package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const providerTestPath = "/v1/model-providers/test-provider"

func testProviderConfig(server *httptest.Server, dir string) ProviderSessionConfig {
	return ProviderSessionConfig{GatewayURL: server.URL, ProviderID: "test-provider", Credential: "fixture-provider",
		StateDir: dir, Models: []string{"model-a"}, MaxWorkers: 3, BusyWorkers: func() int { return 0 }, HTTPClient: server.Client()}
}

func writeProviderOpen(w http.ResponseWriter) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"session_id": "session-1", "heartbeat_interval_seconds": 1, "poll_wait_max_seconds": 1,
		"transports": map[string]string{"websocket": providerTestPath + "/sessions/session-1/stream",
			"long_poll": providerTestPath + "/sessions/session-1/poll"},
	})
}

func providerTestReceive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Provider session event")
		var zero T
		return zero
	}
}

func startTestProvider(t *testing.T, cfg ProviderSessionConfig) (context.CancelFunc, <-chan error) {
	t.Helper()
	session, err := NewProviderSession(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := make(chan error, 1)
	go func() { done <- session.run(ctx, sessionTuning{backoffUnit: 10 * time.Millisecond}) }()
	return cancel, done
}

func TestProviderSessionCatalogRevision(t *testing.T) {
	type inventory struct {
		providerCatalogState
		ManagerID string `json:"manager_id"`
		Protocol  int    `json:"protocol_version"`
		Max       int    `json:"max_workers"`
		Busy      int    `json:"busy_workers"`
	}
	opens := make(chan inventory, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-provider" {
			t.Error("request used the wrong Provider credential")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.URL.Path == providerTestPath+"/sessions" && r.Method == http.MethodPost:
			var body inventory
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			writeProviderOpen(w)
			opens <- body
		case r.URL.Path == providerTestPath+"/sessions/session-1" && r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusUpgradeRequired)
		}
	}))
	defer server.Close()
	cfg := testProviderConfig(server, t.TempDir())
	cfg.BusyWorkers = func() int { return 1 }
	for _, test := range []struct {
		models, want []string
		capacity     int
		revision     int64
	}{
		{[]string{"model-z", "model-a", "model-z"}, []string{"model-a", "model-z"}, 3, 1},
		{[]string{"model-a", "model-z"}, []string{"model-a", "model-z"}, 5, 1},
		{[]string{"model-a", "model-b"}, []string{"model-a", "model-b"}, 5, 2},
		{[]string{"model-b", "model-a"}, []string{"model-a", "model-b"}, 5, 2},
	} {
		cfg.Models, cfg.MaxWorkers = test.models, test.capacity
		stop, done := startTestProvider(t, cfg)
		got := providerTestReceive(t, opens)
		stop()
		if err := providerTestReceive(t, done); err != nil {
			t.Fatal(err)
		}
		if got.ManagerID != cfg.ProviderID || got.Protocol != 1 || got.Revision != test.revision ||
			!slices.Equal(got.Models, test.want) || got.Max != test.capacity || got.Busy != 1 {
			t.Fatalf("unexpected Provider open request: %+v", got)
		}
	}
}

func TestProviderSessionPollFallbackAndOffers(t *testing.T) {
	beats := make(chan providerBeat, 16)
	actions := make(chan string, 8)
	var upgrades, polls, results atomic.Int32
	var busy atomic.Int32
	closed := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST " + providerTestPath + "/sessions":
			writeProviderOpen(w)
		case "GET " + providerTestPath + "/sessions/session-1/stream":
			upgrades.Add(1)
			w.WriteHeader(http.StatusUpgradeRequired)
		case "POST " + providerTestPath + "/sessions/session-1/poll":
			var request struct {
				providerBeat
				Wait int `json:"wait_seconds"`
			}
			decoder := json.NewDecoder(r.Body)
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&request); err != nil || request.Wait != 1 {
				t.Errorf("invalid Provider heartbeat: %+v, %v", request, err)
			}
			select {
			case beats <- request.providerBeat:
			default:
			}
			offers := []providerOffer{}
			if polls.Add(1) == 1 {
				offers = append(offers, providerOffer{"call-a", time.Now().Add(5 * time.Second)},
					providerOffer{"call-b", time.Now().Add(5 * time.Second)})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"offers": offers})
		case "POST " + providerTestPath + "/calls/call-a/accept", "POST " + providerTestPath + "/calls/call-b/accept":
			var request map[string]string
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request) != 1 || request["session_id"] != "session-1" {
				t.Errorf("invalid accept request: %v", err)
			}
			actions <- r.URL.Path
			_, _ = w.Write([]byte(`{"params":{"request":{"messages":[]}}}`))
		case "POST " + providerTestPath + "/calls/call-a/result", "POST " + providerTestPath + "/calls/call-b/result":
			var request struct {
				SessionID string            `json:"session_id"`
				Error     map[string]string `json:"error"`
			}
			decoder := json.NewDecoder(r.Body)
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&request); err != nil || request.SessionID != "session-1" || request.Error["code"] != "not_sent" {
				t.Errorf("invalid Provider result: %+v, %v", request, err)
			}
			actions <- r.URL.Path
			if results.Add(1) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte(`{"status":"not_sent"}`))
		case "DELETE " + providerTestPath + "/sessions/session-1":
			w.WriteHeader(http.StatusNoContent)
			closed <- struct{}{}
		default:
			t.Errorf("unexpected Provider request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	cfg := testProviderConfig(server, t.TempDir())
	changed := make(chan struct{}, 1)
	cfg.BusyWorkers, cfg.OccupancyChanged = func() int { return int(busy.Load()) }, changed
	stop, done := startTestProvider(t, cfg)
	if first := providerTestReceive(t, beats); first != (providerBeat{1, 3, 0, 3}) {
		t.Fatalf("initial heartbeat = %+v", first)
	}
	for _, path := range []string{"call-a/accept", "call-a/result", "call-b/accept", "call-b/result", "call-a/result"} {
		if got := providerTestReceive(t, actions); got != providerTestPath+"/calls/"+path {
			t.Fatalf("request = %s, want %s", got, path)
		}
	}
	busy.Store(2)
	changed <- struct{}{}
	busySeen := false
	for range cap(beats) + 2 {
		if beat := providerTestReceive(t, beats); beat.BusyWorkers == 2 {
			if beat != (providerBeat{1, 3, 2, 1}) {
				t.Fatalf("busy heartbeat = %+v", beat)
			}
			busySeen = true
			break
		}
	}
	if !busySeen {
		t.Fatal("Provider heartbeat did not report the changed occupancy")
	}
	stop()
	if err := providerTestReceive(t, done); err != nil {
		t.Fatal(err)
	}
	providerTestReceive(t, closed)
	if upgrades.Load() != 1 {
		t.Fatalf("attempted %d WebSocket upgrades", upgrades.Load())
	}
}

func TestProviderSessionStopsOnRevocation(t *testing.T) {
	for _, transport := range []string{"open", "websocket", "long_poll"} {
		t.Run(transport, func(t *testing.T) {
			var nodeGateway *fakeGateway
			if transport == "websocket" {
				nodeGateway = newFakeGateway(t)
				node := startSessionManager(t, nodeGateway, fastTuning())
				t.Cleanup(func() {
					if err := node.stop(t); err != nil {
						t.Error(err)
					}
				})
				waitFor(t, "first node heartbeat", func() bool {
					return nodeGateway.count(func() int { return len(nodeGateway.beats) }) > 0
				})
			}
			var opens, streams, polls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "POST " + providerTestPath + "/sessions":
					opens.Add(1)
					if transport == "open" {
						w.WriteHeader(http.StatusUnauthorized)
						return
					}
					writeProviderOpen(w)
				case "GET " + providerTestPath + "/sessions/session-1/stream":
					streams.Add(1)
					if transport == "long_poll" {
						w.WriteHeader(http.StatusUpgradeRequired)
						return
					}
					conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{sessionSubprotocol}})
					if err != nil {
						t.Error(err)
						return
					}
					defer conn.CloseNow()
					var beat struct {
						providerBeat
						Type string `json:"type"`
					}
					if err := wsjson.Read(r.Context(), conn, &beat); err != nil || beat.Type != "heartbeat" || beat.Revision != 1 {
						t.Errorf("WebSocket heartbeat = %+v, %v", beat, err)
					}
					_ = conn.Close(websocket.StatusCode(4001), "")
				case "POST " + providerTestPath + "/sessions/session-1/poll":
					polls.Add(1)
					w.WriteHeader(http.StatusUnauthorized)
				case "DELETE " + providerTestPath + "/sessions/session-1":
					w.WriteHeader(http.StatusUnauthorized)
				default:
					t.Error("unexpected Provider request")
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			_, done := startTestProvider(t, testProviderConfig(server, t.TempDir()))
			var rejected *APIError
			if err := providerTestReceive(t, done); !errors.As(err, &rejected) || rejected.Status != http.StatusUnauthorized {
				t.Fatalf("Provider session returned %v", err)
			}
			if opens.Load() != 1 || streams.Load() > 1 || polls.Load() > 1 {
				t.Fatal("Provider session retried after credential revocation")
			}
			if nodeGateway != nil {
				before := nodeGateway.count(func() int { return len(nodeGateway.beats) })
				waitFor(t, "node heartbeat after Provider revocation", func() bool {
					return nodeGateway.count(func() int { return len(nodeGateway.beats) }) > before
				})
				if nodeGateway.count(func() int { return nodeGateway.streams }) != 1 {
					t.Fatal("node had to reconnect after Provider revocation")
				}
			}
		})
	}
}
