package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/whippet/corgi"
)

const (
	workspace  = "baseline"
	pool       = "shared"
	agent      = "baseline-worker"
	large      = "large"
	small      = "small"
	probeKey   = "renewal-probe"
	adminToken = "baseline-admin"
)

type object map[string]any

type api struct {
	hosts   []string
	client  http.Client
	next    atomic.Uint64
	metrics *httpMetrics
	rolling *rollingRoute
}

func newAPI(instances int) *api {
	return newAPIHosts([]string{"gateway-1", "gateway-2"}[:instances]...)
}

func newAPIHosts(hosts ...string) *api {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.MaxIdleConnsPerHost = 64
	return &api{
		hosts: hosts,
		client: http.Client{
			Transport: transport, Timeout: 5 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (a *api) request(ctx context.Context, operation, method, path, token string, body, result any, expected ...int) error {
	host, phase, release := a.selectHost()
	if release != nil {
		defer release()
	}
	started := time.Now()
	status, err := a.send(ctx, host, method, path, token, body, result, expected...)
	if operation != "" && ctx.Err() == nil {
		a.record(started, phase, operation, host, status, err)
	}
	return err
}

func (a *api) send(ctx context.Context, host, method, path, token string, body, result any, expected ...int) (int, error) {
	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		payload = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+host+":8080"+path, payload)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Gateway-User-ID", "baseline-consumer")
	req.Header.Set("Content-Type", "application/json")
	response, err := a.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	status := response.StatusCode
	if !slices.Contains(expected, status) {
		return status, fmt.Errorf("%s %s on %s returned HTTP %d", method, path, host, status)
	}
	if result != nil && status != http.StatusNoContent {
		return status, json.NewDecoder(response.Body).Decode(result)
	}
	_, err = io.Copy(io.Discard, response.Body)
	return status, err
}

func (a *api) waitReady(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	for _, host := range a.hosts {
		for {
			_, err := a.send(ctx, host, http.MethodGet, "/healthz", "", nil, nil, http.StatusOK)
			if err == nil {
				break
			}
			if !wait(ctx, 200*time.Millisecond) {
				return fmt.Errorf("%s did not become healthy: %w", host, err)
			}
		}
	}
	return nil
}

func (a *api) admin(ctx context.Context, method, path string, body, result any, status int) error {
	return a.request(ctx, "", method, "/v1/admin/"+path, adminToken, body, result, status)
}

func (a *api) seed(ctx context.Context, workers int) (map[string]string, []node, error) {
	if err := a.admin(ctx, http.MethodPost, "company-agents", object{
		"id": agent, "name": agent, "enabled": true, "capability": agent, "model_route": "none",
		"pricing": gateway.AgentPricing{Kind: "fixed", AmountMinor: 1, Currency: "TWD"},
	}, nil, http.StatusCreated); err != nil {
		return nil, nil, err
	}
	if err := a.admin(ctx, http.MethodPut, "resource-pools/"+pool, object{"capacity": workers + 1}, nil, http.StatusOK); err != nil {
		return nil, nil, err
	}
	tokens := make(map[string]string)
	for _, project := range []string{large, small} {
		capacity := 1
		if project == large {
			capacity = workers + 1
		}
		policy := gateway.Policy{
			WorkspaceIDs: []string{workspace}, Capabilities: []string{agent},
			ResourcePools: []string{pool}, MaxConcurrency: capacity,
		}
		key, err := a.createProject(ctx, project, agent, policy)
		if err != nil {
			return nil, nil, err
		}
		tokens[project] = key
	}
	nodes := make([]node, 0, workers+1)
	for i := 0; i <= workers; i++ {
		n, err := a.register(ctx, "worker-"+strconv.Itoa(i))
		if err != nil {
			return nil, nil, err
		}
		nodes = append(nodes, n)
	}
	return tokens, nodes, nil
}

func (a *api) createProject(ctx context.Context, project, agentID string, policy gateway.Policy) (string, error) {
	path := "projects/" + project
	if err := a.admin(ctx, http.MethodPost, "projects", object{
		"id": project, "name": project, "limits": policy, "policy": policy,
	}, nil, http.StatusCreated); err != nil {
		return "", err
	}
	workspacePath := path + "/workspaces/" + workspace
	if err := a.admin(ctx, http.MethodPut, workspacePath, object{"name": workspace, "enabled": true}, nil, http.StatusOK); err != nil {
		return "", err
	}
	if err := a.admin(ctx, http.MethodPut, workspacePath+"/agents/"+agentID, object{"allow_project_customization": false}, nil, http.StatusOK); err != nil {
		return "", err
	}
	return a.issueKey(ctx, project)
}

func (a *api) issueKey(ctx context.Context, project string) (string, error) {
	var key struct{ Token string }
	err := a.admin(ctx, http.MethodPost, "projects/"+project+"/keys", object{
		"name": "fixture", "workspace_ids": []string{workspace},
	}, &key, http.StatusCreated)
	return key.Token, err
}

func (a *api) submit(ctx context.Context, operation, token, key string) (string, error) {
	return a.submitAgent(ctx, operation, token, agent, key)
}

func (a *api) submitAgent(ctx context.Context, operation, token, agentID, key string) (string, error) {
	var task struct {
		ID string `json:"task_id"`
	}
	err := a.request(ctx, operation, http.MethodPost, "/v1/tasks", token, object{
		"workspace_id": workspace, "agent_id": agentID, "input": object{"fixture": true}, "idempotency_key": key,
	}, &task, http.StatusAccepted)
	if err == nil && task.ID == "" {
		err = errors.New("submission omitted the task ID")
	}
	return task.ID, err
}

type node struct {
	api         *api
	path, token string
	interval    time.Duration
}

type lease struct {
	AttemptID string `json:"attempt_id"`
	Version   int64  `json:"lease_version"`
}

type assignment struct {
	lease
	ExpiresAt       time.Time `json:"expires_at"`
	CancelRequested bool      `json:"cancel_requested"`
}

func (a *api) register(ctx context.Context, id string) (node, error) {
	return a.registerNode(ctx, id, "self_managed", "none", agent, []string{large, small}, nil)
}

func (a *api) registerNode(ctx context.Context, id, mode, route, capability string, projects, readyModels []string) (node, error) {
	var key struct{ Token string }
	if err := a.admin(ctx, http.MethodPost, "nodes", object{
		"id": id, "name": id, "kind": "worker", "mode": mode, "model_route": route,
		"capacity": 1, "pool_id": pool, "project_ids": projects,
	}, &key, http.StatusCreated); err != nil {
		return node{}, err
	}
	n := node{api: a, path: "/v1/nodes/" + id, token: key.Token}
	var status struct {
		IntervalSeconds int64 `json:"heartbeat_interval_seconds"`
	}
	body := object{"kind": "worker", "model_route": route, "capabilities": []string{capability}}
	if readyModels != nil {
		body["ready_model_ids"] = readyModels
	}
	err := a.request(ctx, "", http.MethodPost, n.path+"/register", key.Token, body, &status, http.StatusOK)
	if err != nil {
		return node{}, err
	}
	if status.IntervalSeconds <= 0 {
		return node{}, errors.New("registration omitted the heartbeat interval")
	}
	n.interval = time.Duration(status.IntervalSeconds) * time.Second
	return n, nil
}

func (n node) claim(ctx context.Context, operation, key, taskID string) (*assignment, error) {
	body := object{"request_id": key}
	if taskID != "" {
		body["task_id"] = taskID
	}
	var result struct{ Assignment *assignment }
	err := n.api.request(ctx, operation, http.MethodPost, n.path+"/claim", n.token, body, &result, http.StatusOK, http.StatusNoContent)
	return result.Assignment, err
}

func (n node) heartbeat(ctx context.Context, operation string, active *assignment) error {
	var leases []lease
	if active != nil {
		leases = []lease{active.lease}
	}
	var response struct{ Assignments []assignment }
	err := n.api.request(ctx, operation, http.MethodPost, n.path+"/heartbeat", n.token, object{"leases": leases}, &response, http.StatusOK)
	if err != nil || active == nil {
		return err
	}
	for _, updated := range response.Assignments {
		if updated.AttemptID == active.AttemptID && updated.Version == active.Version {
			active.CancelRequested = updated.CancelRequested
			if updated.ExpiresAt.After(active.ExpiresAt) {
				active.ExpiresAt = updated.ExpiresAt
				return nil
			}
		}
	}
	return errors.New("heartbeat did not extend the active lease")
}

func (n node) finishRequest(active *assignment) (string, object) {
	status := "succeeded"
	if active.CancelRequested {
		status = "cancelled"
	}
	return n.path + "/attempts/" + active.AttemptID + "/finish", object{
		"lease_version": active.Version, "status": status, "reclaimed": true,
	}
}
