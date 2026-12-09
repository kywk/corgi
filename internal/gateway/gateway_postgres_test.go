package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/internal/testdb"
)

const testAdmin = "local-gateway-test-admin"
const testAgent = "fixture-agent"
const testProvider = "fixture-provider"
const testModel = "assist"

type fixture struct {
	t             *testing.T
	config        Config
	base          string
	resourceHosts []AgentResourcePolicyHostApproval
}

func postgresFixture(t *testing.T) fixture {
	t.Helper()
	f := newPostgresFixture(t)
	f.base = f.start()
	return f
}

func newPostgresFixture(t *testing.T) fixture {
	t.Helper()
	dsn := testdb.New(t)
	return fixture{t: t, config: Config{
		DatabaseURL: dsn, BootstrapToken: testAdmin, EncryptionKey: bytes.Repeat([]byte{7}, 32),
		HeartbeatInterval: time.Second, LeaseTTL: 3 * time.Second,
		Identity: func(r *http.Request) (Identity, error) {
			if r.Header.Get("X-Test-Host-Session") == "verified-project-session" {
				return Identity{WorkspaceID: "alpha", ProjectID: "qa", UserID: "alice"}, nil
			}
			return Identity{}, nil
		},
	}}
}

func (f fixture) start() string {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	app, err := OpenWithAdmin(ctx, f.config, f.adminConfig())
	if err != nil {
		f.t.Fatal(err)
	}
	server := httptest.NewServer(app.Handler())
	f.t.Cleanup(func() {
		server.Close()
		app.Close()
	})
	return server.URL
}

type wireResponse struct {
	code int
	body []byte
}

func (f fixture) exchange(method, path, token, user string, body any, configure ...func(*http.Request)) (wireResponse, error) {
	return f.exchangeAt(method, "/v1"+path, token, user, body, configure...)
}

func (f fixture) exchangeAt(method, path, token, user string, body any, configure ...func(*http.Request)) (wireResponse, error) {
	var data []byte
	if body != nil {
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			return wireResponse{}, err
		}
	}
	request, err := http.NewRequest(method, f.base+path, bytes.NewReader(data))
	if err != nil {
		return wireResponse{}, err
	}
	if strings.HasPrefix(token, testAdminPrefix) {
		// A host-asserted administrator: the fixture's AdminIdentityProvider reads this header.
		request.Header.Set("X-Test-Admin", token)
	} else if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	} else {
		request.Header.Set("X-Test-Host-Session", "verified-project-session")
	}
	if user != "" {
		request.Header.Set("X-Gateway-User-ID", user)
	}
	request.Header.Set("Content-Type", "application/json")
	for _, configureRequest := range configure {
		configureRequest(request)
	}
	client := &http.Client{Timeout: 5 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return wireResponse{}, err
	}
	defer response.Body.Close()
	value, err := io.ReadAll(response.Body)
	return wireResponse{response.StatusCode, value}, err
}

func (f fixture) want(code int, method, path, token, user string, body any) wireResponse {
	f.t.Helper()
	got, err := f.exchange(method, path, token, user, body)
	if err != nil {
		f.t.Fatal(err)
	}
	if got.code != code {
		f.t.Fatalf("%s %s: got %d, want %d: %s", method, path, got.code, code, got.body)
	}
	return got
}

func unpack[T any](t *testing.T, r wireResponse) T {
	t.Helper()
	var payload T
	if err := json.Unmarshal(r.body, &payload); err != nil {
		t.Fatal(err)
	}
	return payload
}

func checkFault(t *testing.T, r wireResponse, code string) {
	t.Helper()
	out := unpack[map[string]apiError](t, r)
	if out["error"].Code != code {
		t.Fatalf("expected %s, got %s", code, r.body)
	}
}

func (f fixture) project(id string, policy, limits Policy, projects ...string) {
	f.t.Helper()
	f.want(201, "POST", "/admin/workspaces", testAdmin, "", map[string]any{"id": id, "name": id})
	for _, project := range projects {
		f.want(201, "POST", "/admin/workspaces/"+id+"/projects", testAdmin, "", map[string]any{
			"id": project, "name": project, "background": "frozen context", "policy": policy, "limits": limits,
		})
	}
}

func (f fixture) addAgent(id, capability, route string, requests int64, tools ...string) {
	f.t.Helper()
	snapshot := consumerFixtureSnapshot(id, capability, requests)
	snapshot.ModelRoute, snapshot.Tools = route, tools
	f.addConsumerAgent(snapshot)
}

func (f fixture) assignAgent(workspace, project, agent string) {
	f.t.Helper()
	f.want(200, "PUT", releaseProjectPath(Scope{WorkspaceID: workspace, ProjectID: project})+"/agents/"+agent,
		testAdmin, "", map[string]bool{"allow_project_customization": false})
}

func (f fixture) gatewayModel(workspace string, enabled bool) {
	f.t.Helper()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/models" {
			http.NotFound(w, r)
			return
		}
		writeReply(w, respond(200, map[string]any{"data": []map[string]string{{"id": testModel}}}))
	}))
	f.t.Cleanup(provider.Close)
	model := ea5SetupOpenAIModel(f.t, f, testProvider, provider.URL, "fixture-credential", testModel, []string{routeGateway}, nil)
	if !enabled {
		f.want(200, "PUT", providerAdminPath+"/"+model.ProviderID+"/models/"+model.ModelID, testAdmin, "", map[string]bool{"enabled": false})
	}
	f.grantProvider(workspace, model.ProviderID)
}

func (f fixture) grantProvider(workspace, provider string) {
	f.t.Helper()
	f.want(200, "PUT", "/admin/workspaces/"+workspace+"/provider-grants/"+provider, testAdmin, "", map[string]bool{
		"enabled": true,
	})
}

type issuedKey struct {
	Key   ProjectKey `json:"key"`
	Token string     `json:"token"`
}

const testAdminPrefix = "test-admin|"

// testAdminIdentity maps the X-Test-Admin header "test-admin|<role>|<workspace>"
// to one named human with a single role assignment, like a host-provided identity.
func testAdminIdentity(r *http.Request) (AdminIdentity, error) {
	parts := strings.Split(r.Header.Get("X-Test-Admin"), "|")
	if len(parts) != 3 {
		return AdminIdentity{}, nil
	}
	id := "test-" + strings.ReplaceAll(parts[1], " ", "-") + "-" + parts[2]
	return AdminIdentity{
		Actor:       Actor{Kind: "human", ID: id},
		Assignments: []RoleAssignment{{ID: id, Role: parts[1], Scope: Scope{WorkspaceID: parts[2]}}},
	}, nil
}

// workspaceAdmin returns a token for a host-asserted workspace admin of the Workspace.
func (f fixture) workspaceAdmin(workspace string) string {
	return testAdminPrefix + workbenchWorkspaceAdmin + "|" + workspace
}

func (f fixture) key(workspace, project string) issuedKey {
	f.t.Helper()
	return f.scopeKey(workspace, project)
}

func (f fixture) scopeKey(workspace, project string, fields ...func(map[string]any)) issuedKey {
	f.t.Helper()
	body := map[string]any{
		"name":           "fixture",
		"environment":    keyEnvironmentNonProd,
		"owner_actor_id": "test-owner",
		"owning_team":    "test-team",
		"description":    "fixture",
	}
	for _, set := range fields {
		set(body)
	}
	return unpack[issuedKey](f.t, f.want(201, "POST",
		"/admin/workspaces/"+workspace+"/projects/"+project+"/keys", testAdmin, "", body))
}

// node issues a worker node authorized for every Project of the named Workspaces.
func (f fixture) node(id, mode string, workspaces ...string) string {
	f.t.Helper()
	var projects []NodeProject
	for _, workspace := range workspaces {
		listed := unpack[struct {
			Projects []struct {
				ID string `json:"id"`
			} `json:"projects"`
		}](f.t, f.want(200, "GET", "/admin/workspaces/"+workspace+"/projects", testAdmin, "", nil))
		for _, p := range listed.Projects {
			projects = append(projects, NodeProject{WorkspaceID: workspace, ProjectID: p.ID})
		}
	}
	wire := f.want(201, "POST", "/admin/nodes", testAdmin, "", map[string]any{
		"id": id, "name": id, "kind": "worker", "mode": mode, "pool_id": "shared", "capacity": 1, "projects": projects,
	})
	token := unpack[map[string]json.RawMessage](f.t, wire)["token"]
	var value string
	if err := json.Unmarshal(token, &value); err != nil {
		f.t.Fatal(err)
	}
	f.want(200, "POST", "/nodes/"+id+"/register", value, "", map[string]any{
		"capabilities": []string{"work"}, "ready_model_ids": []string{"assist"},
		"agent_resource_capabilities": resourceCapabilities(agentresources.MaxResolveBytes),
	})
	return value
}

func (f fixture) submit(token string, input WorkbenchTaskSubmission) string {
	f.t.Helper()
	return unpack[map[string]string](f.t, f.want(202, "POST", "/tasks", token, "alice", input))["task_id"]
}

func (f fixture) task(token, id string) Task {
	f.t.Helper()
	return unpack[workbenchDispatchTaskView](f.t, f.want(200, "GET", "/tasks/"+id, token, "alice", nil)).Task
}

func (f fixture) adminTask(id string) Task {
	f.t.Helper()
	return unpack[Task](f.t, f.want(200, "GET", "/admin/tasks/"+id, testAdmin, "", nil))
}

func (f fixture) claim(code int, node, token, id string) assignment {
	f.t.Helper()
	response := f.want(code, "POST", "/nodes/"+node+"/claim", token, "", map[string]string{"request_id": id})
	if code != 200 {
		return assignment{}
	}
	return unpack[map[string]assignment](f.t, response)["assignment"]
}

func (f fixture) claimLoaded(node, token, id string) assignment {
	f.t.Helper()
	a := f.claim(200, node, token, id)
	f.loadTaskResources(node, token, a)
	return a
}

func (f fixture) loadTaskResources(node, token string, a assignment) {
	f.t.Helper()
	if a.PolicyAgentResources == nil {
		f.t.Fatal("claimed task did not provide a v2 resource manifest")
	}
	f.want(200, "POST", "/nodes/"+node+"/attempts/"+a.AttemptID+"/agent-resources/loaded", token, "", map[string]any{
		"lease_version": a.LeaseVersion, "event_id": "fixture-load", "status": "loaded",
		"manifest_sha256": a.PolicyAgentResources.ManifestSHA256, "policy_snapshot_digest": a.PolicyAgentResources.PolicySnapshotDigest,
	})
}

func (f fixture) finish(code int, node, token string, a assignment, status, ref string) wireResponse {
	f.t.Helper()
	return f.want(code, "POST", "/nodes/"+node+"/attempts/"+a.AttemptID+"/finish", token, "", map[string]any{
		"lease_version": a.LeaseVersion, "reclaimed": true, "status": status, "result_ref": ref,
	})
}

func basicPolicy() Policy {
	return Policy{
		Capabilities: []string{"work"}, Tools: []string{"records.read"},
		ResourcePools: []string{"shared"}, MaxConcurrency: 1, ModelIDs: []string{"assist"},
	}
}

func taskInput(key string) WorkbenchTaskSubmission {
	return WorkbenchTaskSubmission{
		Target:         WorkbenchTaskTarget{Type: "agent", ID: testAgent},
		Input:          json.RawMessage(`{"x":"synthetic-task","y":1}`),
		IdempotencyKey: key,
	}
}

func TestPostgresAdminScopeCreateConflict(t *testing.T) {
	f := postgresFixture(t)
	f.project("alpha", Policy{}, Policy{})
	for _, test := range []struct {
		name string
		path string
	}{
		{"workspace", "/admin/workspaces"},
		{"project", "/admin/workspaces/alpha/projects"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := f
			f.t = t
			start := make(chan struct{})
			responses := make(chan wireResponse, 2)
			for _, name := range []string{"First", "Second"} {
				go func() {
					<-start
					response, err := f.exchange(http.MethodPost, test.path, testAdmin, "", map[string]string{"id": "shared", "name": name})
					if err != nil {
						t.Error(err)
					}
					responses <- response
				}()
			}
			close(start)
			created, rejected := <-responses, <-responses
			if rejected.code == http.StatusCreated {
				created, rejected = rejected, created
			}
			if created.code != http.StatusCreated || rejected.code != http.StatusConflict {
				t.Fatalf("concurrent create statuses: got %d and %d, want 201 and 409", created.code, rejected.code)
			}
			checkFault(t, rejected, "invalid_state")
			type scopeResource struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			}
			winner := unpack[scopeResource](t, created)
			stored := unpack[scopeResource](t, f.want(200, "GET", test.path+"/shared", testAdmin, "", nil))
			if stored != winner {
				t.Fatalf("stored scope = %+v, want the successful creation %+v", stored, winner)
			}
		})
	}
}

func TestPostgresProjectBoundary(t *testing.T) {
	scope := Scope{WorkspaceID: "alpha", ProjectID: "qa"}
	projectPath := releaseProjectPath(scope)
	snapshot := consumerFixtureSnapshot(testAgent, "work", 1)
	snapshot.Tools = []string{"records.read"}
	f := pw06Start(newPostgresFixture(t).withResourceHosts(routeGateway, []Scope{scope}, "shared-node"),
		consumerFixturePublication{scope: {snapshot}})
	aPolicy, bPolicy := basicPolicy(), basicPolicy()
	aPolicy.ModelRequestBudget = 10
	f.project("alpha", aPolicy, aPolicy, "qa", "ops")
	f.project("beta", bPolicy, bPolicy, "qa")
	f.gatewayModel("alpha", true)
	f.addConsumerAgent(snapshot)
	f.assignAgent("alpha", "qa", testAgent)
	aKey := f.key("alpha", "qa")
	aOps := f.key("alpha", "ops").Token
	bKey := f.key("beta", "qa").Token
	projectAdmin := f.workspaceAdmin("alpha")
	checkFault(t, f.want(403, "GET", "/admin/workspaces/alpha/projects", aKey.Token, "alice", nil), "forbidden")
	checkFault(t, f.want(404, "GET", "/admin/workspaces/beta/projects/qa", projectAdmin, "", nil), "not_found")
	over := aPolicy
	over.MaxConcurrency++
	checkFault(t, f.want(403, "PUT", projectPath+"/policy", projectAdmin, "", map[string]any{
		"expected_version": 1, "policy": over,
	}), "policy_denied")
	input := taskInput("dedupe")
	id := f.submit(aKey.Token, input)
	input.Input = json.RawMessage(`{"y":1,"x":"synthetic-task"}`)
	if same := f.submit(aKey.Token, input); same != id {
		t.Fatalf("same request returned %s instead of %s", same, id)
	}
	input.Input = json.RawMessage(`null`)
	checkFault(t, f.want(409, "POST", "/tasks", aKey.Token, "alice", input), "idempotency_conflict")
	for _, caller := range []struct{ token, user string }{
		{aKey.Token, "mallory"}, {aOps, "alice"}, {bKey, "alice"},
	} {
		checkFault(t, f.want(404, "GET", "/tasks/"+id, caller.token, caller.user, nil), "not_found")
		checkFault(t, f.want(404, "POST", "/tasks/"+id+"/cancel", caller.token, caller.user, nil), "not_found")
	}
	// Consumer reads require a Project Key even with a host session.
	checkFault(t, f.want(401, "GET", "/tasks/"+id, "", "untrusted-header", nil), "unauthenticated")
	node := f.node("shared-node", "managed", "alpha", "beta")
	a := f.claimLoaded("shared-node", node, "isolation")
	if a.TaskID != id || a.Background != "frozen context" || a.PolicyVersion != 1 {
		t.Fatalf("assignment lacks its frozen scope: %+v", a)
	}
	toolPath := "/nodes/shared-node/attempts/" + a.AttemptID + "/tool-grants"
	args := map[string]string{"record": "synthetic-private-record"}
	wire := map[string]any{"lease_version": a.LeaseVersion, "call_id": "read-1", "tool_id": "records.read", "arguments": args}
	grant := unpack[ToolGrant](t, f.want(200, "POST", toolPath, node, "", wire))
	if again := unpack[ToolGrant](t, f.want(200, "POST", toolPath, node, "", wire)); grant.ID != again.ID {
		t.Fatal("tool grant request was executed twice")
	}
	consumePath := "/tool-grants/" + grant.ID + "/consume"
	for _, token := range []string{aOps, bKey} {
		checkFault(t, f.want(404, "POST", consumePath, token, "alice", map[string]any{"arguments": args}), "not_found")
	}
	checkFault(t, f.want(409, "POST", consumePath, aKey.Token, "alice",
		map[string]any{"arguments": map[string]string{"record": "modified"}}), "idempotency_conflict")
	f.want(200, "POST", consumePath, aKey.Token, "alice", map[string]any{"arguments": args})
	checkFault(t, f.want(409, "POST", consumePath, aKey.Token, "alice", map[string]any{"arguments": args}), "invalid_state")
	wire["call_id"], wire["tool_id"] = "write", "records.write"
	checkFault(t, f.want(403, "POST", toolPath, node, "", wire), "policy_denied")
	wire["call_id"], wire["tool_id"] = "read-2", "records.read"
	late := unpack[ToolGrant](t, f.want(200, "POST", toolPath, node, "", wire))

	newKey := unpack[issuedKey](t, f.want(201, "POST", projectPath+"/keys/"+aKey.Key.ID+"/rotate",
		projectAdmin, "", nil))
	f.want(200, "GET", "/tasks/"+id, newKey.Token, "alice", nil)
	f.want(204, "DELETE", projectPath+"/keys/"+aKey.Key.ID, projectAdmin, "", nil)
	checkFault(t, f.want(401, "GET", "/tasks/"+id, aKey.Token, "alice", nil), "unauthenticated")
	checkFault(t, f.want(403, "POST", "/tool-grants/"+late.ID+"/consume", newKey.Token, "alice",
		map[string]any{"arguments": args}), "policy_denied")
	checkFault(t, f.finish(409, "shared-node", node, a, "succeeded", "ref:late"), "stale_lease")
	f.finish(200, "shared-node", node, a, "cancelled", "")
	if got := f.task(newKey.Token, id); got.Status != "cancelled" || got.ReasonCode != "policy_revoked" {
		t.Fatalf("key revocation did not fence the active attempt: %+v", got)
	}
	audit := f.want(200, "GET", "/admin/audit?workspace_id=alpha&project_id=qa", testAdminPrefix+workbenchAudit+"|alpha", "", nil)
	if bytes.Contains(audit.body, []byte(args["record"])) || bytes.Contains(audit.body, []byte(aKey.Token)) {
		t.Fatal("audit included a tool argument or key")
	}
	events := unpack[map[string][]AuditEvent](t, audit)["events"]
	var allowed, denied bool
	for _, event := range events {
		if event.WorkspaceID != "alpha" || event.ProjectID != "qa" {
			t.Fatalf("project audit leaked %q", event.ProjectID)
		}
		if event.AttemptID == a.AttemptID && event.UserID == "alice" && event.PolicyVersion == 1 {
			allowed = allowed || (event.Action == "tool.consume" && event.ToolID == "records.read" && event.Outcome == "ok")
			denied = denied || (event.Action == "tool.grant" && event.ToolID == "records.write" && event.Outcome == "policy_denied")
		}
	}
	if !allowed || !denied {
		t.Fatal("audit lacks grant scope and outcomes")
	}
	oldPoolTask := f.submit(newKey.Token, taskInput("bound-to-old-pool"))
	aPolicy.ResourcePools = []string{"shared", "alternate"}
	policyChange := map[string]any{"expected_version": 1, "policy": aPolicy, "limits": aPolicy}
	f.want(200, "PUT", projectPath+"/policy", testAdmin, "", policyChange)
	checkFault(t, f.want(409, "PUT", projectPath+"/policy", testAdmin, "", policyChange), "version_conflict")
	f.want(200, "PUT", "/admin/nodes/shared-node", testAdmin, "", map[string]any{
		"name": "shared-node", "kind": "worker", "mode": "managed", "pool_id": "alternate",
		"capacity": 1, "projects": []NodeProject{{WorkspaceID: "alpha", ProjectID: "qa"}, {WorkspaceID: "beta", ProjectID: "qa"}},
	})
	f.claim(204, "shared-node", node, "old-pool-mismatch")
	if task := f.task(newKey.Token, oldPoolTask); task.Status != "queued" || task.ReasonCode != "no_eligible_node" {
		t.Fatalf("older task acquired a pool outside its snapshot: %+v", task)
	}
	newPoolTask := f.submit(newKey.Token, taskInput("new-pool"))
	allowedPool := f.claimLoaded("shared-node", node, "new-pool-match")
	if allowedPool.TaskID != newPoolTask || allowedPool.PolicyVersion != 2 {
		t.Fatalf("current task did not use its granted pool: %+v", allowedPool)
	}
	f.finish(200, "shared-node", node, allowedPool, "succeeded", "ref:new-pool")
}

func TestPostgresSchedulingAndReclamation(t *testing.T) {
	f := newPostgresFixture(t)
	f.config.LeaseTTL = 30 * time.Second
	alphaScope := Scope{WorkspaceID: "alpha", ProjectID: "qa"}
	betaScope := Scope{WorkspaceID: "beta", ProjectID: "qa"}
	metered := consumerFixtureSnapshot("metered", "work", 2)
	metered.ModelID = "metered-model"
	plainSnapshot := consumerFixtureSnapshot(testAgent, "work", 1)
	publication := consumerFixturePublication{alphaScope: {metered}, betaScope: {plainSnapshot}}
	f = f.withResourceHosts(routeGateway, []Scope{alphaScope, betaScope}, "node")
	f, other := pw06Start(f, publication), pw06Start(f, publication)
	policy, limits := basicPolicy(), basicPolicy()
	policy.ModelRequestBudget, limits.ModelRequestBudget = 3, 6
	policy.ModelIDs, limits.ModelIDs = []string{"assist", metered.ModelID}, []string{"assist", metered.ModelID}
	f.project("alpha", policy, limits, "qa")
	f.project("beta", policy, limits, "qa")
	db := f.releaseDB()
	const providerKey = "synthetic-provider-credential"
	var invocations atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			fmt.Fprint(w, `{"data":[{"id":"assist"},{"id":"metered-model"}]}`)
			return
		}
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || string(body["model"]) != `"metered-model"` ||
			r.Header.Get("Authorization") != "Bearer "+providerKey {
			t.Error("proxy did not set the configured model and credential")
		}
		if invocations.Add(1) == 2 {
			http.Error(w, providerKey, http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"fixture"}}]}`)
	}))
	defer provider.Close()
	model := ea5SetupOpenAIModel(t, f, metered.ProviderID, provider.URL, providerKey, metered.ModelID, []string{routeGateway}, nil)
	for _, scope := range []Scope{alphaScope, betaScope} {
		f.want(200, "PUT", "/admin/workspaces/"+scope.WorkspaceID+"/provider-grants/"+model.ProviderID, testAdmin, "", map[string]bool{"enabled": true})
	}
	f.addConsumerAgent(metered)
	f.addConsumerAgent(plainSnapshot)
	seedConsumerAgent(t, db, alphaScope, "metered")
	seedConsumerAgent(t, db, betaScope, testAgent)
	alpha, beta := f.key("alpha", "qa").Token, f.key("beta", "qa").Token
	node := f.node("node", "managed", "alpha", "beta")
	self := f.node("external", "self_managed", "alpha")
	modeled := taskInput("model-task")
	modeled.Target.ID = "metered"
	modelTask := f.submit(alpha, modeled)
	plain := f.submit(beta, taskInput("plain-task"))
	if reason := f.task(alpha, modelTask).ReasonCode; reason != "model_not_ready" {
		t.Fatalf("expected the metered model to wait for node readiness, got %q", reason)
	}
	f.claim(204, "external", self, "self-before-config")

	var claims [2]wireResponse
	var errs [2]error
	var concurrent sync.WaitGroup
	for i, instance := range []fixture{f, other} {
		concurrent.Add(1)
		go func() {
			defer concurrent.Done()
			claims[i], errs[i] = instance.exchange("POST", "/nodes/node/claim", node, "",
				map[string]string{"request_id": fmt.Sprintf("race-%d", i)})
		}()
	}
	concurrent.Wait()
	var assigned assignment
	for i, response := range claims {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
		if response.code == 200 && assigned.AttemptID == "" {
			assigned = unpack[map[string]assignment](t, response)["assignment"]
		} else if response.code != 204 {
			t.Fatalf("more than one claimant held the last seat: %d %s", response.code, response.body)
		}
	}
	if assigned.TaskID != plain {
		t.Fatalf("a blocked head of line prevented dispatch of %s: %+v", plain, assigned)
	}
	f.want(200, "POST", "/tasks/"+plain+"/cancel", beta, "alice", nil)
	if task := other.task(beta, plain); task.Status != "cancelling" {
		t.Fatalf("cancel was not persisted across servers: %+v", task)
	}
	f.finish(404, "external", self, assigned, "cancelled", "")
	checkFault(t, f.finish(409, "node", node, assigned, "succeeded", "ref:late"), "stale_lease")

	f.claim(204, "external", self, "self-after-config")
	f.claim(204, "node", node, "reclaim-required")
	const nodePath = "/nodes/node"
	beat := unpack[nodeHeartbeat](t, f.beat(nodePath, node, map[string][]string{"ready_model_ids": {"assist", metered.ModelID}}))
	if len(beat.Assignments) != 1 || !beat.Assignments[0].CancelRequested || beat.Assignments[0].AssignmentWork != nil {
		t.Fatalf("missing cancellation directive or task data exposed: %+v", beat)
	}
	f.finish(200, "node", node, assigned, "cancelled", "")
	other.finish(200, "node", node, assigned, "cancelled", "")

	a := f.claimLoaded("node", node, "model-claim")
	if a.TaskID != modelTask || a.ModelRequests != 2 {
		t.Fatalf("unexpected modeled assignment: %+v", a)
	}
	replay := other.claim(200, "node", node, "model-claim")
	if replay.AttemptID != a.AttemptID {
		t.Fatalf("claim replay returned a different attempt: %+v", replay)
	}
	modelPath := "/nodes/node/attempts/" + a.AttemptID + "/model"
	call := modelCall{Version: a.LeaseVersion, RequestID: "one", Request: json.RawMessage(`{"messages":[{"role":"user","content":"fixture"}],"model":"ignored"}`)}
	f.want(200, "POST", modelPath, node, "", call)
	other.want(200, "POST", modelPath, node, "", call)
	call.RequestID = "two"
	policy.ModelRequestBudget = 1
	const projectPath = "/admin/workspaces/alpha/projects/qa"
	f.want(200, "PUT", projectPath+"/policy", testAdmin, "", map[string]any{"expected_version": 1, "policy": policy})
	checkFault(t, f.want(409, "POST", modelPath, node, "", call), "model_budget_exhausted")
	policy.ModelRequestBudget = 3
	f.want(200, "PUT", projectPath+"/policy", testAdmin, "", map[string]any{"expected_version": 2, "policy": policy})
	failed := f.want(502, "POST", modelPath, node, "", call)
	checkFault(t, failed, "model_provider_failed")
	if bytes.Contains(failed.body, []byte(providerKey)) {
		t.Fatal("provider error leaked a model credential")
	}
	other.want(502, "POST", modelPath, node, "", call)
	call.RequestID = "three"
	checkFault(t, f.want(409, "POST", modelPath, node, "", call), "model_budget_exhausted")
	if invocations.Load() != 2 {
		t.Fatalf("model request limit or idempotency failed: %d provider calls", invocations.Load())
	}
	f.finish(200, "node", node, a, "waiting_input", "ref:question")
	other.finish(200, "node", node, a, "waiting_input", "ref:question")
	project := unpack[Project](t, other.want(200, "GET", projectPath, testAdmin, "", nil))
	if project.ModelRequestsUsed != 2 || project.ModelRequestsReserved != 0 {
		t.Fatalf("attempt did not settle exactly once: %+v", project)
	}
	resume := map[string]any{"input": "synthetic-reply", "idempotency_key": "resume-once"}
	f.want(404, "POST", "/tasks/"+modelTask+"/resume", alpha, "other", resume)
	f.want(202, "POST", "/tasks/"+modelTask+"/resume", alpha, "alice", resume)
	if task := other.task(alpha, modelTask); task.ReasonCode != "model_budget_exhausted" {
		t.Fatalf("project budget was not applied after settlement: %+v", task)
	}

	policy.ModelRequestBudget = 6
	f.want(200, "PUT", projectPath+"/policy", testAdmin, "", map[string]any{"expected_version": 3, "policy": policy})
	lease := unpack[ResourceLease](t, f.want(201, "POST", "/resources/leases", beta, "alice", map[string]string{
		"node_id": "node", "idempotency_key": "domain-resource",
	}))
	if task := f.task(alpha, modelTask); task.ReasonCode != "capacity_exhausted" {
		t.Fatalf("domain lease did not share the physical seat: %+v", task)
	}
	f.claim(204, "node", node, "while-domain-lease")
	release := map[string]any{"lease_version": lease.LeaseVersion, "reclaimed": true}
	f.want(404, "POST", "/resources/leases/"+lease.ID+"/release", alpha, "alice", release)
	f.want(200, "POST", "/resources/leases/"+lease.ID+"/release", beta, "alice", release)
	continued := other.claimLoaded("node", node, "resume-claim")
	if continued.TaskID != modelTask || continued.AttemptID == a.AttemptID || continued.LeaseVersion != a.LeaseVersion+1 ||
		continued.PriorResultRef != "ref:question" || string(continued.ResumeInput) != `"synthetic-reply"` {
		t.Fatalf("resume did not create a fenced attempt with the right input: %+v", continued)
	}
	f.want(202, "POST", "/tasks/"+modelTask+"/resume", alpha, "alice", resume)
	checkFault(t, f.finish(409, "node", node, a, "succeeded", "ref:obsolete"), "stale_lease")
	releaseExec(t, db, `UPDATE gateway_attempts SET expires_at=clock_timestamp() WHERE id=$1`, continued.AttemptID)
	if task := f.task(alpha, modelTask); task.Status != "cancelling" || task.ReasonCode != "lease_expired" {
		t.Fatalf("expired attempt was not fenced: %+v", task)
	}
	finishAfterExpiry := f.finish(409, "node", node, continued, "succeeded", "ref:expired")
	checkFault(t, finishAfterExpiry, "stale_lease")
	beat = unpack[nodeHeartbeat](t, other.beat(nodePath, node, nil))
	if len(beat.Assignments) != 1 || !beat.Assignments[0].CancelRequested {
		t.Fatalf("reconnection lost the unreclaimed attempt: %+v", beat)
	}
	next := f.submit(beta, taskInput("after-reclaim"))
	f.claim(204, "node", node, "still-occupied")
	f.finish(200, "node", node, continued, "cancelled", "")
	final := f.claimLoaded("node", node, "after-reclaim")
	if final.TaskID != next {
		t.Fatalf("reclamation did not return the physical seat: %+v", final)
	}
	f.finish(200, "node", node, final, "succeeded", "ref:done")

	// A reopened Gateway reads the persisted result and settled reservations.
	restarted := f
	restarted.base = restarted.start()
	if task := restarted.task(beta, next); task.Status != "succeeded" || task.ResultRef != "ref:done" {
		t.Fatalf("Gateway reopen lost history: %+v", task)
	}
	project = unpack[Project](t, restarted.want(200, "GET", projectPath, testAdmin, "", nil))
	if project.ModelRequestsUsed != 2 || project.ModelRequestsReserved != 0 {
		t.Fatalf("expired attempt reservation was not settled: %+v", project)
	}
}

func TestPostgresSharedPoolAcrossNodes(t *testing.T) {
	f := newPostgresFixture(t)
	f.config.LeaseTTL = 30 * time.Second
	publication := consumerFixturePublication{
		{WorkspaceID: "alpha", ProjectID: "qa"}: {consumerFixtureSnapshot("domain-work", "domain-work", 1)},
		{WorkspaceID: "beta", ProjectID: "qa"}:  {consumerFixtureSnapshot("generic-work", "generic-work", 1)},
	}
	f = f.withResourceHosts(routeGateway, []Scope{{WorkspaceID: "alpha", ProjectID: "qa"}}, "domain").
		withResourceHosts(routeGateway, []Scope{{WorkspaceID: "beta", ProjectID: "qa"}}, "generic")
	f, other := pw06Start(f, publication), pw06Start(f, publication)
	db := f.releaseDB()
	type participant struct {
		gateway                     fixture
		project, node, capability   string
		projectKey, nodeKey, taskID string
	}
	parties := []participant{
		{gateway: f, project: "alpha", node: "domain", capability: "domain-work"},
		{gateway: other, project: "beta", node: "generic", capability: "generic-work"},
	}
	for i := range parties {
		p := &parties[i]
		policy := basicPolicy()
		policy.Capabilities = []string{p.capability}
		policy.ModelRequestBudget = 10
		f.project(p.project, policy, policy, "qa")
		scope := Scope{WorkspaceID: p.project, ProjectID: "qa"}
		seedConsumerModel(t, db, scope.WorkspaceID, ProviderModelRef{ProviderID: "fixture-provider", ModelID: "assist"})
		f.addConsumerAgent(publication[scope][0])
		seedConsumerAgent(t, db, scope, p.capability)
		p.projectKey = seedConsumerKey(t, db, scope, "").Token
		p.nodeKey = f.node(p.node, "managed", p.project)
		f.want(200, "POST", "/nodes/"+p.node+"/register", p.nodeKey, "", map[string]any{
			"capabilities": []string{p.capability}, "ready_model_ids": []string{testModel},
			"agent_resource_capabilities": resourceCapabilities(agentresources.MaxResolveBytes),
		})
		task := taskInput("shared-pool-task")
		task.Target.ID = p.capability
		p.taskID = f.submit(p.projectKey, task)
	}
	alpha, beta := parties[0], parties[1]
	poolPath := "/admin/resource-pools/shared"
	projectAdmin := f.workspaceAdmin("alpha")
	checkFault(t, f.want(403, "PUT", poolPath, projectAdmin, "", map[string]int{"capacity": 1}), "forbidden")

	reserve := func(p participant, key string, status int) wireResponse {
		t.Helper()
		return p.gateway.want(status, "POST", "/resources/leases", p.projectKey, "alice", map[string]string{
			"node_id": p.node, "idempotency_key": key,
		})
	}
	checkBlocked := func(p participant) {
		t.Helper()
		if task := p.gateway.task(p.projectKey, p.taskID); task.Status != "queued" || task.ReasonCode != "capacity_exhausted" {
			t.Fatalf("pool did not block the other Project task: %+v", task)
		}
		nodes := unpack[map[string][]Node](t, f.want(200, "GET", "/admin/nodes", testAdmin, "", nil))["nodes"]
		for _, node := range nodes {
			if node.ID == p.node && node.Status == "busy" && node.AvailableSlots == 0 {
				return
			}
		}
		t.Fatalf("pool availability is incorrect for %s: %+v", p.node, nodes)
	}
	updateNode := func(p participant, pool string, enabled bool) {
		t.Helper()
		f.want(200, "PUT", "/admin/nodes/"+p.node, testAdmin, "", map[string]any{
			"name": p.node, "kind": "worker", "mode": "managed", "pool_id": pool,
			"capacity": 1, "projects": []NodeProject{{WorkspaceID: p.project, ProjectID: "qa"}}, "enabled": enabled,
		})
	}

	lease := unpack[ResourceLease](t, reserve(alpha, "before-cap", 201))
	unlimited := unpack[resourcePool](t, f.want(200, "GET", poolPath, testAdmin, "", nil))
	if unlimited.Capacity != nil || unlimited.AvailableSlots != nil || unlimited.OccupiedSlots != 1 ||
		beta.gateway.task(beta.projectKey, beta.taskID).ReasonCode != "" {
		t.Fatalf("unconfigured pool changed existing scheduling: %+v", unlimited)
	}
	capped := unpack[resourcePool](t, f.want(200, "PUT", poolPath, testAdmin, "", map[string]int{"capacity": 1}))
	if capped.Capacity == nil || *capped.Capacity != 1 || capped.AvailableSlots == nil ||
		*capped.AvailableSlots != 0 || capped.OccupiedSlots != 1 {
		t.Fatalf("pool did not count the existing external lease: %+v", capped)
	}
	checkBlocked(beta)
	updateNode(alpha, "shared", false)
	resourcePath := "/resources/leases/" + lease.ID
	if got := unpack[ResourceLease](t, f.want(200, "GET", resourcePath, alpha.projectKey, "alice", nil)); got.Status != "cancelling" {
		t.Fatalf("expected external lease to await reclamation: %+v", got)
	}
	beta.gateway.claim(204, beta.node, beta.nodeKey, "unreclaimed-external")
	f.want(200, "POST", resourcePath+"/release", alpha.projectKey, "alice",
		map[string]any{"lease_version": lease.LeaseVersion, "reclaimed": true})
	updateNode(alpha, "shared", true)

	var claims [2]wireResponse
	var errs [2]error
	var concurrent sync.WaitGroup
	for i, p := range parties {
		concurrent.Add(1)
		go func() {
			defer concurrent.Done()
			claims[i], errs[i] = p.gateway.exchange("POST", "/nodes/"+p.node+"/claim", p.nodeKey, "",
				map[string]string{"request_id": "race-for-shared-pool"})
		}()
	}
	concurrent.Wait()
	winner := -1
	var assigned assignment
	for i, response := range claims {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
		if response.code == 200 && winner == -1 {
			winner = i
			assigned = unpack[map[string]assignment](t, response)["assignment"]
		} else if response.code != 204 {
			t.Fatalf("claim violated the shared last seat: %d %s", response.code, response.body)
		}
	}
	if winner == -1 || assigned.TaskID != parties[winner].taskID || assigned.Capability != parties[winner].capability {
		t.Fatalf("expected exactly one correctly scoped assignment: %+v", assigned)
	}
	win, waiting := parties[winner], parties[1-winner]
	checkBlocked(waiting)
	checkFault(t, reserve(waiting, "pool-held-by-task", 409), "capacity_exhausted")
	win.gateway.want(200, "POST", "/tasks/"+win.taskID+"/cancel", win.projectKey, "alice", nil)
	updateNode(win, "other-pool", true)
	checkBlocked(waiting)
	waiting.gateway.claim(204, waiting.node, waiting.nodeKey, "unreclaimed-task")
	win.gateway.finish(200, win.node, win.nodeKey, assigned, "cancelled", "")
	if next := waiting.gateway.claim(200, waiting.node, waiting.nodeKey, "reclaimed-task"); next.TaskID != waiting.taskID {
		t.Fatalf("reclamation did not return the original pool seat: %+v", next)
	}
	cleared := unpack[resourcePool](t, f.want(200, "PUT", poolPath, testAdmin, "", map[string]any{"capacity": nil}))
	if cleared.Capacity != nil || cleared.AvailableSlots != nil || cleared.OccupiedSlots != 1 {
		t.Fatalf("clearing the cap changed the live reservation: %+v", cleared)
	}
}

func TestPostgresClaimScansLaterPage(t *testing.T) {
	f := newPostgresFixture(t)
	f.config.LeaseTTL = 30 * time.Second
	scope := Scope{WorkspaceID: "alpha", ProjectID: "qa"}
	f = pw06Start(f.withResourceHosts(routeGateway, []Scope{scope}, "paged-node"), consumerFixturePublication{scope: {
		consumerFixtureSnapshot("over-budget", "work", 2), consumerFixtureSnapshot(testAgent, "work", 1),
	}})
	policy := basicPolicy()
	policy.ModelRequestBudget = 1
	f.project("alpha", policy, policy, "qa")
	db := f.releaseDB()
	seedConsumerModel(t, db, scope.WorkspaceID, ProviderModelRef{ProviderID: "fixture-provider", ModelID: "assist"})
	f.addConsumerAgent(consumerFixtureSnapshot("over-budget", "work", 2))
	f.addConsumerAgent(consumerFixtureSnapshot(testAgent, "work", 1))
	seedConsumerAgent(t, db, scope, "over-budget")
	seedConsumerAgent(t, db, scope, testAgent)
	key := seedConsumerKey(t, db, scope, "").Token
	for i := range claimCandidatePageSize {
		blocked := taskInput(fmt.Sprintf("over-budget-%d", i))
		blocked.Target.ID = "over-budget"
		f.submit(key, blocked)
	}
	first := f.submit(key, taskInput("first-eligible"))
	f.submit(key, taskInput("second-eligible"))
	node := f.node("paged-node", "managed", "alpha")
	if got := f.claim(200, "paged-node", node, "after-blocked-page"); got.TaskID != first {
		t.Fatalf("expected the first eligible task %s after a full blocked page, got %s", first, got.TaskID)
	}
}

func TestPostgresClaimByTask(t *testing.T) {
	f := newPostgresFixture(t)
	f.config.LeaseTTL = 30 * time.Second
	alphaScope := Scope{WorkspaceID: "alpha", ProjectID: "qa"}
	opsScope := Scope{WorkspaceID: "alpha", ProjectID: "ops"}
	betaScope := Scope{WorkspaceID: "beta", ProjectID: "qa"}
	common := consumerFixtureSnapshot(testAgent, "work", 1)
	publication := consumerFixturePublication{
		alphaScope: {common, consumerFixtureSnapshot("other-agent", "other-capability", 1)},
		opsScope:   {common},
		betaScope:  {common},
	}
	f = f.withResourceHosts(routeGateway, []Scope{alphaScope, opsScope}, "alpha-node")
	f, other := pw06Start(f, publication), pw06Start(f, publication)
	alpha := basicPolicy()
	alpha.Capabilities = append(alpha.Capabilities, "other-capability")
	beta := basicPolicy()
	alpha.ModelRequestBudget, beta.ModelRequestBudget = 10, 10
	f.project("alpha", alpha, alpha, "qa", "ops")
	f.project("beta", beta, beta, "qa")
	db := f.releaseDB()
	for _, workspaceID := range []string{alphaScope.WorkspaceID, betaScope.WorkspaceID} {
		seedConsumerModel(t, db, workspaceID, ProviderModelRef{ProviderID: "fixture-provider", ModelID: "assist"})
	}
	f.addConsumerAgent(common)
	f.addConsumerAgent(publication[alphaScope][1])
	seedConsumerAgent(t, db, alphaScope, testAgent)
	seedConsumerAgent(t, db, opsScope, testAgent)
	seedConsumerAgent(t, db, betaScope, testAgent)
	seedConsumerAgent(t, db, alphaScope, "other-agent")
	alphaKey := seedConsumerKey(t, db, alphaScope, "").Token
	opsKey := seedConsumerKey(t, db, opsScope, "").Token
	betaKey := seedConsumerKey(t, db, betaScope, "").Token
	alphaNode := f.node("alpha-node", "managed", "alpha")
	f.node("beta-node", "managed", "beta")

	opsTask := taskInput("older-in-ops")
	olderInOps := f.submit(opsKey, opsTask)
	olderInQA := f.submit(alphaKey, taskInput("older-in-qa"))
	target := f.submit(alphaKey, taskInput("host-selected"))
	foreign := f.submit(betaKey, taskInput("other-project"))
	ineligibleTask := taskInput("ineligible")
	ineligibleTask.Target.ID = "other-agent"
	ineligible := f.submit(alphaKey, ineligibleTask)

	const claimPath = "/nodes/alpha-node/claim"
	targeted := func(instance fixture, code int, requestID, taskID string) wireResponse {
		t.Helper()
		return instance.want(code, "POST", claimPath, alphaNode, "", map[string]string{
			"request_id": requestID, "task_id": taskID,
		})
	}
	f.want(404, "POST", "/nodes/beta-node/claim", alphaNode, "", map[string]string{
		"request_id": "wrong-node", "task_id": foreign,
	})
	targeted(f, 204, "foreign-project", foreign)
	targeted(f, 204, "wrong-capability", ineligible)
	first := unpack[map[string]assignment](t, targeted(f, 200, "host-author-start", target))["assignment"]
	if first.TaskID != target || first.ProjectID != alphaScope.ProjectID || first.WorkspaceID != alphaScope.WorkspaceID {
		t.Fatalf("unexpected host-selected assignment: %+v", first)
	}
	replay := unpack[map[string]assignment](t, targeted(other, 200, "host-author-start", target))["assignment"]
	if replay.AttemptID != first.AttemptID || replay.LeaseVersion != first.LeaseVersion {
		t.Fatalf("replay allocated a second attempt: %+v", replay)
	}
	checkFault(t, targeted(other, 409, "host-author-start", olderInQA), "idempotency_conflict")
	checkFault(t, other.want(409, "POST", claimPath, alphaNode, "", map[string]string{
		"request_id": "host-author-start",
	}), "idempotency_conflict")

	targeted(f, 204, "poll-in-qa", olderInQA)
	checkFault(t, targeted(other, 409, "poll-in-qa", olderInOps), "idempotency_conflict")
	f.claim(204, "alpha-node", alphaNode, "legacy-poll")
	checkFault(t, targeted(other, 409, "legacy-poll", olderInOps), "idempotency_conflict")
	f.loadTaskResources("alpha-node", alphaNode, first)
	f.finish(200, "alpha-node", alphaNode, first, "succeeded", "ref:first")

	oldest := other.claimLoaded("alpha-node", alphaNode, "legacy-poll")
	if oldest.TaskID != olderInOps || oldest.ProjectID != opsScope.ProjectID || oldest.WorkspaceID != opsScope.WorkspaceID {
		t.Fatalf("unfiltered claim changed the original queue order: %+v", oldest)
	}
	checkFault(t, targeted(f, 409, "legacy-poll", olderInOps), "idempotency_conflict")
	f.finish(200, "alpha-node", alphaNode, oldest, "succeeded", "ref:oldest")

	next := unpack[map[string]assignment](t, targeted(other, 200, "poll-in-qa", olderInQA))["assignment"]
	if next.TaskID != olderInQA {
		t.Fatalf("polling with the original selector did not acquire its task: %+v", next)
	}
	checkFault(t, targeted(f, 409, "host-author-start", target), "stale_lease")
	f.loadTaskResources("alpha-node", alphaNode, next)
	f.finish(200, "alpha-node", alphaNode, next, "succeeded", "ref:next")
}
