package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	r "github.com/redis/go-redis/v9"
	"github.com/whippet/corgi/internal/artifact"
	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/mount"
	"github.com/whippet/corgi/internal/platform/crypto"
	"github.com/whippet/corgi/internal/platform/redis"
	"github.com/whippet/corgi/internal/scheduler"
	"github.com/whippet/corgi/internal/scheduler/outbound"
)

type bridgeTestEnv struct {
	hub  *outbound.Hub
	eng  *bridgeFakeEngine
	bill *bridgeFakeBilling
	srv  *httptest.Server
	mux  *http.ServeMux
}

func setupBridgeTestEnv(t *testing.T, rejectWS bool) *bridgeTestEnv {
	t.Helper()
	rdb, redisSrv := openMemRedis(t)
	eng := newBridgeFakeEngine()
	bill := &bridgeFakeBilling{}
	objs, err := artifact.OpenLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = objs.Close() })

	hub, err := outbound.NewHub(outbound.HubConfig{
		InstanceID:        "gw-test",
		Redis:             rdb,
		Engine:            eng,
		Billing:           bill,
		Objects:           objs,
		Tasks:             eng,
		SessionTTL:        30 * time.Second,
		HeartbeatInterval: 200 * time.Millisecond,
		AckTimeout:        2 * time.Second,
		PollTimeout:       2 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- hub.Run(runCtx) }()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	redisSrv.awaitSubscriber(t)

	mux := http.NewServeMux()
	if rejectWS {
		mux.HandleFunc("/v1/upstream/outbound/connect", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "upgrade required", http.StatusUpgradeRequired)
		})
	} else {
		mux.HandleFunc("/v1/upstream/outbound/connect", hub.HandleWS)
	}
	mux.HandleFunc("/v1/upstream/outbound/poll", hub.HandlePoll)
	mux.HandleFunc("/v1/upstream/outbound/send", hub.HandleSend)

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &bridgeTestEnv{hub: hub, eng: eng, bill: bill, srv: srv, mux: mux}
}

func startTestMCPBridge(t *testing.T, gwURL, token, role string, maxSlots int, logBuf *bytes.Buffer) (*Transport, *mcp.ClientSession) {
	t.Helper()
	opts := bridgeOptions{
		GatewayURL:   gwURL,
		Role:         role,
		Skills:       "go,sql",
		ModelProfile: "fast",
		MaxSlots:     maxSlots,
		Name:         "test-bridge-" + role,
	}
	card, meta, err := buildAgentCard(opts, "mcp")
	if err != nil {
		t.Fatal(err)
	}
	var logger *slog.Logger
	if logBuf != nil {
		logger = slog.New(slog.NewJSONHandler(logBuf, nil))
	}
	tr, err := NewTransport(TransportConfig{
		GatewayURL:        gwURL,
		Token:             token,
		AgentCard:         card,
		RuntimeMeta:       meta,
		HeartbeatInterval: 80 * time.Millisecond,
		Logger:            logger,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv, _ := NewMCPServer(tr)
	sT, cT := mcp.NewInMemoryTransports()

	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)

	go func() { _ = srv.Run(ctx, sT) }()
	go func() { _ = tr.Run(ctx) }()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	cs, err := client.Connect(ctx, cT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	select {
	case <-tr.Ready():
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for bridge registration")
	}
	return tr, cs
}

type bridgeFakeEngine struct {
	mu          sync.Mutex
	tokens      map[string]scheduler.AgentKey
	tasks       map[string]scheduler.Task
	inputs      map[string]json.RawMessage
	attempts    map[string]scheduler.Attempt
	receipts    map[string]scheduler.Receipt
	pausedParts map[string]json.RawMessage
	signKey     ed25519.PrivateKey
	mounts      []mount.Resource
	loaded      []mount.Loaded
}

func (f *bridgeFakeEngine) ConfirmLoaded(_ context.Context, _ scheduler.Execution, loaded []mount.Loaded) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.loaded = append(f.loaded, loaded...)
	return nil
}

func newBridgeFakeEngine() *bridgeFakeEngine {
	_, priv, _ := ed25519.GenerateKey(nil)
	return &bridgeFakeEngine{
		tokens:      map[string]scheduler.AgentKey{},
		tasks:       map[string]scheduler.Task{},
		inputs:      map[string]json.RawMessage{},
		attempts:    map[string]scheduler.Attempt{},
		receipts:    map[string]scheduler.Receipt{},
		pausedParts: map[string]json.RawMessage{},
		signKey:     priv,
	}
}

func (f *bridgeFakeEngine) addTask(ws, proj, taskID, alias string, input json.RawMessage) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tasks[taskID] = scheduler.Task{
		TaskKey:              scheduler.TaskKey{WorkspaceID: ws, ProjectID: proj, TaskID: taskID},
		PublicationProjectID: proj,
		ContextID:            "ctx-" + taskID,
		Alias:                alias,
		Revision:             1,
		Version:              1,
		Status:               scheduler.Submitted,
	}
	f.inputs[taskID] = input
}

func (f *bridgeFakeEngine) resumeTask(taskID string, input json.RawMessage) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := f.tasks[taskID]
	t.Status = scheduler.Submitted
	t.Version++
	f.tasks[taskID] = t
	f.inputs[taskID] = input
}

func (f *bridgeFakeEngine) AuthenticateAgent(_ context.Context, token string) (scheduler.AgentKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ak, ok := f.tokens[token]
	if !ok {
		return scheduler.AgentKey{}, identity.ErrDenied
	}
	return ak, nil
}

func (f *bridgeFakeEngine) StartAttempt(_ context.Context, k scheduler.TaskKey, pubProj, agentID string, lease time.Duration) (scheduler.Attempt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.tasks[k.TaskID]
	if !ok || t.Status != scheduler.Submitted {
		return scheduler.Attempt{}, scheduler.ErrConflict
	}
	t.Status = scheduler.Working
	t.Version++
	f.tasks[k.TaskID] = t
	att := scheduler.Attempt{
		Task:           t,
		AttemptID:      rand.Text(),
		AgentID:        agentID,
		LeaseExpiresAt: time.Now().Add(lease),
		Input:          f.inputs[k.TaskID],
		Mounts:         f.mounts,
	}
	att.PublicationProjectID = pubProj
	f.attempts[att.AttemptID] = att
	return att, nil
}

func (f *bridgeFakeEngine) PauseForInput(ctx context.Context, agent scheduler.AgentKey, attemptID string, version int64, parts json.RawMessage) (scheduler.Task, error) {
	t, _, err := f.FinishAttempt(ctx, agent, attemptID, version, scheduler.InputRequired, parts)
	if err == nil {
		f.mu.Lock()
		f.pausedParts[attemptID] = parts
		f.mu.Unlock()
	}
	return t, err
}

func (f *bridgeFakeEngine) CompleteAttempt(ctx context.Context, agent scheduler.AgentKey, done scheduler.Completion) (scheduler.Task, *scheduler.Receipt, error) {
	t, receipt, err := f.FinishAttempt(ctx, agent, done.AttemptID, done.Version, scheduler.Completed, done.Output)
	if err == nil && done.Record != nil {
		done.Record(ctx, nil)
	}
	return t, receipt, err
}

func (f *bridgeFakeEngine) FinishAttempt(_ context.Context, agent scheduler.AgentKey, id string, version int64, to scheduler.Status, output json.RawMessage) (scheduler.Task, *scheduler.Receipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	att, ok := f.attempts[id]
	if !ok || att.AgentID != agent.AgentID {
		return scheduler.Task{}, nil, scheduler.ErrConflict
	}
	t := f.tasks[att.TaskID]
	if t.Status != scheduler.Working || t.Version != version {
		return scheduler.Task{}, nil, scheduler.ErrConflict
	}
	t.Status = to
	t.Version++
	f.tasks[att.TaskID] = t
	delete(f.attempts, id)
	if to != scheduler.Completed {
		return t, nil, nil
	}
	canon, err := scheduler.CanonicalOutput(output)
	if err != nil {
		return scheduler.Task{}, nil, err
	}
	sum := sha256.Sum256(canon)
	claims := scheduler.ReceiptClaims{
		ReceiptID: rand.Text(), TaskID: t.TaskID, AttemptID: id,
		AgentID: agent.AgentID, OutputSHA256: hex.EncodeToString(sum[:]),
		IssuedAt: time.Now().UTC().Truncate(time.Microsecond),
	}
	b, _ := json.Marshal(claims)
	jws, _ := crypto.SignJWS(f.signKey, "k1", b)
	rec := scheduler.Receipt{ReceiptClaims: claims, JWS: jws}
	f.receipts[t.TaskID] = rec
	return t, &rec, nil
}

func (f *bridgeFakeEngine) ResetAttemptToSubmitted(_ context.Context, att scheduler.Attempt) error {
	return nil
}
func (f *bridgeFakeEngine) ResolveOutboundCandidates(_ context.Context, _ scheduler.TaskKey) ([]outbound.OutboundCandidate, error) {
	return nil, nil
}
func (f *bridgeFakeEngine) FindPendingTaskForAgent(_ context.Context, _ scheduler.AgentKey) (scheduler.TaskKey, bool, error) {
	return scheduler.TaskKey{}, false, nil
}
func (f *bridgeFakeEngine) RecordFileArtifact(_ context.Context, _ scheduler.TaskKey, _, _, _, _ string) error {
	return nil
}

type bridgeFakeBilling struct {
	mu      sync.Mutex
	records []billing.UsageReport
}

func (b *bridgeFakeBilling) RecordUsage(_ context.Context, _ pgx.Tx, _ billing.Task, _, _ string, r billing.UsageReport) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.records = append(b.records, r)
}

func openMemRedis(t *testing.T) (r.UniversalClient, *memRedisSrv) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &memRedisSrv{kv: map[string]memEntry{}, lists: map[string][]string{}, subs: map[string][]chan string{}, scripts: map[string]string{}}
	go srv.serve(ln)
	t.Cleanup(func() { _ = ln.Close() })
	c := redis.New(r.UniversalOptions{Addrs: []string{ln.Addr().String()}})
	t.Cleanup(func() { _ = c.Close() })
	return c, srv
}

type memEntry struct {
	val string
	exp time.Time
}

type memRedisSrv struct {
	mu      sync.Mutex
	kv      map[string]memEntry
	lists   map[string][]string
	subs    map[string][]chan string
	scripts map[string]string
}

func (m *memRedisSrv) serve(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go m.handle(conn)
	}
}

func (m *memRedisSrv) handle(conn net.Conn) {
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
		args, err := readRESPArgs(rd)
		if err != nil || len(args) == 0 {
			return
		}
		if m.dispatchRESP(conn, args, &subCh, &subNames) {
			return
		}
	}
}

func (m *memRedisSrv) dispatchRESP(conn net.Conn, args []string, subCh *chan string, subNames *[]string) bool {
	switch strings.ToUpper(args[0]) {
	case "PING":
		_, _ = conn.Write([]byte("+PONG\r\n"))
	case "HELLO":
		_, _ = conn.Write([]byte("*2\r\n$5\r\nproto\r\n:2\r\n"))
	case "CLIENT", "SELECT":
		_, _ = conn.Write([]byte("+OK\r\n"))
	case "QUIT":
		_, _ = conn.Write([]byte("+OK\r\n"))
		return true
	case "SUBSCRIBE":
		m.execSub(conn, args[1:], subCh, subNames)
	case "PUBLISH":
		m.execPub(conn, args[1], args[2])
	case "PTTL":
		m.mu.Lock()
		ttl := int64(-2)
		if e, ok := m.getAlive(args[1]); ok {
			ttl = -1
			if !e.exp.IsZero() {
				ttl = max(0, time.Until(e.exp).Milliseconds())
			}
		}
		m.mu.Unlock()
		_, _ = fmt.Fprintf(conn, ":%d\r\n", ttl)
	case "GET":
		m.execGet(conn, args[1])
	case "SET":
		m.execSet(conn, args[1:])
	case "DEL":
		m.execDel(conn, args[1:])
	case "EXPIRE":
		m.execExpire(conn, args[1], args[2])
	case "RPUSH":
		m.execRPush(conn, args[1], args[2:])
	case "LPOP":
		m.execLPop(conn, args[1])
	case "LRANGE":
		m.execLRange(conn, args[1], args[2], args[3])
	case "SCRIPT":
		m.execScript(conn, args[1:])
	case "EVAL", "EVALSHA":
		m.execEval(conn, strings.ToUpper(args[0]), args[1:])
	default:
		_, _ = conn.Write([]byte("-ERR unsupported\r\n"))
	}
	return false
}
