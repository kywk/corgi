package workermcp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// sessionGateway serves node sessions in front of the HTTP fixture.
type sessionGateway struct {
	f             *fixture
	mu            sync.Mutex
	upgradeStatus int  // refuse the WebSocket upgrade with this status
	expireNext    bool // answer the next long poll with session_expired
	empty         bool // push snapshots that omit the assignment
	wrongAck      bool // reply with a different seq to test sync timeout
	hangPoll      bool // hold the next long poll until context cancellation
	closeCode     int  // close the stream with this application code
	opens, closes int
	streams       int
	frames, polls int
	leased        int     // heartbeats that carried the lease
	seqs          []int64 // seq numbers observed on WebSocket heartbeats
	pollWaits     []int64 // wait_seconds observed on long polls
}

func newSessionGateway(t *testing.T, f *fixture) (*sessionGateway, config) {
	t.Helper()
	g := &sessionGateway{f: f}
	server := httptest.NewServer(g)
	t.Cleanup(server.Close)
	cfg := testConfig(t, f, false)
	cfg.GatewayURL = server.URL + "/corgi"
	cfg.gatewayHTTP.Transport = nil
	return g, cfg
}

func (g *sessionGateway) change(fn func()) {
	g.mu.Lock()
	defer g.mu.Unlock()
	fn()
}

func (g *sessionGateway) wait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		g.mu.Lock()
		done := ok()
		g.mu.Unlock()
		if done {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for " + what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (g *sessionGateway) state(beat sessionBeat, ack *int64, transport, wake string) map[string]any {
	g.f.mu.Lock()
	defer g.f.mu.Unlock()
	if wake == "heartbeat" {
		g.f.draining = beat.Draining
		if len(beat.Leases) > 0 && g.f.assigned && g.f.cancelReason == "" {
			g.f.expiry = time.Now().UTC().Add(g.f.leaseTTL())
		}
	}
	state := g.f.beat()
	if transport == "websocket" {
		state["type"] = "state"
		if ack == nil {
			state["ack"] = nil
		} else {
			state["ack"] = *ack
		}
	}
	state["session"] = map[string]any{
		"session_id": "sess-1", "epoch": 1, "transport": transport, "wake_reason": wake,
	}
	return state
}

func (g *sessionGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const root = "/corgi/v1/nodes/node-test/sessions"
	if !strings.HasPrefix(r.URL.Path, root) {
		forward := r.Clone(r.Context())
		forward.URL.Scheme, forward.URL.Host = "https", "gateway.test"
		resp, err := g.f.RoundTrip(forward)
		if err != nil {
			panic(http.ErrAbortHandler)
		}
		for name, values := range resp.Header {
			w.Header()[name] = values
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
		return
	}
	if r.Header.Get("Authorization") != "Bearer GATEWAY_NODE_TOKEN" {
		g.f.t.Error("session request without the node credential")
	}
	switch {
	case r.URL.Path == root:
		g.change(func() { g.opens++ })
		writeJSON(w, 200, map[string]any{
			"session_id": "sess-1", "epoch": 1, "heartbeat_interval_seconds": 1, "lease_ttl_seconds": 10,
			"poll_wait_max_seconds": 25,
			"transports": map[string]string{
				"websocket": "/v1/nodes/node-test/sessions/sess-1/stream",
				"long_poll": "/v1/nodes/node-test/sessions/sess-1/poll",
			},
		})
	case r.Method == http.MethodDelete:
		g.change(func() { g.closes++ })
		w.WriteHeader(204)
	case strings.HasSuffix(r.URL.Path, "/poll"):
		var body struct {
			sessionBeat
			WaitSeconds int64 `json:"wait_seconds"`
		}
		g.f.decode(r, &body)
		g.mu.Lock()
		g.polls++
		g.pollWaits = append(g.pollWaits, body.WaitSeconds)
		if len(body.Leases) == 1 {
			g.leased++
		}
		expired := g.expireNext
		g.expireNext = false
		hang := g.hangPoll && body.WaitSeconds > 1
		g.mu.Unlock()
		if expired {
			writeJSON(w, 409, map[string]any{"error": map[string]string{"code": "session_expired"}})
			return
		}
		if hang {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(5 * time.Second):
			}
		} else {
			time.Sleep(50 * time.Millisecond)
		}
		writeJSON(w, 200, g.state(body.sessionBeat, nil, "long_poll", "heartbeat"))
	default:
		g.stream(w, r)
	}
}

type wireWSBeat struct {
	Type string `json:"type"`
	Seq  int64  `json:"seq"`
	sessionBeat
}

func (g *sessionGateway) stream(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	status := g.upgradeStatus
	g.mu.Unlock()
	if status != 0 {
		w.WriteHeader(status)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{sessionSubprotocol}})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	g.change(func() { g.streams++ })
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	beats := make(chan wireWSBeat)
	go func() {
		defer close(beats)
		var lastSeq int64
		for {
			var beat wireWSBeat
			if wsjson.Read(ctx, conn, &beat) != nil {
				return
			}
			if beat.Type != "heartbeat" || beat.Seq <= lastSeq {
				_ = conn.Close(4400, "invalid_request")
				return
			}
			lastSeq = beat.Seq
			select {
			case beats <- beat:
			case <-ctx.Done():
				return
			}
		}
	}()
	var last sessionBeat
	push := time.NewTicker(20 * time.Millisecond)
	defer push.Stop()
	for {
		var ack *int64
		wake := "work"
		select {
		case beat, ok := <-beats:
			if !ok {
				return
			}
			last = beat.sessionBeat
			seq := beat.Seq
			ack = &seq
			wake = "heartbeat"
			g.change(func() {
				g.frames++
				g.seqs = append(g.seqs, seq)
				if len(beat.Leases) == 1 {
					g.leased++
				}
			})
		case <-push.C:
		}
		g.mu.Lock()
		code, empty, wrongAck := g.closeCode, g.empty, g.wrongAck
		g.mu.Unlock()
		if code != 0 {
			_ = conn.Close(websocket.StatusCode(code), "")
			return
		}
		if ack != nil && wrongAck {
			*ack += 1000
		}
		state := g.state(last, ack, "websocket", wake)
		if ack == nil && empty {
			state["assignments"] = []any{}
		}
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		err := wsjson.Write(ctx, conn, state)
		cancel()
		if err != nil {
			return
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	resp := response(status, value)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.Copy(w, resp.Body)
}

func stopReason(c *testSession) string {
	c.bridge.mu.Lock()
	defer c.bridge.mu.Unlock()
	return c.bridge.state.StopReason
}
