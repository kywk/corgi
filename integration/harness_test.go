package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/internal/gateway"
)

const (
	capability = "notes.summarize"
	modelID    = "assistant"
	workspace  = "qa"
	retriesFor = 12 * time.Second
)

type object = map[string]any

type api struct {
	client      *http.Client
	base, token string
	actor       string
}

type response struct {
	status int
	body   []byte
}

func (a api) request(ctx context.Context, method, path string, input any) (response, error) {
	var body io.Reader
	if input != nil {
		value, err := json.Marshal(input)
		if err != nil {
			return response{}, err
		}
		body = bytes.NewReader(value)
	}
	r, err := http.NewRequestWithContext(ctx, method, a.base+path, body)
	if err != nil {
		return response{}, err
	}
	if input != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if a.token != "" {
		r.Header.Set("Authorization", "Bearer "+a.token)
	}
	if strings.HasPrefix(path, "/v1/projects/") && strings.HasSuffix(path, "/a2a") {
		r.Header.Set("A2A-Version", "1.0")
	}
	if strings.HasPrefix(path, "/v1/projects/") && strings.Contains(path, "/http/") {
		r.Header.Set("A2A-Version", "1.0")
		r.Header.Set("Accept", "application/a2a+json")
		if input != nil {
			r.Header.Set("Content-Type", "application/a2a+json")
		}
	}
	if a.actor != "" {
		r.Header.Set("X-Integration-Actor", a.actor)
	}
	reply, err := a.client.Do(r)
	if err != nil {
		return response{}, err
	}
	defer reply.Body.Close()
	buf, err := io.ReadAll(io.LimitReader(reply.Body, 1<<20))
	return response{reply.StatusCode, buf}, err
}

func (a api) want(t *testing.T, status int, method, path string, input any) response {
	t.Helper()
	r, err := a.request(context.Background(), method, path, input)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	if r.status != status {
		var failure struct {
			Error struct{ Code string } `json:"error"`
		}
		_ = json.Unmarshal(r.body, &failure)
		t.Fatalf("%s %s: HTTP %d (%s), want %d", method, path, r.status, failure.Error.Code, status)
	}
	return r
}

func readJSON[T any](t *testing.T, r response) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(r.body, &v); err != nil {
		t.Fatalf("decode %T: %v", v, err)
	}
	return v
}

func expect[T comparable](t *testing.T, label string, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("%s = %v, want %v", label, got, want)
	}
}

func eventually(t *testing.T, label string, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(retriesFor)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", label)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

type harness struct {
	cfg    gateway.Config
	admin  api
	public *httptest.Server
	proxy  *gatewayProxy
}

// Reserve the actual listener before opening Gateway so Cards advertise this server.
func publicServer(t *testing.T, cfg *gateway.Config) *httptest.Server {
	t.Helper()
	server := httptest.NewUnstartedServer(nil)
	t.Setenv("GATEWAY_ARTIFACT_DIR", t.TempDir())
	t.Cleanup(server.Close)
	cfg.PublicBaseURL = "https://" + server.Listener.Addr().String()
	cfg.Artifacts = &gateway.ArtifactConfig{Backend: "local", LocalDir: os.Getenv("GATEWAY_ARTIFACT_DIR")}
	return server
}

func (h harness) serviceKey(token string) api {
	return api{base: h.public.URL, client: h.public.Client(), token: token}
}

func openHarness(t *testing.T, cfg gateway.Config, adminDir string, hosts ...gateway.AgentResourcePolicyHostApproval) harness {
	t.Helper()
	if cfg.HeartbeatInterval == 0 {
		cfg.HeartbeatInterval = time.Second
	}
	if cfg.LeaseTTL == 0 {
		cfg.LeaseTTL = 5 * time.Second
	}
	public := publicServer(t, &cfg)
	lookup := func(_ context.Context, actor string) (gateway.AdminIdentity, error) {
		identity := gateway.AdminIdentity{Actor: gateway.Actor{Kind: "human", ID: actor}}
		addAdmin := func(w string) {
			identity.Assignments = append(identity.Assignments, gateway.RoleAssignment{
				ID: actor + "-" + w, Role: "workspace admin", Scope: gateway.Scope{WorkspaceID: w},
			})
		}
		switch actor {
		case "fixture-author", "fixture-reviewer":
			identity.Assignments = []gateway.RoleAssignment{{ID: actor, Role: "superadmin"}}
		case "fixture-source":
			addAdmin(workspace)
		case "fixture-target":
			addAdmin(otherWorkspace)
		case "fixture-both":
			addAdmin(workspace)
			addAdmin(otherWorkspace)
		default:
			return gateway.AdminIdentity{}, nil
		}
		return identity, nil
	}
	adminConfig := gateway.AdminConfig{AgentResourcePolicyHostApprovals: hosts, LookupIdentity: lookup, Identity: func(r *http.Request) (gateway.AdminIdentity, error) {
		actor := r.Header.Get("X-Integration-Actor")
		if actor == "" && adminDir != "" && strings.HasPrefix(r.URL.Path, "/v1/admin/") {
			actor = "fixture-author"
		}
		return lookup(r.Context(), actor)
	}}
	app, err := gateway.OpenWithAdmin(gateway.WithEventLoopbackHTTP(context.Background()), cfg, adminConfig)
	if err != nil {
		t.Fatalf("start fixture Gateway: %v", err)
	}
	t.Cleanup(func() { app.Close() })
	public.Config.Handler = app.Handler()
	public.StartTLS()
	public.Client().Timeout = 3 * time.Second
	server := httptest.NewServer(governanceHandler(app.Handler(), adminDir))
	t.Cleanup(server.Close)
	admin := api{client: server.Client(), base: server.URL, actor: "fixture-author"}
	admin.client.Timeout = 3 * time.Second
	return harness{cfg: cfg, admin: admin, public: public, proxy: newGatewayProxy(t, server.URL)}
}

func fixtureResourceHost(p project, nodeID, route string) gateway.AgentResourcePolicyHostApproval {
	return gateway.AgentResourcePolicyHostApproval{
		WorkspaceID: p.workspace, ProjectID: p.id, NodeID: nodeID, ModelRoute: route,
		RuntimeCapabilities: []string{agentresources.LayeredLoad},
	}
}

func fixtureResourceCapabilities() agentresources.Capabilities {
	return agentresources.Capabilities{
		ManifestVersions: []int{agentresources.PolicyVersion}, ContentFormats: []string{agentresources.TextFormat},
		RuntimeCapabilities: []string{agentresources.LayeredLoad}, MaxResolvedTextBytes: agentresources.MaxResolveBytes,
	}
}

func fixtureBinary(t *testing.T, variable string) string {
	t.Helper()
	binary := os.Getenv(variable)
	if binary == "" {
		t.Skip("run integration/run.sh to build subprocess fixtures")
	}
	if _, err := exec.LookPath(binary); err != nil {
		t.Fatalf("fixture binary in %s is unavailable", variable)
	}
	return binary
}

type exchange struct {
	path   string
	status int
}

// gatewayProxy exposes the deployment prefix and can interrupt the node's
// connection while the harness observes committed state directly.
type modelReservationRequest struct {
	RequestID string `json:"request_id"`
	Digest    string `json:"request_sha256"`
}

type gatewayProxy struct {
	base       string
	client     *http.Client
	mu         sync.Mutex
	seen       map[exchange]int
	reserves   map[string]modelReservationRequest
	upgraded   []net.Conn
	drop       exchange
	pauseReply func(*http.Response)
	down       bool
}

func newGatewayProxy(t *testing.T, gatewayURL string) *gatewayProxy {
	t.Helper()
	target, err := url.Parse(gatewayURL)
	if err != nil {
		t.Fatal(err)
	}
	p := &gatewayProxy{seen: make(map[exchange]int), reserves: make(map[string]modelReservationRequest)}
	forward := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
		},
		ModifyResponse: func(r *http.Response) error {
			path := r.Request.URL.Path
			p.mu.Lock()
			p.seen[exchange{path, r.StatusCode}]++
			pause := p.pauseReply
			drop := p.drop == (exchange{path, r.StatusCode})
			if drop {
				p.drop = exchange{}
			}
			p.mu.Unlock()
			if pause != nil {
				pause(r)
			}
			if drop {
				_ = r.Body.Close()
				panic(http.ErrAbortHandler)
			}
			return nil
		},
	}
	mux := http.NewServeMux()
	mux.Handle("/corgi/", http.StripPrefix("/corgi", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.seen[exchange{r.URL.Path, 0}]++
		down := p.down
		p.mu.Unlock()
		if down {
			panic(http.ErrAbortHandler)
		}
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/model/reserve") {
			raw, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = r.Body.Close()
			r.Body = io.NopCloser(bytes.NewReader(raw))
			var reservation modelReservationRequest
			if json.Unmarshal(raw, &reservation) == nil {
				p.mu.Lock()
				p.reserves[r.URL.Path] = reservation
				p.mu.Unlock()
			}
		}
		forward.ServeHTTP(w, r)
	})))
	server := httptest.NewUnstartedServer(mux)
	server.Config.ConnState = func(conn net.Conn, state http.ConnState) {
		if state != http.StateHijacked {
			return
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.down {
			_ = conn.Close()
			return
		}
		p.upgraded = append(p.upgraded, conn)
	}
	server.Start()
	t.Cleanup(server.Close)
	p.base = server.URL + "/corgi"
	p.client = server.Client()
	p.client.Timeout = 3 * time.Second
	return p
}

func (p *gatewayProxy) dropNextOK(path string) {
	p.dropNext(path, http.StatusOK)
}

func (p *gatewayProxy) dropNext(path string, status int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.drop = exchange{path, status}
}

func (p *gatewayProxy) setDown(down bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.down = down
	if down {
		for _, conn := range p.upgraded {
			_ = conn.Close()
		}
		p.upgraded = nil
	}
}

// A zero status counts incoming requests, including dropped connections.
func (p *gatewayProxy) count(path string, status int) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.seen[exchange{path, status}]
}

func (p *gatewayProxy) modelReservation(path string) modelReservationRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.reserves[path]
}

type project struct {
	id, workspace, pool string
	consumer, admin     api
}

func projectPath(ws, id string) string {
	return "/v1/admin/workspaces/" + ws + "/projects/" + id
}

func (h harness) createWorkspace(t *testing.T, ws string) {
	t.Helper()
	h.admin.want(t, 201, "POST", "/v1/admin/workspaces", object{"id": ws, "name": ws})
}

func fixturePolicy(pool string, models, tools []string) object {
	policy := object{"capabilities": []string{capability}, "resource_pools": []string{pool},
		"model_ids": models, "max_concurrency": 1, "model_request_budget": 20}
	if len(tools) > 0 {
		policy["tools"] = tools
	}
	return policy
}

func (h harness) createProject(t *testing.T, ws, slug, pool string, models, tools []string) project {
	t.Helper()
	return h.createWithPolicy(t, ws, slug, pool, fixturePolicy(pool, models, tools))
}

func (h harness) createWithPolicy(t *testing.T, ws, slug, pool string, policy object) project {
	t.Helper()
	created := readJSON[struct{ ID, Slug string }](t, h.admin.want(t, 201, "POST", "/v1/admin/workspaces/"+ws+"/projects", object{
		"slug": slug, "name": slug, "limits": policy, "policy": policy,
	}))
	if !strings.HasPrefix(created.ID, "prj_") || created.Slug != slug {
		t.Fatal("missing generated project ID or slug")
	}
	return project{id: created.ID, workspace: ws, pool: pool, admin: h.admin}
}

// Host approvals are immutable at Gateway startup. Resolve the scope before
// opening the Gateway that will accept worker registrations.
func workerHarness(t *testing.T, cfg gateway.Config, dir, ws, slug, pool string, models, tools []string, route string, nodes ...string) (harness, project) {
	t.Helper()
	// The setup Gateway lacks worker host approvals. Stop its lease sweeper
	// before starting the Gateway that owns the approved worker pool.
	setup := bootstrapHarness(t, cfg, ws)
	p := setup.createProject(t, ws, slug, pool, models, tools)
	setup.stop()
	var hosts []gateway.AgentResourcePolicyHostApproval
	for _, node := range nodes {
		hosts = append(hosts, fixtureResourceHost(p, node, route))
	}
	h := openHarness(t, cfg, dir, hosts...)
	p.admin = h.admin
	return h, p
}

type setupHarness struct {
	harness
	stop func()
}

func bootstrapHarness(t *testing.T, cfg gateway.Config, ws string) setupHarness {
	t.Helper()
	url, stop := startGovernanceGateway(t, cfg, "", "fixture-author")
	h := setupHarness{harness{admin: api{base: url, client: http.DefaultClient}}, stop}
	h.createWorkspace(t, ws)
	return h
}

const (
	gatewayProviderID = "fixture-gateway"
	companyAgentsPath = "/v1/admin/company-agents"
	providersPath     = "/v1/admin/providers"
	directProviderID  = "fixture-direct"
	externalModelID   = "fixture-external-model"
)

func (h harness) createAgent(t *testing.T, id, route, provider, model string, tools []string, pricing object) {
	t.Helper()
	requests := 0
	if route != "external" {
		requests = 1
	}
	if pricing == nil {
		pricing = object{"kind": "free", "amount_minor": 0, "currency": ""}
	}
	h.admin.want(t, 201, "POST", companyAgentsPath, object{
		"id": id, "name": id, "enabled": true, "capability": capability,
		"provider_id": provider, "model_id": model, "model_route": route, "model_requests": requests,
		"tools": append([]string{}, tools...), "harness": "", "skills": []string{}, "pricing": pricing,
	})
}

func (h harness) assignAgent(t *testing.T, p project, id string) {
	t.Helper()
	h.admin.want(t, 200, "PUT", projectPath(p.workspace, p.id)+"/agents/"+id, object{"allow_project_customization": false})
}

func (h harness) publish(t *testing.T, p project, ids ...string) int64 {
	t.Helper()
	return h.publishTargets(t, p, object{}, ids...)
}

func (h harness) publishTargets(t *testing.T, p project, groups object, ids ...string) int64 {
	t.Helper()
	base := projectPath(p.workspace, p.id) + "/publication"
	current, err := h.admin.request(context.Background(), "GET", base, nil)
	if err != nil {
		t.Fatal(err)
	}
	var revision int64
	switch current.status {
	case 200:
		revision = readJSON[struct{ Revision int64 }](t, current).Revision
	case 404:
	default:
		t.Fatalf("read publication: HTTP %d", current.status)
	}
	contract := object{
		"contract_id": "notes-summary", "version": 1,
		"input_schema":  object{"type": "object", "properties": object{"note_id": object{"type": "string"}, "case": object{"type": "string"}}, "required": []string{"note_id"}, "additionalProperties": false},
		"output_schema": object{"type": "object"},
		"semantics":     object{"capability": capability, "artifact_media_types": object{"text": []string{"text/plain"}}},
		"capabilities":  object{"streaming": false, "multi_turn": false, "input_required": false, "cancel": true},
		"side_effects":  "none", "idempotency": "required", "timeout_seconds": 30, "retention": object{"mode": "timed", "seconds": 600},
	}
	var aliases []object
	bind := func(kind, id string) {
		alias := p.alias(id)
		aliases = append(aliases, object{"target": object{"type": kind, "id": id}, "alias": alias, "tool_name": alias, "contract": contract})
	}
	for id := range groups {
		bind("group", id)
	}
	pins := make(object, len(ids))
	for _, id := range ids {
		assignment := readJSON[struct {
			Revision int64
			Agent    struct{ Revision int64 }
		}](t, h.admin.want(t, 200, "GET", projectPath(p.workspace, p.id)+"/agents/"+id, nil))
		bind("agent", id)
		pins[id] = object{"contract": contract, "company_revision": assignment.Agent.Revision, "assignment_revision": assignment.Revision}
	}
	type draft struct {
		ID      string `json:"draft_id"`
		Version int64  `json:"draft_version"`
	}
	created := readJSON[draft](t, h.admin.want(t, 201, "POST", base+"/drafts", object{
		"base_revision": revision, "change_reason_code": "integration_fixture",
		"settings": object{"direct_agent_ids": ids, "groups": groups, "agents": pins, "aliases": aliases},
	}))
	path := base + "/drafts/" + created.ID
	input := object{"expected_draft_version": created.Version}
	h.admin.want(t, 200, "POST", path+"/preflight", input)
	reviewer := h.admin
	reviewer.actor = "fixture-reviewer"
	reviewer.want(t, 200, "POST", path+"/approve", input)
	published := readJSON[struct{ Revision int64 }](t, h.admin.want(t, 200, "POST", path+"/publish", input)).Revision
	expect(t, "published revision", published, revision+1)
	return published
}

func (h harness) grantProvider(t *testing.T, ws, provider string) {
	t.Helper()
	h.admin.want(t, 200, "PUT", "/v1/admin/workspaces/"+ws+"/provider-grants/"+provider, object{"enabled": true})
}

func (h harness) configureGatewayModel(t *testing.T, workspaces ...string) {
	h.registerGatewayProvider(t, nil, workspaces...)
}

func (h harness) registerGatewayProvider(t *testing.T, complete http.HandlerFunc, workspaces ...string) {
	t.Helper()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == "/v1/models" {
			writeJSON(w, object{"data": []object{{"id": modelID}}})
			return
		}
		if complete != nil && r.Method == "POST" && r.URL.Path == completionPath {
			complete(w, r)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(provider.Close)
	path := providersPath + "/" + gatewayProviderID
	h.admin.want(t, 200, "PUT", path, object{
		"kind": "openai_compatible", "name": gatewayProviderID, "enabled": true,
		"expected_version": 0, "endpoint": provider.URL + "/v1", "credential": providerToken,
	})
	h.admin.want(t, 200, "POST", path+"/sync", object{})
	for _, ws := range workspaces {
		h.grantProvider(t, ws, gatewayProviderID)
	}
}

func (h harness) configureDirectModel(t *testing.T, workspaces ...string) {
	t.Helper()
	path := providersPath + "/" + directProviderID
	h.admin.want(t, 200, "PUT", path, object{
		"kind": "openai_compatible", "name": directProviderID, "enabled": true,
		"expected_version": 0, "endpoint": "https://example.invalid/v1",
	})
	h.admin.want(t, 200, "PUT", path+"/models/"+modelID, object{"enabled": true, "routes": []string{"node_direct"}})
	for _, ws := range workspaces {
		h.grantProvider(t, ws, directProviderID)
	}
}

func (h harness) externalProvider(t *testing.T, ws, provider string, models ...string) func() {
	t.Helper()
	renew := h.providerHeartbeat(t, ws, provider, models...)
	return func() { renew(h.admin.base) }
}

func (h harness) providerHeartbeat(t *testing.T, ws, provider string, models ...string) func(string) {
	t.Helper()
	path := providersPath + "/" + provider
	h.admin.want(t, 200, "PUT", path, object{
		"kind": "mcp_manager", "name": provider, "connection_mode": "outbound", "enabled": true, "expected_version": 0,
	})
	caller := h.admin
	caller.actor = ""
	caller.token = readJSON[struct{ Token string }](t, h.admin.want(t, 201, "POST", path+"/credentials", nil)).Token
	opened := readJSON[gateway.SessionOpenedProvider](t, caller.want(t, 200, "POST", "/v1/model-providers/"+provider+"/sessions", object{
		"protocol_version": 1, "client_name": "integration", "client_version": "1",
		"transport_fallbacks": 0, "manager_id": provider, "revision": 1, "models": models,
		"max_workers": 1, "busy_workers": 0,
	}))
	h.grantProvider(t, ws, provider)
	return func(base string) {
		client := caller
		client.base = base
		client.want(t, 200, "POST", opened.Transports.LongPoll, object{"revision": 1, "max_workers": 1, "busy_workers": 0, "free_slots": 1, "wait_seconds": 1})
	}
}

func workspaceKeys(ws string) string { return "/v1/admin/workspaces/" + ws + "/api-keys" }

func (a api) revision(t *testing.T, ws string) int64 {
	t.Helper()
	list := readJSON[struct {
		Revision *int64
		Items    []json.RawMessage
	}](t, a.want(t, 200, "GET", workspaceKeys(ws), nil))
	if list.Revision == nil || list.Items == nil {
		t.Fatal("missing workspace key list or revision")
	}
	return *list.Revision
}

func grants(ids ...string) []object {
	out := make([]object, 0, len(ids))
	for _, id := range ids {
		out = append(out, object{"projectId": id, "enabled": true, "actions": []string{"discover", "invoke", "read", "resume", "cancel"}, "targets": []string{"*"}})
	}
	return out
}

func (a api) keyBody(t *testing.T, name string, p project, others ...project) object {
	t.Helper()
	ids := []string{p.id}
	for _, other := range others {
		ids = append(ids, other.id)
	}
	return object{"name": name, "environment": "non_prod", "owner": "fixture-owner", "owningTeam": "reporting", "grants": grants(ids...), "revision": a.revision(t, p.workspace)}
}

func (a api) issueKey(t *testing.T, name string, p project, others ...project) consumerEventKey {
	t.Helper()
	key := readJSON[consumerEventKey](t, a.want(t, 201, "POST", workspaceKeys(p.workspace), a.keyBody(t, name, p, others...)))
	if key.Token == "" || key.Key.LineageID == "" || key.Key.ID == "" {
		t.Fatal("missing workspace key, lineage or token")
	}
	return key
}

func (h harness) serviceFor(t *testing.T, p project) api {
	t.Helper()
	return h.serviceKey(h.admin.issueKey(t, "integration-fixture", p).Token)
}

func (h harness) issueNode(t *testing.T, id, pool, mode, route string, projects ...project) string {
	t.Helper()
	scopes := make([]gateway.NodeProject, 0, len(projects))
	for _, p := range projects {
		scopes = append(scopes, gateway.NodeProject{WorkspaceID: p.workspace, ProjectID: p.id})
	}
	in := object{
		"id": id, "name": id, "kind": "worker", "mode": mode, "model_route": route, "capacity": 1,
		"pool_id": pool, "projects": scopes,
	}
	token := readJSON[struct{ Token string }](t, h.admin.want(t, 201, "POST", "/v1/admin/nodes", in)).Token
	if token == "" {
		t.Fatal("Gateway gave no node token")
	}
	return token
}

func wantError(t *testing.T, caller api, status int, code, method, path string, input any) {
	t.Helper()
	out := readJSON[struct{ Error struct{ Code string } }](t, caller.want(t, status, method, path, input))
	expect(t, method+" "+path+" error code", out.Error.Code, code)
}

type task struct {
	ID        string `json:"task_id"`
	Project   string `json:"project_id"`
	Workspace string `json:"workspace_id"`
	User      string `json:"user_id"`
	AgentID   string `json:"agent_id"`
	Status    string `json:"status"`
	Reason    string `json:"reason_code"`
	ResultRef string `json:"result_ref"`
	Attempt   *struct {
		ID      string `json:"attempt_id"`
		NodeID  string `json:"node_id"`
		Version int64  `json:"lease_version"`
	} `json:"attempt"`
}

func (p project) alias(target string) string {
	return strings.ToLower(target)
}

func (p project) agentPath(target string) string {
	return "/v1/projects/" + p.id + "/agents/" + p.alias(target)
}

func (p project) cardPath(target string) string {
	return p.agentPath(target) + "/.well-known/agent-card.json"
}

func (p project) httpPath(target string) string {
	return p.agentPath(target) + "/http"
}

func (p project) requireAgentTarget(t *testing.T, revision int64, target string) {
	t.Helper()
	published := readJSON[struct {
		Publications []gateway.EffectivePublication
	}](t, p.admin.want(t, 200, "GET", projectPath(p.workspace, p.id)+"/publication", nil))
	for _, item := range published.Publications {
		if item.Alias != p.alias(target) {
			continue
		}
		expect(t, "published revision", item.Revision, revision)
		expect(t, "published target", item.Target.ID, target)
		expect(t, "Card path", "/"+item.CardPath, p.cardPath(target))
		card := readJSON[struct {
			SupportedInterfaces []struct{ ProtocolBinding, URL string }
		}](t, p.consumer.want(t, 200, "GET", p.cardPath(target), nil))
		for _, binding := range card.SupportedInterfaces {
			if binding.ProtocolBinding == "HTTP+JSON" {
				expect(t, "HTTP+JSON URL", binding.URL, p.consumer.base+p.httpPath(target))
				return
			}
		}
	}
	t.Fatalf("missing HTTP+JSON binding for %s", target)
}

func message(key string, data object) object {
	return object{"message": object{"messageId": key, "role": "ROLE_USER", "parts": []object{{"data": data}}}, "configuration": object{"returnImmediately": true}}
}

func noteMessage(key string) object {
	return message(key, object{"note_id": "welcome", "case": key})
}

type a2aTask struct {
	ID     string
	Status struct{ State string }
}

func (p project) submit(t *testing.T, key, target string) string {
	t.Helper()
	out := readJSON[struct{ Task a2aTask }](t, p.consumer.want(t, 200, "POST", p.httpPath(target)+"/message:send", noteMessage(key))).Task
	if out.ID == "" || out.Status.State == "" {
		t.Fatal("A2A did not return a Task with a state")
	}
	return out.ID
}

func (p project) checkState(t *testing.T, target, id, state string) {
	t.Helper()
	out := readJSON[a2aTask](t, p.consumer.want(t, 200, "GET", p.httpPath(target)+"/tasks/"+id, nil))
	expect(t, "A2A task ID", out.ID, id)
	expect(t, "A2A task state", out.Status.State, state)
}

// Only the test operator can inspect dispatch, queue and lease details.
func (p project) task(t *testing.T, id string) task {
	t.Helper()
	return readJSON[task](t, p.admin.want(t, 200, "GET", "/v1/admin/tasks/"+id, nil))
}

func (p project) waitForTask(t *testing.T, id, status string) task {
	t.Helper()
	var last task
	defer func() {
		if t.Failed() {
			t.Logf("last task state %s, reason %s", last.Status, last.Reason)
		}
	}()
	eventually(t, id+" to be "+status, func() bool {
		last = p.task(t, id)
		return last.Status == status
	})
	return last
}

type auditEvent struct {
	Action    string `json:"action"`
	Outcome   string `json:"outcome"`
	TaskID    string `json:"task_id"`
	AttemptID string `json:"attempt_id"`
	NodeID    string `json:"node_id"`
	RequestID string `json:"request_id"`
	Route     string `json:"model_route"`
}

func (h harness) audit(t *testing.T, workspaceID, projectID string) []auditEvent {
	t.Helper()
	page := readJSON[struct{ Events []auditEvent }](t, h.admin.want(t, 200, "GET", "/v1/admin/audit?limit=200&workspace_id="+workspaceID+"&project_id="+projectID, nil))
	return page.Events
}

func (h harness) nodeConfig(nodeID, route string, projects ...object) object {
	return object{
		"gateway_url": h.proxy.base, "node_id": nodeID, "kind": "worker", "model_route": route,
		"capacity": 1, "capabilities": []string{capability}, "projects": projects,
	}
}

func (p project) nodeProject(settings object) object {
	settings["workspace_id"], settings["project_id"] = p.workspace, p.id
	return settings
}

func command(t *testing.T, binary, token string, config object, env ...string) *exec.Cmd {
	t.Helper()
	path := filepath.Join(t.TempDir(), "node.json")
	blob, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, blob, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, "-config", path)
	cmd.Env = append([]string{"GATEWAY_NODE_TOKEN=" + token, "N6_CALLBACK_TOKEN=" + callbackToken}, env...)
	cmd.Stderr = os.Stderr
	return cmd
}

type process struct {
	cmd  *exec.Cmd
	done chan struct{}
	err  error // read only after done is closed
}

func start(t *testing.T, cmd *exec.Cmd) *process {
	t.Helper()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := &process{cmd: cmd, done: make(chan struct{})}
	go func() {
		p.err = cmd.Wait()
		close(p.done)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-p.done
	})
	return p
}

func (p *process) wait(t *testing.T) {
	t.Helper()
	select {
	case <-p.done:
		if p.err != nil {
			t.Fatalf("%s: %v", p.cmd.Path, p.err)
		}
	case <-time.After(retriesFor):
		t.Fatalf("%s did not exit", p.cmd.Path)
	}
}

func (p *process) stop(t *testing.T) {
	t.Helper()
	if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	p.wait(t)
}
