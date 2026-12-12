package contracts

import (
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	policyFixtureDir = "fixtures/agent-resource-policy/"
	policyPath       = "/v1/admin/agent-resources/{resource_id}/policy"
	effectivePath    = "/v1/admin/workspaces/{workspace_id}/projects/{project_id}/effective-agent-resources"
)

var agentResourcePolicyRoutes = map[string]bool{
	"GET " + policyPath:                                             true,
	"GET " + policyPath + "/draft":                                  true,
	"PUT " + policyPath + "/draft":                                  true,
	"POST " + policyPath + "/draft/preflight":                       true,
	"GET " + policyPath + "/draft/preflight/{preflight_id}/impacts": true,
	"POST " + policyPath + "/draft/approve":                         true,
	"POST " + policyPath + "/draft/reject":                          true,
	"POST " + policyPath + "/publish":                               true,
	"GET " + policyPath + "/revisions":                              true,
	"GET " + policyPath + "/revisions/{revision}":                   true,
	"POST " + policyPath + "/emergency-disable":                     true,
	"GET " + policyPath + "/emergency-disables/{disable_id}":        true,
	"GET " + effectivePath:                                          true,
	"PUT " + effectivePath + "/{resource_id}/selection":             true,
}

type policyWireCase struct {
	Name        string          `json:"name"`
	Actor       string          `json:"actor"`
	OperationID string          `json:"operation_id"`
	Method      string          `json:"method"`
	Path        string          `json:"path"`
	Request     json.RawMessage `json:"request"`
	Status      int             `json:"expected_status"`
	Body        json.RawMessage `json:"expected_body"`
	ETag        string          `json:"expected_etag"`
}

func TestAgentResourcePolicyGovernanceBindings(t *testing.T) {
	var fixture struct{ Cases []policyWireCase }
	readAgentResourceJSON(t, policyFixtureDir+"admin.json", &fixture)
	cases := make(map[string]policyWireCase)
	for _, c := range fixture.Cases {
		cases[c.Name] = c
	}
	published := decodePolicyObject(t, cases["publish-reviewed-policy"].Body)
	approved := decodePolicyObject(t, cases["second-person-approves"].Body)
	preflight := decodePolicyObject(t, cases["preflight"].Body)
	approveInput := decodePolicyObject(t, cases["second-person-approves"].Request)
	publishInput := decodePolicyObject(t, cases["publish-reviewed-policy"].Request)
	if reflect.DeepEqual(published["author"], approved["actor"]) || !reflect.DeepEqual(published["review"], approved) {
		t.Error("published policy must carry the separate approver's decision")
	}
	for _, field := range []string{"preflight_id", "preflight_digest"} {
		if approved[field] != preflight[field] || approveInput[field] != preflight[field] || publishInput[field] != preflight[field] {
			t.Errorf("%s must bind the same preflight in the review and publish", field)
		}
	}
	if preflight["draft_version"] != approveInput["expected_draft_version"] ||
		preflight["draft_version"] != publishInput["expected_draft_version"] ||
		preflight["base_revision"] != published["previous_revision"] {
		t.Error("review and publish must bind the same candidate and base revisions")
	}
	for _, pair := range [][2]string{
		{"publish-reviewed-policy", "publish-idempotent-replay"},
		{"emergency-fences-project-a", "emergency-replays-the-same-disable"},
	} {
		first, replay := cases[pair[0]], cases[pair[1]]
		if first.Actor != replay.Actor || first.Status != replay.Status ||
			!reflect.DeepEqual(decodePolicyObject(t, first.Request), decodePolicyObject(t, replay.Request)) ||
			!reflect.DeepEqual(decodePolicyObject(t, first.Body), decodePolicyObject(t, replay.Body)) {
			t.Errorf("%s and %s must preserve the request key and the accepted receipt", pair[0], pair[1])
		}
	}
}

type policyWireSchema struct {
	Ref                  string                      `json:"$ref"`
	Required             []string                    `json:"required"`
	Properties           map[string]policyWireSchema `json:"properties"`
	AdditionalProperties json.RawMessage             `json:"additionalProperties"`
	Enum                 []json.RawMessage           `json:"enum"`
	Const                json.RawMessage             `json:"const"`
	Default              json.RawMessage             `json:"default"`
	Pattern              string                      `json:"pattern"`
	AllOf                []policyWireSchema          `json:"allOf"`
	AnyOf                []policyWireSchema          `json:"anyOf"`
	OneOf                []policyWireSchema          `json:"oneOf"`
	Items                json.RawMessage             `json:"items"`
}

type policyWireResponse struct {
	Ref     string                     `json:"$ref"`
	Headers map[string]json.RawMessage `json:"headers"`
	Content map[string]struct {
		Schema policyWireSchema `json:"schema"`
	} `json:"content"`
}

type queryParameter struct {
	Ref      string `json:"$ref"`
	Name, In string
	Required bool
}

type policyOpenAPI struct {
	Paths      map[string]map[string]json.RawMessage `json:"paths"`
	Components struct {
		Parameters map[string]queryParameter
		Schemas    map[string]policyWireSchema   `json:"schemas"`
		Responses  map[string]policyWireResponse `json:"responses"`
	} `json:"components"`
}

func (spec policyOpenAPI) schemaFields(t *testing.T, schema policyWireSchema, body json.RawMessage) {
	t.Helper()
	if schema.Ref != "" {
		target := strings.TrimPrefix(schema.Ref, "#/components/schemas/")
		resolved, ok := spec.Components.Schemas[target]
		if !ok {
			t.Fatalf("missing schema %s", target)
		}
		schema = resolved
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	for _, name := range schema.Required {
		if _, ok := fields[name]; !ok {
			t.Errorf("fixture missing required property %q", name)
		}
	}
	if string(schema.AdditionalProperties) == "false" {
		for name := range fields {
			if _, ok := schema.Properties[name]; !ok {
				t.Errorf("fixture contains undocumented property %q", name)
			}
		}
	}
}

func (spec policyOpenAPI) permitsErrorCode(schema policyWireSchema, code json.RawMessage) bool {
	if schema.Ref != "" {
		target := strings.TrimPrefix(schema.Ref, "#/components/schemas/")
		resolved, ok := spec.Components.Schemas[target]
		return ok && spec.permitsErrorCode(resolved, code)
	}
	for _, part := range schema.AllOf {
		if !spec.permitsErrorCode(part, code) {
			return false
		}
	}
	if len(schema.AnyOf) != 0 && !slices.ContainsFunc(schema.AnyOf, func(part policyWireSchema) bool {
		return spec.permitsErrorCode(part, code)
	}) {
		return false
	}
	value := schema.Properties["error"].Properties["code"]
	return (len(value.Const) == 0 || string(value.Const) == string(code)) &&
		(len(value.Enum) == 0 || slices.ContainsFunc(value.Enum, func(item json.RawMessage) bool {
			return string(item) == string(code)
		}))
}

func TestAgentResourcePolicyPlatformAcceptanceContract(t *testing.T) {
	var spec policyOpenAPI
	readAgentResourceJSON(t, "openapi-v1.json", &spec)
	var example struct {
		Settings json.RawMessage `json:"settings"`
	}
	readAgentResourceJSON(t, "../examples/rudy-apply/platform-policy-cases.json", &example)
	schemas := spec.Components.Schemas
	settings := schemas["AgentResourcePolicySettings"]
	spec.schemaFields(t, settings, example.Settings)
	var suites struct {
		Cases []json.RawMessage `json:"platform_cases"`
	}
	if err := json.Unmarshal(example.Settings, &suites); err != nil || len(suites.Cases) != 4 {
		t.Fatalf("expected four synthetic platform cases: %v", err)
	}
	item := func(schema policyWireSchema) policyWireSchema {
		t.Helper()
		var out policyWireSchema
		if err := json.Unmarshal(schema.Items, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	caseItem := item(settings.Properties["platform_cases"])
	if caseItem.Ref != "#/components/schemas/PlatformAcceptanceCase" {
		t.Fatal("policy must use the platform-owned synthetic case shape")
	}
	for _, c := range suites.Cases {
		spec.schemaFields(t, caseItem, c)
	}
	caseSchema := schemas["PlatformAcceptanceCase"]
	for _, field := range []string{"tool_fixtures", "create_test_ticket"} {
		if _, ok := caseSchema.Properties[field]; ok {
			t.Errorf("platform case schema exposes %s", field)
		}
	}
	for _, name := range []string{"RudyResourceComparison", "AgentResourcePreflight", "RudyResourceReleaseEvidence"} {
		if item(schemas[name].Properties["platform_cases"]).Ref != "#/components/schemas/RudyPlatformCaseResults" {
			t.Errorf("%s does not expose scoped platform case results", name)
		}
	}
	for _, name := range []string{"RudyResourceEvidencePreparation", "RudySandboxRun", "RudyPlatformCaseResults"} {
		if schemas[name].Properties["platform_policy"].Ref != "#/components/schemas/PlatformCasePolicyReference" {
			t.Errorf("%s does not bind the platform policy revision", name)
		}
	}
	blocked := spec.Components.Responses["AgentResourceError409"].Content["application/json"].Schema
	for _, code := range []json.RawMessage{json.RawMessage(`"platform_cases_required"`), json.RawMessage(`"platform_cases_failed"`)} {
		if !spec.permitsErrorCode(blocked, code) || !slices.ContainsFunc(schemas["AgentResourceProblem"].Properties["code"].Enum,
			func(item json.RawMessage) bool { return string(item) == string(code) }) {
			t.Errorf("missing platform gate code %s", code)
		}
	}
	targetCheck := item(schemas["ReleasePreflight"].Properties["target_checks"])
	for name, schema := range map[string]policyWireSchema{
		"AgentResourceProblem": schemas["AgentResourceProblem"],
		"AgentResourceError":   schemas["AgentResourceError"].Properties["error"],
		"target_checks":        targetCheck,
	} {
		if schema.Properties["platform_case"].Ref != "#/components/schemas/PlatformCaseMountLocation" {
			t.Errorf("%s must use the shared mount location", name)
		}
	}
	location := schemas["PlatformCaseMountLocation"]
	for _, property := range []string{"platform_policy", "resource", "case_ids"} {
		if !slices.Contains(location.Required, property) {
			t.Errorf("platform_case must require %s", property)
		}
	}
	if location.Properties["platform_policy"].Ref != "#/components/schemas/PlatformCasePolicyReference" ||
		location.Properties["resource"].Ref != "#/components/schemas/AgentResourceReference" ||
		item(location.Properties["case_ids"]).Ref != "#/components/schemas/Identifier" {
		t.Error("platform_case must carry the fixed policy, resource and affected case IDs")
	}
}

func testPlatformCaseMountResponses(t *testing.T) {
	var spec policyOpenAPI
	readAgentResourceJSON(t, "openapi-v1.json", &spec)
	const project = "/v1/admin/workspaces/{workspace_id}/projects/{project_id}"
	const assignment = project + "/agents/{agent_id}"
	for _, route := range []string{
		"put " + assignment,
		"patch " + assignment,
		"post " + assignment + "/drafts/{draft_id}/preflight",
		"post " + assignment + "/drafts/{draft_id}/approve",
		"post " + assignment + "/drafts/{draft_id}/reject",
		"post " + assignment + "/drafts/{draft_id}/publish",
		"post " + project + "/publication/drafts/{draft_id}/publish",
	} {
		method, path, _ := strings.Cut(route, " ")
		var operation struct {
			Responses map[string]policyWireResponse
		}
		if err := json.Unmarshal(spec.Paths[path][method], &operation); err != nil {
			t.Fatalf("%s: %v", route, err)
		}
		response := operation.Responses["409"]
		if response.Ref != "" {
			response = spec.Components.Responses[strings.TrimPrefix(response.Ref, "#/components/responses/")]
		}
		conflict, ok := response.Content["application/json"]
		if !ok {
			t.Errorf("%s has no JSON conflict response", route)
			continue
		}
		for _, code := range []json.RawMessage{json.RawMessage(`"platform_cases_required"`), json.RawMessage(`"platform_cases_failed"`)} {
			if !spec.permitsErrorCode(conflict.Schema, code) {
				t.Errorf("%s does not document 409 %s", route, code)
			}
		}
	}
}

func matchesPolicyRoute(pattern, path string) bool {
	want, got := strings.Split(pattern, "/"), strings.Split(path, "/")
	if len(want) != len(got) {
		return false
	}
	for i, part := range want {
		if part != got[i] && (!strings.HasPrefix(part, "{") || got[i] == "") {
			return false
		}
	}
	return true
}

func TestAgentResourcePolicyWireFixtures(t *testing.T) {
	type operation struct {
		ID        string                        `json:"operationId"`
		Responses map[string]policyWireResponse `json:"responses"`
		Request   struct {
			Content map[string]struct {
				Schema policyWireSchema `json:"schema"`
			} `json:"content"`
		} `json:"requestBody"`
		Path, Method string
	}
	var spec policyOpenAPI
	readAgentResourceJSON(t, "openapi-v1.json", &spec)
	operations := make(map[string]operation)
	for path, item := range spec.Paths {
		for method, raw := range item {
			if method == "parameters" {
				continue
			}
			op := operation{Path: path, Method: strings.ToUpper(method)}
			if err := json.Unmarshal(raw, &op); err != nil {
				t.Fatal(err)
			}
			operations[op.ID] = op
		}
	}
	for route := range agentResourcePolicyRoutes {
		method, path, _ := strings.Cut(route, " ")
		if len(spec.Paths[path][strings.ToLower(method)]) == 0 {
			t.Errorf("missing P0 operation: %s", route)
		}
	}
	for _, file := range []string{"admin.json", "runtime.json"} {
		var fixture struct {
			Cases []policyWireCase `json:"cases"`
		}
		readAgentResourceJSON(t, policyFixtureDir+file, &fixture)
		for _, c := range fixture.Cases {
			t.Run(c.Name, func(t *testing.T) {
				op := operations[c.OperationID]
				if op.Method != c.Method || !matchesPolicyRoute(op.Path, c.Path) {
					t.Fatalf("%s %s does not match operation %q", c.Method, c.Path, c.OperationID)
				}
				response, ok := op.Responses[strconv.Itoa(c.Status)]
				if !ok {
					t.Fatalf("HTTP %d missing from %s", c.Status, c.OperationID)
				}
				if response.Ref != "" {
					response = spec.Components.Responses[strings.TrimPrefix(response.Ref, "#/components/responses/")]
				}
				responseSchema, ok := response.Content["application/json"]
				if !ok {
					t.Fatal("expected a documented JSON response")
				}
				if c.Status >= 400 {
					var failure struct {
						Error struct{ Code json.RawMessage } `json:"error"`
					}
					if err := json.Unmarshal(c.Body, &failure); err != nil {
						t.Fatal(err)
					}
					if len(failure.Error.Code) == 0 || !spec.permitsErrorCode(responseSchema.Schema, failure.Error.Code) {
						t.Errorf("code %s is not documented for HTTP %d", failure.Error.Code, c.Status)
					}
				} else {
					spec.schemaFields(t, responseSchema.Schema, c.Body)
				}
				if request, ok := op.Request.Content["application/json"]; ok {
					spec.schemaFields(t, request.Schema, c.Request)
				}
				if c.ETag != "" {
					var tagged struct{ Etag string }
					if err := json.Unmarshal(c.Body, &tagged); err != nil {
						t.Fatal(err)
					}
					if tagged.Etag != c.ETag || len(response.Headers["ETag"]) == 0 {
						t.Errorf("standard ETag header and body disagree: %q / %q", c.ETag, tagged.Etag)
					}
				}
				if file == "admin.json" || c.Status >= 400 {
					checkPolicyMetadata(t, c.Body)
				}
			})
		}
	}
}

func checkPolicyMetadata(t *testing.T, raw json.RawMessage) {
	t.Helper()
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	var visit func(any)
	visit = func(value any) {
		switch value := value.(type) {
		case map[string]any:
			for key, child := range value {
				switch key {
				case "text_body", "asset_id", "output", "input", "arguments", "token", "literals":
					t.Errorf("metadata exposes %q", key)
				}
				visit(child)
			}
		case []any:
			for _, child := range value {
				visit(child)
			}
		}
	}
	visit(value)
}

type fixturePolicyRule struct {
	State        string   `json:"state"`
	AgentIDs     []string `json:"agent_ids"`
	Capabilities []string `json:"capabilities"`
}

type fixturePublishedPolicy struct {
	ResourceID string `json:"resource_id"`
	Revision   int
	Settings   struct {
		Baseline  fixturePolicyRule
		Overrides []struct {
			WorkspaceID string `json:"workspace_id"`
			ProjectID   string `json:"project_id"`
			Rule        fixturePolicyRule
		} `json:"project_overrides"`
	}
}

func TestAgentResourcePolicyResolutionVectors(t *testing.T) {
	var fixture struct {
		Policies []fixturePublishedPolicy
		Cases    []struct {
			Name      string
			Resource  string `json:"resource_id"`
			Revision  int    `json:"policy_revision"`
			Project   string `json:"project_id"`
			Agent     string `json:"agent_id"`
			Cap       string `json:"capability"`
			Selection string
			Delegated bool
			State     string `json:"expected_state"`
			Included  bool   `json:"expected_included"`
		} `json:"resolution_cases"`
		SelectionHistory []struct {
			State, Selection string
			Version          int `json:"selection_version"`
		} `json:"selection_history"`
	}
	readAgentResourceJSON(t, policyFixtureDir+"scenario.json", &fixture)
	for _, c := range fixture.Cases {
		t.Run(c.Name, func(t *testing.T) {
			index := slices.IndexFunc(fixture.Policies, func(p fixturePublishedPolicy) bool {
				return p.ResourceID == c.Resource && p.Revision == c.Revision
			})
			if index < 0 {
				t.Fatal("missing published policy for vector")
			}
			settings := fixture.Policies[index].Settings
			rule := settings.Baseline
			for _, override := range settings.Overrides {
				if override.ProjectID == c.Project {
					rule = override.Rule
				}
			}
			matches := (len(rule.AgentIDs) == 0 || slices.Contains(rule.AgentIDs, c.Agent)) &&
				(len(rule.Capabilities) == 0 || slices.Contains(rule.Capabilities, c.Cap))
			state := rule.State
			if !matches {
				state = "blocked"
			}
			included := state == "required" || state != "blocked" && (c.Selection == "on" ||
				c.Selection == "inherit" && (state == "default_on" || c.Delegated))
			if state != c.State || included != c.Included {
				t.Errorf("resolved (%s, %t), want (%s, %t)", state, included, c.State, c.Included)
			}
		})
	}
	history := fixture.SelectionHistory
	if len(history) != 3 || history[0].Selection != "off" || history[1].State != "blocked" ||
		history[1].Selection != "inherit" || history[2].Selection != "inherit" ||
		history[0].Version+1 != history[1].Version || history[1].Version != history[2].Version {
		t.Errorf("closing and reopening must reset selection without reusing a version: %+v", history)
	}

	var spec policyOpenAPI
	readAgentResourceJSON(t, "openapi-v1.json", &spec)
	for schema, expected := range map[string][]string{
		"AgentResourcePolicyState":     {"blocked", "optional", "default_on", "required"},
		"AgentResourcePolicySelection": {"inherit", "on", "off"},
	} {
		var values []string
		for _, raw := range spec.Components.Schemas[schema].Enum {
			value, err := strconv.Unquote(string(raw))
			if err != nil {
				t.Fatal(err)
			}
			values = append(values, value)
		}
		if !reflect.DeepEqual(values, expected) {
			t.Errorf("%s = %v, want %v", schema, values, expected)
		}
	}
}
