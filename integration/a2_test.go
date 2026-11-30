package integration

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sync"
	"testing"
)

const (
	directModel    = "fixture-direct-assistant"
	providerToken  = "n6-fixture-provider"
	directOutput   = "Summary from the node's provider."
	completionPath = "/v1/chat/completions"
)

func TestA2(t *testing.T) {
	h := newHarness(t)
	provider := startProvider(t, os.Getenv("CORGI_N6_PROVIDER_ADDR"))
	api{client: http.DefaultClient, base: provider.url}.want(t, 204, "GET", "/healthz", nil)
	h.admin.want(t, 204, "GET", "/__n6/provider-unreachable", nil)
	t.Log("A2 network probe: provider reachable from the node namespace; Gateway dial failed")

	const nodeID, pool = "a2-worker", "a2-pool"
	primary := h.setUpProject(t, "a2-primary", pool, []string{workspace}, nil)
	other := h.setUpProject(t, "a2-other", pool, []string{workspace}, nil)
	h.configureDirectModel(t, primary.id)
	h.configureDirectModel(t, other.id)
	primaryDomain := newDomain(t, h, primary.id, api{}, false)
	otherDomain := newDomain(t, h, other.id, api{}, false)
	token := h.issueNode(t, nodeID, pool, "managed", "node_direct", []string{primary.id, other.id}, nil)
	assertDirectOnly(t, h, primary.id)

	node := h.admin
	node.token = token
	base := "/v1/nodes/" + nodeID
	launch := func(ready bool) *process {
		main := primaryDomain.config()
		foreign := otherDomain.config()
		foreign["models"] = modelBinding(provider.url, "other-project-assistant", "N6_OTHER_PROVIDER_TOKEN")
		if ready {
			main["models"] = modelBinding(provider.url, directModel, "N6_PROVIDER_TOKEN")
		}
		config := h.nodeConfig(nodeID, "node_direct", object{primary.id: main, other.id: foreign})
		p := start(t, command(t, "node", token, config, "N6_PROVIDER_TOKEN="+providerToken, "N6_OTHER_PROVIDER_TOKEN=n6-fixture-other-provider"))
		eventually(t, "node's Project-scoped readiness", func() bool {
			return nodeReady(t, h, nodeID, primary.id, other.id, ready)
		})
		return p
	}

	worker := launch(true)
	success := primary.submit(t, "offline-success", workspace, true)
	completed := primary.waitForTask(t, success, "succeeded")
	worker.stop(t)
	primaryDomain.verifyOwnerRead(t, primary, completed, directOutput)
	call := provider.verifyCall(t, 1)
	assertModelReceipt(t, h, node, base, completed, call, "succeeded")
	expect(t, "successful result writes", primaryDomain.counts().ResultWrites, 1)

	interrupted := primary.submit(t, "offline-provider-interrupted", workspace, true)
	priorClaims := h.proxy.count(base+"/claim", http.StatusNoContent)
	worker = launch(false)
	eventually(t, "real worker claim returning HTTP 204", func() bool {
		return h.proxy.count(base+"/claim", http.StatusNoContent) > priorClaims
	})
	queued := primary.task(t, interrupted)
	expect(t, "task without its Project model", queued.Status, "queued")
	expect(t, "task queue reason", queued.Reason, "model_not_ready")
	worker.stop(t)
	provider.verifyCall(t, 1)
	t.Logf("A2 claim HTTP 204: task=%s queued=model_not_ready while the other Project reports %s ready", interrupted, modelID)

	provider.interrupt()
	worker = launch(true)
	failed := primary.waitForTask(t, interrupted, "failed")
	worker.stop(t)
	call = provider.verifyCall(t, 2)
	assertModelReceipt(t, h, node, base, failed, call, "failed", "unknown")
	expect(t, "interrupted result reference", failed.ResultRef, "")
	expect(t, "result callback posts after provider interruption", primaryDomain.counts().ResultPosts, 1)
	expect(t, "other Project result writes", otherDomain.counts().ResultWrites, 0)
}

func modelBinding(base, model, credentialEnv string) object {
	return object{modelID: object{"endpoint": base + completionPath, "model": model, "credential_env": credentialEnv}}
}

func assertDirectOnly(t *testing.T, h harness, projectID string) {
	t.Helper()
	settings := readJSON[struct {
		Models []struct {
			ID         string   `json:"id"`
			Routes     []string `json:"routes"`
			Endpoint   string   `json:"endpoint"`
			Credential bool     `json:"credential_configured"`
		} `json:"models"`
	}](t, h.admin.want(t, 200, "GET", "/v1/admin/projects/"+projectID+"/models", nil))
	if len(settings.Models) != 1 || settings.Models[0].ID != modelID ||
		!slices.Equal(settings.Models[0].Routes, []string{"node_direct"}) ||
		settings.Models[0].Endpoint != "" || settings.Models[0].Credential {
		t.Fatal("Gateway model must have only the node_direct route and no provider binding")
	}
}

func nodeReady(t *testing.T, h harness, id, primary, other string, ready bool) bool {
	t.Helper()
	list := readJSON[struct {
		Nodes []struct {
			ID     string              `json:"node_id"`
			Status string              `json:"status"`
			Route  string              `json:"model_route"`
			Models map[string][]string `json:"ready_models"`
		}
	}](t, h.admin.want(t, 200, "GET", "/v1/admin/nodes", nil))
	for _, node := range list.Nodes {
		if node.ID != id || node.Route != "node_direct" || (node.Status != "online" && node.Status != "busy") {
			continue
		}
		return slices.Contains(node.Models[primary], modelID) == ready && slices.Contains(node.Models[other], modelID)
	}
	return false
}

func assertModelReceipt(t *testing.T, h harness, node api, base string, outcome task, digest string, statuses ...string) {
	t.Helper()
	if outcome.Attempt == nil {
		t.Fatal("task has no attempt")
	}
	attempt := outcome.Attempt
	events := h.audit(t, outcome.Project)
	var reserved, settled []auditEvent
	for _, e := range events {
		if e.TaskID != outcome.ID || e.AttemptID != attempt.ID {
			continue
		}
		switch e.Action {
		case "model.reserve":
			reserved = append(reserved, e)
		case "model.settle":
			settled = append(settled, e)
		}
	}
	if len(reserved) != 1 || len(settled) != 1 || reserved[0].Outcome != "reserved" ||
		reserved[0].RequestID == "" || reserved[0].RequestID != settled[0].RequestID ||
		reserved[0].Route != "node_direct" || settled[0].Route != "node_direct" ||
		reserved[0].NodeID != attempt.NodeID || settled[0].NodeID != attempt.NodeID ||
		!slices.Contains(statuses, settled[0].Outcome) {
		t.Fatalf("attempt %s: expected one direct model reservation and matching settlement (%v)", attempt.ID, statuses)
	}
	modelPath := base + "/attempts/" + attempt.ID + "/model"
	expect(t, "Gateway-routed model requests", h.proxy.count(modelPath, 0), 0)
	receipt := readJSON[struct {
		RequestID string `json:"request_id"`
		Status    string `json:"status"`
		Dispatch  *bool  `json:"dispatch"`
	}](t, node.want(t, 200, "POST", modelPath+"/reserve", object{
		"lease_version": attempt.Version, "request_id": reserved[0].RequestID, "request_sha256": digest,
	}))
	if receipt.RequestID != reserved[0].RequestID || receipt.Status != settled[0].Outcome || receipt.Dispatch == nil || *receipt.Dispatch {
		t.Fatal("persisted receipt did not match the provider request bytes and settled attempt")
	}
	t.Logf("A2 task=%s attempt=%s model_request=%s receipt=%s route=node_direct provider_requests=1 gateway_model_requests=0 result=%t",
		outcome.ID, attempt.ID, receipt.RequestID, receipt.Status, outcome.ResultRef != "")
}

type providerCall struct {
	digest string
	valid  bool
}

type fakeProvider struct {
	url      string
	mu       sync.Mutex
	calls    []providerCall
	disabled bool
}

func startProvider(t *testing.T, addr string) *fakeProvider {
	t.Helper()
	listener, err := net.Listen("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	p := &fakeProvider{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("POST "+completionPath, p.complete)
	server := httptest.NewUnstartedServer(mux)
	_ = server.Listener.Close()
	server.Listener = listener
	server.Start()
	t.Cleanup(server.Close)
	p.url = server.URL
	return p
}

func (p *fakeProvider) complete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model    string
		Messages []json.RawMessage
		Stream   bool
		Store    bool
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	valid := err == nil && json.Unmarshal(body, &req) == nil && len(req.Messages) > 0 &&
		!req.Stream && !req.Store && req.Model == directModel && r.Header.Get("Authorization") == "Bearer "+providerToken
	p.mu.Lock()
	p.calls = append(p.calls, providerCall{fmt.Sprintf("%x", sha256.Sum256(body)), valid})
	interrupted := p.disabled
	p.mu.Unlock()
	if !valid {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if interrupted {
		panic(http.ErrAbortHandler)
	}
	writeJSON(w, object{"choices": []object{{"finish_reason": "stop", "message": object{"role": "assistant", "content": directOutput}}}})
}

func (p *fakeProvider) verifyCall(t *testing.T, total int) string {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	expect(t, "cumulative provider requests", len(p.calls), total)
	if !p.calls[total-1].valid {
		t.Fatal("provider request used the wrong Project binding, credential, or completion shape")
	}
	return p.calls[total-1].digest
}

func (p *fakeProvider) interrupt() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.disabled = true
}
