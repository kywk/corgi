package integration

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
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
	binary := fixtureBinary(t, "CORGI_INTEGRATION_NODE")
	const nodeID, replacementID, pool, agentID = "a2-worker", "a2-replacement", "a2-pool", "a2-notes"
	const unavailableAgent, unavailableModel, groupID = "a2-unavailable", "a2-unavailable-model", "a2-chain"
	scope := project{id: "a2-primary", workspace: workspace}
	h := newHarness(t, nil,
		fixtureResourceHost(scope, nodeID, "node_direct"), fixtureResourceHost(scope, replacementID, "node_direct"))
	provider := startProvider(t, "127.0.0.1:0")
	api{client: http.DefaultClient, base: provider.url}.want(t, 204, "GET", "/healthz", nil)

	h.createWorkspace(t, workspace)
	primary := h.createProject(t, workspace, "a2-primary", pool, []string{modelID, unavailableModel}, nil)
	other := h.createProject(t, workspace, "a2-other", pool, []string{modelID}, nil)
	h.configureDirectModel(t, workspace)
	h.createAgent(t, agentID, "node_direct", directProviderID, modelID, nil, nil)
	h.assignAgent(t, primary, agentID)
	revision := h.publish(t, primary, agentID)
	primary.consumer, other.consumer = h.projectKey(t, primary), h.projectKey(t, other)
	primary.requireAgentTarget(t, revision, agentID)
	assertStrictSubmission(t, primary.consumer, agentID)
	other.consumer.want(t, 404, "POST", "/v1/tasks", taskRequest("unassigned", agentID))
	primaryDomain := newDomain(t, h, primary.id, api{}, false)
	otherDomain := newDomain(t, h, other.id, api{}, false)
	token := h.issueNode(t, nodeID, pool, "managed", "node_direct", primary, other)
	assertDirectOnly(t, h)

	base := "/v1/nodes/" + nodeID
	workingModel := modelBinding(provider.url, directModel, "N6_PROVIDER_TOKEN")
	launch := func(id, nodeToken string, models object) *process {
		main := primaryDomain.config()
		foreign := otherDomain.config()
		foreign["models"] = modelBinding(provider.url, "other-project-assistant", "N6_OTHER_PROVIDER_TOKEN")
		if models != nil {
			main["models"] = models
		}
		config := h.nodeConfig(id, "node_direct", primary.nodeProject(main), other.nodeProject(foreign))
		p := start(t, command(t, binary, nodeToken, config, "N6_PROVIDER_TOKEN="+providerToken, "N6_OTHER_PROVIDER_TOKEN=n6-fixture-other-provider"))
		eventually(t, "node's Project-scoped readiness", func() bool {
			return nodeReady(t, h, id, primary.id, other.id, models != nil)
		})
		return p
	}

	worker := launch(nodeID, token, workingModel)
	success := primary.submit(t, "offline-success", agentID)
	completed := primary.waitForTask(t, success, "succeeded")
	worker.stop(t)
	primaryDomain.verifyOwnerRead(t, primary, completed, directOutput)
	call := provider.verifyCall(t, 1)
	assertModelReceipt(t, h, base, completed, call, "succeeded")
	expect(t, "successful result writes", primaryDomain.counts().ResultWrites, 1)

	interrupted := primary.submit(t, "offline-provider-interrupted", agentID)
	priorClaims := h.proxy.count(base+"/claim", http.StatusNoContent)
	worker = launch(nodeID, token, nil)
	eventually(t, "real worker claim returning HTTP 204", func() bool {
		return h.proxy.count(base+"/claim", http.StatusNoContent) > priorClaims
	})
	queued := primary.task(t, interrupted)
	expect(t, "task without its Project model", queued.Status, "queued")
	expect(t, "task queue reason", queued.Reason, "model_not_ready")
	worker.stop(t)
	provider.verifyCall(t, 1)
	t.Logf("A2 claim HTTP 204: task=%s queued=model_not_ready while the other Project reports %s ready", interrupted, modelID)

	provider.setInterrupted(true)
	worker = launch(nodeID, token, workingModel)
	failed := primary.waitForTask(t, interrupted, "failed")
	worker.stop(t)
	call = provider.verifyCall(t, 2)
	assertModelReceipt(t, h, base, failed, call, "failed", "unknown")
	expect(t, "interrupted result reference", failed.ResultRef, "")
	expect(t, "result callback posts after provider interruption", primaryDomain.counts().ResultPosts, 1)
	expect(t, "other Project result writes", otherDomain.counts().ResultWrites, 0)

	replacementToken := h.issueNode(t, replacementID, pool, "managed", "node_direct", primary, other)
	provider.setInterrupted(false)
	worker = launch(replacementID, replacementToken, workingModel)
	expect(t, "original request after node replacement", primary.submit(t, "offline-success", agentID), success)
	next := primary.submit(t, "offline-replacement", agentID)
	replaced := primary.waitForTask(t, next, "succeeded")
	worker.stop(t)
	primaryDomain.verifyOwnerRead(t, primary, replaced, directOutput)
	expect(t, "replacement assignment node", replaced.Attempt.NodeID, replacementID)
	assertModelReceipt(t, h, "/v1/nodes/"+replacementID, replaced, provider.verifyCall(t, 3), "succeeded")

	t.Run("group_fallback_after_connection_failure", func(t *testing.T) {
		h.admin.want(t, 200, "PUT", providersPath+"/"+directProviderID+"/models/"+unavailableModel, object{
			"enabled": true, "routes": []string{"node_direct"},
		})
		h.createAgent(t, unavailableAgent, "node_direct", directProviderID, unavailableModel, nil, nil)
		h.assignAgent(t, primary, unavailableAgent)
		h.publishTargets(t, primary, object{
			groupID: object{"strategy": "ordered", "agent_ids": []string{unavailableAgent, agentID}},
		}, unavailableAgent, agentID)
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		unavailableEndpoint := "http://" + listener.Addr().String() + completionPath
		if err := listener.Close(); err != nil {
			t.Fatal(err)
		}
		models := modelBinding(provider.url, directModel, "N6_PROVIDER_TOKEN")
		models[unavailableModel] = object{"endpoint": unavailableEndpoint, "model": unavailableModel, "credential_env": "N6_PROVIDER_TOKEN"}
		worker := launch(replacementID, replacementToken, models)
		defer worker.stop(t)
		type attempt struct {
			AgentID string `json:"agent_id"`
			Outcome string `json:"outcome"`
			Reason  string `json:"reason_code"`
		}
		readAttempts := func(id string) []attempt {
			view := readJSON[struct {
				Dispatch struct{ Attempts []attempt }
			}](t, primary.consumer.want(t, 200, "GET", "/v1/tasks/"+id, nil))
			return view.Dispatch.Attempts
		}
		first := attempt{unavailableAgent, "not_sent", "provider_connect_failed"}
		fixed := primary.submit(t, "unavailable-fixed-agent", unavailableAgent)
		primary.waitForTask(t, fixed, "failed")
		if got := readAttempts(fixed); !slices.Equal(got, []attempt{first}) {
			t.Fatalf("fixed Agent dispatch: %+v", got)
		}
		request := taskRequest("unavailable-group-member", unavailableAgent)
		request["target"] = object{"type": "group", "id": groupID}
		grouped := readJSON[task](t, primary.consumer.want(t, 202, "POST", "/v1/tasks", request)).ID
		completed := primary.waitForTask(t, grouped, "succeeded")
		if got := readAttempts(grouped); !slices.Equal(got, []attempt{first, {agentID, "succeeded", ""}}) {
			t.Fatalf("Group dispatch: %+v", got)
		}
		primaryDomain.verifyOwnerRead(t, primary, completed, directOutput)
		provider.verifyCall(t, 4)
	})
}

func assertStrictSubmission(t *testing.T, consumer api, agentID string) {
	t.Helper()
	const path = "/v1/tasks"
	consumer.want(t, 400, "POST", path, object{
		"workspace_id": workspace, "capability": capability, "model_id": modelID, "model_requests": 1,
		"input": object{"note_id": "welcome"}, "idempotency_key": "reject-execution-fields",
	})
	overrides := object{
		"capability": capability, "tools": []string{readTool}, "model_id": modelID, "model_requests": 1,
		"model_route": "gateway", "node_id": "a2-worker", "pricing": object{"kind": "free"},
	}
	for field, value := range overrides {
		request := taskRequest("override-"+field, agentID)
		request[field] = value
		t.Run("reject_"+field, func(t *testing.T) {
			consumer.want(t, 400, "POST", path, request)
		})
	}
}

func modelBinding(base, model, credentialEnv string) object {
	return object{modelID: object{"endpoint": base + completionPath, "model": model, "credential_env": credentialEnv}}
}

func assertDirectOnly(t *testing.T, h harness) {
	t.Helper()
	settings := readJSON[struct {
		Models []struct {
			ID         string   `json:"model_id"`
			Routes     []string `json:"routes"`
			Endpoint   string   `json:"endpoint"`
			Credential bool     `json:"credential_configured"`
		} `json:"models"`
	}](t, h.admin.want(t, 200, "GET", providersPath+"/"+directProviderID+"/models", nil))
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
			ID        string `json:"node_id"`
			Status    string `json:"status"`
			Route     string `json:"model_route"`
			Resources *struct {
				Runtime []string `json:"runtime_capabilities"`
			} `json:"agent_resource_capabilities"`
			Models []struct {
				ProjectID string   `json:"project_id"`
				ModelIDs  []string `json:"model_ids"`
			} `json:"ready_models"`
		}
	}](t, h.admin.want(t, 200, "GET", "/v1/admin/nodes", nil))
	for _, node := range list.Nodes {
		if node.ID != id || node.Route != "node_direct" || (node.Status != "online" && node.Status != "busy") {
			continue
		}
		models := make(map[string][]string)
		for _, entry := range node.Models {
			models[entry.ProjectID] = entry.ModelIDs
		}
		return slices.Contains(models[primary], modelID) == ready && slices.Contains(models[other], modelID) &&
			node.Resources != nil && slices.Contains(node.Resources.Runtime, "layered_load")
	}
	return false
}

func assertModelReceipt(t *testing.T, h harness, base string, outcome task, digest string, statuses ...string) {
	t.Helper()
	if outcome.Attempt == nil {
		t.Fatal("task has no attempt")
	}
	attempt := outcome.Attempt
	events := h.audit(t, outcome.Workspace, outcome.Project)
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
	reservation := h.proxy.modelReservation(modelPath + "/reserve")
	expect(t, "reservation digest matches provider request", reservation.Digest, digest)
	expect(t, "recorded request ID", reservation.RequestID, reserved[0].RequestID)
	type receipt struct {
		RequestID string `json:"request_id"`
		Status    string
	}
	diagnostic := readJSON[struct {
		Attempts []struct {
			ID       string    `json:"attempt_id"`
			Receipts []receipt `json:"model_receipts"`
		}
	}](t, h.admin.want(t, 200, "GET", "/v1/admin/tasks/"+outcome.ID+"/diagnostics", nil))
	if len(diagnostic.Attempts) != 1 || diagnostic.Attempts[0].ID != attempt.ID ||
		!slices.Equal(diagnostic.Attempts[0].Receipts, []receipt{{reservation.RequestID, settled[0].Outcome}}) {
		t.Fatal("task diagnostics did not return the matching settled model receipt")
	}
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

func (p *fakeProvider) setInterrupted(interrupted bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.disabled = interrupted
}
