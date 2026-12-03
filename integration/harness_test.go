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
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	capability = "notes.summarize"
	modelID    = "assistant"
	owner      = "fixture-owner"
	workspace  = "qa"
	retriesFor = 12 * time.Second
)

type object = map[string]any

type api struct {
	client      *http.Client
	base, token string
	user, actor string
	headers     map[string]string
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
	if a.user != "" {
		r.Header.Set("X-Gateway-User-ID", a.user)
	}
	if a.actor != "" {
		r.Header.Set("X-Corgi-PT-Actor", a.actor)
	}
	for name, value := range a.headers {
		r.Header.Set(name, value)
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
	admin api
	proxy *gatewayProxy
}

func newHarness(t *testing.T) harness {
	t.Helper()
	if os.Getenv("CORGI_N6_ACCEPTANCE") != "1" {
		t.Skip("run the isolated acceptance environment with integration/run.sh")
	}
	socket := os.Getenv("CORGI_N6_GATEWAY_SOCKET")
	token := os.Getenv("CORGI_N6_ADMIN_TOKEN")
	if socket == "" || token == "" {
		t.Fatal("fixture Gateway socket and admin token are required")
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	t.Cleanup(transport.CloseIdleConnections)
	admin := api{client: &http.Client{Transport: transport, Timeout: 3 * time.Second}, base: "http://gateway", token: token}
	eventually(t, "Gateway readiness", func() bool {
		r, err := admin.request(context.Background(), "GET", "/healthz", nil)
		return err == nil && r.status == http.StatusOK
	})
	return harness{admin, newGatewayProxy(t, transport)}
}

type exchange struct {
	path   string
	status int
}

// gatewayProxy exposes the deployment prefix and can interrupt the node's
// connection while the harness observes committed state over the Unix socket.
type gatewayProxy struct {
	base   string
	client *http.Client
	mu     sync.Mutex
	seen   map[exchange]int
	drop   exchange
	down   bool
}

func newGatewayProxy(t *testing.T, transport http.RoundTripper) *gatewayProxy {
	p := &gatewayProxy{seen: make(map[exchange]int)}
	forward := &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(&url.URL{Scheme: "http", Host: "gateway"})
		},
		ModifyResponse: func(r *http.Response) error {
			path := r.Request.URL.Path
			p.mu.Lock()
			p.seen[exchange{path, r.StatusCode}]++
			drop := p.drop == (exchange{path, r.StatusCode})
			if drop {
				p.drop = exchange{}
			}
			p.mu.Unlock()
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
		forward.ServeHTTP(w, r)
	})))
	server := httptest.NewServer(mux)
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
}

// A zero status counts incoming requests, including dropped connections.
func (p *gatewayProxy) count(path string, status int) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.seen[exchange{path, status}]
}

type project struct {
	id, pool  string
	consumers map[string]api
}

func (h harness) setUpProject(t *testing.T, id, pool string, workspaces, tools []string) project {
	t.Helper()
	policy := object{
		"workspace_ids": workspaces, "capabilities": []string{capability}, "resource_pools": []string{pool},
		"model_ids": []string{modelID}, "max_concurrency": 1, "model_request_budget": 20,
	}
	if len(tools) > 0 {
		policy["tools"] = tools
	}
	path := "/v1/admin/projects/" + id
	h.admin.want(t, 201, "POST", "/v1/admin/projects", object{"id": id, "name": id, "limits": policy, "policy": policy})
	consumers := make(map[string]api, len(workspaces))
	for _, ws := range workspaces {
		h.admin.want(t, 200, "PUT", path+"/workspaces/"+ws, object{"name": ws, "enabled": true})
		consumers[ws] = h.projectKey(t, id, ws)
	}
	return project{id, pool, consumers}
}

const companyAgentsPath = "/v1/admin/company-agents"

func (h harness) createAgent(t *testing.T, id, route, model string, tools []string, pricing object) {
	t.Helper()
	requests := 0
	if model != "" {
		requests = 1
	}
	if pricing == nil {
		pricing = object{"kind": "free", "amount_minor": 0, "currency": ""}
	}
	h.admin.want(t, 201, "POST", companyAgentsPath, object{
		"id": id, "name": id, "enabled": true, "capability": capability,
		"model_id": model, "model_route": route, "model_requests": requests,
		"tools": append([]string{}, tools...), "harness": "", "skills": []string{}, "pricing": pricing,
	})
}

func (h harness) assignAgent(t *testing.T, p project, ws, id string) {
	t.Helper()
	path := "/v1/admin/projects/" + p.id + "/workspaces/" + ws + "/agents/" + id
	h.admin.want(t, 200, "PUT", path, object{"allow_project_customization": false})
}

func (h harness) configureDirectModel(t *testing.T, projectID string) {
	t.Helper()
	h.admin.want(t, 200, "PUT", "/v1/admin/projects/"+projectID+"/models/"+modelID, object{
		"name": modelID, "enabled": true, "routes": []string{"node_direct"},
	})
}

func (h harness) projectKey(t *testing.T, id, ws string) api {
	t.Helper()
	consumer := h.admin
	consumer.token = readJSON[struct{ Token string }](t, h.admin.want(t, 201, "POST", "/v1/admin/projects/"+id+"/keys", object{
		"name": "n6-fixture", "workspace_ids": []string{ws},
	})).Token
	if consumer.token == "" {
		t.Fatal("Gateway gave no project key")
	}
	consumer.user = owner
	return consumer
}

func (h harness) issueNode(t *testing.T, id, pool, mode, route string, projects, workspaces []string) string {
	t.Helper()
	in := object{
		"id": id, "name": id, "kind": "worker", "mode": mode, "model_route": route, "capacity": 1,
		"pool_id": pool, "project_ids": projects,
	}
	if len(workspaces) > 0 {
		in["workspace_ids"] = workspaces
	}
	token := readJSON[struct{ Token string }](t, h.admin.want(t, 201, "POST", "/v1/admin/nodes", in)).Token
	if token == "" {
		t.Fatal("Gateway gave no node token")
	}
	return token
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

func taskRequest(key, ws, agentID string) object {
	return object{
		"workspace_id": ws, "agent_id": agentID, "input": object{"note_id": "welcome", "case": key}, "idempotency_key": key,
	}
}

func (p project) submit(t *testing.T, key, ws, agentID string) string {
	t.Helper()
	id := readJSON[task](t, p.consumers[ws].want(t, 202, "POST", "/v1/tasks", taskRequest(key, ws, agentID))).ID
	if id == "" {
		t.Fatal("Gateway gave no task ID")
	}
	return id
}

func (p project) task(t *testing.T, id string) task {
	t.Helper()
	return p.taskIn(t, workspace, id)
}

func (p project) taskIn(t *testing.T, ws, id string) task {
	t.Helper()
	return readJSON[task](t, p.consumers[ws].want(t, 200, "GET", "/v1/tasks/"+id, nil))
}

func (p project) waitForTask(t *testing.T, id, status string) task {
	t.Helper()
	var last task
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

func (h harness) audit(t *testing.T, projectID string) []auditEvent {
	t.Helper()
	page := readJSON[struct{ Events []auditEvent }](t, h.admin.want(t, 200, "GET", "/v1/admin/audit?limit=200&project_id="+projectID, nil))
	return page.Events
}

func (h harness) nodeConfig(nodeID, route string, projects object) object {
	return object{
		"gateway_url": h.proxy.base, "node_id": nodeID, "kind": "worker", "model_route": route,
		"capacity": 1, "capabilities": []string{capability}, "projects": projects,
	}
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
