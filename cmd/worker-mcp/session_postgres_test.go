package main

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/lib/pq"

	gateway "github.com/whippet/corgi"
	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/internal/testdb"
)

// A real worker-mcp process against a real Gateway and PostgreSQL.
type liveGateway struct {
	t          *testing.T
	url        string
	binary     string
	results    string
	db         *sql.DB
	admin      string
	projectID  string
	keyID      string
	lineage    string
	consumerID string
	clientID   string
	pins       map[string]liveBinding

	mu     sync.Mutex
	seen   map[string]int // "METHOD last-path-segment"
	refuse map[string]int // last path segment -> status
}

const (
	liveWorkspace = "qa"

	liveProvider = "fixture-manager"
	liveClaude   = "m-claude"
	liveCodex    = "m-codex"
)

func newLiveGateway(t *testing.T) *liveGateway {
	t.Helper()
	return newLiveGatewayWithProviderSession(t, true)
}

func newLiveGatewayWithProviderSession(t *testing.T, seedProviderSession bool) *liveGateway {
	t.Helper()
	dsn := testdb.New(t)
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	g := &liveGateway{t: t, db: db, admin: "fixture-admin", seen: map[string]int{}, refuse: map[string]int{}}
	config := gateway.Config{
		DatabaseURL: dsn, BootstrapToken: g.admin, EncryptionKey: bytes.Repeat([]byte{7}, 32),
		HeartbeatInterval: time.Second, LeaseTTL: 3 * time.Second,
	}
	// Deployment approvals require the generated project ID before Gateway starts.
	g.seedProject(config)
	var hosts []gateway.AgentResourcePolicyHostApproval
	for _, node := range []string{"mgr", "mgr-kill", "mgr-cancel", "mgr-restart", "ws-node", "poll-node", "twin-node"} {
		hosts = append(hosts, gateway.AgentResourcePolicyHostApproval{
			NodeID: node, WorkspaceID: liveWorkspace, ProjectID: g.projectID, ModelRoute: "external",
			RuntimeCapabilities: []string{agentresources.LayeredLoad},
		})
	}
	app, err := gateway.OpenWithAdmin(context.Background(), config, gateway.AdminConfig{AgentResourcePolicyHostApprovals: hosts})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	handler := app.Handler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		last := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		if r.Method == http.MethodDelete {
			last = "session"
		}
		g.mu.Lock()
		g.seen[r.Method+" "+last]++
		status := g.refuse[last]
		g.mu.Unlock()
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	g.url = server.URL
	results := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]string{"result_ref": "results/live"})
	}))
	t.Cleanup(results.Close)
	g.results = results.URL

	g.binary = filepath.Join(t.TempDir(), "worker-mcp")
	if out, err := exec.Command("go", "build", "-o", g.binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build worker-mcp: %s", out)
	}

	provider := "/v1/admin/providers/" + liveProvider
	g.api(200, "PUT", provider, g.admin, map[string]any{
		"kind": "mcp_manager", "name": liveProvider, "connection_mode": "outbound", "enabled": true, "expected_version": 0,
	})
	if seedProviderSession {
		credential := g.api(201, "POST", provider+"/credentials", g.admin, map[string]any{})["token"].(string)
		g.api(200, "POST", "/v1/model-providers/"+liveProvider+"/sessions", credential, map[string]any{
			"protocol_version": 1, "client_name": "test", "client_version": "1",
			"manager_id": liveProvider, "revision": 1, "models": []string{liveClaude, liveCodex}, "max_workers": 5, "busy_workers": 0,
		})
	}
	g.api(200, "PUT", "/v1/admin/workspaces/"+liveWorkspace+"/provider-grants/"+liveProvider, g.admin, map[string]bool{"enabled": true})
	return g
}

func (g *liveGateway) seedProject(config gateway.Config) {
	g.t.Helper()
	app, err := gateway.OpenWithAdmin(g.t.Context(), config, gateway.AdminConfig{Identity: func(*http.Request) (gateway.AdminIdentity, error) {
		return gateway.AdminIdentity{Actor: gateway.Actor{Kind: "human", ID: "operator"}, Assignments: []gateway.RoleAssignment{{ID: "operator", Role: "superadmin"}}}, nil
	}})
	if err != nil {
		g.t.Fatal(err)
	}
	defer app.Close()
	create := func(path string, body map[string]any) map[string]any {
		g.t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			g.t.Fatal(err)
		}
		req := httptest.NewRequestWithContext(g.t.Context(), http.MethodPost, path, bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, req)
		var result map[string]any
		if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &result) != nil {
			g.t.Fatalf("POST %s: unexpected response (HTTP %d)", path, w.Code)
		}
		return result
	}
	policy := map[string]any{"capabilities": []string{"notes.summarize"},
		"resource_pools": []string{"local"}, "model_ids": []string{liveClaude, liveCodex}, "max_concurrency": 10, "model_request_budget": 20}
	create("/v1/admin/workspaces", map[string]any{"id": liveWorkspace, "name": liveWorkspace})
	w := "/v1/admin/workspaces/" + liveWorkspace
	project := create(w+"/projects", map[string]any{"slug": "notes", "name": "notes", "limits": policy, "policy": policy})
	g.projectID = project["id"].(string)
	key := create(w+"/api-keys", map[string]any{
		"name": "fixture", "environment": "non_prod", "owner": "fixture-owner", "owningTeam": "fixture-team", "revision": project["revision"],
		"grants": []map[string]any{{"projectId": g.projectID, "enabled": true, "actions": []string{"invoke", "read"},
			"targets": []string{"summary", "summary-" + liveClaude, "summary-" + liveCodex, "codex-only", "codex-summary", "summary-codex"}}},
	})["key"].(map[string]any)
	if key["maskedKey"] == "" || key["maskedKey"] == nil || key["expiresAt"] == nil || key["revision"] == nil {
		g.t.Fatal("missing key metadata")
	}
	g.keyID, g.lineage = key["id"].(string), key["lineageId"].(string)
	g.pins = make(map[string]liveBinding)
	err = g.db.QueryRow(`WITH consumer AS (
		SELECT id, access_client_id FROM gateway_consumers WHERE workspace_id=$1 AND project_id=$2 AND lineage_id=$3
	), principal AS (
		INSERT INTO gateway_principals SELECT $1,$2,id,'alice','service','service',id FROM consumer
	) SELECT id, access_client_id FROM consumer`, liveWorkspace, g.projectID, g.lineage).Scan(&g.consumerID, &g.clientID)
	if err != nil {
		g.t.Fatal(err)
	}
}

func (g *liveGateway) api(want int, method, path, token string, body any) map[string]any {
	g.t.Helper()
	data, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, g.url+path, bytes.NewReader(data))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		g.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != want {
		g.t.Fatalf("%s %s: status %d, error %v", method, path, resp.StatusCode, out["error"])
	}
	return out
}

func (g *liveGateway) count(key string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.seen[key]
}

func (g *liveGateway) submit(key string) string {
	g.t.Helper()
	return g.submitTo("summary", key, liveClaude)
}

type liveBinding struct {
	pin   testdb.BindingPin
	model string
}

// Publish one managed member per alias. Repeated submissions share the
// approved revision, while each queued task gets its own immutable run pin.
func (g *liveGateway) publish(snapshot gateway.CompanyAgentSnapshot) testdb.BindingPin {
	g.t.Helper()
	agent := snapshot.AgentID
	if binding, ok := g.pins[agent]; ok {
		if binding.model != snapshot.ModelID {
			g.t.Fatalf("agent %s already published for model %s", agent, binding.model)
		}
		return binding.pin
	}
	tx, err := g.db.Begin()
	if err != nil {
		g.t.Fatal(err)
	}
	defer tx.Rollback()
	exec := func(query string, args ...any) {
		g.t.Helper()
		if _, err := tx.Exec(query, args...); err != nil {
			g.t.Fatal(err)
		}
	}
	exec(`INSERT INTO gateway_company_agents (id, name, enabled, capability, provider_id, model_id, model_route,
		model_requests, tools, harness, skills, pricing_kind, price_amount_minor, price_currency)
		VALUES ($1,$1,true,'notes.summarize',$2,$3,'external',0,'{}','','{}','free',0,'')`, agent, liveProvider, snapshot.ModelID)
	exec(`INSERT INTO gateway_agent_grants (workspace_id,agent_id,enabled,revision,reason)
		VALUES ($1,$2,true,1,'fixture')`, liveWorkspace, agent)
	exec(`INSERT INTO gateway_project_agents (workspace_id,project_id,agent_id,provider_id,model_id,allow_project_customization,company_revision)
		VALUES ($1,$2,$3,$4,$5,false,1)`, liveWorkspace, g.projectID, agent, liveProvider, snapshot.ModelID)
	pub := "agent:" + agent
	scope := []any{liveWorkspace, g.projectID, pub}
	exec(`INSERT INTO gateway_contracts VALUES ($1,$2,$3)`, scope...)
	exec(`INSERT INTO gateway_contract_versions VALUES ($1,$2,$3,1,'{"type":"object"}','{"type":"object"}',
		'{"capability":"notes.summarize"}','{"cancel":true,"input_required":true,"streaming":false,"multi_turn":true}',
		'none','required',60,'{"mode":"metadata_only"}')`, scope...)
	exec(`INSERT INTO gateway_publications VALUES ($1,$2,$3,$4,$4,false,NULL)`, append(scope, agent)...)
	exec(`INSERT INTO gateway_publication_revisions(workspace_id,project_id,publication_id,revision,contract_id,contract_version,agent_id,strategy,member_count)
		VALUES ($1,$2,$3,1,$3,1,$4,'ordered',1)`, append(scope, agent)...)
	exec(`INSERT INTO gateway_publication_members VALUES ($1,$2,$3,1,$4,1,'managed',1,1,NULL)`, append(scope, agent)...)
	exec(`UPDATE gateway_publications SET enabled=true,current_revision=1 WHERE workspace_id=$1 AND project_id=$2 AND id=$3`, scope...)
	if err := tx.Commit(); err != nil {
		g.t.Fatal(err)
	}
	pin := testdb.ApproveBinding(g.t, g.db, testdb.BindingTarget{
		WorkspaceID: liveWorkspace, ProjectID: g.projectID, LineageID: g.lineage, Alias: agent,
		ManagedSnapshot: func(_ *sql.Tx, publication string, revision int64, member string) (any, error) {
			if publication != pub || revision != 1 || member != agent {
				return nil, errors.New("unexpected managed publication member")
			}
			return snapshot, nil
		},
	})
	if _, err := g.db.Exec(`INSERT INTO gateway_linear_definitions VALUES ($1,$2,$3,1,jsonb_build_object(
		'workspace_id',$1::text,'project_id',$2::text,'definition_id',$3::text,'revision',1,'published_version',1,
		'graph',jsonb_build_object('model_request_limit',0,'nodes',jsonb_build_array(
		'{"id":"start","kind":"start","output":"json"}'::jsonb,
		jsonb_build_object('id','work','kind','target','target',jsonb_build_object('type','agent','id',$4::text),
		'publication_revision',1,'input','json','output','result_ref','timeout_seconds',60),
		'{"id":"end","kind":"end","input":"result_ref"}'::jsonb),
		'edges','[{"from":"start","to":"work"},{"from":"work","to":"end"}]'::jsonb)), '{}')`, liveWorkspace, g.projectID, pin.ID, agent); err != nil {
		g.t.Fatal(err)
	}
	g.pins[agent] = liveBinding{pin: pin, model: snapshot.ModelID}
	return pin
}

func (g *liveGateway) submitTo(agent, key, model string) string {
	g.t.Helper()
	id := "task-" + key
	pinned := agentresources.Manifest{
		ManifestVersion: agentresources.PolicyVersion, ResolverVersion: agentresources.PolicyVersion,
		AgentRevision: 1, AssignmentRevision: 1, Entries: []agentresources.Entry{},
	}
	pinned.ManifestSHA256 = pinned.Hash()
	policy := agentresources.PolicySnapshot{
		PolicyFormatVersion: agentresources.PolicyVersion, WorkspaceID: liveWorkspace, ProjectID: g.projectID,
		AgentID: agent, Capability: "notes.summarize", Decisions: []agentresources.PolicyDecision{},
		Resolution: agentresources.PolicyResolution{
			ManifestVersion: agentresources.PolicyVersion, ResolverVersion: agentresources.PolicyVersion,
			AgentRevision: 1, AssignmentRevision: 1,
			InstructionLayers: []agentresources.InstructionLayer{
				{Layer: agentresources.PlatformRequired, Entries: []agentresources.PolicyEntry{}},
				{Layer: agentresources.StandardInstructions, Entries: []agentresources.PolicyEntry{}},
			},
			ToolAllowlist: []string{}, RequiredSteps: []agentresources.PolicyStep{},
			RequiredHostCapabilities: []string{agentresources.LayeredLoad}, ResultMode: agentresources.HostReference,
		},
	}
	var err error
	policy.PolicySnapshotDigest, err = policy.Hash()
	if err != nil {
		g.t.Fatal(err)
	}
	snapshot := gateway.CompanyAgentSnapshot{AgentID: agent, AgentRevision: 1, AssignmentRevision: 1, PolicyVersion: 1,
		Capability: "notes.summarize", ModelRoute: "external", ProviderID: liveProvider, ModelID: model,
		Tools: []string{}, Skills: []string{}, Pricing: gateway.AgentPricing{Kind: "free"}, Resources: &pinned, ResourcePolicy: &policy}
	pin := g.publish(snapshot)
	raw, err := json.Marshal(snapshot)
	if err != nil {
		g.t.Fatal(err)
	}
	// As in Gateway's scheduler fixtures, attach the linear run and pin
	// atomically so no node can claim work before its authorization exists.
	_, err = g.db.Exec(`WITH task AS (
		INSERT INTO gateway_tasks (id, workspace_id, project_id, user_id, capability, tools,
			model_id, model_requests, input, background, policy_version, status, idempotency_key,
			request_hash, created_at, updated_at, agent_id, agent_snapshot, key_id, key_lineage_id)
		VALUES ($1, $2, $3, 'alice', 'notes.summarize', '{}', '', 0, $4, '', 1, 'queued', $1,
			$5, now(), now(), $6, $7::jsonb, $10, $11)
		RETURNING id, workspace_id, project_id, user_id, request_hash, input, key_lineage_id
	), run AS (
		INSERT INTO gateway_linear_runs(id,workspace_id,project_id,definition_id,version,user_id,consumer_id,start_key,start_hash,input,state)
		SELECT 'run-'||id,workspace_id,project_id,$12,1,user_id,$13,id,request_hash,input,
		jsonb_build_object('run_id','run-'||id,'definition_id',$12::text,'version',1,'status','running','node_id','work','task_id',id) FROM task
	), pin AS (
		INSERT INTO gateway_run_binding_pins(workspace_id,project_id,access_client_id,consumer_id,principal_id,lineage_id,
		run_kind,run_id,node_id,binding_id,binding_revision,task_id)
		SELECT workspace_id,project_id,$14,$13,user_id,key_lineage_id,'linear','run-'||id,'work',$12,$15,id FROM task
	), binding AS (
		INSERT INTO gateway_task_model_bindings (task_id, provider_id, model_id)
		SELECT id, $8, $9 FROM task
	)
	SELECT pg_notify('corgi_session', json_build_object('k', 'node', 'i', n.node_id, 'r', 'work')::text)
	FROM task JOIN gateway_node_projects n USING (workspace_id, project_id)`,
		id, liveWorkspace, g.projectID, []byte(`{"note_id":"welcome"}`), []byte(id), agent, string(raw),
		liveProvider, model, g.keyID, g.lineage, pin.ID, g.consumerID, g.clientID, pin.Revision)
	if err != nil {
		g.t.Fatal(err)
	}
	return id
}

func (g *liveGateway) taskStatus(id string) string {
	g.t.Helper()
	var status string
	if err := g.db.QueryRow("SELECT status FROM gateway_tasks WHERE id=$1", id).Scan(&status); err != nil {
		g.t.Fatal(err)
	}
	return status
}

func (g *liveGateway) cancelTask(id string) {
	g.t.Helper()
	result, err := g.db.Exec(`WITH stopped AS (
		UPDATE gateway_tasks t SET status='cancelling', reason_code='cancelled', updated_at=now()
		FROM gateway_attempts a WHERE t.id=$1 AND t.attempt_id=a.id AND t.status='running'
		RETURNING a.node_id
	)
	SELECT pg_notify('corgi_session', json_build_object('k', 'node', 'i', node_id, 'r', 'lease')::text) FROM stopped`, id)
	if err != nil {
		g.t.Fatal(err)
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		g.t.Fatalf("expected one running attempt to cancel, affected %d (%v)", n, err)
	}
}

// node issues an external worker node and returns its process configuration.
func (g *liveGateway) node(id string) (token string, cfg map[string]any) {
	g.t.Helper()
	token, _ = g.api(201, "POST", "/v1/admin/nodes", g.admin, map[string]any{"id": id, "name": id, "kind": "worker",
		"mode": "self_managed", "model_route": "external", "capacity": 1, "pool_id": "local",
		"projects": []map[string]any{{"workspace_id": liveWorkspace, "project_id": g.projectID}}})["token"].(string)
	return token, map[string]any{"gateway_url": g.url, "node_id": id, "kind": "worker", "model_route": "external",
		"capacity": 1, "capabilities": []string{"notes.summarize"},
		"projects":     []map[string]any{{"workspace_id": liveWorkspace, "project_id": g.projectID, "result_url": g.results}},
		"worker_pools": []map[string]any{hostPool("default", liveClaude, "", 1, "", g.t.TempDir(), 0, 0)}}
}

type liveWorker struct {
	t        *testing.T
	in       io.WriteCloser
	out      *bufio.Scanner
	cmd      *exec.Cmd
	stateDir string
	id       int
}

func (g *liveGateway) start(token string, cfg map[string]any) *liveWorker {
	t := g.t
	t.Helper()
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	cfg["state_dir"] = stateDir
	data, _ := json.Marshal(cfg)
	path := filepath.Join(dir, "node.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(g.binary, "-config", path)
	cmd.Env = []string{"GATEWAY_NODE_TOKEN=" + token}
	cmd.Stderr = os.Stderr
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	w := &liveWorker{t: t, in: in, out: bufio.NewScanner(out), cmd: cmd, stateDir: stateDir}
	w.out.Buffer(make([]byte, 4096), 16<<20)
	t.Cleanup(w.stop)
	w.rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": struct{}{},
		"clientInfo": map[string]string{"name": "test", "version": "1"}})
	_, _ = io.WriteString(in, "{\"jsonrpc\":\"2.0\",\"method\":\"notifications/initialized\"}\n")
	return w
}

func (w *liveWorker) stop() {
	if w.cmd.ProcessState != nil {
		return
	}
	w.in.Close()
	kill := time.AfterFunc(5*time.Second, func() { _ = w.cmd.Process.Kill() })
	defer kill.Stop()
	if err := w.cmd.Wait(); err != nil {
		w.t.Error("worker-mcp did not exit cleanly")
	}
}

func (w *liveWorker) rpc(method string, params any) testReply {
	w.t.Helper()
	w.id++
	data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": w.id, "method": method, "params": params})
	if _, err := w.in.Write(append(data, '\n')); err != nil {
		w.t.Fatal(err)
	}
	var reply testReply
	if !w.out.Scan() || json.Unmarshal(w.out.Bytes(), &reply) != nil {
		w.t.Fatal("worker-mcp gave no reply")
	}
	return reply
}

func (w *liveWorker) call(name, arguments string) testReply {
	w.t.Helper()
	return w.rpc("tools/call", map[string]any{"name": name, "arguments": json.RawMessage(arguments)})
}

func (w *liveWorker) claim() (attempt string) {
	w.t.Helper()
	w.checkIn()
	claim := w.call(claimName, `{}`)
	claim.wantValue(w.t, "status", "assigned")
	assigned := liveAssignment(w.t, claim)
	w.rpc("tools/call", map[string]any{"name": resourcesLoadedName, "arguments": liveLoadEvent(w.t, assigned)}).
		wantValue(w.t, "status", "loaded")
	return assigned.AttemptID
}

func liveResourceOffer() agentresources.Capabilities {
	return agentresources.Capabilities{
		ManifestVersions: []int{agentresources.PolicyVersion}, ContentFormats: []string{agentresources.TextFormat},
		MaxResolvedTextBytes: agentresources.MaxResolveBytes, RuntimeCapabilities: []string{agentresources.LayeredLoad},
	}
}

func (w *liveWorker) checkIn() {
	w.t.Helper()
	w.rpc("tools/call", map[string]any{"name": checkInName, "arguments": map[string]any{
		"agent_resource_capabilities": liveResourceOffer(),
	}}).wantValue(w.t, "status", "ready")
}

func liveAssignment(t *testing.T, reply testReply) publicAssignment {
	t.Helper()
	var out struct {
		Status     string           `json:"status"`
		Assignment publicAssignment `json:"assignment"`
	}
	if err := json.Unmarshal(reply.Result["structuredContent"], &out); err != nil || out.Status != "assigned" || out.Assignment.AgentResources == nil {
		t.Fatal("worker did not receive an assignment with a v2 resource manifest")
	}
	return out.Assignment
}

func liveLoadEvent(t *testing.T, a publicAssignment) map[string]string {
	t.Helper()
	if !a.AgentResources.VerifyText() {
		t.Fatal("worker received an invalid v2 resource manifest")
	}
	return map[string]string{
		"attempt_id": a.AttemptID, "event_id": "fixture-load", "status": "loaded",
		"manifest_sha256": a.AgentResources.ManifestSHA256, "policy_snapshot_digest": a.AgentResources.PolicySnapshotDigest,
	}
}

func (w *liveWorker) journalHas(text string) bool {
	found := false
	_ = filepath.WalkDir(w.stateDir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			data, _ := os.ReadFile(path)
			found = found || bytes.Contains(data, []byte(text))
		}
		return nil
	})
	return found
}

func eventuallyLive(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for " + what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// hold keeps the attempt idle for longer than the lease and checks that only
// the session transport under test renewed it without calling /heartbeat.
func (g *liveGateway) hold(task, renewal string) {
	g.t.Helper()
	time.Sleep(time.Second) // let the check-in and claim heartbeats finish
	renewals := g.count(renewal)
	time.Sleep(4 * time.Second)
	if status := g.taskStatus(task); status != "running" {
		g.t.Fatalf("task is %s after one lease period", status)
	}
	if beats := g.count("POST heartbeat"); beats != 0 {
		g.t.Fatalf("unexpected HTTP /heartbeat calls: %d", beats)
	}
	if g.count(renewal) == renewals {
		g.t.Fatalf("no %s during the hold", renewal)
	}
}

func TestLiveGatewayNodeSessions(t *testing.T) {
	g := newLiveGateway(t)
	succeed := func(w *liveWorker, task, attempt string) {
		t.Helper()
		w.call(finishName, `{"attempt_id":"`+attempt+`","status":"succeeded","output":"done"}`).wantValue(t, "status", "succeeded")
		if status := g.taskStatus(task); status != "succeeded" {
			t.Fatalf("task = %s", status)
		}
		w.stop()
	}

	t.Run("websocket", func(t *testing.T) {
		g.t = t
		otherModel := g.submitTo("codex-summary", "unmatched-model", liveCodex)
		task := g.submit("websocket")
		w := g.start(g.node("ws-node"))
		attempt := w.claim()
		if g.taskStatus(task) != "running" || g.taskStatus(otherModel) != "queued" {
			t.Fatal("stdio Worker did not claim the task for its declared model")
		}
		// A heartbeat frame is not an HTTP request; the stream stays open.
		time.Sleep(time.Second)
		time.Sleep(4 * time.Second)
		if g.taskStatus(task) != "running" || g.count("POST heartbeat") != 0 || g.count("GET stream") != 1 ||
			g.count("POST poll") != 0 {
			t.Fatalf("session did not hold the lease alone: heartbeats %d, streams %d, polls %d",
				g.count("POST heartbeat"), g.count("GET stream"), g.count("POST poll"))
		}
		g.cancelTask(task)
		started := time.Now()
		eventuallyLive(t, "the pushed cancellation", func() bool { return w.journalHas(`"cancelled"`) })
		t.Logf("cancellation reached the worker after %s", time.Since(started).Round(time.Millisecond))
		w.call(statusName, `{"attempt_id":"`+attempt+`"}`).wantValue(t, "status", "cancelling")
		w.call(finishName, `{"attempt_id":"`+attempt+`","status":"cancelled"}`).wantValue(t, "status", "cancelled")
		eventuallyLive(t, "the session to close", func() bool { return g.count("DELETE session") == 1 })
		w.stop()
	})

	t.Run("long_poll", func(t *testing.T) {
		g.t = t
		g.mu.Lock()
		g.refuse["stream"] = http.StatusForbidden
		g.mu.Unlock()
		t.Cleanup(func() {
			g.mu.Lock()
			delete(g.refuse, "stream")
			g.mu.Unlock()
		})
		task := g.submit("long-poll")
		w := g.start(g.node("poll-node"))
		attempt := w.claim()
		g.hold(task, "POST poll")
		succeed(w, task, attempt)
	})

	t.Run("superseded", func(t *testing.T) {
		g.t = t
		token, cfg := g.node("twin-node")
		streams := g.count("GET stream")
		first := g.start(token, cfg)
		first.checkIn()
		second := g.start(token, cfg)
		second.checkIn()
		g.submit("twin")
		// The superseded process stops claiming and ends instead of staying half alive.
		exited := make(chan error, 1)
		go func() { exited <- first.cmd.Wait() }()
		select {
		case err := <-exited:
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 {
				t.Fatalf("superseded process exit = %v, want status 1", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("superseded process kept running")
		}
		if g.count("GET stream") != streams+2 {
			t.Fatalf("superseded process reconnected: %d streams", g.count("GET stream")-streams)
		}
		second.call(claimName, `{}`).wantValue(t, "status", "assigned")
	})
}
