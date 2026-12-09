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

	"github.com/whippet/corgi/internal/agentresources"
)

type object = map[string]any

type api struct {
	base, token, user string
	reviewer          bool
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
	if a.reviewer {
		r.Header.Set("X-Integration-Actor", "fixture-reviewer")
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

// 測試後端缺少情境所需能力時回報 skipped。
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
	f := &fixture{admin: admin, project: "os12-" + run, workspace: "os12-ws-" + run, pool: "os12-pool-" + run, agent: "os12-agent-" + run}
	workspace := "/v1/admin/workspaces/" + f.workspace
	project := workspace + "/projects/" + f.project
	provider := "os12-provider-" + run
	policy := object{
		"capabilities": []string{capability}, "resource_pools": []string{f.pool},
		"model_ids": []string{modelID}, "max_concurrency": 100000, "model_request_budget": 100000,
	}
	send := func(caller api, method, path string, input any, want int, output any) error {
		status, body, err := caller.do(ctx, method, path, input)
		if err != nil {
			return err
		}
		if status != want {
			return fmt.Errorf("建立測試資料失敗 %s %s：HTTP %d %s", method, path, status, errCode(body))
		}
		if output != nil {
			return json.Unmarshal(body, output)
		}
		return nil
	}
	listing := project + "/publication"
	status, _, err := admin.do(ctx, "GET", listing, nil)
	if err != nil {
		return nil, err
	}
	if status != 200 {
		steps := []struct {
			method, path string
			body         any
			want         int
		}{
			{"POST", "/v1/admin/workspaces", object{"id": f.workspace, "name": f.workspace}, 201},
			{"POST", workspace + "/projects", object{"id": f.project, "name": f.project, "limits": policy, "policy": policy}, 201},
			{"PUT", "/v1/admin/resource-pools/" + f.pool, object{"capacity": poolCap}, 200},
			{"PUT", "/v1/admin/providers/" + provider, object{"kind": "openai_compatible", "name": provider,
				"endpoint": admin.base + "/fixture-provider/v1", "enabled": true, "expected_version": 0, "credential": "integration-model-credential"}, 200},
			{"POST", "/v1/admin/providers/" + provider + "/sync", object{}, 200},
			{"PUT", workspace + "/provider-grants/" + provider, object{"enabled": true}, 200},
			{"POST", "/v1/admin/company-agents", object{
				"id": f.agent, "name": f.agent, "enabled": true, "capability": capability, "provider_id": provider,
				"model_id": modelID, "model_route": "gateway", "model_requests": 1,
				"tools": []string{}, "pricing": object{"kind": "free"},
			}, 201},
		}
		for _, step := range steps {
			if err := send(admin, step.method, step.path, step.body, step.want, nil); err != nil {
				return nil, err
			}
		}
		var assignment struct {
			Revision int64
			Agent    struct{ Revision int64 }
		}
		if err := send(admin, "PUT", project+"/agents/"+f.agent, object{"allow_project_customization": false}, 200, &assignment); err != nil {
			return nil, err
		}
		var draft struct {
			ID      string `json:"draft_id"`
			Version int64  `json:"draft_version"`
		}
		if err := send(admin, "POST", listing+"/drafts", object{
			"base_revision": 0, "change_reason_code": "session_fixture",
			"settings": object{"direct_agent_ids": []string{f.agent}, "groups": object{}, "agents": object{
				f.agent: object{"company_revision": assignment.Agent.Revision, "assignment_revision": assignment.Revision},
			}},
		}, 201, &draft); err != nil {
			return nil, err
		}
		path := listing + "/drafts/" + draft.ID
		reviewer := admin
		reviewer.reviewer = true
		for _, step := range []struct {
			action string
			caller api
		}{
			{"preflight", admin}, {"approve", reviewer}, {"publish", admin},
		} {
			if err := send(step.caller, "POST", path+"/"+step.action, object{"expected_draft_version": draft.Version}, 200, nil); err != nil {
				return nil, err
			}
		}
	}
	var key struct{ Token string }
	if err := send(admin, "POST", project+"/keys", object{"name": "os12", "environment": "non_prod",
		"owner_actor_id": "fixture-author", "owning_team": "qa"}, 201, &key); err != nil {
		return nil, err
	}
	f.consumer = api{base: admin.base, token: key.Token, user: testUser, hc: admin.hc}
	return f, nil
}

// issueNode 核發受管 Worker 節點並報到，回傳 token（只在記憶體中使用）。
func (f *fixture) issueNode(ctx context.Context, id string) (string, error) {
	status, body, err := f.admin.do(ctx, "POST", "/v1/admin/nodes", object{
		"id": id, "name": id, "kind": "worker", "mode": "managed", "model_route": "gateway", "capacity": 1,
		"pool_id": f.pool, "projects": []object{{"workspace_id": f.workspace, "project_id": f.project}},
	})
	if err != nil || status != 201 {
		return "", fmt.Errorf("核發節點失敗：HTTP %d %s", status, errCode(body))
	}
	var out struct{ Token string }
	_ = json.Unmarshal(body, &out)
	node := api{base: f.admin.base, token: out.Token, hc: f.admin.hc}
	status, body, err = node.do(ctx, "POST", "/v1/nodes/"+id+"/register", object{
		"kind": "worker", "model_route": "gateway", "capabilities": []string{capability},
		"ready_model_ids": []string{modelID},
		"agent_resource_capabilities": agentresources.Capabilities{
			ManifestVersions: []int{agentresources.PolicyVersion}, ContentFormats: []string{agentresources.TextFormat},
			MaxResolvedTextBytes: agentresources.MaxResolveBytes, RuntimeCapabilities: []string{agentresources.LayeredLoad},
		},
	})
	if err != nil || status != 200 {
		return "", fmt.Errorf("節點報到失敗：HTTP %d %s", status, errCode(body))
	}
	return out.Token, nil
}

func (f *fixture) submit(ctx context.Context, consumer api) (string, error) {
	key := fmt.Sprintf("os12-%d-%d", time.Now().UnixNano(), f.seq.Add(1))
	status, body, err := consumer.do(ctx, "POST", "/v1/tasks", object{
		"target": object{"type": "agent", "id": f.agent}, "input": object{"case": key}, "idempotency_key": key,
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
