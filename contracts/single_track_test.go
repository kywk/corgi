package contracts

import (
	"bytes"
	"encoding/json"
	"reflect"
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

type singleTrackScope struct{ Workspace, Project string }

type singleTrackOperation struct {
	Parameters  []queryParameter
	ID          string `json:"operationId"`
	RequestBody struct {
		Content map[string]struct{ Schema policyWireSchema }
	} `json:"requestBody"`
	Responses map[string]policyWireResponse `json:"responses"`
}

// TestSingleTrackScopeFixture 驗證單軌 fixture（Workspace、Project、Key、目標、任務）
// 分別依 OpenAPI 與 A2A 驗證，並檢查歸屬、冪等與跨範圍拒絕。
func TestSingleTrackScopeFixture(t *testing.T) {
	var spec policyOpenAPI
	readJSON(t, "openapi-v1.json", &spec)
	var fixture struct {
		Contract   string
		Workspaces []json.RawMessage
		Projects   []json.RawMessage
		Keys       []json.RawMessage
		A2A        map[string]singleTrackStep
		Directory  map[string]json.RawMessage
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

	type scope = singleTrackScope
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
	keyScopes := make(map[string]map[scope]bool)
	check("WorkspaceKey", fixture.Keys, func(raw json.RawMessage) {
		var v struct {
			ID, WorkspaceID string
			Grants          []struct {
				ProjectID string
				Enabled   bool
			}
		}
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		grants := map[scope]bool{}
		for _, grant := range v.Grants {
			target := scope{v.WorkspaceID, grant.ProjectID}
			if _, seen := grants[target]; seen || !projects[target] {
				t.Fatalf("duplicate or out-of-scope grant for %s: %v", v.ID, target)
			}
			grants[target] = grant.Enabled
		}
		keyScopes[v.ID] = grants
	})
	aliases := map[string]map[string]bool{}
	for project, raw := range fixture.Directory {
		var page struct {
			Items []struct {
				Alias   string
				CardURL string `json:"card_url"`
			}
		}
		if err := json.Unmarshal(raw, &page); err != nil || len(page.Items) == 0 {
			t.Fatalf("invalid fixture directory for %s", project)
		}
		aliases[project] = map[string]bool{}
		for _, item := range page.Items {
			if item.Alias == "" || aliases[project][item.Alias] || item.CardURL != "https://gateway.example.invalid/v1/projects/"+project+"/agents/"+item.Alias+"/.well-known/agent-card.json" {
				t.Fatalf("invalid or duplicate published alias %q", item.Alias)
			}
			aliases[project][item.Alias] = true
		}
		if !slices.ContainsFunc(fixture.Projects, func(p json.RawMessage) bool {
			var v struct{ ID string }
			_ = json.Unmarshal(p, &v)
			return v.ID == project
		}) {
			t.Errorf("directory refers to unknown project %s", project)
		}
	}

	callers := map[string]map[scope]bool{}
	for name, principal := range fixture.Principals {
		if principal.Kind == "key" {
			keyScope, ok := keyScopes[principal.KeyID]
			if !ok {
				t.Fatalf("%s has no workspace key", name)
			}
			callers[name] = keyScope
		}
	}
	var owner scope
	for _, raw := range fixture.Projects {
		var p struct {
			ID, Slug    string
			WorkspaceID string `json:"workspace_id"`
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
		if p.Slug == "pr-notes" {
			owner = scope{p.WorkspaceID, p.ID}
		}
	}
	if len(callers["key-notes"]) != 2 {
		t.Fatal("missing multi-project key")
	}
	for target, enabled := range callers["key-notes"] {
		if !enabled || !aliases[target.Project]["summary"] {
			t.Fatal("missing same-name publication")
		}
	}
	checkA2ASteps(t, fixture.A2A, owner, callers, aliases[owner.Project])
	if step := fixture.Steps["list-agents"]; step.Method != "GET" || step.Path != "/v1/projects/"+owner.Project+"/agents" || step.Expect.Status != 200 || step.As != "key-notes" || string(step.Expect.Body) != strconv.Quote("directory/"+owner.Project) {
		t.Fatal("invalid directory request")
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
			op, found := operationFor(step.Method, step.Path)
			if !found {
				t.Fatalf("%s %s is not described in OpenAPI", step.Method, step.Path)
			}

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
			if id == "list-agents" {
				params := op.Parameters
				if raw := spec.Paths[step.Path]["parameters"]; raw != nil {
					var shared []queryParameter
					if err := json.Unmarshal(raw, &shared); err != nil {
						t.Fatal(err)
					}
					params = append(params, shared...)
				}
				if !slices.ContainsFunc(params, func(p queryParameter) bool {
					if p.Ref != "" {
						p = spec.Components.Parameters[strings.TrimPrefix(p.Ref, "#/components/parameters/")]
					}
					return p.Name == "cursor" && p.In == "query" && !p.Required
				}) {
					t.Error("directory must accept an optional cursor")
				}
				checkDirectorySchema(t, spec, response.Content["application/json"].Schema, fixture.Directory)
			}
		})
	}
}

func checkA2ASteps(t *testing.T, steps map[string]singleTrackStep, owner singleTrackScope, callers map[string]map[singleTrackScope]bool, aliases map[string]bool) {
	t.Helper()

	for id, status := range map[string]int{
		"submit-direct": 200, "replay-submit": 200, "submit-group": 200, "reject-scope-fields": 400,
		"submit-unpublished-target": 404, "read-own-task": 200, "read-sibling-project-task": 404, "read-other-workspace-task": 404,
	} {
		step := steps[id]
		caller, ok := callers[step.As]
		if !ok || step.Expect.Status != status || caller[owner] != (status != 404) {
			t.Fatalf("%s: wrong consumer scope or status", id)
		}
		for target := range caller {
			if id == "read-sibling-project-task" && target.Workspace != owner.Workspace || id == "read-other-workspace-task" && target.Workspace == owner.Workspace {
				t.Errorf("%s: wrong workspace boundary", id)
			}
		}
		alias := "summary"
		if id == "submit-group" {
			alias = "chain"
		}
		if !aliases[alias] {
			t.Errorf("%s: wrong publication owner", id)
		}
		base := "/v1/projects/" + owner.Project + "/agents/" + alias + "/http"
		if strings.HasPrefix(id, "read-") {
			if step.Method != "GET" || step.Path != base+"/tasks/task-notes-1" || len(step.Body) != 0 {
				t.Errorf("%s: invalid GetTask", id)
			}
		} else {
			if step.Method != "POST" || step.Path != base+"/message:send" {
				t.Errorf("%s: invalid SendMessage", id)
			}
			var req struct {
				Message struct {
					MessageID string
					Role      string
					Parts     []struct{ Data map[string]any }
				}
				Configuration struct{ ReturnImmediately bool }
				WorkspaceID   string `json:"workspace_id"`
			}
			decodeStrictFixture(t, step.Body, &req)
			m := req.Message
			if (req.WorkspaceID != "") != (status == 400) || !req.Configuration.ReturnImmediately || m.MessageID == "" || m.Role != "ROLE_USER" || len(m.Parts) != 1 || m.Parts[0].Data == nil {
				t.Errorf("%s: invalid A2A input or scope override case", id)
			}
		}
		if status == 200 {
			task := decodePolicyObject(t, step.Expect.Body)
			if step.Method == "POST" {
				if len(task) != 1 {
					t.Fatalf("%s: unexpected SendMessage fields", id)
				}
				task, _ = task["task"].(map[string]any)
			}
			if id == "submit-group" {
				if task["id"] != "task-chain-1" {
					t.Error("group must create its own task")
				}
			} else if task["id"] != "task-notes-1" || !reflect.DeepEqual(task, decodePolicyObject(t, steps["read-own-task"].Expect.Body)) {
				t.Errorf("%s: SendMessage and GetTask disagree", id)
			}
			if len(task) != 3 || task["contextId"] == nil || task["contextId"] == "" || !reflect.DeepEqual(task["status"], map[string]any{"state": "TASK_STATE_SUBMITTED"}) {
				t.Errorf("%s: malformed Task", id)
			}
		} else if len(step.Expect.Body) != 0 {
			t.Errorf("%s: rejection exposes task data", id)
		}
	}
	if !reflect.DeepEqual(decodePolicyObject(t, steps["submit-direct"].Body), decodePolicyObject(t, steps["replay-submit"].Body)) || steps["submit-direct"].As != steps["replay-submit"].As {
		t.Error("replay must repeat the same message and return the same task")
	}
}

func decodeStrictFixture(t *testing.T, raw json.RawMessage, dest any) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dest); err != nil {
		t.Fatal(err)
	}
}

func checkDirectorySchema(t *testing.T, spec policyOpenAPI, page policyWireSchema, pages map[string]json.RawMessage) {
	t.Helper()
	resolve := func(schema policyWireSchema) policyWireSchema {
		if schema.Ref != "" {
			return spec.Components.Schemas[strings.TrimPrefix(schema.Ref, "#/components/schemas/")]
		}
		return schema
	}
	page = resolve(page)
	if _, ok := page.Properties["next_cursor"]; !ok || len(page.Properties) != 2 || !slices.Equal(page.Required, []string{"items"}) {
		t.Fatal("expected items and optional next_cursor")
	}
	var item policyWireSchema
	if err := json.Unmarshal(resolve(page.Properties["items"]).Items, &item); err != nil {
		t.Fatal(err)
	}
	item = resolve(item)
	if len(item.Properties) != 2 || !slices.Contains(item.Required, "alias") || !slices.Contains(item.Required, "card_url") {
		t.Fatal("expected alias and card_url")
	}
	for _, raw := range pages {
		spec.schemaFields(t, page, raw)
		var body struct{ Items []json.RawMessage }
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatal(err)
		}
		for _, entry := range body.Items {
			spec.schemaFields(t, item, entry)
		}
	}
}

// TestSingleTrackDispatchFixture 驗證內部調度輸入，
// 發布清冊中的 Group 成員、Provider 授權撤銷後的可用模型與備援結果一致。
func TestSingleTrackDispatchFixture(t *testing.T) {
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
		var request struct {
			Target struct{ Type, ID string }
			Input  map[string]any
			Key    string `json:"idempotency_key"`
		}
		decodeStrictFixture(t, submission.Request, &request)
		if request.Input == nil || request.Key == "" || request.Target.ID == "" || (request.Target.Type != "agent" && request.Target.Type != "group") {
			t.Fatalf("%s: invalid internal dispatch request", name)
		}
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
