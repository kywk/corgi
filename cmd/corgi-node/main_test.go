package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/whippet/corgi/runtime"
)

type nodeFixtureTransport func(*http.Request) (*http.Response, error)

func (f nodeFixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body != nil {
		defer r.Body.Close()
	}
	return f(r)
}

func fixtureJSON(status int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestNodeRoleConfigsStartStopAndRestartIndependently(t *testing.T) {
	const completion = `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"fixture output"}}]}`
	t.Setenv("NOTES_PROVIDER_TOKEN", "fixture-direct-credential")
	t.Setenv("NOTES_RESULT_TOKEN", "fixture-result-credential")
	type roleSpec struct {
		id, kind, route, token, model string
		reg                           chan struct{}
		finished                      chan struct{}
		claimed, active               bool
		stored, settled               bool
	}
	manager := &roleSpec{id: "notes-manager", kind: "manager", route: "gateway", token: "fixture-manager", model: "assistant-gateway",
		reg: make(chan struct{}, 4), finished: make(chan struct{}, 1)}
	worker := &roleSpec{id: "notes-local-worker", kind: "worker", route: "node_direct", token: "fixture-worker", model: "assistant",
		reg: make(chan struct{}, 4), finished: make(chan struct{}, 1)}
	roles := map[string]*roleSpec{manager.id: manager, worker.id: worker}
	var mu sync.Mutex
	managerHeartbeats, directCalls := 0, 0
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	http.DefaultTransport = nodeFixtureTransport(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		var body []byte
		if r.Body != nil {
			var err error
			if body, err = io.ReadAll(r.Body); err != nil {
				return nil, err
			}
		}
		bearer := r.Header.Get("Authorization")
		switch r.URL.Host {
		case "notes.example.internal":
			var result struct {
				Attempt string `json:"attempt_id"`
				Output  string `json:"output"`
			}
			if json.Unmarshal(body, &result) != nil || result.Output != "fixture output" || bearer != "Bearer fixture-result-credential" || r.URL.Path != "/results" {
				t.Error("result callback did not receive the authorized output")
				return fixtureJSON(400, `{}`)
			}
			role := roles[strings.TrimPrefix(result.Attempt, "attempt-")]
			if role == nil || role.stored || role == worker && !role.settled {
				t.Error("unexpected result callback or result stored before settlement")
				return fixtureJSON(400, `{}`)
			}
			role.stored = true
			return fixtureJSON(200, fmt.Sprintf(`{"result_ref":"notes/%s"}`, result.Attempt))
		case "provider.example":
			directCalls++
			if r.URL.Path != "/v1/chat/completions" || bearer != "Bearer fixture-direct-credential" || !strings.Contains(string(body), `"model":"provider-assistant"`) {
				t.Error("direct worker did not use its deployment model and credential")
				return fixtureJSON(400, `{}`)
			}
			return fixtureJSON(200, completion)
		}
		const nodePrefix = "/corgi/v1/nodes/"
		id, path, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, nodePrefix), "/")
		role := roles[id]
		if r.URL.Host != "gateway.example.internal" || !strings.HasPrefix(r.URL.Path, nodePrefix) || role == nil || bearer != "Bearer "+role.token {
			t.Errorf("unexpected Gateway destination or credential for %q", r.URL.Path)
			return fixtureJSON(404, `{"error":{"code":"not_found"}}`)
		}
		pulse := fmt.Sprintf(`{"agent":{"node_id":%q,"kind":%q,"model_route":%q},"heartbeat_interval_seconds":1}`, id, role.kind, role.route)
		switch path {
		case "register":
			if !strings.Contains(string(body), `"kind":"`+role.kind+`"`) || !strings.Contains(string(body), `"model_route":"`+role.route+`"`) ||
				role == worker && !strings.Contains(string(body), `"ready_models":[{"workspace_id":"notes","project_id":"prj_019b4a2e-7c12-7000-8000-123456789abc","model_ids":["assistant"]}]`) ||
				role == manager && !strings.Contains(string(body), `"ready_model_ids":["assistant-gateway"]`) {
				t.Error("role config did not report its assigned identity and model readiness")
			}
			role.reg <- struct{}{}
			return fixtureJSON(200, pulse)
		case "heartbeat", "sessions/sess-1/poll":
			if role == manager && strings.Contains(string(body), `"draining":false`) {
				managerHeartbeats++
			}
			if role.active {
				pulse = strings.TrimSuffix(pulse, "}") + fmt.Sprintf(`,"assignments":[{"attempt_id":%q,"lease_version":1,"expires_at":%q}]}`,
					"attempt-"+role.id, time.Now().Add(time.Minute).UTC().Format(time.RFC3339))
			}
			if path != "heartbeat" {
				pulse = strings.TrimSuffix(pulse, "}") + `,"session":{"session_id":"sess-1","epoch":1,"transport":"long_poll","wake_reason":"heartbeat"}}`
			}
			return fixtureJSON(200, pulse)
		case "sessions":
			root := nodePrefix[len("/corgi"):] + id + "/sessions/sess-1"
			return fixtureJSON(200, fmt.Sprintf(`{"session_id":"sess-1","epoch":1,"heartbeat_interval_seconds":1,"lease_ttl_seconds":60,"poll_wait_max_seconds":1,`+
				`"transports":{"websocket":%q,"long_poll":%q}}`, root+"/stream", root+"/poll"))
		case "sessions/sess-1/stream":
			return fixtureJSON(400, `{"error":{"code":"invalid_request","message":"no upgrade"}}`)
		case "sessions/sess-1":
			return fixtureJSON(204, "")
		case "claim":
			if role.claimed {
				return fixtureJSON(204, "")
			}
			role.claimed, role.active = true, true
			assignment := runtime.Assignment{Lease: runtime.Lease{AttemptID: "attempt-" + role.id, LeaseVersion: 1},
				ExpiresAt: time.Now().Add(time.Minute), ProjectID: "prj_019b4a2e-7c12-7000-8000-123456789abc", WorkspaceID: "notes", UserID: "owner",
				ModelID: role.model, ModelRequests: 1, Input: json.RawMessage(`{}`)}
			if role == worker {
				assignment.ModelRoute = runtime.ModelRouteNodeDirect
			}
			data, _ := json.Marshal(map[string]runtime.Assignment{"assignment": assignment})
			return fixtureJSON(200, string(data))
		case "attempts/attempt-" + role.id + "/model":
			if role == manager {
				return fixtureJSON(200, completion)
			}
		case "attempts/attempt-" + role.id + "/model/reserve":
			if role == worker {
				return fixtureJSON(200, fmt.Sprintf(`{"request_id":"model-0","status":"reserved","dispatch":true,"dispatch_before":%q}`, time.Now().Add(time.Minute).UTC().Format(time.RFC3339)))
			}
		case "attempts/attempt-" + role.id + "/model/settle":
			if role == worker && strings.Contains(string(body), `"status":"succeeded"`) {
				role.settled = true
				return fixtureJSON(200, `{"request_id":"model-0","status":"succeeded"}`)
			}
		case "attempts/attempt-" + role.id + "/finish":
			if !role.active && strings.Contains(string(body), `"status":"cancelled"`) {
				// A session snapshot sent before the first finish reconciles as an orphan.
				return fixtureJSON(200, `{}`)
			}
			if !role.stored || !strings.Contains(string(body), `"status":"succeeded"`) || !strings.Contains(string(body), `"result_ref":"notes/attempt-`+role.id+`"`) {
				t.Errorf("role %s did not finish with its stored result: stored=%v body=%s", role.id, role.stored, body)
			}
			role.active = false
			role.finished <- struct{}{}
			return fixtureJSON(200, `{}`)
		}
		t.Errorf("unexpected node operation %q", path)
		return fixtureJSON(404, `{}`)
	})

	ctx, stop := context.WithTimeout(context.Background(), 8*time.Second)
	defer stop()
	await := func(signal <-chan struct{}, event string) {
		t.Helper()
		select {
		case <-signal:
		case <-ctx.Done():
			t.Fatalf("did not observe %s", event)
		}
	}
	start := func(role *roleSpec) func() {
		t.Setenv("GATEWAY_NODE_TOKEN", role.token)
		roleCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		var runErr error
		go func() {
			path := filepath.Join("..", "..", "deploy", "nodes", role.kind+".example.json")
			runErr = run(roleCtx, path, role.kind)
			close(done)
		}()
		t.Cleanup(func() { cancel(); <-done })
		await(role.reg, role.kind+" registration")
		return func() {
			cancel()
			await(done, role.kind+" shutdown")
			if runErr != nil {
				t.Fatalf("%s returned %v", role.kind, runErr)
			}
		}
	}
	stopManager := start(manager)
	stopWorker := start(worker)
	await(manager.finished, "Gateway model task completion")
	await(worker.finished, "node direct model task completion")
	stopWorker()
	mu.Lock()
	previousHeartbeats := managerHeartbeats
	mu.Unlock()
	for {
		mu.Lock()
		managerStillRunning := managerHeartbeats > previousHeartbeats
		mu.Unlock()
		if managerStillRunning {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("Manager stopped sending heartbeats after Worker shutdown")
		case <-time.After(50 * time.Millisecond):
		}
	}
	stopWorker = start(worker)
	stopWorker()
	stopManager()
	if directCalls != 1 {
		t.Fatalf("direct provider received %d requests", directCalls)
	}
}
