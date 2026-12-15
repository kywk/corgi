package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
)

type object = map[string]any

type api struct {
	base, token string
	reviewer    bool
	hc          *http.Client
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
	if strings.HasPrefix(path, "/v1/projects/") {
		r.Header.Set("A2A-Version", "1.0")
		r.Header.Set("Content-Type", "application/a2a+json")
		r.Header.Set("Accept", "application/a2a+json")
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
	f := &fixture{admin: admin, workspace: "os12-ws-" + run, pool: "os12-pool-" + run, agent: "os12-agent-" + run}
	workspace := "/v1/admin/workspaces/" + f.workspace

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
	var ids map[string]string
	if raw := os.Getenv("OS_PROJECT_IDS"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &ids); err != nil {
			return nil, err
		}
	}
	f.project = ids[f.workspace]
	if f.project == "" {
		if err := send(admin, "POST", "/v1/admin/workspaces", object{"id": f.workspace, "name": f.workspace}, 201, nil); err != nil {
			return nil, err
		}
		var created struct{ ID string }
		slug := "os12-" + run
		if err := send(admin, "POST", workspace+"/projects", object{"slug": slug, "name": slug, "limits": policy, "policy": policy}, 201, &created); err != nil {
			return nil, err
		}
		f.project = created.ID
	}
	if !strings.HasPrefix(f.project, "prj_") {
		return nil, fmt.Errorf("缺少正式 Project ID")
	}
	project := workspace + "/projects/" + f.project
	listing := project + "/publication"
	status, _, err := admin.do(ctx, "GET", listing, nil)
	if err != nil {
		return nil, err
	}
	if status != 200 && status != 404 {
		return nil, fmt.Errorf("讀取發布清冊失敗：HTTP %d", status)
	}
	if status == 404 {
		steps := []struct {
			method, path string
			body         any
			want         int
		}{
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
		contract := object{"contract_id": "session", "version": 1, "input_schema": object{"type": "object"}, "output_schema": object{"type": "object"},
			"semantics": object{"capability": capability}, "capabilities": object{"streaming": false, "multi_turn": false, "input_required": false, "cancel": true},
			"side_effects": "none", "idempotency": "required", "timeout_seconds": 300, "retention": object{"mode": "metadata_only"}}
		if err := send(admin, "POST", listing+"/drafts", object{
			"base_revision": 0, "change_reason_code": "session_fixture",
			"settings": object{
				"aliases":          []object{{"target": object{"type": "agent", "id": f.agent}, "alias": f.agent, "tool_name": "session", "contract": contract}},
				"direct_agent_ids": []string{f.agent}, "groups": object{},
				"agents": object{
					f.agent: object{"contract": contract, "company_revision": assignment.Agent.Revision, "assignment_revision": assignment.Revision},
				},
			},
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
	keys := workspace + "/api-keys"
	var list struct{ Revision int64 }
	if err := send(admin, "GET", keys, nil, 200, &list); err != nil {
		return nil, err
	}
	var key struct{ Token string }
	if err := send(admin, "POST", keys, object{"name": "os12", "environment": "non_prod", "owner": "fixture-author", "owningTeam": "qa", "revision": list.Revision,
		"grants": []object{{"projectId": f.project, "enabled": true, "actions": []string{"discover", "invoke", "read", "cancel"}, "targets": []string{f.agent}}}}, 201, &key); err != nil {
		return nil, err
	}
	if key.Token == "" {
		return nil, fmt.Errorf("核發回應缺少 token")
	}
	f.consumer = api{base: admin.base, token: key.Token, hc: admin.hc}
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
	status, body, err := consumer.do(ctx, "POST", "/v1/projects/"+f.project+"/agents/"+f.agent+"/http/message:send", object{
		"message": object{"messageId": key, "role": "ROLE_USER", "parts": []object{{"data": object{"case": key}}}}, "configuration": object{"returnImmediately": true},
	})
	if err != nil {
		return "", err
	}
	if status != 200 {
		return "", fmt.Errorf("送件失敗：HTTP %d %s", status, errCode(body))
	}
	var out struct {
		Task struct{ ID string }
	}
	if json.Unmarshal(body, &out) != nil || out.Task.ID == "" {
		return "", fmt.Errorf("A2A 未回傳 task.id")
	}
	return out.Task.ID, nil
}

func (f *fixture) cancel(ctx context.Context, consumer api, id string) error {
	status, body, err := consumer.do(ctx, "POST", "/v1/projects/"+f.project+"/agents/"+f.agent+"/http/tasks/"+id+":cancel", object{})
	if err != nil {
		return err
	}
	if status != 200 {
		return fmt.Errorf("取消失敗：HTTP %d %s", status, errCode(body))
	}
	return nil
}

func trimURL(s string) string { return strings.TrimRight(s, "/") }
