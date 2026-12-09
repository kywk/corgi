package contracts

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const singleTrackFixtures = "fixtures/single-track/"

type singleTrackStep struct {
	As     string          `json:"as"`
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Body   json.RawMessage `json:"body"`
	Expect struct {
		Status    int             `json:"status"`
		ErrorCode string          `json:"error_code"`
		Body      json.RawMessage `json:"body"`
	} `json:"expect"`
}

type singleTrackOperation struct {
	ID          string `json:"operationId"`
	RequestBody struct {
		Content map[string]struct{ Schema policyWireSchema }
	} `json:"requestBody"`
	Responses map[string]policyWireResponse `json:"responses"`
}

// TestSingleTrackScopeFixture 驗證單軌 fixture（Workspace、Project、Key、目標、任務）
// 的形狀符合 OpenAPI、歸屬鏈完整，且每個步驟的路由、狀態碼與錯誤碼都有文件。
func TestSingleTrackScopeFixture(t *testing.T) {
	var spec policyOpenAPI
	readJSON(t, "openapi-v1.json", &spec)
	var fixture struct {
		Contract   string
		Workspaces []json.RawMessage
		Projects   []json.RawMessage
		Keys       []json.RawMessage
		Tasks      []json.RawMessage
		Targets    map[string]json.RawMessage
		Principals map[string]struct {
			Kind  string
			KeyID string `json:"key_id"`
		}
		Steps map[string]singleTrackStep
	}
	readJSON(t, singleTrackFixtures+"scope.json", &fixture)
	if fixture.Contract != "single-track-v1" || len(fixture.Steps) == 0 {
		t.Fatal("missing single-track scope fixture")
	}

	type scope struct{ Workspace, Project string }
	workspaces := make(map[string]bool)
	projects := make(map[scope]bool)
	check := func(name string, items []json.RawMessage, visit func(raw json.RawMessage)) {
		for _, raw := range items {
			spec.schemaFields(t, policyWireSchema{Ref: "#/components/schemas/" + name}, raw)
			visit(raw)
		}
	}
	check("Workspace", fixture.Workspaces, func(raw json.RawMessage) {
		var v struct{ ID string }
		_ = json.Unmarshal(raw, &v)
		if workspaces[v.ID] {
			t.Errorf("duplicate workspace %s", v.ID)
		}
		workspaces[v.ID] = true
	})
	check("Project", fixture.Projects, func(raw json.RawMessage) {
		var v struct {
			WorkspaceID string `json:"workspace_id"`
			ID          string
		}
		_ = json.Unmarshal(raw, &v)
		key := scope{v.WorkspaceID, v.ID}
		if !workspaces[v.WorkspaceID] || projects[key] {
			t.Errorf("project %v has no workspace or is duplicated", key)
		}
		projects[key] = true
	})
	keyScopes := make(map[string]scope)
	check("ProjectKey", fixture.Keys, func(raw json.RawMessage) {
		var v struct {
			ID          string
			WorkspaceID string `json:"workspace_id"`
			ProjectID   string `json:"project_id"`
		}
		_ = json.Unmarshal(raw, &v)
		keyScopes[v.ID] = scope{v.WorkspaceID, v.ProjectID}
		if !projects[keyScopes[v.ID]] {
			t.Errorf("key %s belongs to an unknown project", v.ID)
		}
	})
	taskScopes := make(map[string]scope)
	check("Task", fixture.Tasks, func(raw json.RawMessage) {
		var v struct {
			TaskID      string `json:"task_id"`
			WorkspaceID string `json:"workspace_id"`
			ProjectID   string `json:"project_id"`
		}
		_ = json.Unmarshal(raw, &v)
		taskScopes[v.TaskID] = scope{v.WorkspaceID, v.ProjectID}
		if !projects[taskScopes[v.TaskID]] {
			t.Errorf("task %s belongs to an unknown project", v.TaskID)
		}
	})
	for project, raw := range fixture.Targets {
		spec.schemaFields(t, policyWireSchema{Ref: "#/components/schemas/Targets"}, raw)
		if !slices.ContainsFunc(fixture.Projects, func(p json.RawMessage) bool {
			var v struct{ ID string }
			_ = json.Unmarshal(p, &v)
			return v.ID == project
		}) {
			t.Errorf("targets refer to unknown project %s", project)
		}
	}

	operationFor := func(method, path string) (singleTrackOperation, bool) {
		for pattern, item := range spec.Paths {
			if raw, ok := item[strings.ToLower(method)]; ok && matchesPolicyRoute(pattern, path) {
				var op singleTrackOperation
				if err := json.Unmarshal(raw, &op); err != nil {
					t.Fatal(err)
				}
				return op, true
			}
		}
		return singleTrackOperation{}, false
	}
	for id, step := range fixture.Steps {
		t.Run(id, func(t *testing.T) {
			if _, found := operationFor(step.Method, step.Path); !found {
				t.Fatalf("%s %s is not described in OpenAPI", step.Method, step.Path)
			}
			op, _ := operationFor(step.Method, step.Path)
			response, ok := op.Responses[strconv.Itoa(step.Expect.Status)]
			if !ok {
				t.Fatalf("HTTP %d is not documented for %s", step.Expect.Status, op.ID)
			}
			if response.Ref != "" {
				response = spec.Components.Responses[strings.TrimPrefix(response.Ref, "#/components/responses/")]
			}
			if step.Expect.ErrorCode != "" {
				media := response.Content["application/json"]
				if !spec.permitsErrorCode(media.Schema, json.RawMessage(strconv.Quote(step.Expect.ErrorCode))) {
					t.Errorf("error code %s is not documented for HTTP %d", step.Expect.ErrorCode, step.Expect.Status)
				}
			}
			if request, ok := op.RequestBody.Content["application/json"]; ok && step.Expect.Status < 400 && len(step.Body) != 0 {
				spec.schemaFields(t, request.Schema, step.Body)
			}
			// 跨範圍讀取一律 404：持有 Key 的範圍與目標資源的範圍不同。
			if step.Expect.Status == 404 && step.Method == "GET" && strings.HasPrefix(step.Path, "/v1/tasks/") {
				key := fixture.Principals[step.As].KeyID
				task := taskScopes[strings.TrimPrefix(step.Path, "/v1/tasks/")]
				if key == "" || keyScopes[key] == task {
					t.Errorf("%s: a 404 task read must cross a Project boundary", id)
				}
			}
		})
	}
}

// TestSingleTrackDispatchFixture 驗證調度情境：送件格式符合 TaskSubmission，
// 發布清冊中的 Group 成員、Provider 授權撤銷後的可用模型與備援結果一致。
func TestSingleTrackDispatchFixture(t *testing.T) {
	var spec policyOpenAPI
	readJSON(t, "openapi-v1.json", &spec)
	var fixture struct {
		Contract string
		Revoke   struct {
			WorkspaceID string `json:"workspace_id"`
			ProviderID  string `json:"provider_id"`
		}
		EligibleModels struct {
			After map[string][][2]string
		} `json:"eligible_models"`
		Bindings map[string]struct {
			ProviderID string `json:"provider_id"`
			ModelID    string `json:"model_id"`
		} `json:"bindings"`
		Publication struct {
			DirectAgentIDs []string `json:"direct_agent_ids"`
			Groups         map[string]struct {
				Strategy string
				AgentIDs []string `json:"agent_ids"`
			}
		}
		Submissions map[string]struct {
			Request  json.RawMessage
			Attempts []struct {
				AgentID string `json:"agent_id"`
				Outcome string
			}
			Fallback bool
			Skipped  []string `json:"skipped_agent_ids"`
		}
	}
	readJSON(t, singleTrackFixtures+"dispatch.json", &fixture)
	if fixture.Contract != "single-track-v1" || len(fixture.Submissions) == 0 {
		t.Fatal("missing single-track dispatch fixture")
	}
	for name, submission := range fixture.Submissions {
		spec.schemaFields(t, policyWireSchema{Ref: "#/components/schemas/TaskSubmission"}, submission.Request)
		var request struct {
			Target struct{ Type, ID string }
		}
		_ = json.Unmarshal(submission.Request, &request)
		members := []string{request.Target.ID}
		if request.Target.Type == "group" {
			group, ok := fixture.Publication.Groups[request.Target.ID]
			if !ok {
				t.Errorf("%s: target group is not published", name)
			}
			members = group.AgentIDs
		} else if !slices.Contains(fixture.Publication.DirectAgentIDs, request.Target.ID) {
			t.Errorf("%s: target agent is not published", name)
		}
		for _, attempt := range submission.Attempts {
			if !slices.Contains(members, attempt.AgentID) {
				t.Errorf("%s: attempt agent %s is not a member of the target", name, attempt.AgentID)
			}
		}
		for _, skipped := range submission.Skipped {
			binding := fixture.Bindings[skipped]
			if binding.ProviderID != fixture.Revoke.ProviderID {
				t.Errorf("%s: skipped agent %s is not bound to the revoked provider", name, skipped)
			}
		}
		if !submission.Fallback && len(submission.Attempts) > 1 {
			t.Errorf("%s: multiple attempts require a confirmed-not-sent fallback", name)
		}
	}
	for _, pair := range fixture.EligibleModels.After[fixture.Revoke.WorkspaceID] {
		if pair[0] == fixture.Revoke.ProviderID {
			t.Errorf("revoked provider %s is still eligible", pair[0])
		}
	}
}
