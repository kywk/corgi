package contracts

import (
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

type spExchange struct {
	Method, Path, Split, Client string
	Headers, ResponseHeaders    map[string]string
	Body, Response              map[string]any
	HTTP                        int
}

type spCases struct {
	Services map[string][]string
	Wire     map[string]spExchange
}

func spRead(t *testing.T) spCases {
	t.Helper()
	var data spCases
	readJSON(t, "../integration/testdata/subproject/cases.json", &data)
	return data
}

// AC01 核對 HTTP v1 範例、母子案握手與 SP4 公開操作。
func TestSubprojectAC01Published(t *testing.T) {
	doc, err := os.ReadFile("http-v1.md")
	if err != nil {
		t.Fatal(err)
	}
	var shared struct{ Request, Response json.RawMessage }
	readJSON(t, "../integration/testdata/subproject/handshake.json", &shared)
	sample := availabilityExchange{
		Method: "POST", Path: "/v1/handshake", HTTP: 200,
		Body: shared.Request, Response: shared.Response,
	}
	var cases struct {
		Wire map[string]availabilityExchange
	}
	readJSON(t, "../integration/testdata/subproject/cases.json", &cases)
	create := cases.Wire["createWorkspace"]
	child := cases.Wire["childHello"]
	for label, raw := range map[string]json.RawMessage{
		"handshake request": shared.Request, "handshake response": shared.Response,
		"child request":  child.Body,
		"create request": create.Body, "create response": create.Response,
	} {
		var want map[string]any
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatal(err)
		}
		found := false
		for block := range strings.SplitSeq(string(doc), "```json\n") {
			example, _, ok := strings.Cut(block, "\n```")
			var got map[string]any
			if ok && json.Unmarshal([]byte(example), &got) == nil && reflect.DeepEqual(got, want) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("shared %s differs from HTTP v1", label)
		}
	}
	for _, spec := range []struct{ file, request, result string }{
		{"openapi-v1.json", "RegistrationProjectRequest", "HandshakeProject"},
		{"openapi-consumer-registration.json", "ProjectRequest", "ProjectResult"},
	} {
		t.Run(spec.file, func(t *testing.T) {
			var api policyOpenAPI
			readJSON(t, spec.file, &api)
			checkAvailabilityExchange(t, api, sample)
			const p = "/v1/projects/{project}/subprojects"
			const w = "/v1/admin/workspaces/{workspace_id}"
			const a = w + "/projects/{project_id}"
			wantRoutes := map[string][]string{
				w + "/transfers":                             {"get"},
				a + "/transfers":                             {"get", "post"},
				w + "/transfers/{transferId}/accept":         {"post"},
				w + "/transfers/{transferId}/reject":         {"post"},
				w + "/transfers/{transferId}/cancel":         {"post"},
				p:                                            {"get", "post"},
				w + "/subproject-bindings/preview":           {"post"},
				w + "/subproject-bindings/apply":             {"post"},
				p + "/{childId}":                             {"get", "patch"},
				p + "/{childId}/archive":                     {"post"},
				p + "/status-query":                          {"post"},
				a + "/subproject":                            {"patch"},
				a + "/subproject/archive":                    {"post"},
				a + "/subproject-access":                     {"get", "post"},
				a + "/subproject-access/{grantId}":           {"patch"},
				a + "/subproject-access/impact":              {"get"},
				a + "/subprojects":                           {"get"},
				a + "/subproject-policy":                     {"patch"},
				w + "/access-clients/{id}/subproject-policy": {"patch"},
			}
			for path, methods := range wantRoutes {
				for _, method := range methods {
					if api.Paths[path][method] == nil {
						t.Errorf("missing subproject operation %s %s", method, path)
					}
				}
			}
			for path, item := range api.Paths {
				if strings.Contains(path, "/subproject") || strings.Contains(path, "/transfers") {
					for method := range item {
						if method != "parameters" && !slices.Contains(wantRoutes[path], method) {
							t.Errorf("unexpected public operation %s %s", method, path)
						}
					}
				}
			}
			schemas := api.Components.Schemas
			selector := schemas[spec.request]
			if slices.Contains(selector.Required, "ref") || len(selector.OneOf) != 2 || string(selector.AdditionalProperties) != "false" {
				t.Fatal("expected closed selector with alternatives")
			}
			checkAvailabilityExchange(t, api, cases.Wire["parentHello"])
			checkAvailabilityExchange(t, api, child)
			for _, name := range []string{spec.result, "ConsumerProjectSummary"} {
				if name == "ConsumerProjectSummary" && spec.file != "openapi-v1.json" {
					continue
				}
				if len(schemas[name].Properties["parentProjectId"].OneOf) != 2 {
					t.Errorf("%s must support parent and child", name)
				}
			}
		})
	}
}

func TestSubprojectAC01Vectors(t *testing.T) {
	data := spRead(t)
	w := data.Wire
	const collection = "/v1/projects/testing/subprojects"
	a := w["createWorkspace"].Response
	child := collection + "/" + a["id"].(string)
	parent := w["parentHello"].Response["projects"].([]any)[0].(map[string]any)
	hello := w["childHello"].Response["projects"].([]any)[0].(map[string]any)
	var api policyOpenAPI
	readJSON(t, "openapi-v1.json", &api)
	const ordinary = "/v1/admin/workspaces/{workspace_id}/projects"
	var op singleTrackOperation
	if err := json.Unmarshal(api.Paths[ordinary]["post"], &op); err != nil {
		t.Fatal(err)
	}
	schema := api.Components.Schemas[strings.TrimPrefix(op.RequestBody.Content["application/json"].Schema.Ref, "#/components/schemas/")]
	if string(schema.AdditionalProperties) != "false" || !slices.Contains(schema.Required, "name") {
		t.Fatal("ordinary create must be closed")
	}
	canonical := regexp.MustCompile(api.Components.Schemas["CanonicalProjectId"].Pattern)
	external := regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
	hidden := map[string]any{"code": "project_inaccessible", "message": "Project inaccessible"}
	codes := map[string]int{
		"invalid_request": 400,
		"unauthenticated": 401, "credential_suspended": 401,
		"forbidden": 403, "target_disabled": 403, "project_suspended": 403,
		"project_inaccessible": 404,
		"invalid_state":        409, "idempotency_conflict": 409, "external_project_id_conflict": 409,
		"subproject_limit_exceeded": 409, "revision_conflict": 409, "agent_not_configured": 409,
		"rate_limited": 429,
	}
	seen := map[string]bool{}
	check := func(key, method, path string, http int, code string) {
		t.Helper()
		seen[key] = true
		t.Run(key, func(t *testing.T) {
			x := w[key]
			if x.Method != method || x.Path != path || x.HTTP != http || x.Response == nil {
				t.Fatalf("expected %s %s HTTP %d", method, path, http)
			}
			if code != "" {
				e := x.Response["error"].(map[string]any)
				fields := 2
				if path == "/v1/handshake" || strings.HasSuffix(path, "/messages:send") {
					fields = 5
					if e["retryable"] != false || e["traceId"] == nil || e["actionRequired"] == nil {
						t.Fatal("missing registration problem")
					}
				}
				if codes[code] != http || e["code"] != code || len(x.Response) != 1 || len(e) != fields || strings.TrimSpace(e["message"].(string)) == "" {
					t.Fatal("incorrect error envelope")
				}
				if http == 404 && !reflect.DeepEqual(e, hidden) {
					t.Fatal("visibility leak")
				}
				if http == 429 && !regexp.MustCompile(`^[1-9][0-9]*$`).MatchString(x.ResponseHeaders["Retry-After"]) {
					t.Fatal("missing retry delay")
				}
			} else if x.Response["error"] != nil {
				t.Fatal("unexpected error")
			}
			if method == "POST" && path == collection {
				id, _ := x.Body["externalProjectId"].(string)
				name, _ := x.Body["name"].(string)
				valid := len(name) <= 256 && !strings.ContainsRune(name, 0) && len(x.Body) == 2 && external.MatchString(id) && strings.TrimSpace(name) != "" && x.Headers["Idempotency-Key"] != ""
				if valid == (http == 400) {
					t.Fatal("creation input and expected status disagree")
				}
				if http < 300 {
					r := x.Response
					if !canonical.MatchString(r["id"].(string)) ||
						r["id"] == parent["id"] ||
						r["parentProjectId"] != parent["id"] ||
						r["externalProjectId"] != id ||
						r["name"] != name ||
						r["status"] != "PENDING_CONFIGURATION" ||
						r["revision"] != 1.0 ||
						r["configured"] != 0.0 ||
						r["available"] != 0.0 ||
						r["total"] != 2.0 ||
						!reflect.DeepEqual(r["permissions"], map[string]any{"access": true, "createSubproject": false, "rename": false, "archive": false}) {
						t.Fatal("initial summary or scope mismatch")
					}
				}
			}
		})
	}
	for _, k := range []string{"createWorkspace", "createProject", "dot", "doubleDot", "caseDistinct", "maxLength"} {
		check(k, "POST", collection, 201, "")
	}
	check("replay", "POST", collection, 200, "")
	for _, k := range []string{"empty", "tooLong", "slash", "unicode", "newline",
		"injectWorkspaceId", "injectParentProjectId", "injectId", "injectBindings", "injectEnabled",
		"blankName", "missingExternalProjectId", "missingName", "missingKey"} {
		check(k, "POST", collection, 400, "invalid_request")
	}
	for _, code := range []string{"unauthenticated", "credential_suspended", "forbidden", "invalid_state",
		"subproject_limit_exceeded", "rate_limited", "external_project_id_conflict", "idempotency_conflict"} {
		check(code, "POST", collection, codes[code], code)
	}
	for _, field := range []string{"ParentProjectId", "Bindings", "Enabled"} {
		key := "ordinary" + field
		check(key, "POST", "/v1/admin/workspaces/demo/projects", 400, "invalid_request")
		name := strings.ToLower(field[:1]) + field[1:]
		_, allowed := schema.Properties[name]
		if allowed || len(w[key].Body) != 2 || w[key].Body[name] == nil || w[key].Body["name"] == nil {
			t.Errorf("ordinary create injection %s", name)
		}
	}
	check("grandchild", "POST", "/v1/projects/"+a["id"].(string)+"/subprojects", 409, "invalid_state")
	check("list", "GET", collection+"?externalProjectId=..", 200, "")
	check("batch", "POST", collection+"/status-query", 200, "")
	check("wrongParent", "GET", strings.Replace(child, "testing", "other", 1), 404, "project_inaccessible")
	check("missing", "GET", collection+"/prj_019b4a2e-7c12-7000-8000-123456789ab9", 404, "project_inaccessible")
	for _, k := range []string{"denied", "otherClient"} {
		check(k, "GET", child, 404, "project_inaccessible")
	}
	for _, k := range []string{"detail", "independent"} {
		check(k, "GET", child, 200, "")
	}
	check("rename", "PATCH", child, 200, "")
	check("stale", "PATCH", child, 409, "revision_conflict")
	check("archive", "POST", child+"/archive", 200, "")
	for _, k := range []string{"parentHello", "childHello"} {
		check(k, "POST", "/v1/handshake", 200, "")
	}
	check("mixedSelector", "POST", "/v1/handshake", 400, "invalid_request")
	for _, code := range []string{"agent_not_configured", "target_disabled", "project_suspended"} {
		check(code, "POST", "/v1/projects/"+a["id"].(string)+"/messages:send", codes[code], code)
	}
	for k := range w {
		if !seen[k] {
			t.Errorf("unverified vector %s", k)
		}
	}
	if t.Failed() {
		return
	}
	if w["createWorkspace"].Split != "workspace" ||
		w["createProject"].Split != "project" ||
		w["createWorkspace"].Client != "ac_erp" ||
		w["createProject"].Client != "ac_erp" ||
		w["createProject"].Response["id"] == a["id"] ||
		!reflect.DeepEqual(a, w["replay"].Response) {
		t.Error("business split or replay mismatch")
	}
	if !canonical.MatchString(parent["id"].(string)) ||
		parent["parentProjectId"] != nil ||
		parent["permissions"].(map[string]any)["createSubproject"] != true ||
		hello["id"] != a["id"] ||
		hello["parentProjectId"] != parent["id"] ||
		hello["permissions"].(map[string]any)["createSubproject"] != false ||
		hello["accessClient"] != parent["accessClient"] ||
		!reflect.DeepEqual(hello["agents"], w["detail"].Response["agents"]) {
		t.Error("handshake identity mismatch")
	}
	for _, k := range []string{"childHello", "mixedSelector"} {
		selector := w[k].Body["projects"].([]any)[0].(map[string]any)
		if !reflect.DeepEqual(selector["subproject"], map[string]any{"parent": parent["slug"], "externalProjectId": a["externalProjectId"]}) ||
			(selector["ref"] != nil) != (k == "mixedSelector") {
			t.Errorf("bad selector %s", k)
		}
	}
	results := []any{
		map[string]any{"index": 0.0, "subproject": a},
		map[string]any{"index": 1.0, "error": hidden},
		map[string]any{"index": 2.0, "subproject": a},
	}
	if !reflect.DeepEqual(w["list"].Response["subprojects"], []any{w["doubleDot"].Response}) ||
		!reflect.DeepEqual(w["batch"].Body["externalProjectIds"], []any{a["externalProjectId"], "hidden", a["externalProjectId"]}) ||
		!reflect.DeepEqual(w["batch"].Response["results"], results) {
		t.Error("list or batch isolation mismatch")
	}
	first := w["createWorkspace"]
	if !reflect.DeepEqual(first.Body, w["replay"].Body) || !reflect.DeepEqual(first.Headers, w["replay"].Headers) ||
		!reflect.DeepEqual(first.Headers, w["idempotency_conflict"].Headers) ||
		reflect.DeepEqual(first.Headers, w["external_project_id_conflict"].Headers) {
		t.Error("replay and conflict keys disagree")
	}
	if w["dot"].Body["externalProjectId"] != "." || w["doubleDot"].Body["externalProjectId"] != ".." ||
		len(w["maxLength"].Body["externalProjectId"].(string)) != 128 || len(w["tooLong"].Body["externalProjectId"].(string)) != 129 ||
		w["caseDistinct"].Body["externalProjectId"] != strings.ToLower(a["externalProjectId"].(string)) || w["caseDistinct"].Response["id"] == a["id"] {
		t.Error("external ID boundary mismatch")
	}
	renamed, archived := w["rename"], w["archive"]
	if renamed.Body["revision"] != a["revision"] || renamed.Response["revision"] != 2.0 ||
		renamed.Response["name"] != renamed.Body["name"] || !reflect.DeepEqual(renamed.Body, w["stale"].Body) ||
		archived.Body["revision"] != renamed.Response["revision"] || archived.Response["revision"] != 3.0 ||
		archived.Response["status"] != "ARCHIVED" || archived.Response["externalProjectId"] != a["externalProjectId"] {
		t.Error("rename/archive revision or identity mismatch")
	}
	if !slices.Equal(data.Services["ac_audit"], []string{"reviewer", "auditor"}) || w["independent"].Client != w["otherClient"].Client {
		t.Error("missing second service with distinct demands")
	}
	for k, want := range map[string][]string{"detail": {"writer", "reviewer"}, "independent": {"reviewer"}} {
		x := w[k]
		var names []string
		for _, item := range x.Response["agents"].([]any) {
			agent := item.(map[string]any)
			name := agent["name"].(string)
			if !slices.Contains(data.Services["ac_erp"], name) ||
				!slices.Contains(data.Services[x.Client], name) ||
				agent["enabled"] != false ||
				agent["available"] != false ||
				agent["reason"] != "agent_not_configured" {
				t.Errorf("%s: invalid inherited agent %s", k, name)
			}
			names = append(names, name)
		}
		if !slices.Equal(names, want) || x.Response["total"] != float64(len(want)) {
			t.Errorf("%s visibility mismatch", k)
		}
	}
}
