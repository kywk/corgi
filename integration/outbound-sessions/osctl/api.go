package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

type object = map[string]any

type api struct {
	base, token, user string
	hc                *http.Client
}

func newHTTPClient(timeout time.Duration, keepAlive bool) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext:         (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
			DisableKeepAlives:   !keepAlive,
			MaxIdleConnsPerHost: 64,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (a api) do(ctx context.Context, method, path string, in any) (int, []byte, error) {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return 0, nil, err
		}
		body = bytes.NewReader(raw)
	}
	r, err := http.NewRequestWithContext(ctx, method, a.base+path, body)
	if err != nil {
		return 0, nil, err
	}
	if in != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if a.token != "" {
		r.Header.Set("Authorization", "Bearer "+a.token)
	}
	if a.user != "" {
		r.Header.Set("X-Gateway-User-ID", a.user)
	}
	resp, err := a.hc.Do(r)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	buf, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, buf, err
}

// errCode 只取錯誤碼，不回傳訊息本文，避免輸出敏感內容。
func errCode(body []byte) string {
	var e struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &e) != nil {
		return ""
	}
	return e.Error.Code
}

// 契約端點尚未實作時（路由不存在）回報 skipped。
type skipError struct{ reason string }

func (e skipError) Error() string { return e.reason }

const (
	capability = "notes.summarize"
	modelID    = "assistant"
	testUser   = "os12-user"
)

// fixture 為一次測試用的 Project／Workspace／Agent／資源池與消費端金鑰。
type fixture struct {
	admin     api
	project   string
	workspace string
	pool      string
	agent     string
	consumer  api
	seq       atomic.Int64
}

func newFixture(ctx context.Context, admin api, run string, poolCap int) (*fixture, error) {
	f := &fixture{admin: admin, project: "os12-" + run, workspace: "ws", pool: "os12-pool-" + run, agent: "os12-agent-" + run}
	policy := object{
		"workspace_ids": []string{f.workspace}, "capabilities": []string{capability}, "resource_pools": []string{f.pool},
		"model_ids": []string{modelID}, "max_concurrency": 100000, "model_request_budget": 100000,
	}
	steps := []struct {
		method, path string
		body         any
		want         int
	}{
		{"POST", "/v1/admin/projects", object{"id": f.project, "name": f.project, "limits": policy, "policy": policy}, 201},
		{"PUT", "/v1/admin/projects/" + f.project + "/workspaces/" + f.workspace, object{"name": f.workspace, "enabled": true}, 200},
		{"PUT", "/v1/admin/resource-pools/" + f.pool, object{"capacity": poolCap}, 200},
		{"POST", "/v1/admin/company-agents", object{
			"id": f.agent, "name": f.agent, "enabled": true, "capability": capability, "model_id": "", "model_route": "external",
			"model_requests": 0, "tools": []string{}, "harness": "", "skills": []string{},
			"pricing": object{"kind": "free", "amount_minor": 0, "currency": ""},
		}, 201},
		{"PUT", "/v1/admin/projects/" + f.project + "/workspaces/" + f.workspace + "/agents/" + f.agent, object{"allow_project_customization": false}, 200},
	}
	for _, s := range steps {
		status, body, err := admin.do(ctx, s.method, s.path, s.body)
		if err != nil {
			return nil, err
		}
		if status != s.want {
			return nil, fmt.Errorf("建立測試資料失敗 %s %s：HTTP %d %s", s.method, s.path, status, errCode(body))
		}
	}
	status, body, err := admin.do(ctx, "POST", "/v1/admin/projects/"+f.project+"/keys", object{"name": "os12", "workspace_ids": []string{f.workspace}})
	if err != nil || status != 201 {
		return nil, fmt.Errorf("建立 Project key 失敗：HTTP %d", status)
	}
	var key struct{ Token string }
	_ = json.Unmarshal(body, &key)
	f.consumer = api{base: admin.base, token: key.Token, user: testUser, hc: admin.hc}
	return f, nil
}

// issueNode 核發外部 Worker 節點並報到，回傳 token（只在記憶體中使用）。
func (f *fixture) issueNode(ctx context.Context, id string) (string, error) {
	status, body, err := f.admin.do(ctx, "POST", "/v1/admin/nodes", object{
		"id": id, "name": id, "kind": "worker", "mode": "self_managed", "model_route": "external", "capacity": 1,
		"pool_id": f.pool, "project_ids": []string{f.project}, "workspace_ids": []string{f.workspace},
	})
	if err != nil || status != 201 {
		return "", fmt.Errorf("核發節點失敗：HTTP %d %s", status, errCode(body))
	}
	var out struct{ Token string }
	_ = json.Unmarshal(body, &out)
	node := api{base: f.admin.base, token: out.Token, hc: f.admin.hc}
	status, body, err = node.do(ctx, "POST", "/v1/nodes/"+id+"/register", object{
		"kind": "worker", "model_route": "external", "capabilities": []string{capability},
	})
	if err != nil || status != 200 {
		return "", fmt.Errorf("節點報到失敗：HTTP %d %s", status, errCode(body))
	}
	return out.Token, nil
}

func (f *fixture) submit(ctx context.Context, consumer api) (string, error) {
	key := fmt.Sprintf("os12-%d-%d", time.Now().UnixNano(), f.seq.Add(1))
	status, body, err := consumer.do(ctx, "POST", "/v1/tasks", object{
		"workspace_id": f.workspace, "agent_id": f.agent, "input": object{"case": key}, "idempotency_key": key,
	})
	if err != nil {
		return "", err
	}
	if status != 202 {
		return "", fmt.Errorf("送件失敗：HTTP %d %s", status, errCode(body))
	}
	var out struct {
		TaskID string `json:"task_id"`
	}
	_ = json.Unmarshal(body, &out)
	return out.TaskID, nil
}

func (f *fixture) cancel(ctx context.Context, consumer api, id string) {
	_, _, _ = consumer.do(ctx, "POST", "/v1/tasks/"+id+"/cancel", object{})
}

func trimURL(s string) string { return strings.TrimRight(s, "/") }
