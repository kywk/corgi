package gateway

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// nodeSessionEnv is a Gateway with one Project, one registered node and a
// project key. LeaseTTL is 20 seconds, so a long poll hangs for 5 seconds.
type nodeSessionEnv struct {
	f     fixture
	db    *sql.DB
	node  string
	other string
	key   string
}

func newNodeSessionEnv(t *testing.T) nodeSessionEnv {
	t.Helper()
	f := newPostgresFixture(t)
	f.config.LeaseTTL = 20 * time.Second
	scope := Scope{WorkspaceID: "alpha", ProjectID: fixtureQA}
	f = f.withResourceHosts(routeGateway, []Scope{scope}, "n1", "n2")
	f.base = f.start()
	db, err := sql.Open("postgres", f.config.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	policy, limits := basicPolicy(), basicPolicy()
	policy.ModelRequestBudget, limits.ModelRequestBudget = 10, 20
	f.project("alpha", policy, limits, fixtureQA)
	f.gatewayModel("alpha", true)
	f.addAgent(testAgent, "work", routeGateway, 1)
	f.assignAgent("alpha", fixtureQA, testAgent)
	return nodeSessionEnv{f: f, db: db, key: f.key("alpha", fixtureQA).Token,
		node: f.node("n1", "managed", "alpha"), other: f.node("n2", "managed", "alpha")}
}

type sessionInfo struct {
	SessionID  string `json:"session_id"`
	Epoch      int64  `json:"epoch"`
	Transports struct {
		WebSocket string `json:"websocket"`
		LongPoll  string `json:"long_poll"`
	} `json:"transports"`
	HeartbeatInterval int `json:"heartbeat_interval_seconds"`
	LeaseTTL          int `json:"lease_ttl_seconds"`
	PollWaitMax       int `json:"poll_wait_max_seconds"`
	ModelCallTimeout  int `json:"model_call_timeout_seconds"`
}

func (e nodeSessionEnv) open(node, token string) sessionInfo {
	e.f.t.Helper()
	return unpack[sessionInfo](e.f.t, e.f.want(200, "POST", "/nodes/"+node+"/sessions", token, "", map[string]any{
		"protocol_version": 1, "client_name": "test", "client_version": "1", "transport_fallbacks": 0,
	}))
}

// poll sends one long poll and returns the status and the decoded state.
func (e nodeSessionEnv) poll(node, token, sid string, body any) (int, map[string]any) {
	e.f.t.Helper()
	got, err := e.f.exchange("POST", "/nodes/"+node+"/sessions/"+sid+"/poll", token, "", body, func(r *http.Request) {})
	if err != nil {
		e.f.t.Fatal(err)
	}
	var state map[string]any
	_ = json.Unmarshal(got.body, &state)
	return got.code, state
}

// beatWant sends one heartbeat through a fresh long-poll session of the node
// and expects the given status for the heartbeat. A nil body is an empty heartbeat.
func (f fixture) beatWant(code int, nodePath, token string, body any, configure ...func(*http.Request)) wireResponse {
	f.t.Helper()
	openedWire, err := f.exchange("POST", nodePath+"/sessions", token, "", map[string]any{
		"protocol_version": 1, "client_name": "test", "client_version": "1",
	}, configure...)
	if err != nil {
		f.t.Fatal(err)
	}
	if openedWire.code != 200 {
		if openedWire.code != code {
			f.t.Fatalf("open session: got %d, want %d: %s", openedWire.code, code, openedWire.body)
		}
		return openedWire
	}
	opened := unpack[sessionInfo](f.t, openedWire)
	message := map[string]any{"wait_seconds": 1}
	if body != nil {
		data, err := json.Marshal(body)
		if err == nil {
			err = json.Unmarshal(data, &message)
		}
		if err != nil {
			f.t.Fatal(err)
		}
		if _, set := message["wait_seconds"]; !set {
			message["wait_seconds"] = 1
		}
	}
	got, err := f.exchange("POST", nodePath+"/sessions/"+opened.SessionID+"/poll", token, "", message, configure...)
	if err != nil || got.code != code {
		f.t.Fatalf("session poll: got %d, want %d: %v %s", got.code, code, err, got.body)
	}
	return got
}

func (f fixture) beat(nodePath, token string, body any) wireResponse {
	f.t.Helper()
	return f.beatWant(200, nodePath, token, body)
}

func wakeReason(state map[string]any) string {
	session, _ := state["session"].(map[string]any)
	reason, _ := session["wake_reason"].(string)
	return reason
}

func errorCode(state map[string]any) string {
	e, _ := state["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

func (e nodeSessionEnv) dial(node, token, sid string) (*websocket.Conn, *http.Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return websocket.Dial(ctx, "ws"+strings.TrimPrefix(e.f.base, "http")+"/v1/nodes/"+node+"/sessions/"+sid+"/stream",
		&websocket.DialOptions{Subprotocols: []string{sessionSubprotocol}, HTTPHeader: http.Header{"Authorization": {"Bearer " + token}}})
}

func nsRead(t *testing.T, c *websocket.Conn) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, data, err := c.Read(ctx)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var state map[string]any
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	return state
}

func nsWrite(t *testing.T, c *websocket.Conn, message string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageText, []byte(message)); err != nil {
		t.Fatal(err)
	}
}

func nsExpectClose(t *testing.T, c *websocket.Conn, code websocket.StatusCode, reason string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		if _, _, err := c.Read(ctx); err != nil {
			if got := websocket.CloseStatus(err); got != code {
				t.Fatalf("close code = %d (%v), want %d %s", got, err, code, reason)
			}
			var closed websocket.CloseError
			if asCloseError(err, &closed) && closed.Reason != reason {
				t.Fatalf("close reason = %q, want %q", closed.Reason, reason)
			}
			return
		}
	}
}

func (e nodeSessionEnv) expiresAt(attemptID string) time.Time {
	e.f.t.Helper()
	var at time.Time
	if err := e.db.QueryRow(`SELECT expires_at FROM gateway_attempts WHERE id=$1`, attemptID).Scan(&at); err != nil {
		e.f.t.Fatal(err)
	}
	return at
}

// pollAsync starts a long poll and delivers its result on the returned channel.
func (e nodeSessionEnv) pollAsync(node, token, sid string, body any) <-chan map[string]any {
	out := make(chan map[string]any, 1)
	go func() {
		code, state := e.poll(node, token, sid, body)
		if state == nil {
			state = map[string]any{}
		}
		state["http_status"] = float64(code)
		out <- state
	}()
	return out
}

func nsAwait(t *testing.T, c <-chan map[string]any, d time.Duration) map[string]any {
	t.Helper()
	select {
	case state := <-c:
		return state
	case <-time.After(d):
		t.Fatal("long poll did not answer")
		return nil
	}
}

func TestPostgresNodeSessionOpenAndRejections(t *testing.T) {
	e := newNodeSessionEnv(t)
	info := e.open("n1", e.node)
	if info.Epoch != 1 || info.LeaseTTL != 20 || info.HeartbeatInterval != 1 || info.PollWaitMax != 5 || info.ModelCallTimeout != 300 ||
		!strings.HasPrefix(info.SessionID, "sess-1-") || info.Transports.WebSocket != "/v1/nodes/n1/sessions/"+info.SessionID+"/stream" ||
		info.Transports.LongPoll != "/v1/nodes/n1/sessions/"+info.SessionID+"/poll" {
		t.Fatalf("unexpected session %+v", info)
	}
	if again := e.open("n1", e.node); again.Epoch != 2 || again.SessionID == info.SessionID {
		t.Fatalf("epoch must grow: %+v", again)
	}

	open := func(code int, node, token string, body any) wireResponse {
		return e.f.want(code, "POST", "/nodes/"+node+"/sessions", token, "", body)
	}
	valid := map[string]any{"protocol_version": 1, "client_name": "test", "client_version": "1"}
	checkFault(t, open(400, "n1", e.node, map[string]any{"protocol_version": 2, "client_name": "test", "client_version": "1"}), "invalid_request")
	checkFault(t, open(400, "n1", e.node, map[string]any{"client_name": "test"}), "invalid_request")
	checkFault(t, open(400, "n1", e.node, map[string]any{"protocol_version": 1, "surprise": true}), "invalid_request")
	checkFault(t, open(400, "n1", e.node, map[string]any{"protocol_version": 1, "client_name": strings.Repeat("x", 65)}), "invalid_request")
	checkFault(t, open(404, "n1", e.other, valid), "not_found")
	checkFault(t, open(401, "n1", "gw_node_unknown", valid), "unauthenticated")
	checkFault(t, open(403, "n1", testAdmin, valid), "forbidden")
	checkFault(t, open(403, "n1", e.key, valid), "forbidden")

	// A node that has not registered cannot open a session.
	fresh := unpack[map[string]json.RawMessage](t, e.f.want(201, "POST", "/admin/nodes", testAdmin, "", map[string]any{
		"id": "fresh", "name": "fresh", "kind": "worker", "mode": "managed", "pool_id": "shared", "capacity": 1, "projects": []NodeProject{{WorkspaceID: "alpha", ProjectID: fixtureQA}},
	}))
	var token string
	_ = json.Unmarshal(fresh["token"], &token)
	checkFault(t, open(409, "fresh", token, valid), "invalid_state")
}

func TestPostgresNodeSessionEpochIsolation(t *testing.T) {
	e := newNodeSessionEnv(t)
	task := e.f.seedTask(e.key, consumerFixtureSnapshot(testAgent, "work", 1), "epoch-task")
	a := e.open("n1", e.node)
	granted := e.f.claim(200, "n1", e.node, "claim-epoch")
	if granted.TaskID != task {
		t.Fatalf("claimed %q", granted.TaskID)
	}
	lease := []map[string]any{{"attempt_id": granted.AttemptID, "lease_version": granted.LeaseVersion}}

	// The live WebSocket of the older session learns about its replacement at once.
	ws, _, err := e.dial("n1", e.node, a.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	nsWrite(t, ws, `{"type":"heartbeat","seq":1,"leases":[{"attempt_id":"`+granted.AttemptID+`","lease_version":1}]}`)
	if state := nsRead(t, ws); state["ack"] != float64(1) || state["type"] != "state" {
		t.Fatalf("unexpected ack %v", state)
	}
	before := e.expiresAt(granted.AttemptID)

	b := e.open("n1", e.node)
	nsExpectClose(t, ws, 4009, "session_superseded")
	time.Sleep(20 * time.Millisecond)

	// Every later request of the old session is refused and renews nothing.
	code, state := e.poll("n1", e.node, a.SessionID, map[string]any{"leases": lease})
	if code != 409 || errorCode(state) != "session_superseded" {
		t.Fatalf("old session poll = %d %v", code, state)
	}
	if after := e.expiresAt(granted.AttemptID); !after.Equal(before) {
		t.Fatalf("superseded session renewed the lease: %v -> %v", before, after)
	}
	e.f.want(409, "DELETE", "/nodes/n1/sessions/"+a.SessionID, e.node, "", nil)

	// The new session renews it and sees its assignment.
	code, state = e.poll("n1", e.node, b.SessionID, map[string]any{"leases": lease, "wait_seconds": 1})
	if code != 200 || wakeReason(state) != "timeout" {
		t.Fatalf("new session poll = %d %v", code, state)
	}
	if after := e.expiresAt(granted.AttemptID); !after.After(before) {
		t.Fatalf("new session did not renew the lease: %v -> %v", before, after)
	}
	session := state["session"].(map[string]any)
	if session["epoch"] != float64(2) || session["session_id"] != b.SessionID || session["transport"] != "long_poll" {
		t.Fatalf("unexpected session block %v", session)
	}
	if len(state["assignments"].([]any)) != 1 || state["lease_ttl_seconds"] != float64(20) {
		t.Fatalf("unexpected state %v", state)
	}
}

func TestPostgresNodeSessionExpiredAndGone(t *testing.T) {
	e := newNodeSessionEnv(t)
	task := e.f.seedTask(e.key, consumerFixtureSnapshot(testAgent, "work", 1), "expire-task")
	s := e.open("n1", e.node)
	granted := e.f.claim(200, "n1", e.node, "claim-expire")
	if granted.TaskID != task {
		t.Fatal("claim")
	}
	age := func(d time.Duration) {
		t.Helper()
		if _, err := e.db.Exec(`UPDATE gateway_node_sessions SET last_seen_at=now()-$1::interval WHERE node_id='n1'`, d.String()); err != nil {
			t.Fatal(err)
		}
	}
	age(25 * time.Second)
	code, state := e.poll("n1", e.node, s.SessionID, map[string]any{})
	if code != 409 || errorCode(state) != "session_expired" {
		t.Fatalf("silent session = %d %v", code, state)
	}
	// A silent WebSocket is closed with 4010 on its next heartbeat.
	if ws, _, err := e.dial("n1", e.node, s.SessionID); err == nil {
		ws.CloseNow()
		t.Fatal("upgrade of an expired session must be refused")
	}
	age(11 * time.Minute)
	code, state = e.poll("n1", e.node, s.SessionID, map[string]any{})
	if code != 404 || errorCode(state) != "not_found" {
		t.Fatalf("gone session = %d %v", code, state)
	}

	// Reopening reconciles: the node still holds a lease the Gateway may have
	// moved on from; the heartbeat answers with the Gateway's view.
	next := e.open("n1", e.node)
	if next.Epoch != 2 {
		t.Fatalf("epoch = %d", next.Epoch)
	}
	code, state = e.poll("n1", e.node, next.SessionID, map[string]any{"wait_seconds": 1,
		"leases": []map[string]any{{"attempt_id": granted.AttemptID, "lease_version": granted.LeaseVersion}}})
	if code != 200 || len(state["assignments"].([]any)) != 1 {
		t.Fatalf("reconcile = %d %v", code, state)
	}
}

func TestPostgresNodeSessionSilentWebSocketGets4010(t *testing.T) {
	e := newNodeSessionEnv(t)
	s := e.open("n1", e.node)
	ws, _, err := e.dial("n1", e.node, s.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	nsWrite(t, ws, `{"type":"heartbeat","seq":1}`)
	nsRead(t, ws)
	if _, err := e.db.Exec(`UPDATE gateway_node_sessions SET last_seen_at=now()-interval '30 seconds' WHERE node_id='n1'`); err != nil {
		t.Fatal(err)
	}
	nsWrite(t, ws, `{"type":"heartbeat","seq":2}`)
	nsExpectClose(t, ws, 4010, "session_expired")
}

func TestPostgresNodeSessionTransportReplaced(t *testing.T) {
	e := newNodeSessionEnv(t)
	s := e.open("n1", e.node)
	ws, _, err := e.dial("n1", e.node, s.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	nsWrite(t, ws, `{"type":"heartbeat","seq":1}`)
	nsRead(t, ws)

	// A long poll takes over: the WebSocket closes with 4011.
	hanging := e.pollAsync("n1", e.node, s.SessionID, map[string]any{"wait_seconds": 20})
	nsExpectClose(t, ws, 4011, "transport_replaced")

	// A new WebSocket takes over from the hanging poll, which answers "replaced".
	ws2, _, err := e.dial("n1", e.node, s.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer ws2.CloseNow()
	state := nsAwait(t, hanging, 5*time.Second)
	if state["http_status"] != float64(200) || wakeReason(state) != "replaced" {
		t.Fatalf("replaced poll = %v", state)
	}
	nsWrite(t, ws2, `{"type":"heartbeat","seq":1}`)
	if reply := nsRead(t, ws2); wakeReason(reply) != "heartbeat" || reply["session"].(map[string]any)["transport"] != "websocket" {
		t.Fatalf("unexpected reply %v", reply)
	}
	// Bad messages end the connection with 4400.
	nsWrite(t, ws2, `{"type":"heartbeat","seq":2,"surprise":1}`)
	nsExpectClose(t, ws2, 4400, "invalid_request")
}

func TestPostgresNodeSessionCrossScopeRejected(t *testing.T) {
	e := newNodeSessionEnv(t)
	mine := e.open("n1", e.node)
	other := e.open("n2", e.other)
	probe := func(code int, method, path, token string) wireResponse {
		return e.f.want(code, method, path, token, "", map[string]any{})
	}
	// n2's token on n1's session paths: another identity's valid token is not_found.
	checkFault(t, probe(404, "POST", "/nodes/n1/sessions/"+mine.SessionID+"/poll", e.other), "not_found")
	checkFault(t, probe(404, "DELETE", "/nodes/n1/sessions/"+mine.SessionID, e.other), "not_found")
	// n1's session id under n2's own path does not exist for n2.
	checkFault(t, probe(404, "POST", "/nodes/n2/sessions/"+mine.SessionID+"/poll", e.other), "not_found")
	checkFault(t, probe(404, "POST", "/nodes/n2/sessions/sess-9-"+strings.Repeat("0", 20)+"/poll", e.other), "not_found")
	// Non-node credentials are refused outright.
	checkFault(t, probe(403, "POST", "/nodes/n1/sessions/"+mine.SessionID+"/poll", e.key), "forbidden")
	checkFault(t, probe(403, "POST", "/nodes/n1/sessions/"+mine.SessionID+"/poll", testAdmin), "forbidden")
	checkFault(t, probe(401, "POST", "/nodes/n1/sessions/"+mine.SessionID+"/poll", "gw_node_nope"), "unauthenticated")
	// The WebSocket upgrade enforces the same rules.
	if _, resp, err := e.dial("n1", e.other, mine.SessionID); err == nil || resp == nil || resp.StatusCode != 404 {
		t.Fatalf("cross-node upgrade must be 404, got %v %v", resp, err)
	}
	// Neither session was disturbed.
	if code, _ := e.poll("n1", e.node, mine.SessionID, map[string]any{"wait_seconds": 1}); code != 200 {
		t.Fatalf("n1 session = %d", code)
	}
	if code, _ := e.poll("n2", e.other, other.SessionID, map[string]any{"wait_seconds": 1}); code != 200 {
		t.Fatalf("n2 session = %d", code)
	}
}

func TestPostgresNodeSessionClose(t *testing.T) {
	e := newNodeSessionEnv(t)
	task := e.f.seedTask(e.key, consumerFixtureSnapshot(testAgent, "work", 1), "close-task")
	s := e.open("n1", e.node)
	granted := e.f.claim(200, "n1", e.node, "claim-close")
	e.f.want(204, "DELETE", "/nodes/n1/sessions/"+s.SessionID, e.node, "", nil)
	// Closing leaves the lease alone.
	if task := e.f.adminTask(task); task.Status != "running" || e.expiresAt(granted.AttemptID).IsZero() {
		t.Fatalf("task = %+v", task)
	}
	checkFault(t, e.f.want(404, "POST", "/nodes/n1/sessions/"+s.SessionID+"/poll", e.node, "", map[string]any{}), "not_found")
	checkFault(t, e.f.want(404, "DELETE", "/nodes/n1/sessions/"+s.SessionID, e.node, "", nil), "not_found")
	if again := e.open("n1", e.node); again.Epoch != 2 {
		t.Fatalf("epoch after close = %d", again.Epoch)
	}
}

func TestPostgresNodeSessionNotifications(t *testing.T) {
	e := newNodeSessionEnv(t)
	s := e.open("n1", e.node)
	empty := map[string]any{"wait_seconds": 20}

	// New work wakes the poll with work_available.
	hanging := e.pollAsync("n1", e.node, s.SessionID, empty)
	time.Sleep(300 * time.Millisecond)
	select {
	case state := <-hanging:
		t.Fatalf("poll answered without an event: %v", state)
	default:
	}
	task := e.f.seedTask(e.key, consumerFixtureSnapshot(testAgent, "work", 1), "notify-task")
	state := nsAwait(t, hanging, 3*time.Second)
	if wakeReason(state) != "work" || state["work_available"] != true {
		t.Fatalf("work wake = %v", state)
	}
	// A node without a session, or one that cannot take the work, is not woken.
	other := e.open("n2", e.other)
	granted := e.f.claim(200, "n1", e.node, "claim-notify")
	lease := []map[string]any{{"attempt_id": granted.AttemptID, "lease_version": granted.LeaseVersion}}

	// Matching leases let the poll hang; cancelling the task wakes it with lease.
	hanging = e.pollAsync("n1", e.node, s.SessionID, map[string]any{"wait_seconds": 20, "leases": lease})
	time.Sleep(300 * time.Millisecond)
	select {
	case state := <-hanging:
		t.Fatalf("poll with matching leases answered: %v", state)
	default:
	}
	e.f.cancelSeed(task)
	state = nsAwait(t, hanging, 3*time.Second)
	assignments := state["assignments"].([]any)
	if wakeReason(state) != "lease" || len(assignments) != 1 || assignments[0].(map[string]any)["cancel_requested"] != true {
		t.Fatalf("lease wake = %v", state)
	}
	// n2 saw neither the work (n1 took it before n2 polled) nor n1's lease.
	if code, state := e.poll("n2", e.other, other.SessionID, map[string]any{"wait_seconds": 1}); code != 200 || wakeReason(state) != "timeout" {
		t.Fatalf("n2 = %d %v", code, state)
	}

	// A lease the node no longer holds, or one it forgot, answers at once.
	e.f.finish(200, "n1", e.node, granted, "cancelled", "")
	code, state := e.poll("n1", e.node, s.SessionID, map[string]any{"wait_seconds": 20, "leases": lease})
	if code != 200 || wakeReason(state) != "heartbeat" || len(state["assignments"].([]any)) != 0 {
		t.Fatalf("stale lease = %d %v", code, state)
	}

	// Admin changes reach the node as policy.
	hanging = e.pollAsync("n1", e.node, s.SessionID, empty)
	time.Sleep(300 * time.Millisecond)
	e.f.want(200, "PUT", "/admin/nodes/n1", testAdmin, "", map[string]any{
		"id": "n1", "name": "renamed", "kind": "worker", "mode": "managed", "pool_id": "shared", "capacity": 1,
		"projects": []NodeProject{{WorkspaceID: "alpha", ProjectID: fixtureQA}}, "enabled": false,
	})
	if state := nsAwait(t, hanging, 3*time.Second); wakeReason(state) != "policy" {
		t.Fatalf("policy wake = %v", state)
	}
}

func TestPostgresNodeSessionNotifiesAcrossInstances(t *testing.T) {
	e := newNodeSessionEnv(t)
	s := e.open("n1", e.node)
	second := e.f
	second.base = second.start()
	// The session is served by the second instance; the writes go to the first.
	waiting := make(chan map[string]any, 1)
	go func() {
		got, err := second.exchange("POST", "/nodes/n1/sessions/"+s.SessionID+"/poll", e.node, "", map[string]any{"wait_seconds": 20})
		state := map[string]any{}
		if err == nil {
			_ = json.Unmarshal(got.body, &state)
		}
		waiting <- state
	}()
	time.Sleep(500 * time.Millisecond)
	e.f.seedTask(e.key, consumerFixtureSnapshot(testAgent, "work", 1), "cross-instance-task")
	if state := nsAwait(t, waiting, 4*time.Second); wakeReason(state) != "work" {
		t.Fatalf("cross-instance wake = %v", state)
	}
	// Opening a newer session through the first instance ends the old one on the second.
	ws, _, err := second.dialNode("n1", e.node, s.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	nsWrite(t, ws, `{"type":"heartbeat","seq":1}`)
	nsRead(t, ws)
	e.open("n1", e.node)
	nsExpectClose(t, ws, 4009, "session_superseded")
}

func (f fixture) dialNode(node, token, sid string) (*websocket.Conn, *http.Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return websocket.Dial(ctx, "ws"+strings.TrimPrefix(f.base, "http")+"/v1/nodes/"+node+"/sessions/"+sid+"/stream",
		&websocket.DialOptions{Subprotocols: []string{sessionSubprotocol}, HTTPHeader: http.Header{"Authorization": {"Bearer " + token}}})
}

func TestPostgresNodeSessionWorkWakesWebSocketAndResume(t *testing.T) {
	e := newNodeSessionEnv(t)
	s := e.open("n1", e.node)
	ws, _, err := e.dial("n1", e.node, s.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	nsWrite(t, ws, `{"type":"heartbeat","seq":1,"leases":[]}`)
	if state := nsRead(t, ws); state["work_available"] != false {
		t.Fatalf("idle state = %v", state)
	}
	e.f.seedTask(e.key, consumerFixtureSnapshot(testAgent, "work", 1), "ws-task")
	state := nsRead(t, ws)
	if state["ack"] != nil || wakeReason(state) != "work" || state["work_available"] != true {
		t.Fatalf("pushed state = %v", state)
	}
}

func TestPostgresNodeAdminProjection(t *testing.T) {
	e := newNodeSessionEnv(t)
	type node struct {
		ID              string     `json:"node_id"`
		ConnectionState string     `json:"connection_state"`
		Transport       *string    `json:"transport"`
		LastSeenAt      *time.Time `json:"last_seen_at"`
		SessionEpoch    *int64     `json:"session_epoch"`
	}
	list := func() map[string]node {
		t.Helper()
		out := map[string]node{}
		for _, n := range unpack[struct {
			Nodes []node `json:"nodes"`
		}](t, e.f.want(200, "GET", "/admin/nodes", testAdmin, "", nil)).Nodes {
			out[n.ID] = n
		}
		return out
	}
	if n := list()["n1"]; n.ConnectionState != "disconnected" || n.Transport != nil || n.LastSeenAt != nil || n.SessionEpoch != nil {
		t.Fatalf("before any session: %+v", n)
	}
	s := e.open("n1", e.node)
	if code, _ := e.poll("n1", e.node, s.SessionID, map[string]any{"wait_seconds": 1}); code != 200 {
		t.Fatal("poll")
	}
	n := list()["n1"]
	if n.ConnectionState != "connected" || n.Transport == nil || *n.Transport != "long_poll" || n.LastSeenAt == nil || n.SessionEpoch == nil || *n.SessionEpoch != 1 {
		t.Fatalf("connected: %+v", n)
	}
	if other := list()["n2"]; other.ConnectionState != "disconnected" {
		t.Fatalf("legacy node: %+v", other)
	}
	if _, err := e.db.Exec(`UPDATE gateway_node_sessions SET last_seen_at=now()-interval '30 seconds' WHERE node_id='n1'`); err != nil {
		t.Fatal(err)
	}
	if n := list()["n1"]; n.ConnectionState != "disconnected" || n.Transport != nil || n.SessionEpoch != nil || n.LastSeenAt == nil {
		t.Fatalf("silent: %+v", n)
	}
	e.open("n1", e.node)
	e.f.want(204, "DELETE", "/nodes/n1/sessions/"+e.currentSession(), e.node, "", nil)
	if n := list()["n1"]; n.ConnectionState != "disconnected" {
		t.Fatalf("closed: %+v", n)
	}
}

func (e nodeSessionEnv) currentSession() string {
	e.f.t.Helper()
	var id string
	if err := e.db.QueryRow(`SELECT session_id FROM gateway_node_sessions WHERE node_id='n1'`).Scan(&id); err != nil {
		e.f.t.Fatal(err)
	}
	return id
}

func TestPostgresNodeSessionRevokedCredentialEndsSession(t *testing.T) {
	e := newNodeSessionEnv(t)
	s := e.open("n1", e.node)
	ws, _, err := e.dial("n1", e.node, s.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	nsWrite(t, ws, `{"type":"heartbeat","seq":1}`)
	nsRead(t, ws)
	var credential string
	if err := e.db.QueryRow(`SELECT credential_id FROM gateway_node_sessions WHERE node_id='n1'`).Scan(&credential); err != nil {
		t.Fatal(err)
	}
	e.f.want(204, "DELETE", "/admin/nodes/n1/credentials/"+credential, testAdmin, "", nil)
	nsExpectClose(t, ws, 4001, "unauthenticated")
	checkFault(t, e.f.want(401, "POST", "/nodes/n1/sessions/"+s.SessionID+"/poll", e.node, "", map[string]any{}), "unauthenticated")
}

func TestPostgresNodeSessionHeartbeatBodyValidation(t *testing.T) {
	f := newPostgresFixture(t)
	f.base = f.start()
	f.project("alpha", basicPolicy(), basicPolicy(), fixtureQA)
	e := nodeSessionEnv{f: f, node: f.node("n1", "managed", "alpha")}
	s := e.open("n1", e.node)
	code, state := e.poll("n1", e.node, s.SessionID, map[string]any{"wait_seconds": 1, "draining": true})
	if code != 200 {
		t.Fatalf("poll = %d %v", code, state)
	}
	if agent := state["agent"].(map[string]any); agent["status"] != "draining" || agent["node_id"] != "n1" {
		t.Fatalf("heartbeat did not apply draining: %v", agent)
	}
	e.f.want(404, "POST", "/nodes/n1/heartbeat", e.node, "", map[string]any{})
	checkFault(t, e.f.want(400, "POST", "/nodes/n1/sessions/"+s.SessionID+"/poll", e.node, "", map[string]any{"wait_seconds": 0}), "invalid_request")
	checkFault(t, e.f.want(400, "POST", "/nodes/n1/sessions/"+s.SessionID+"/poll", e.node, "", map[string]any{"wait_seconds": 1, "nonsense": 1}), "invalid_request")
}

func TestPostgresNodeSessionDefaults(t *testing.T) {
	f := newPostgresFixture(t)
	f.config.HeartbeatInterval, f.config.LeaseTTL = 10*time.Second, 0
	f.config.Sessions.PollWaitMax = time.Minute
	f.base = f.start()
	f.project("alpha", basicPolicy(), basicPolicy(), fixtureQA)
	token := f.node("n1", "managed", "alpha")
	info := unpack[sessionInfo](t, f.want(200, "POST", "/nodes/n1/sessions", token, "", map[string]any{"protocol_version": 1}))
	if info.LeaseTTL != 60 || info.HeartbeatInterval != 10 || info.PollWaitMax != 25 {
		t.Fatalf("defaults = %+v", info)
	}
}

func TestSessionHeartbeatBody(t *testing.T) {
	clean, leases, err := sessionHeartbeatBody(json.RawMessage(
		`{"type":"heartbeat","seq":3,"wait_seconds":5,"worker_pools":[{"pool_id":"a"}],"draining":true,"leases":[{"attempt_id":"a1","lease_version":2}]}`))
	if err != nil || bytes.Contains(clean, []byte("seq")) || !bytes.Contains(clean, []byte("worker_pools")) || !bytes.Contains(clean, []byte("draining")) ||
		len(leases) != 1 || leases[0] != (leaseReference{AttemptID: "a1", LeaseVersion: 2}) {
		t.Fatalf("clean = %s %v %v", clean, leases, err)
	}
	if _, _, err := sessionHeartbeatBody(json.RawMessage(`[1]`)); err == nil {
		t.Fatal("arrays are not heartbeats")
	}
	if !leasesDiffer(nil, []assignment{{AttemptID: "a", LeaseVersion: 1}}) ||
		leasesDiffer([]leaseReference{{"a", 1}}, []assignment{{AttemptID: "a", LeaseVersion: 1}}) ||
		!leasesDiffer([]leaseReference{{"a", 2}}, []assignment{{AttemptID: "a", LeaseVersion: 1}}) {
		t.Fatal("lease comparison")
	}
	for id, want := range map[string]int64{"sess-4-abc": 4, "sess-x-abc": 0, "sess-0-a": 0, "other": 0, "sess-12": 0} {
		if got := sessionEpoch(id); got != want {
			t.Errorf("sessionEpoch(%q) = %d, want %d", id, got, want)
		}
	}
}
