package gateway

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/internal/modelmeter"
	"github.com/whippet/corgi/internal/testdb"
)

const interopDir = "../../integration/agent-gateway/interop"
const interopIssuer = "https://idp.example"

func TestPostgresAgentGatewayInterop(t *testing.T) {
	if os.Getenv("CORGI_TEST_INTEROP") != "1" {
		t.Skip("set CORGI_TEST_INTEROP=1 to run the three external clients")
	}
	if os.Getenv("GATEWAY_TEST_DATABASE_URL") == "" {
		t.Fatal("interop requires GATEWAY_TEST_DATABASE_URL")
	}
	scope := Scope{WorkspaceID: "team", ProjectID: fixtureWork}
	f := newPostgresFixture(t).withResourceHosts(routeNodeDirect, []Scope{scope}, "echo-worker")
	mux := http.NewServeMux()
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	f.config.PublicBaseURL = server.URL
	f.config.Artifacts = &ArtifactConfig{Backend: "local", LocalDir: t.TempDir()}
	// Allow for a cold go run before the first request.
	f.config.LeaseTTL = 4 * time.Minute
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f.config.OAuth = &OAuthConfig{Issuer: interopIssuer, Audience: "gateway", JWKS: json.RawMessage(`{"keys":[{"kid":"test","kty":"RSA","e":"AQAB","n":"` + base64.RawURLEncoding.EncodeToString(key.N.Bytes()) + `"}]}`)}
	admin := releaseTestAdmin(map[string][]RoleAssignment{
		policyTestAuthor: {{Role: workbenchSuperadmin}}, policyTestReviewer: {{Role: workbenchSuperadmin}},
	})
	admin.AgentResourcePolicyHostApprovals = f.resourceHosts

	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}

	remotes := startInteropUpstreams(t, server, ca, &f.config)
	f = f.withReleaseAdmin(admin)
	mux.Handle("/", f.app.Handler())

	policy := basicPolicy()
	policy.Capabilities = []string{"echo"}
	policy.ModelRequestBudget = 32
	policy.MaxConcurrency = 8
	f.project(scope.WorkspaceID, policy, policy, scope.ProjectID)
	contract, managed := managedInteropEcho(t, f, scope)
	path := pw07PublicationPath(scope)
	revision := publishInteropEcho(t, f, path, 0, contract, "managed-echo", managed)

	grant := consumerGrant{Issuer: interopIssuer, ClientID: "web", Enabled: true, Actions: []string{"discover", "invoke", "read"}, Targets: []string{"echo"}}
	consumers := releaseProjectPath(scope) + "/consumers/"
	f.want(200, "PUT", consumers+"web", f.workspaceAdmin(scope.WorkspaceID), "", grant)
	grant.ClientID = "agent"
	f.want(200, "PUT", consumers+"agent", f.workspaceAdmin(scope.WorkspaceID), "", grant)
	// A newly published implementation never inherits execution approval.
	approve := func(rev int64) {
		releaseExec(t, f.app.db, `UPDATE gateway_binding_revisions SET is_default=false WHERE workspace_id=$1 AND project_id=$2 AND is_default`, scope.WorkspaceID, scope.ProjectID)
		for _, client := range []string{"web", "agent"} {
			approvedBinding(t, f.app, testdb.BindingTarget{WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, ConsumerID: client, Alias: "echo", Name: fmt.Sprintf("echo-v%d", rev)})
		}
	}
	approve(revision)
	worker := registerInteropWorker(t, f, scope)

	env := append(os.Environ(), "SSL_CERT_FILE="+ca, "NODE_EXTRA_CA_CERTS="+ca, "NO_PROXY=127.0.0.1", "no_proxy=127.0.0.1",
		"HTTP_URL="+server.URL+"/v1/projects/"+fixtureWork+"/agents/echo/http", "CARD_URL="+server.URL+"/v1/projects/"+fixtureWork+"/agents/echo/.well-known/agent-card.json", "MCP_URL="+server.URL+"/v1/projects/"+fixtureWork+"/mcp",
		"WEB_TOKEN="+interopJWT(t, key, "web", "web", "client_credentials"), "SERVICE_TOKEN="+interopJWT(t, key, "agent", "agent", "client_credentials"), "DELEGATED_TOKEN="+interopJWT(t, key, "agent", "user", "authorization_code"))

	runInteropClients(t, env, worker)
	entry := checkInteropRound(t, f, path, revision, "managed-echo")
	for _, remote := range remotes {
		pin := registerInteropRemote(t, f, scope, remote, contract)
		revision = publishInteropEcho(t, f, path, revision, contract, remote.id, pin)
		approve(revision)
		runInteropClients(t, env, nil)
		got := checkInteropRound(t, f, path, revision, remote.id)
		checkInteropEntry(t, entry, got)
	}
	bad := contract
	bad.Output = json.RawMessage(`{"type":"object","required":["result"],"properties":{"result":{"type":"number"}},"additionalProperties":false}`)
	managed.Contract = &bad
	draft := interopDraft(t, f, path, revision, contract, "managed-echo", managed)
	pre := unpack[ReleasePreflight](t, f.releaseWant(200, "POST", path+"/drafts/"+draft.DraftID+"/preflight", policyTestAuthor, releaseExpected(draft.DraftVersion)))
	if !pre.Blocked || len(pre.TargetChecks) != 1 || pre.TargetChecks[0].ReasonCode != "contract_incompatible" {
		t.Fatalf("expected incompatible echo member to be blocked: %+v", pre.TargetChecks)
	}
	checkInteropEntry(t, entry, interopEntry(t, f, path, revision))
}

func runInteropClients(t *testing.T, env []string, worker func(int) bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "run.sh", "clients")
	cmd.Dir = interopDir
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if worker == nil {
		if err := cmd.Run(); err != nil {
			t.Fatalf("remote interop clients: %v", err)
		}
		return
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	tick := time.NewTicker(75 * time.Millisecond)
	defer tick.Stop()
	completed := 0
	for i := 0; ; i++ {
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("interop clients after %d completions: %v", completed, err)
			}
			if completed != 15 {
				t.Fatalf("completed %d managed tasks, want 15", completed)
			}
			return
		case <-tick.C:
			if worker(i) {
				completed++
			}
		}
	}
}

func interopJWT(t *testing.T, key *rsa.PrivateKey, client, sub, grant string) string {
	t.Helper()
	now := time.Now().Unix()
	claims, err := json.Marshal(map[string]any{"iss": interopIssuer, "client_id": client, "sub": sub, "aud": "gateway", "grant_type": grant, "scope": "discover invoke read", "iat": now - 1, "exp": now + 300, "jti": sub})
	if err != nil {
		t.Fatal(err)
	}
	encode := base64.RawURLEncoding.EncodeToString
	input := encode([]byte(`{"kid":"test","typ":"at+jwt","alg":"RS256"}`)) + "." + encode(claims)
	digest := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return input + "." + encode(sig)
}

func managedInteropEcho(t *testing.T, f fixture, scope Scope) (PublicationContract, workbenchAgentPin) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(interopDir, "contract.json"))
	if err != nil {
		t.Fatal(err)
	}
	var c PublicationContract
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	db := f.releaseDB()
	seedReleaseFixtureModel(t, db, scope.WorkspaceID)
	agent := releaseFixtureAgent("managed-echo")
	agent.Capability = c.capability()
	f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", agent)
	seedConsumerAgent(t, db, scope, agent.ID)
	return c, workbenchAgentPin{CompanyRevision: 1, AssignmentRevision: 1, Contract: &c}
}

func registerInteropWorker(t *testing.T, f fixture, s Scope) func(int) bool {
	t.Helper()
	const node = "echo-worker"
	const path = "/nodes/" + node
	project := NodeProject{WorkspaceID: s.WorkspaceID, ProjectID: s.ProjectID}
	token := unpack[issuedKey](t, f.want(201, "POST", "/admin/nodes", testAdmin, "", map[string]any{
		"id": node, "name": node, "kind": "worker", "mode": "managed", "model_route": routeNodeDirect, "pool_id": "shared", "capacity": 1, "projects": []NodeProject{project},
	})).Token
	post := func(endpoint string, body any) wireResponse {
		t.Helper()
		res, err := f.exchange("POST", path+endpoint, token, "", body, func(r *http.Request) { r.Header.Set(modelmeter.AccountingHeader, "1") })
		if err != nil || res.code != 200 && !(endpoint == "/claim" && res.code == 204) {
			t.Fatalf("%s HTTP %d %s (%v)", endpoint, res.code, res.body, err)
		}
		return res
	}
	post("/register", map[string]any{
		"kind": "worker", "model_route": routeNodeDirect, "capabilities": []string{"echo"},
		"ready_models":                []ProjectReadyModels{{NodeProject: project, ModelIDs: []string{"assist"}}},
		"agent_resource_capabilities": resourceCapabilities(agentresources.MaxResolveBytes),
	})
	return func(i int) bool {
		res := post("/claim", map[string]string{"request_id": fmt.Sprintf("echo-%d", i)})
		if res.code == 204 {
			return false
		}
		a := unpack[map[string]assignment](t, res)["assignment"]
		if a.AssignmentWork == nil || a.AgentID != "managed-echo" || !a.OutputRequired {
			t.Fatal("unexpected echo assignment")
		}
		if a.PolicyAgentResources != nil {
			f.loadTaskResources(node, token, a)
		}
		var input struct{ Text string }
		if err := json.Unmarshal(a.Input, &input); err != nil {
			t.Fatal(err)
		}
		out, err := json.Marshal(map[string]string{"result": input.Text})
		if err != nil {
			t.Fatal(err)
		}
		post("/attempts/"+a.AttemptID+"/finish", map[string]any{"lease_version": a.LeaseVersion, "reclaimed": true, "status": "succeeded", "output": string(out)})
		return true
	}
}
