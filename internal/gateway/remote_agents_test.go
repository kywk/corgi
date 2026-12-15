package gateway

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

const remoteTestCardURL = "https://upstream.invalid/card"
const remoteTestEndpoint = "https://upstream.invalid/a2a"

func TestRemoteDestinationBinding(t *testing.T) {
	c := RemoteConfig{remoteTestCardURL: {Client: http.DefaultClient, ConnectionMode: "direct", CostPolicyID: "basic", Pricing: AgentPricing{Kind: "free"}, AllowedEndpoints: []string{remoteTestEndpoint}}}
	r := remoteSettings{CardURL: remoteTestCardURL, ConnectionMode: "direct", Timeout: 10, CostPolicyID: "basic"}
	if _, err := c.target(r); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*remoteSettings){
		func(s *remoteSettings) { s.CardURL += "/other" },
		func(s *remoteSettings) { s.CredentialRef = "other" },
		func(s *remoteSettings) { s.ConnectionMode = "connector" },
		func(s *remoteSettings) { s.CostPolicyID = "other" },
	} {
		bad := r
		change(&bad)
		if _, err := c.target(bad); err != errForbidden {
			t.Fatalf("unexpected destination decision: %v", err)
		}
	}
}

func TestPostgresRemoteAgentAT06(t *testing.T) {
	f := postgresFixture(t)
	f.project("alpha", basicPolicy(), basicPolicy(), fixtureQA)
	f.project("beta", basicPolicy(), basicPolicy(), fixtureQA)
	g := openEnterprise(t, f.config, releaseTestAdmin(map[string][]RoleAssignment{
		"editor": {{Role: workbenchSuperadmin}}, "reviewer": {{Role: workbenchSuperadmin}},
		"manager": {{Role: workbenchAIManager, Scope: Scope{WorkspaceID: "alpha"}}},
		"local":   {{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "alpha"}}},
	}))
	const card = `{"name":"Work","version":"1","capabilities":{"streaming":false},"skills":[],"outputSchema":{"required":["summary"]},"supportedInterfaces":[{"protocolBinding":"HTTP+JSON","protocolVersion":"1.0","url":"https://upstream.invalid/a2a"}]}`
	var stage atomic.Int32
	client := &http.Client{Transport: providerRoundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != remoteTestCardURL || req.Header.Get("Authorization") != "" {
			t.Error("unexpected remote request")
		}
		status, body := 200, card
		switch stage.Load() {
		case 1:
			status, body = 503, ""
		case 2:
			body = strings.NewReplacer("false", "true", "summary", "details").Replace(card)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	g.remoteConfig = RemoteConfig{remoteTestCardURL: {Client: client, ConnectionMode: "direct", CredentialRef: "private-ref", AllowedEndpoints: []string{remoteTestEndpoint}, CostPolicyID: "basic", Pricing: AgentPricing{Kind: "free"}}}
	server := httptest.NewServer(g.Handler())
	defer server.Close()
	f.base = server.URL
	const path = companyAgentCatalogPath + "/upstream"
	const grant = "/admin/workspaces/alpha/agent-grants/upstream"
	const project = "/admin/workspaces/alpha/projects/" + fixtureQA + "/agents/upstream"
	input := map[string]any{"kind": "remote", "id": "upstream", "name": "Upstream", "enabled": true, "capability": "work",
		"remote": remoteSettings{CardURL: remoteTestCardURL, CredentialRef: "private-ref", ConnectionMode: "direct", Timeout: 10, CostPolicyID: "basic"}}
	input["model_id"] = ""
	f.releaseWant(400, "POST", companyAgentCatalogPath, "editor", input)
	delete(input, "model_id")
	f.releaseWant(201, "POST", companyAgentCatalogPath, "editor", input)
	type detail struct {
		Health       string `json:"health"`
		Approved     int    `json:"approved_revision"`
		Incompatible bool   `json:"incompatible"`
		LastSuccess  string `json:"last_success_at"`
		Candidate    struct {
			Digest string
			Diff   struct{ Changes []string }
		}
	}
	syncCard := func() detail {
		f.releaseWant(202, "POST", path+"/sync", "editor", nil)
		out := f.releaseWant(200, "GET", path, "editor", nil)
		if bytes.Contains(out.body, []byte("private-ref")) || bytes.Contains(out.body, []byte("model_id")) {
			t.Fatal("unexpected remote detail")
		}
		return unpack[struct{ Remote detail }](t, out).Remote
	}
	first := syncCard()
	contract := aliasTestContract()
	contract.Timeout = 10
	review := map[string]any{"contract": contract, "expected_revision": 1, "digest": first.Candidate.Digest, "reason": "checked"}
	f.releaseWant(403, "POST", path+"/approve", "editor", review)
	f.releaseWant(200, "POST", path+"/approve", "reviewer", review)
	pin := map[string]int{"remote_revision": 1}
	f.releaseWant(404, "PUT", project, "editor", pin)
	access := map[string]any{"expected_revision": 0, "enabled": true, "reason": "approved"}
	checkGrant := func(enabled bool, revision int64) {
		t.Helper()
		out := f.releaseWant(200, "GET", grant, "manager", nil)
		got := unpack[map[string]any](t, out)
		if len(got) != 4 || got["workspace_id"] != "alpha" || got["agent_id"] != "upstream" || got["enabled"] != enabled || got["revision"] != float64(revision) {
			t.Fatalf("unexpected grant projection: %s", out.body)
		}
	}
	f.releaseWant(403, "GET", grant, "local", nil)
	f.releaseWant(404, "GET", strings.Replace(grant, "alpha", "beta", 1), "manager", nil)
	f.releaseWant(404, "GET", grant+"-unknown", "manager", nil)
	checkGrant(false, 0)
	f.releaseWant(403, "PUT", grant, "local", access)
	f.releaseWant(200, "PUT", grant, "editor", access)
	checkGrant(true, 1)
	f.releaseWant(409, "PUT", grant, "editor", access)
	f.releaseWant(404, "PUT", strings.Replace(project, "alpha", "beta", 1), "editor", pin)
	f.releaseWant(200, "PUT", project, "editor", pin)
	stage.Store(1)
	if d := syncCard(); d.Health != "unhealthy" || d.LastSuccess == "" || d.LastSuccess != first.LastSuccess || d.Approved != 1 {
		t.Fatal(d)
	}
	stage.Store(2)
	d := syncCard()
	if d.Health != "healthy" || !d.Incompatible || d.Approved != 1 || !slices.Equal(d.Candidate.Diff.Changes, []string{"capabilities", "outputSchema"}) {
		t.Fatal(d)
	}
	f.releaseWant(409, "PUT", project, "editor", pin)
	f.releaseWant(409, "POST", path+"/approve", "reviewer", review)
	review["expected_revision"], review["digest"] = 2, d.Candidate.Digest
	f.releaseWant(200, "POST", path+"/approve", "reviewer", review)
	out := f.releaseWant(200, "GET", project, "local", nil)
	if unpack[WorkspaceAgentAssignment](t, out).RemoteRevision != 1 || bytes.Contains(out.body, []byte("upstream.invalid")) {
		t.Fatal("project pin or redaction changed")
	}
	access["expected_revision"], access["enabled"] = 1, false
	f.releaseWant(200, "PUT", grant, "editor", access)
	checkGrant(false, 2)
	f.releaseWant(403, "PUT", project, "editor", map[string]int{"remote_revision": 2})
}
