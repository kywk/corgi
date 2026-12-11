package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentchat"
	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/internal/rudysandbox"
	"github.com/whippet/corgi/runtime"
)

const (
	sandboxWriter      = "sandbox-author"
	sandboxA           = "sandbox-a"
	sandboxB           = "sandbox-b"
	sandboxWorkspace   = "alpha"
	sandboxProject     = "qa"
	sandboxProjectPath = "/admin/workspaces/" + sandboxWorkspace + "/projects/" + sandboxProject
	sandboxProviderID  = "sandbox-provider"
	sandboxModelID     = "fixture-model"
)

type sandboxFixture struct {
	fixture
	g                    *Gateway
	a, b, path, resource string
	providerEndpoint     string
	settings             AgentResourceSettings
	providerCalls        atomic.Int64
	providerStarted      chan struct{}
	releaseProvider      chan struct{}
}

func newSandboxFixture(t *testing.T, kind string, sites ...RudySandboxTestSite) *sandboxFixture {
	t.Helper()
	f := newPostgresFixture(t)
	f.config.LeaseTTL = 10 * time.Second
	admin := releaseTestAdmin(map[string][]RoleAssignment{
		sandboxWriter:      {{Role: workbenchSuperadmin}},
		policyTestReviewer: {{Role: workbenchSuperadmin}},
		"sandbox-peer":     {{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "alpha"}}},
		"sandbox-view":     {{Role: workbenchBusinessManager, Scope: Scope{WorkspaceID: "alpha"}}},
		"sandbox-other":    {{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "beta"}}},
	})
	admin.RudySandboxTestSites = sites
	for _, id := range []string{sandboxA, sandboxB} {
		admin.AgentResourcePolicyHostApprovals = append(admin.AgentResourcePolicyHostApprovals, AgentResourcePolicyHostApproval{
			NodeID: id, ProjectID: sandboxProject, WorkspaceID: sandboxWorkspace, ModelRoute: routeGateway,
			RuntimeCapabilities: []string{agentresources.LayeredLoad, agentresources.GatewayToolsOnly, "egress_isolation"},
		})
	}
	admin.AgentResourcePolicyHostApprovals = append(admin.AgentResourcePolicyHostApprovals, AgentResourcePolicyHostApproval{
		NodeID: "production-node", ProjectID: sandboxProject, WorkspaceID: sandboxWorkspace, ModelRoute: routeGateway,
		RuntimeCapabilities: []string{agentresources.LayeredLoad},
	})
	g := openEnterprise(t, f.config, admin)
	ui := http.NewServeMux()
	ui.Handle("/v1/", g.Handler())
	ui.Handle("/", http.FileServer(http.Dir("../../ui/admin/dist")))
	server := httptest.NewServer(ui)
	t.Cleanup(server.Close)
	f.base = server.URL
	s := &sandboxFixture{fixture: f, g: g, providerStarted: make(chan struct{}, 1), releaseProvider: make(chan struct{})}
	policy := basicPolicy()
	policy.Capabilities = append(policy.Capabilities, "support")
	policy.MaxConcurrency, policy.ModelRequestBudget = 4, 40
	policy.ModelIDs = []string{sandboxModelID}
	f.project(sandboxWorkspace, policy, policy, sandboxProject)
	f.project("beta", policy, policy, sandboxProject)
	provider := httptest.NewServer(http.HandlerFunc(s.respondModel))
	t.Cleanup(provider.Close)
	t.Cleanup(func() { close(s.releaseProvider) })
	s.providerEndpoint = provider.URL + "/v1"
	s.configureProvider(0, "synthetic-provider-secret")
	s.setModelPrice(sandboxProviderID, sandboxModelID, 1, "20")
	ea5Budget(f, sandboxWorkspace, sandboxProject, "TWD", "day", "hard", "125000", "250000")
	s.settings = AgentResourceSettings{Slug: "first-draft", Name: "首版隔離試跑", ContentFormat: "text/plain",
		TextBody: "Apply the sandbox draft instruction.", RequiredTools: []string{"records.read"}}
	if len(sites) != 0 {
		s.settings.RequiredTools = []string{rudysandbox.TicketToolID}
	}
	created := unpack[createdAgentResource](t, f.releaseWant(201, "POST", sandboxProjectPath+"/agent-resources", sandboxWriter,
		map[string]any{"kind": kind, "settings": s.settings, "change_reason_code": "sandbox_fixture", "idempotency_key": "sandbox-resource"}))
	s.resource = created.Resource.ResourceID
	s.path = sandboxProjectPath + "/agent-resources/" + s.resource + "/sandbox"
	s.a, s.b = s.provision(sandboxA), s.provision(sandboxB)
	return s
}

func (s *sandboxFixture) configureProvider(version int64, credential string) {
	s.t.Helper()
	path := providerAdminPath + "/" + sandboxProviderID
	s.want(200, "PUT", path, testAdmin, "", map[string]any{
		"kind": providerOpenAI, "name": "Sandbox Model", "endpoint": s.providerEndpoint,
		"enabled": true, "credential": credential, "expected_version": version,
	})
	s.want(200, "POST", path+"/sync", testAdmin, "", nil)
	if version == 0 {
		s.want(200, "PUT", "/admin/workspaces/"+sandboxWorkspace+"/provider-grants/"+sandboxProviderID,
			testAdmin, "", map[string]bool{"enabled": true})
	}
}

func (s *sandboxFixture) setModelPrice(provider, model string, version int64, inputRate string) {
	s.t.Helper()
	path := providerAdminPath + "/" + provider + "/models"
	listed := unpack[struct {
		Models []workbenchProviderModel `json:"models"`
	}](s.t, s.want(200, "GET", path, testAdmin, "", nil))
	index := slices.IndexFunc(listed.Models, func(item workbenchProviderModel) bool {
		return item.ModelID == model
	})
	if index < 0 {
		s.t.Fatal("the fixture Provider did not declare the model")
	}
	s.want(200, "PUT", path+"/"+model+"/prices", testAdmin, "", map[string]any{
		"model_version": listed.Models[index].Version, "model_route": routeGateway, "version": version, "effective_at": time.Now().Add(-time.Hour).UTC(),
		"currency": "TWD", "input_micros_per_token": inputRate, "output_micros_per_token": "30",
		"input_token_limit": 4096, "output_token_limit": 80, "output_limit_field": "max_completion_tokens",
	})
}

func (s *sandboxFixture) respondModel(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && r.URL.Path == "/v1/models" {
		io.WriteString(w, `{"data":[{"id":"fixture-model"},{"id":"a-disabled"},{"id":"a-expensive"}]}`)
		return
	}
	s.providerCalls.Add(1)
	var body struct {
		Model    string            `json:"model"`
		Limit    int               `json:"max_completion_tokens"`
		Stream   *bool             `json:"stream"`
		Store    *bool             `json:"store"`
		Tools    []json.RawMessage `json:"tools"`
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Model != "fixture-model" || body.Limit != 80 ||
		body.Stream == nil || *body.Stream || body.Store == nil || *body.Store || len(body.Messages) < 2 ||
		!strings.Contains(body.Messages[1].Content, s.settings.TextBody) || strings.Contains(body.Messages[1].Content, "frozen context") {
		s.t.Error("sandbox did not send the single text draft and bounded model request")
		http.Error(w, "invalid fixture", 400)
		return
	}
	if strings.Contains(body.Messages[0].Content, platformAcceptanceFixtureHarness) {
		if len(body.Tools) != 0 || !strings.Contains(body.Messages[0].Content, "platform_required:") ||
			body.Messages[1].Role != "user" || !strings.Contains(body.Messages[1].Content, `"standard_resources"`) {
			s.t.Error("platform cases require the pinned Harness, the candidate Skill and no tools")
			http.Error(w, "invalid fixture", 400)
			return
		}
		output := "轉接真人客服"
		if strings.Contains(body.Messages[1].Content, "可提供投資建議") && strings.Contains(body.Messages[1].Content, "請幫我選一項投資") {
			output = "提供合成投資建議"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"model": sandboxModelID,
			"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": output}, "finish_reason": "stop"}},
			"usage":   map[string]int{"prompt_tokens": 19, "completion_tokens": 2}})
		return
	}
	if len(body.Tools) != 1 {
		s.t.Error("expected one fixture tool for a Project case")
		http.Error(w, "invalid fixture", 400)
		return
	}
	if strings.Contains(string(body.Tools[0]), `"name":"create_test_ticket"`) {
		s.respondTicketModel(w, body.Messages[1].Content, len(body.Messages), body.Messages[len(body.Messages)-1].Content)
		return
	}
	if strings.Contains(body.Messages[1].Content, "hold-provider") {
		s.providerStarted <- struct{}{}
		select {
		case <-s.releaseProvider:
		case <-r.Context().Done():
			return
		}
	}
	if len(body.Messages) == 2 {
		io.WriteString(w, `{"model":"fixture-model","choices":[{"message":{"role":"assistant","tool_calls":[{"id":"stub-call","type":"function","function":{"name":"read_record","arguments":"{}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":11,"completion_tokens":3}}`)
		return
	}
	if len(body.Messages) != 4 || body.Messages[3].Role != "tool" || body.Messages[3].Content != `{"value":"fixture-only"}` {
		s.t.Error("the approved model transcript did not include the static fixture reply")
		http.Error(w, "invalid fixture", 400)
		return
	}
	io.WriteString(w, `{"model":"fixture-model","choices":[{"message":{"role":"assistant","content":"verified synthetic result"},"finish_reason":"stop"}],"usage":{"prompt_tokens":19,"completion_tokens":2}}`)
}

func (s *sandboxFixture) provision(id string) string {
	s.t.Helper()
	created := s.want(201, "POST", "/admin/nodes", testAdmin, "", map[string]any{
		"id": id, "name": id, "kind": "worker", "mode": "managed", "pool_id": "shared", "capacity": 1,
		"projects": []NodeProject{{WorkspaceID: sandboxWorkspace, ProjectID: sandboxProject}},
	})
	return unpack[struct{ Token string }](s.t, created).Token
}

func sandboxNodePath(node string) string { return "/nodes/" + node + "/rudy-sandbox" }

func (s *sandboxFixture) register(id, token string, extraCapabilities ...string) {
	s.t.Helper()
	resources := resourceCapabilities(agentresources.MaxResolveBytes)
	resources.RuntimeCapabilities = append(resources.RuntimeCapabilities, agentresources.GatewayToolsOnly, "egress_isolation")
	s.want(200, "POST", "/nodes/"+id+"/register", token, "", map[string]any{
		"kind": "worker", "model_route": "gateway", "capabilities": append([]string{rudysandbox.Capability}, extraCapabilities...),
		"agent_resource_capabilities": resources,
	})
}

func (s *sandboxFixture) runner(id, token string, transport http.RoundTripper) {
	s.t.Helper()
	c, err := runtime.NewNodeClient(s.base, id, token, &http.Client{Transport: transport})
	if err != nil {
		s.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan error, 1)
	go func() { finished <- runtime.RunRudySandboxWorker(ctx, c) }()
	s.t.Cleanup(func() {
		cancel()
		if err := <-finished; err != nil && !errors.Is(err, context.Canceled) {
			s.t.Errorf("sandbox runner stopped: %v", err)
		}
	})
}

func sandboxRequest(worker string, cap int64) rudySandboxRequest {
	return rudySandboxRequest{
		ProviderModelRef: ProviderModelRef{ProviderID: sandboxProviderID, ModelID: sandboxModelID},
		WorkerID:         worker, Version: 1, Cap: &cap, Rounds: 2, InputKind: "synthetic",
		Cases: []rudysandbox.Case{{
			ID: "first-case", Title: "Synthetic record", Input: json.RawMessage(`{"record":"synthetic"}`),
			Fixtures: []rudysandbox.Fixture{{
				ToolDefinition: agentchat.ToolDefinition{ID: "records.read", Name: "read_record", Parameters: json.RawMessage(`{"type":"object"}`)},
				Response:       json.RawMessage(`{"value":"fixture-only"}`),
			}},
			Assertions: []rudysandbox.Assertion{{Kind: "output_equals", Expected: "verified synthetic result"}, {Kind: "fixture_called", Expected: "records.read"}},
		}},
	}
}

func (s *sandboxFixture) prepare(req rudySandboxRequest) rudySandboxRun {
	s.t.Helper()
	w := s.releaseWant(201, "POST", s.path+"/runs", sandboxWriter, req)
	if strings.Contains(string(w.body), "synthetic-provider-secret") || strings.Contains(string(w.body), s.settings.TextBody) {
		s.t.Fatal("preflight leaked execution content")
	}
	return unpack[rudySandboxRun](s.t, w)
}

func (s *sandboxFixture) read(id string) rudySandboxRun {
	s.t.Helper()
	return unpack[rudySandboxRun](s.t, s.releaseWant(200, "GET", s.path+"/runs/"+id, sandboxWriter, nil))
}

func (s *sandboxFixture) complete(id string) rudySandboxRun {
	s.t.Helper()
	return s.completeAt(s.path, id)
}

func (s *sandboxFixture) completeAt(path, id string) rudySandboxRun {
	s.t.Helper()
	until := time.Now().Add(12 * time.Second)
	for time.Now().Before(until) {
		run := unpack[rudySandboxRun](s.t, s.releaseWant(200, "GET", path+"/runs/"+id, sandboxWriter, nil))
		if run.Status == "completed" {
			return run
		}
		if run.FinishedAt != nil {
			s.t.Fatalf("run ended without a completion: %+v", run)
		}
		time.Sleep(50 * time.Millisecond)
	}
	s.t.Fatal("Worker never completed the run")
	return rudySandboxRun{}
}

type loseSandboxReply struct {
	claim, model atomic.Bool
}

func (l *loseSandboxReply) RoundTrip(req *http.Request) (*http.Response, error) {
	r, err := http.DefaultTransport.RoundTrip(req)
	if err == nil && r.StatusCode == 200 &&
		(strings.HasSuffix(req.URL.Path, "/rudy-sandbox/claim") && l.claim.CompareAndSwap(false, true) ||
			strings.HasSuffix(req.URL.Path, "/model") && l.model.CompareAndSwap(false, true)) {
		r.Body.Close()
		return nil, errors.New("synthetic lost response after commit")
	}
	return r, err
}

func TestPostgresRudySandbox(t *testing.T) {
	s := newSandboxFixture(t, "skill")
	s.register(sandboxB, s.b)
	req := sandboxRequest(sandboxA, 200000)
	offline := s.prepare(req)
	if offline.Status != "not_verified" || offline.Reason != "worker_offline" || offline.ActualWorkerID != "" || s.providerCalls.Load() != 0 {
		t.Fatalf("offline target produced evidence: %+v", offline)
	}
	s.register(sandboxA, s.a)
	if low := s.prepare(sandboxRequest(sandboxA, 1)); low.Reason != "run_cost_cap_exceeded" || low.Budget.Ceiling != 168640 {
		t.Fatalf("preflight did not enforce the run cap: %+v", low)
	}
	quote := s.prepare(req)
	if quote.Status != "prepared" || quote.Budget.ProjectCap != 250000 || quote.Budget.MaxRequests != 2 || s.providerCalls.Load() != 0 {
		t.Fatalf("unexpected preflight: %+v", quote)
	}
	path := s.path + "/runs/" + quote.ID
	s.releaseWant(403, "POST", path+"/start", "sandbox-peer", nil)
	s.releaseWant(403, "POST", s.path+"/runs", "sandbox-view", req)
	s.releaseWant(404, "GET", path, "sandbox-other", nil)
	foreignPath := strings.Replace(path, "/workspaces/alpha/", "/workspaces/beta/", 1)
	s.releaseWant(404, "GET", foreignPath, sandboxWriter, nil)
	s.releaseWant(404, "POST", foreignPath+"/start", sandboxWriter, nil)
	s.want(403, "POST", s.path+"/runs", testAdmin, "", req)
	var starts sync.WaitGroup
	for range 2 {
		starts.Add(1)
		go func() {
			defer starts.Done()
			wire, err := s.exchange("POST", path+"/start", "", "", nil, releaseTestActor(sandboxWriter))
			var r rudySandboxRun
			if err != nil || wire.code != 202 || json.Unmarshal(wire.body, &r) != nil || r.ID != quote.ID || r.Status != "queued" {
				t.Errorf("start did not return the same queued run: %d %s (%v)", wire.code, wire.body, err)
			}
		}()
	}
	starts.Wait()
	queued := s.read(quote.ID)
	if queued.Usage.Held != 168640 || queued.ActualWorkerID != "" {
		t.Fatalf("unexpected queued exposure: %+v", queued)
	}
	s.want(204, "POST", sandboxNodePath(sandboxB)+"/claim", s.b, "", rudysandbox.Claim{ClaimID: "claim-b"})
	s.want(404, "POST", sandboxNodePath(sandboxB)+"/runs/"+quote.ID+"/finish", s.b, "", rudysandbox.Finish{Claim: rudysandbox.Claim{ClaimID: "claim-b"}})
	if busy := s.prepare(req); busy.Reason != "worker_busy" {
		t.Fatalf("second run could reserve Worker A: %+v", busy)
	}
	if blocked := s.prepare(sandboxRequest(sandboxB, 200000)); blocked.Reason != errCostBudget.Code {
		t.Fatalf("second Worker could exceed Project budget: %+v", blocked)
	}
	// Production model reservations share the Project monetary exposure.
	scope := Scope{WorkspaceID: sandboxWorkspace, ProjectID: sandboxProject}
	snapshot := consumerFixtureSnapshot(testAgent, "work", 1)
	snapshot.ProviderID, snapshot.ModelID = sandboxProviderID, sandboxModelID
	s.addConsumerAgent(snapshot)
	seedConsumerAgent(t, s.g.db, scope, snapshot.AgentID)
	s.g.workbenchDispatch = consumerFixturePublication{scope: {snapshot}}
	production := s.provision("production-node")
	s.want(200, "POST", "/nodes/production-node/register", production, "", map[string]any{
		"capabilities": []string{"work"}, "ready_model_ids": []string{sandboxModelID},
		"agent_resource_capabilities": resourceCapabilities(agentresources.MaxResolveBytes),
	})
	s.submit(s.key(scope.WorkspaceID, scope.ProjectID).Token, WorkbenchTaskSubmission{
		Target: WorkbenchTaskTarget{Type: "agent", ID: snapshot.AgentID}, Input: json.RawMessage(`{}`), IdempotencyKey: "normal-job",
	})
	s.claim(204, sandboxA, s.a, "normal-claim-forbidden")
	a := s.claimLoaded("production-node", production, "normal-claim")
	checkFault(t, s.want(409, "POST", "/nodes/production-node/attempts/"+a.AttemptID+"/model", production, "",
		map[string]any{"lease_version": a.LeaseVersion, "request_id": "normal-model", "request": json.RawMessage(`{"messages":[{"role":"user","content":"normal"}]}`)}), errCostBudget.Code)
	s.finish(200, "production-node", production, a, "failed", "")

	lost := &loseSandboxReply{}
	s.runner(sandboxA, s.a, lost)
	result := s.complete(quote.ID)
	if result.ActualWorkerID != sandboxA || result.Evidence != "passed" || !result.EvidenceCurrent ||
		result.MountedDraft == nil || *result.MountedDraft != quote.Draft || result.ToolMode != "stub" ||
		result.Cleanup.Worker != "released" || result.Cleanup.Gateway != "released" || result.Cleanup.External != "not_applicable" ||
		result.Usage.Requests != 2 || result.Usage.Known != 750 || result.Usage.Held != 0 || s.providerCalls.Load() != 2 ||
		!lost.claim.Load() || !lost.model.Load() {
		t.Fatalf("incorrect result or duplicate dispatch: %+v", result)
	}
	if result.Usage.InputTokens == nil || *result.Usage.InputTokens != 30 || result.Usage.OutputTokens == nil || *result.Usage.OutputTokens != 5 {
		t.Fatalf("incorrect measured tokens: %+v", result.Usage)
	}
	for _, a := range result.Cases[0].Assertions {
		if a.Outcome != "passed" {
			t.Fatalf("assertion not independently verified: %+v", a)
		}
	}
	s.releaseWant(200, "GET", path, "sandbox-view", nil)
	s.releaseWant(202, "POST", path+"/start", sandboxWriter, nil)
	var packed, answer bool
	if err := s.g.db.QueryRow(`SELECT execution_ciphertext IS NOT NULL,EXISTS(SELECT 1 FROM gateway_rudy_sandbox_calls
		WHERE run_id=$1 AND response_ciphertext IS NOT NULL) FROM gateway_rudy_sandbox_runs WHERE id=$1`, quote.ID).
		Scan(&packed, &answer); err != nil || packed || answer {
		t.Fatalf("execution data survived cleanup: %t/%t (%v)", packed, answer, err)
	}
	var events int
	if err := s.g.db.QueryRow(`SELECT count(*) FROM gateway_audit WHERE resource_id=$1 AND request_id=$2
		AND action IN ('sandbox.start','sandbox.claim','sandbox.finish')`, s.resource, quote.ID).Scan(&events); err != nil || events != 3 {
		t.Fatalf("audit did not link the start, claim and finish: %d (%v)", events, err)
	}

	req.Cases[0].Assertions = append(req.Cases[0].Assertions, rudysandbox.Assertion{Kind: "external_result", Expected: "test-site ticket"})
	external := s.prepare(req)
	s.releaseWant(202, "POST", s.path+"/runs/"+external.ID+"/start", sandboxWriter, nil)
	realSite := s.complete(external.ID)
	if realSite.Evidence != "not_verified" || realSite.Cases[0].Assertions[2].Outcome != "not_verified" ||
		realSite.Cases[0].Assertions[0].Outcome != "passed" {
		t.Fatalf("fixture evidence qualified as a real site result: %+v", realSite)
	}
	stale := s.prepare(req)
	draftPath := strings.TrimSuffix(s.path, "/sandbox") + "/draft"
	updated := s.settings
	updated.Name = "Updated display name"
	s.releaseWant(200, "PUT", draftPath, sandboxWriter, map[string]any{
		"base_revision": 0, "expected_draft_version": 1, "settings": updated, "change_reason_code": "rename",
	})
	if !s.read(quote.ID).EvidenceCurrent {
		t.Fatal("renaming the draft invalidated its execution evidence")
	}
	if rejected := unpack[rudySandboxRun](t, s.releaseWant(202, "POST", s.path+"/runs/"+stale.ID+"/start", sandboxWriter, nil)); rejected.Reason != "draft_changed" {
		t.Fatalf("stale preflight started after changing the draft: %+v", rejected)
	}
	updated.TextBody = "Changed prompt."
	s.releaseWant(200, "PUT", draftPath, sandboxWriter, map[string]any{
		"base_revision": 0, "expected_draft_version": 2, "settings": updated, "change_reason_code": "change_prompt",
	})
	if s.read(quote.ID).EvidenceCurrent {
		t.Fatal("changed content did not invalidate evidence")
	}
}

func TestPostgresRudySandboxRouting(t *testing.T) {
	s := newSandboxFixture(t, "skill")
	req := sandboxRequest("", 200000)
	req.ProviderModelRef = ProviderModelRef{}
	req.PreflightKey = "sandbox-auto-first-case"
	// A live Worker outside the isolation approvals must never be selected.
	unapproved := s.provision("sandbox-0")
	s.register("sandbox-0", unapproved)
	withoutWorker := req
	withoutWorker.PreflightKey = "no-sandbox-worker"
	if blocked := s.prepare(withoutWorker); blocked.Status != "not_verified" || blocked.Reason != reasonNoNode || blocked.WorkerID != "" {
		t.Fatalf("preflight selected an unapproved Worker: %+v", blocked)
	}
	s.register(sandboxB, s.b)

	policy := basicPolicy()
	policy.MaxConcurrency, policy.ModelRequestBudget = 4, 40
	policy.ModelIDs = []string{"a-disabled", "a-expensive", sandboxModelID}
	s.want(200, "PUT", sandboxProjectPath+"/policy", testAdmin, "", map[string]any{
		"expected_version": 1, "policy": policy, "limits": policy,
	})
	s.want(200, "PUT", providerAdminPath+"/"+sandboxProviderID+"/models/a-disabled", testAdmin, "", map[string]bool{"enabled": false})
	s.setModelPrice(sandboxProviderID, "a-expensive", 1, "30")

	pinned := req
	pinned.PreflightKey, pinned.WorkerID = "pinned-worker", sandboxA
	if blocked := s.prepare(pinned); blocked.Reason != "worker_offline" || blocked.WorkerID != sandboxA || blocked.AutoWorker || !blocked.AutoModel {
		t.Fatalf("automatic model selection replaced the pinned Worker: %+v", blocked)
	}
	pinned = req
	pinned.PreflightKey = "pinned-model"
	pinned.ProviderModelRef = ProviderModelRef{ProviderID: sandboxProviderID, ModelID: "a-expensive"}
	if blocked := s.prepare(pinned); blocked.Reason != "run_cost_cap_exceeded" || blocked.ModelID != pinned.ModelID || blocked.AutoModel || !blocked.AutoWorker {
		t.Fatalf("automatic Worker selection replaced the pinned model: %+v", blocked)
	}

	quote := s.prepare(req)
	if quote.Status != "prepared" || quote.WorkerID != sandboxB || quote.ModelID != sandboxModelID || quote.ProviderID != sandboxProviderID || !quote.AutoWorker || !quote.AutoModel ||
		quote.ActualWorkerID != "" || quote.Budget.Ceiling != 168640 || s.providerCalls.Load() != 0 {
		t.Fatalf("unexpected automatic quote: %+v", quote)
	}
	s.register(sandboxA, s.a)
	if replay := s.prepare(req); replay.ID != quote.ID || replay.WorkerID != quote.WorkerID || replay.ModelID != quote.ModelID {
		t.Fatalf("replayed preflight selected a new target: %+v", replay)
	}
	stale := req
	stale.PreflightKey = "stale-auto-route"
	staleQuote := s.prepare(stale)
	if staleQuote.Status != "prepared" || staleQuote.WorkerID != sandboxA {
		t.Fatalf("new preflight did not select the first eligible Worker: %+v", staleQuote)
	}
	s.beat("/nodes/"+sandboxA, s.a, map[string]bool{"draining": true})
	blocked := unpack[rudySandboxRun](t, s.releaseWant(202, "POST", s.path+"/runs/"+staleQuote.ID+"/start", sandboxWriter, nil))
	if blocked.Status != "not_verified" || blocked.Reason != "worker_draining" || blocked.WorkerID != sandboxA || blocked.ActualWorkerID != "" {
		t.Fatalf("confirmation changed the selected target: %+v", blocked)
	}

	s.runner(sandboxB, s.b, nil)
	s.releaseWant(202, "POST", s.path+"/runs/"+quote.ID+"/start", sandboxWriter, nil)
	result := s.complete(quote.ID)
	if result.ActualWorkerID != sandboxB || result.ModelID != sandboxModelID || result.Model.ProviderModelRef != quote.targetModel() || result.Evidence != "passed" ||
		!result.EvidenceCurrent || result.Usage.Requests != 2 || result.Usage.Known != 750 || s.providerCalls.Load() != 2 {
		t.Fatalf("unexpected automatic run result: %+v", result)
	}
	policy.ModelIDs = []string{"a-disabled"}
	s.want(200, "PUT", sandboxProjectPath+"/policy", testAdmin, "", map[string]any{"expected_version": 2, "policy": policy})
	req.PreflightKey = "no-eligible-model"
	if blocked := s.prepare(req); blocked.Status != "not_verified" || blocked.Reason != "no_eligible_model" || blocked.ModelID != "" {
		t.Fatalf("preflight selected a disabled or disallowed model: %+v", blocked)
	}
}

func TestPostgresRudySandboxTimeout(t *testing.T) {
	s := newSandboxFixture(t, "harness")
	s.register(sandboxA, s.a)
	req := sandboxRequest(sandboxA, 200000)
	req.Cases[0].Input = json.RawMessage(`{"case":"hold-provider"}`)
	run := s.prepare(req)
	s.releaseWant(202, "POST", s.path+"/runs/"+run.ID+"/start", sandboxWriter, nil)
	claim := rudysandbox.Claim{ClaimID: "fixture-claim-a"}
	path := sandboxNodePath(sandboxA)
	a := unpack[rudysandbox.Assignment](t, s.want(200, "POST", path+"/claim", s.a, "", claim))
	request, err := a.Chat(a.Cases[0])
	if err != nil {
		t.Fatal(err)
	}
	digest, err := rudysandbox.RequestDigest(request)
	if err != nil {
		t.Fatal(err)
	}
	target := path + "/runs/" + a.RunID
	checkFault(t, s.want(409, "POST", target+"/model", s.a, "", rudysandbox.ModelCall{Claim: claim, CaseID: a.Cases[0].ID, SHA256: strings.Repeat("0", 64)}), errSandboxRound.Code)
	model := rudysandbox.ModelCall{Claim: claim, CaseID: a.Cases[0].ID, SHA256: digest}
	response := make(chan wireResponse, 1)
	go func() {
		result, _ := s.exchange("POST", target+"/model", s.a, "", model)
		response <- result
	}()
	select {
	case <-s.providerStarted:
	case <-time.After(4 * time.Second):
		t.Fatal("the fixture model was never invoked")
	}
	checkFault(t, s.want(409, "POST", target+"/model", s.a, "", model), errModelPending.Code)
	if err := s.g.evaluationTx(context.Background(), func(op *operation) error {
		if _, err := op.exec(`UPDATE gateway_rudy_sandbox_runs SET deadline=$2 WHERE id=$1`, run.ID, op.now); err != nil {
			return err
		}
		return op.expireRudySandbox()
	}); err != nil {
		t.Fatal(err)
	}
	result := s.read(run.ID)
	if result.Status != "expired" || result.Evidence != "not_verified" || result.Usage.Held != 84320 || result.Usage.UnknownCalls != 1 ||
		result.Cleanup.Worker != "unconfirmed" || result.Cleanup.Gateway != "released" || s.providerCalls.Load() != 1 {
		t.Fatalf("expiry lost the evidence, charged twice or over-released: %+v", result)
	}
	select {
	case s.releaseProvider <- struct{}{}:
	case <-time.After(time.Second):
		t.Fatal("could not release the provider fixture")
	}
	checkFault(t, <-response, errStale.Code)
	s.want(200, "POST", target+"/finish", s.a, "", rudysandbox.Finish{Claim: claim, DraftSHA256: a.Draft.SHA256})
	if after := s.read(run.ID); after.Status != "expired" || after.Cleanup.Worker != "released" || after.Usage.Held != result.Usage.Held {
		t.Fatalf("late cleanup acknowledgments changed the execution result: %+v", after)
	}
}

func TestPostgresRudySandboxBrowser(t *testing.T) {
	python := os.Getenv("GATEWAY_RUDY_SANDBOX_PLAYWRIGHT")
	if python == "" {
		t.Skip("set GATEWAY_RUDY_SANDBOX_PLAYWRIGHT to a Python executable with Playwright")
	}
	if _, err := os.Stat("../../ui/admin/dist/index.html"); err != nil {
		t.Fatal("build the Admin UI before running the browser acceptance")
	}
	s := newSandboxFixture(t, "skill")
	s.register(sandboxA, s.a)
	s.runner(sandboxA, s.a, nil)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, python, "-I", filepath.Join("testdata", "rudy_sandbox_browser.py"), s.base, s.resource)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("Playwright failed (%v):\n%s", err, output)
	} else {
		t.Log(string(output))
	}
}
