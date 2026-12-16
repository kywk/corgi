package contracts

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// 管理台仍操作發布開關，消費端只看註冊與配給投影。
func TestProjectAvailabilityWire(t *testing.T) {
	var v1, registration policyOpenAPI
	readJSON(t, "openapi-v1.json", &v1)
	readJSON(t, "openapi-consumer-registration.json", &registration)
	var cases struct {
		Wire map[string]availabilityExchange
	}
	readJSON(t, "../integration/testdata/availability/cases.json", &cases)
	consumer := []string{"helloA", "helloB", "helloC", "helloD", "A1", "B1", "query"}
	for _, suite := range []struct {
		name    string
		spec    policyOpenAPI
		samples []string
	}{
		{"registration", registration, consumer},
		{"v1", v1, consumer},
		{"admin", v1, []string{"disable-x", "pause", "resume", "enable-x", "disable-g", "enable-g"}},
	} {
		for _, name := range suite.samples {
			t.Run(suite.name+"/"+name, func(t *testing.T) {
				checkAvailabilityExchange(t, suite.spec, cases.Wire[name])
			})
		}
	}
}

type availabilityExchange struct {
	Method, Path   string
	HTTP           int
	Body, Response json.RawMessage
}

func checkAvailabilityExchange(t *testing.T, spec policyOpenAPI, sample availabilityExchange) {
	t.Helper()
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
		if sample.HTTP != 200 || len(sample.Response) == 0 {
			t.Fatal("expected a complete HTTP 200 exchange")
		}
		response := op.Responses["200"]
		checkAvailabilityValue(t, spec, response.Content["application/json"].Schema, sample.Response)
		switch {
		case strings.HasPrefix(path, "/v1/admin/"):
			if _, ok := op.Responses["409"]; !ok {
				t.Error("missing revision conflict")
			}
		case strings.HasSuffix(path, "/availability"):
			for _, code := range []string{"200", "304"} {
				for _, header := range []string{"Cache-Control", "Date", "ETag"} {
					if op.Responses[code].Headers[header] == nil {
						t.Errorf("missing %s %s", code, header)
					}
				}
			}
			if !slices.ContainsFunc(op.Parameters, func(q queryParameter) bool { return q.In == "query" && q.Name == "manifestHash" && !q.Required }) {
				t.Error("missing manifest filter")
			}
			for _, q := range op.Parameters {
				if q.In == "query" && q.Name == "alias" {
					t.Error("unexpected alias filter")
				}
			}
		case strings.HasSuffix(path, "/availability/query"):
			if _, ok := op.Responses["304"]; ok {
				t.Error("exact query must return a full snapshot")
			}
		}
		return
	}
	t.Fatalf("missing %s %s", sample.Method, sample.Path)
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
