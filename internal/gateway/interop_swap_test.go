package gateway

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type interopUpstream struct {
	id       string
	settings remoteSettings
}

func startInteropUpstreams(t *testing.T, server *httptest.Server, ca string, cfg *Config) []interopUpstream {
	t.Helper()
	dir := t.TempDir()
	key := filepath.Join(dir, "key.pem")
	der, err := x509.MarshalPKCS8PrivateKey(server.TLS.Certificates[0].PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "echo-go")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", binary, "upstream/main.go")
	build.Dir = interopDir
	build.Env = append(os.Environ(), "GO111MODULE=off", "GOPROXY=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build Go upstream: %s (%v)", out, err)
	}

	cfg.RemoteConfig = RemoteConfig{}
	var remotes []interopUpstream
	for _, up := range []struct {
		id  string
		cmd *exec.Cmd
	}{
		{"go-echo", exec.CommandContext(t.Context(), binary)},
		{"python-echo", exec.CommandContext(t.Context(), "python3", "-B", "reference.py", "upstream")},
	} {
		token := rand.Text()
		cmd := up.cmd
		cmd.Dir, cmd.Stderr = interopDir, os.Stderr
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "TLS_CERT=" + ca, "TLS_KEY=" + key, "UPSTREAM_TOKEN=" + token}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		timeout := time.AfterFunc(10*time.Second, func() { _ = cmd.Process.Kill() })
		scanner := bufio.NewScanner(stdout)
		ready := scanner.Scan()
		timeout.Stop()
		base := scanner.Text()
		if !ready || !strings.HasPrefix(base, "https://127.0.0.1:") {
			t.Fatalf("%s upstream failed to start: %v", up.id, scanner.Err())
		}
		card := base + "/.well-known/agent-card.json"
		settings := remoteSettings{CardURL: card, ConnectionMode: "direct", CredentialRef: up.id + "-auth", Timeout: 30, CostPolicyID: "basic"}
		// Share only the test TLS transport. Each destination has its own credential.
		client := &http.Client{Transport: providerRoundTrip(func(req *http.Request) (*http.Response, error) {
			if "https://"+req.URL.Host != base || req.URL.Scheme != "https" || req.Header.Get("Authorization") != "" {
				return nil, fmt.Errorf("unexpected destination or forwarded credential for %s", up.id)
			}
			r := req.Clone(req.Context())
			r.Header.Set("Authorization", "Bearer "+token)
			return server.Client().Transport.RoundTrip(r)
		})}
		cfg.RemoteConfig[card] = RemoteTarget{
			Client: client, AllowedEndpoints: []string{base + "/http"},
			ConnectionMode: settings.ConnectionMode, CredentialRef: settings.CredentialRef,
			CostPolicyID: settings.CostPolicyID, Pricing: AgentPricing{Kind: "free"},
		}
		remotes = append(remotes, interopUpstream{up.id, settings})
	}
	return remotes
}

func registerInteropRemote(t *testing.T, f fixture, scope Scope, remote interopUpstream, c PublicationContract) workbenchAgentPin {
	t.Helper()
	id := remote.id
	path := companyAgentCatalogPath + "/" + id
	f.releaseWant(201, "POST", companyAgentCatalogPath, policyTestAuthor, map[string]any{"kind": "remote", "id": id, "name": id, "enabled": true, "capability": c.capability(), "remote": remote.settings})
	sync := unpack[struct {
		Status string `json:"sync_status"`
	}](t, f.releaseWant(202, "POST", path+"/sync", policyTestAuthor, nil))
	if sync.Status != "succeeded" {
		t.Fatalf("card sync %s: %s", id, sync.Status)
	}
	detail := unpack[struct {
		Remote struct{ Candidate struct{ Digest string } }
	}](t, f.releaseWant(200, "GET", path, policyTestAuthor, nil))
	f.releaseWant(200, "POST", path+"/approve", policyTestReviewer, map[string]any{"contract": c, "expected_revision": 1, "digest": detail.Remote.Candidate.Digest, "reason": "checked"})
	f.releaseWant(200, "PUT", "/admin/workspaces/"+scope.WorkspaceID+"/agent-grants/"+id, policyTestAuthor, map[string]any{"expected_revision": 0, "enabled": true, "reason": "approved"})
	pin := unpack[WorkspaceAgentAssignment](t, f.releaseWant(200, "PUT", releaseProjectPath(scope)+"/agents/"+id, policyTestAuthor, map[string]int{"remote_revision": 1}))
	return workbenchAgentPin{AssignmentRevision: pin.Revision, RemoteRevision: pin.RemoteRevision, Contract: &c}
}

func interopDraft(t *testing.T, f fixture, path string, base int64, c PublicationContract, id string, pin workbenchAgentPin) ReleaseDraft {
	t.Helper()
	settings := workbenchPublicationSettings{
		DirectAgentIDs: []string{},
		Agents:         map[string]workbenchAgentPin{id: pin},
		Groups:         map[string]workbenchGroup{"echo": {WorkbenchGroupRoute: WorkbenchGroupRoute{"ordered", []string{id}}}},
		Aliases:        []publicationBinding{{WorkbenchTarget{"group", "echo"}, "echo", "echo", c}},
	}
	return unpack[ReleaseDraft](t, f.releaseWant(201, "POST", path+"/drafts", policyTestAuthor, releaseBody(base, "publish", settings)))
}

func publishInteropEcho(t *testing.T, f fixture, path string, base int64, c PublicationContract, id string, pin workbenchAgentPin) int64 {
	t.Helper()
	draft := interopDraft(t, f, path, base, c, id, pin)
	return pw07Publish(t, f, draft, path, policyTestAuthor, policyTestReviewer).Revision
}

func interopEntry(t *testing.T, f fixture, path string, revision int64) EffectivePublication {
	t.Helper()
	res := unpack[struct{ Publications []EffectivePublication }](t, f.releaseWant(200, "GET", path, policyTestAuthor, nil))
	if len(res.Publications) != 1 || res.Publications[0].Revision != revision {
		t.Fatalf("expected one active echo publication at revision %d", revision)
	}
	return res.Publications[0]
}

func checkInteropEntry(t *testing.T, want, got EffectivePublication) {
	t.Helper()
	if got.Target != want.Target || got.Alias != want.Alias || got.ToolName != want.ToolName ||
		got.CardPath != want.CardPath || got.HTTPPath != want.HTTPPath || got.JSONRPCPath != want.JSONRPCPath ||
		!bytes.Equal(got.Contract.json(), want.Contract.json()) {
		t.Fatalf("echo discovery or contract changed at revision %d", got.Revision)
	}
}

func checkInteropRound(t *testing.T, f fixture, path string, revision int64, id string) EffectivePublication {
	t.Helper()
	page := unpack[adminTaskPage](t, f.want(200, "GET", "/admin/tasks?workspace_id=team&project_id="+fixtureWork+"&limit=200", testAdmin, "", nil))
	count := 0
	for _, task := range page.Tasks {
		if task.PublicationRev == nil || *task.PublicationRev != revision {
			continue
		}
		if task.Status != "succeeded" || task.EffectiveAgentID == nil || *task.EffectiveAgentID != id {
			t.Fatalf("revision %d task %s: expected success by %s, got %s by %s", revision, task.ID, id, task.Status, task.AgentID)
		}
		count++
	}
	if count != 15 {
		t.Fatalf("revision %d: %d completions by %s, want 15", revision, count, id)
	}
	t.Logf("echo revision %d: %d successes by %s", revision, count, id)
	return interopEntry(t, f, path, revision)
}
