package contracts

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// 直接使用三語 SDK 的 B0 樣本，檢查巢狀授權、拒絕項目與快照。
func TestProjectAvailabilityWire(t *testing.T) {
	var spec policyOpenAPI
	readJSON(t, "openapi-v1.json", &spec)
	var cases struct {
		Wire map[string]struct {
			Method, Path   string
			Body, Response json.RawMessage
		}
	}
	readJSON(t, "../integration/testdata/availability/cases.json", &cases)
	for _, name := range []string{"helloA", "helloB", "helloC", "helloD", "A1", "B1", "A2", "A3", "A4", "A5", "A6", "A7", "disable-x", "pause", "enable-g"} {
		t.Run(name, func(t *testing.T) {
			sample := cases.Wire[name]
			for path, item := range spec.Paths {
				if !matchesPolicyRoute(path, sample.Path) {
					continue
				}
				var op singleTrackOperation
				if err := json.Unmarshal(item[strings.ToLower(sample.Method)], &op); err != nil {
					t.Fatal(err)
				}
				if sample.Body != nil {
					checkAvailabilityValue(t, spec, op.RequestBody.Content["application/json"].Schema, sample.Body)
				}
				response := op.Responses["200"]
				if strings.HasPrefix(path, "/v1/admin/") {
					// B0 的管理回應只擷取 revision。
					if !slices.Contains(spec.Components.Schemas[strings.TrimPrefix(response.Content["application/json"].Schema.Ref, "#/components/schemas/")].Required, "revision") {
						t.Error("missing revision")
					}
					if _, ok := op.Responses["409"]; !ok {
						t.Error("missing revision conflict")
					}
				} else {
					if response.Headers["Cache-Control"] == nil {
						t.Error("missing private cache policy")
					}
					checkAvailabilityValue(t, spec, response.Content["application/json"].Schema, sample.Response)
					if strings.HasSuffix(path, "/availability") && !slices.ContainsFunc(op.Parameters, func(q queryParameter) bool { return q.In == "query" && q.Name == "alias" && !q.Required }) {
						t.Error("missing exact alias query")
					}
				}
				return
			}
			t.Fatalf("missing %s %s", sample.Method, sample.Path)
		})
	}
}

func checkAvailabilityValue(t *testing.T, spec policyOpenAPI, schema policyWireSchema, raw json.RawMessage) {
	t.Helper()
	if schema.Ref != "" {
		var ok bool
		schema, ok = spec.Components.Schemas[strings.TrimPrefix(schema.Ref, "#/components/schemas/")]
		if !ok {
			t.Fatal("missing schema")
		}
	}
	if len(schema.Enum) > 0 && !slices.ContainsFunc(schema.Enum, func(v json.RawMessage) bool { return string(v) == string(raw) }) {
		t.Errorf("unexpected enum value %s", raw)
	}
	if len(schema.Const) > 0 && string(schema.Const) != string(raw) {
		t.Errorf("expected %s, got %s", schema.Const, raw)
	}
	switch raw[0] {
	case '{':
		if string(schema.AdditionalProperties) != "false" {
			t.Fatal("expected closed response or request object")
		}
		spec.schemaFields(t, schema, raw)
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		for name, value := range fields {
			checkAvailabilityValue(t, spec, schema.Properties[name], value)
		}
	case '[':
		var item policyWireSchema
		var values []json.RawMessage
		if err := json.Unmarshal(schema.Items, &item); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &values); err != nil {
			t.Fatal(err)
		}
		for _, value := range values {
			checkAvailabilityValue(t, spec, item, value)
		}
	}
}
