package dispatch_test

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5/pgxpool"
	r "github.com/redis/go-redis/v9"
	"github.com/whippet/corgi/internal/artifact"
	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/governance"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/platform/redis"
	"github.com/whippet/corgi/internal/scheduler"
	"github.com/whippet/corgi/internal/scheduler/dispatch"
	"github.com/whippet/corgi/internal/scheduler/outbound"
	"github.com/whippet/corgi/internal/testdb"
	"github.com/whippet/corgi/internal/testredis"
)

type testEnv struct {
	db     *pgxpool.Pool
	rdb    r.UniversalClient
	keys   redis.Keys
	ids    *identity.Store
	cat    catalog.Store
	gov    governance.Store
	bill   *billing.Store
	engine *scheduler.Engine
	hub    *outbound.Hub
	direct *fakeDirectRunner
	svc    *dispatch.Service
	pubKey ed25519.PublicKey
}

type fakeDirectRunner struct {
	mu       sync.Mutex
	runFn    func(context.Context, dispatch.DirectDispatchInput) (dispatch.DirectDispatchResult, error)
	canceled []string
}

func (f *fakeDirectRunner) RunDirect(ctx context.Context, req dispatch.DirectDispatchInput) (dispatch.DirectDispatchResult, error) {
	if f.runFn != nil {
		return f.runFn(ctx, req)
	}
	return dispatch.DirectDispatchResult{
		Status: scheduler.Completed,
		Output: json.RawMessage(`{"direct":"ok"}`),
	}, nil
}

func (f *fakeDirectRunner) CancelDirect(_ context.Context, _, _, taskID, attemptID, agentID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.canceled = append(f.canceled, taskID+":"+attemptID+":"+agentID)
	return nil
}

func setupDispatchEnv(t *testing.T) *testEnv {
	t.Helper()
	ctx := t.Context()
	db, err := database.Open(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)

	rdb := openTestRedis(t)
	keys := dispatchTestKeys()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	bill, err := billing.New(db, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	objs, err := artifact.OpenLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = objs.Close() })

	cat := catalog.Store{Pool: db}
	engine := &scheduler.Engine{
		DB:          db,
		Sessions:    redis.Sessions{Client: rdb, Keys: keys},
		Key:         priv,
		KeyID:       "k1",
		TaskTimeout: 30 * time.Minute,
	}
	hub, err := outbound.NewHub(outbound.HubConfig{
		InstanceID:  "gw-test",
		Redis:       rdb,
		Keys:        keys,
		Engine:      engine,
		Catalog:     cat,
		Billing:     bill,
		Objects:     objs,
		DB:          db,
		SessionTTL:  30 * time.Second,
		AckTimeout:  time.Second,
		PollTimeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	direct := &fakeDirectRunner{}
	svc, err := dispatch.NewService(dispatch.Config{
		Store:        dispatch.NewStore(db),
		Engine:       engine,
		Outbound:     hub,
		Billing:      bill,
		Direct:       direct,
		Redis:        rdb,
		Keys:         keys,
		AttemptLease: 60 * time.Second,
		PollInterval: 30 * time.Millisecond,
		TaskTimeout:  30 * time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	hub.OnDispatchRoster = svc.HandleRoster
	hub.OnManagerRequest = svc.HandleManagerRequest

	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- hub.Run(runCtx) }()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	time.Sleep(25 * time.Millisecond)

	ids := identity.New(db)
	if err := ids.PutWorkspace(ctx, identity.Workspace{ID: "ws", Name: "WS", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := ids.PutClient(ctx, identity.AccessClient{WorkspaceID: "ws", ClientID: "cli", Name: "Client", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	for _, actor := range []string{"pub", "rev"} {
		if err := ids.CreateAdmin(ctx, identity.AdminUser{ID: actor, Login: actor, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	return &testEnv{
		db:     db,
		rdb:    rdb,
		keys:   keys,
		ids:    ids,
		cat:    cat,
		gov:    governance.Store{Pool: db},
		bill:   bill,
		engine: engine,
		hub:    hub,
		direct: direct,
		svc:    svc,
		pubKey: pub,
	}
}

func (e *testEnv) createProjectAndGrant(t *testing.T, projID, slug string) {
	t.Helper()
	ctx := t.Context()
	if err := e.cat.CreateProject(ctx, catalog.Project{
		Scope: catalog.Scope{WorkspaceID: "ws", ProjectID: projID}, Slug: slug, Name: projID, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.ids.ReplaceGrants(ctx, identity.ClientRef{WorkspaceID: "ws", ClientID: "cli"}, []string{projID}); err != nil {
		t.Fatal(err)
	}
}

func (e *testEnv) createSubproject(t *testing.T, parentID, childID, extID, slug string) {
	t.Helper()
	ctx := t.Context()
	if err := e.cat.CreateSubproject(ctx, catalog.Scope{WorkspaceID: "ws", ProjectID: parentID}, childID, extID, slug, childID); err != nil {
		t.Fatal(err)
	}
	if err := e.cat.SetProjectEnabled(ctx, catalog.Scope{WorkspaceID: "ws", ProjectID: childID}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(ctx, `INSERT INTO identity_project_grants (workspace_id, client_id, project_id) VALUES ('ws', 'cli', $1) ON CONFLICT DO NOTHING`, childID); err != nil {
		t.Fatal(err)
	}
}

func (e *testEnv) createUpstreamAndPublish(t *testing.T, projID, agentID, alias, mode, role, endpoint string, capacity int, card json.RawMessage, publish bool) string {
	t.Helper()
	ctx := t.Context()
	if len(card) == 0 {
		card = json.RawMessage(`{"name":"` + alias + `","version":"1"}`)
	}
	err := e.cat.CreateUpstreamAgent(ctx, catalog.UpstreamAgent{
		Agent:          catalog.Agent{Scope: catalog.Scope{WorkspaceID: "ws", ProjectID: projID}, AgentID: agentID, Name: alias},
		Alias:          alias,
		ConnectionMode: mode,
		Role:           role,
		Endpoint:       endpoint,
		Capacity:       max(capacity, 1),
		AgentCard:      card,
	})
	if err != nil {
		t.Fatal(err)
	}
	if publish {
		target := governance.Target{WorkspaceID: "ws", ProjectID: projID, Alias: alias, Revision: 1}
		if err := e.gov.Submit(ctx, target, "rev-"+projID+"-"+alias, "pub"); err != nil {
			t.Fatal(err)
		}
		if err := e.gov.Review(ctx, target, governance.Decision{ID: "rev-" + projID + "-" + alias, Actor: "rev", Approve: true}); err != nil {
			t.Fatal(err)
		}
	}
	_, tok, err := e.engine.IssueAgentCredential(ctx, scheduler.AgentKey{WorkspaceID: "ws", ProjectID: projID, AgentID: agentID}, "cred-"+agentID, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func connectTestWS(t *testing.T, srvURL, token, name, role, model string, maxSlots, avail int, skills []string) (*websocket.Conn, func(outbound.Frame), func() outbound.Frame) {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(srvURL, "http")
	conn, _, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + token}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	send := func(f outbound.Frame) {
		b, _ := json.Marshal(f)
		if err := conn.Write(t.Context(), websocket.MessageText, b); err != nil {
			t.Fatal(err)
		}
	}
	read := func() outbound.Frame {
		_, data, err := conn.Read(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var f outbound.Frame
		if err := json.Unmarshal(data, &f); err != nil {
			t.Fatal(err)
		}
		return f
	}
	card, _ := json.Marshal(map[string]any{
		"name": name, "version": "1.0.0",
		"capabilities": map[string]any{
			"extensions": []map[string]any{{
				"uri": outbound.AgentRuntimeExtURI,
				"params": map[string]any{
					"role": role, "modelProfile": model, "skills": skills,
					"maxSlots": maxSlots, "availableSlots": avail,
					"crew": []map[string]any{{"name": "helper", "skills": skills, "modelProfile": model, "maxSlots": 1, "availableSlots": 1}},
				},
			}},
		},
	})
	send(outbound.Frame{FrameType: outbound.FrameRegister, CorrelationID: "reg-" + name, Payload: card})
	if ack := read(); ack.FrameType != outbound.FrameAck {
		t.Fatalf("expected ack for %s, got %+v", name, ack)
	}
	return conn, send, read
}

func readNextWSRequest(ctx context.Context, read func() outbound.Frame) (outbound.A2ARequestPayload, bool) {
	for ctx.Err() == nil {
		f := read()
		if f.FrameType != outbound.FrameA2ARequest {
			continue
		}
		var rp outbound.A2ARequestPayload
		if json.Unmarshal(f.Payload, &rp) == nil {
			return rp, true
		}
	}
	return outbound.A2ARequestPayload{}, false
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// Cancellation holds outlive sessions, including across repeated test runs.
func dispatchTestKeys() redis.Keys {
	return redis.Keys{Prefix: "dispatch-test-" + rand.Text()}
}

func cleanupCancelHold(t *testing.T, rdb r.UniversalClient, keys redis.Keys, project, agent string) {
	t.Helper()
	t.Cleanup(func() {
		if err := rdb.Del(context.Background(), keys.Of("outbound:holds:ws:"+project+":"+agent)).Err(); err != nil {
			t.Error(err)
		}
	})
}

func openTestRedis(t *testing.T) r.UniversalClient {
	t.Helper()
	if addr := os.Getenv("GATEWAY_TEST_REDIS_ADDR"); addr != "" {
		c := redis.New(r.UniversalOptions{Addrs: []string{addr}})
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &memRedis{kv: map[string]memEntry{}, lists: map[string][]string{}, subs: map[string][]chan string{}, scripts: map[string]string{}}
	go srv.serve(ln)
	t.Cleanup(func() { _ = ln.Close() })
	c := redis.New(r.UniversalOptions{Addrs: []string{ln.Addr().String()}})
	t.Cleanup(func() { _ = c.Close() })
	return c
}

type memEntry struct {
	val       string
	expiresAt time.Time
}

type memRedis struct {
	mu      sync.Mutex
	kv      map[string]memEntry
	lists   map[string][]string
	subs    map[string][]chan string
	scripts map[string]string
}

func (m *memRedis) serve(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go m.handle(conn)
	}
}

func (m *memRedis) handle(conn net.Conn) {
	defer conn.Close()
	rd := bufio.NewReader(conn)
	var subCh chan string
	var subNames []string
	defer func() {
		if subCh != nil {
			m.removeSub(subNames, subCh)
		}
	}()
	for {
		args, err := readRESP(rd)
		if err != nil || len(args) == 0 {
			return
		}
		cmd := strings.ToUpper(args[0])
		switch cmd {
		case "PING":
			_, _ = conn.Write([]byte("+PONG\r\n"))
		case "HELLO":
			_, _ = conn.Write([]byte("*2\r\n$5\r\nproto\r\n:2\r\n"))
		case "CLIENT", "SELECT", "QUIT":
			_, _ = conn.Write([]byte("+OK\r\n"))
			if cmd == "QUIT" {
				return
			}
		case "SUBSCRIBE":
			if subCh == nil {
				subCh = make(chan string, 64)
				go func() {
					for msg := range subCh {
						_, _ = conn.Write([]byte(msg))
					}
				}()
			}
			m.mu.Lock()
			for i, ch := range args[1:] {
				m.subs[ch] = append(m.subs[ch], subCh)
				subNames = append(subNames, ch)
				subCh <- fmt.Sprintf("*3\r\n$9\r\nsubscribe\r\n$%d\r\n%s\r\n:%d\r\n", len(ch), ch, i+1)
			}
			m.mu.Unlock()
		case "PUBLISH":
			frame := fmt.Sprintf("*3\r\n$7\r\nmessage\r\n$%d\r\n%s\r\n$%d\r\n%s\r\n", len(args[1]), args[1], len(args[2]), args[2])
			m.mu.Lock()
			targets := append([]chan string(nil), m.subs[args[1]]...)
			for _, target := range targets {
				select {
				case target <- frame:
				default:
				}
			}
			m.mu.Unlock()
			_, _ = fmt.Fprintf(conn, ":%d\r\n", len(targets))
		case "PTTL":
			m.mu.Lock()
			ttl := int64(-2)
			if e, ok := m.getAlive(args[1]); ok {
				ttl = -1
				if !e.expiresAt.IsZero() {
					ttl = max(0, time.Until(e.expiresAt).Milliseconds())
				}
			}
			m.mu.Unlock()
			_, _ = fmt.Fprintf(conn, ":%d\r\n", ttl)
		case "GET":
			m.mu.Lock()
			e, ok := m.getAlive(args[1])
			m.mu.Unlock()
			if !ok {
				_, _ = conn.Write([]byte("$-1\r\n"))
			} else {
				_, _ = fmt.Fprintf(conn, "$%d\r\n%s\r\n", len(e.val), e.val)
			}
		case "SET":
			var exp time.Time
			for i := 3; i+1 < len(args); i += 2 {
				if strings.ToUpper(args[i]) == "EX" {
					sec, _ := strconv.Atoi(args[i+1])
					exp = time.Now().Add(time.Duration(sec) * time.Second)
				} else if strings.ToUpper(args[i]) == "PX" {
					ms, _ := strconv.Atoi(args[i+1])
					exp = time.Now().Add(time.Duration(ms) * time.Millisecond)
				}
			}
			m.mu.Lock()
			m.kv[args[1]] = memEntry{val: args[2], expiresAt: exp}
			m.mu.Unlock()
			_, _ = conn.Write([]byte("+OK\r\n"))
		case "DEL":
			m.mu.Lock()
			n := 0
			for _, k := range args[1:] {
				if _, ok := m.kv[k]; ok {
					delete(m.kv, k)
					n++
				}
				if _, ok := m.lists[k]; ok {
					delete(m.lists, k)
					n++
				}
			}
			m.mu.Unlock()
			_, _ = fmt.Fprintf(conn, ":%d\r\n", n)
		case "EXPIRE":
			sec, _ := strconv.Atoi(args[2])
			m.mu.Lock()
			res := 0
			if e, ok := m.getAlive(args[1]); ok {
				e.expiresAt = time.Now().Add(time.Duration(sec) * time.Second)
				m.kv[args[1]] = e
				res = 1
			} else if _, ok := m.lists[args[1]]; ok {
				res = 1
			}
			m.mu.Unlock()
			_, _ = fmt.Fprintf(conn, ":%d\r\n", res)
		case "RPUSH":
			m.mu.Lock()
			m.lists[args[1]] = append(m.lists[args[1]], args[2:]...)
			n := len(m.lists[args[1]])
			m.mu.Unlock()
			_, _ = fmt.Fprintf(conn, ":%d\r\n", n)
		case "LPOP":
			m.mu.Lock()
			list := m.lists[args[1]]
			if len(list) == 0 {
				m.mu.Unlock()
				_, _ = conn.Write([]byte("$-1\r\n"))
			} else {
				val := list[0]
				m.lists[args[1]] = list[1:]
				m.mu.Unlock()
				_, _ = fmt.Fprintf(conn, "$%d\r\n%s\r\n", len(val), val)
			}
		case "LRANGE":
			m.mu.Lock()
			list := append([]string(nil), m.lists[args[1]]...)
			m.mu.Unlock()
			start, _ := strconv.Atoi(args[2])
			stop, _ := strconv.Atoi(args[3])
			if stop < 0 {
				stop = len(list) + stop
			}
			if start < 0 || start >= len(list) || stop < start {
				_, _ = conn.Write([]byte("*0\r\n"))
				continue
			}
			if stop >= len(list) {
				stop = len(list) - 1
			}
			sub := list[start : stop+1]
			_, _ = fmt.Fprintf(conn, "*%d\r\n", len(sub))
			for _, v := range sub {
				_, _ = fmt.Fprintf(conn, "$%d\r\n%s\r\n", len(v), v)
			}
		case "SCRIPT":
			if len(args) >= 3 && strings.ToUpper(args[1]) == "LOAD" {
				sum := sha1.Sum([]byte(args[2]))
				sha := hex.EncodeToString(sum[:])
				m.mu.Lock()
				m.scripts[sha] = args[2]
				m.mu.Unlock()
				_, _ = fmt.Fprintf(conn, "$%d\r\n%s\r\n", len(sha), sha)
			} else {
				_, _ = conn.Write([]byte("+OK\r\n"))
			}
		case "EVAL", "EVALSHA":
			m.execEval(conn, cmd, args[1:])
		default:
			_, _ = conn.Write([]byte("-ERR unsupported " + cmd + "\r\n"))
		}
	}
}

func (m *memRedis) getAlive(key string) (memEntry, bool) {
	e, ok := m.kv[key]
	if !ok {
		return memEntry{}, false
	}
	if !e.expiresAt.IsZero() && time.Now().After(e.expiresAt) {
		delete(m.kv, key)
		return memEntry{}, false
	}
	return e, true
}

func (m *memRedis) execEval(conn net.Conn, cmd string, args []string) {
	src := args[0]
	if cmd == "EVALSHA" {
		m.mu.Lock()
		found, ok := m.scripts[src]
		m.mu.Unlock()
		if !ok {
			_, _ = conn.Write([]byte("-NOSCRIPT No matching script\r\n"))
			return
		}
		src = found
	}
	nKeys, _ := strconv.Atoi(args[1])
	keys := args[2 : 2+nKeys]
	argv := args[2+nKeys:]
	m.mu.Lock()
	defer m.mu.Unlock()
	scripts := testredis.ExecutionScripts{
		Get: func(k string) string { e, _ := m.getAlive(k); return e.val },
		Put: func(k, v string, expiry time.Time) {
			e := m.kv[k]
			e.val = v
			if !expiry.IsZero() {
				e.expiresAt = expiry
			}
			m.kv[k] = e
		},
		Delete: func(k string) { delete(m.kv, k) }, Lists: m.lists,
	}
	if reply := scripts.Eval(src, keys, argv); reply != "" {
		_, _ = conn.Write([]byte(reply))
		return
	}
	switch {
	case strings.Contains(src, "availableSlots") && strings.Contains(src, "- 1"):
		sess, ok1 := m.getAlive(keys[0])
		rtEntry, ok2 := m.getAlive(keys[1])
		if !ok1 || !ok2 {
			_, _ = conn.Write([]byte("$-1\r\n"))
			return
		}
		var rt outbound.RuntimeState
		if json.Unmarshal([]byte(rtEntry.val), &rt) != nil || rt.AvailableSlots <= 0 {
			_, _ = conn.Write([]byte("$-1\r\n"))
			return
		}
		rt.AvailableSlots--
		b, _ := json.Marshal(rt)
		rtEntry.val = string(b)
		m.kv[keys[1]] = rtEntry
		_, _ = fmt.Fprintf(conn, "$%d\r\n%s\r\n", len(sess.val), sess.val)
	case strings.Contains(src, "availableSlots") && strings.Contains(src, "+ 1"):
		if len(keys) == 5 {
			stored, ok := m.getAlive(keys[2])
			if !ok || stored.val != argv[1] {
				_, _ = conn.Write([]byte(":0\r\n"))
				return
			}
			delete(m.kv, keys[2])
			delete(m.lists, keys[3])
			scripts.Remove(keys[4], argv[2])
		}
		if current, ok := m.getAlive(keys[1]); !ok || current.val != argv[0] {
			_, _ = conn.Write([]byte(":0\r\n"))
			return
		}

		rtEntry, ok := m.getAlive(keys[0])
		if !ok {
			_, _ = conn.Write([]byte(":0\r\n"))
			return
		}
		var rt outbound.RuntimeState
		_ = json.Unmarshal([]byte(rtEntry.val), &rt)
		if rt.AvailableSlots < rt.MaxSlots {
			rt.AvailableSlots++
			b, _ := json.Marshal(rt)
			rtEntry.val = string(b)
			m.kv[keys[0]] = rtEntry
		}
		_, _ = fmt.Fprintf(conn, ":%d\r\n", rt.AvailableSlots)
	case strings.Contains(src, "redis.call('DEL'"):
		sess, ok := m.getAlive(keys[0])
		if ok && sess.val == argv[0] {
			delete(m.kv, keys[0])
			delete(m.kv, keys[1])
			_, _ = conn.Write([]byte(":2\r\n"))
			return
		}
		_, _ = conn.Write([]byte(":0\r\n"))
	}
}

func (m *memRedis) removeSub(names []string, ch chan string) {
	m.mu.Lock()
	for _, n := range names {
		list := m.subs[n]
		for i, c := range list {
			if c == ch {
				m.subs[n] = append(list[:i], list[i+1:]...)
				break
			}
		}
	}
	close(ch)
	m.mu.Unlock()
}

func readRESP(rd *bufio.Reader) ([]string, error) {
	line, err := rd.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	if !strings.HasPrefix(line, "*") {
		return nil, errors.New("expected array")
	}
	n, err := strconv.Atoi(line[1:])
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, n)
	for range n {
		hdr, err := rd.ReadString('\n')
		if err != nil || !strings.HasPrefix(hdr, "$") {
			return nil, errors.New("expected bulk")
		}
		sz, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSuffix(hdr[1:], "\n"), "\r"))
		if err != nil {
			return nil, err
		}
		buf := make([]byte, sz+2)
		if _, err := io.ReadFull(rd, buf); err != nil {
			return nil, err
		}
		out = append(out, string(buf[:sz]))
	}
	return out, nil
}
