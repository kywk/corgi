package contracts

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
)

func readJSON(t *testing.T, path string, dst any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, dst); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func TestOpenAPI31MatchesControlPlane(t *testing.T) {
	var spec struct {
		OpenAPI string
		Info    struct{ Title, Version string }
		Paths   map[string]map[string]struct {
			OperationID string
			Responses   map[string]json.RawMessage
		}
	}
	readJSON(t, "openapi-v1.json", &spec)
	if !strings.HasPrefix(spec.OpenAPI, "3.1.") || spec.Info.Title == "" || spec.Info.Version == "" {
		t.Fatalf("invalid OpenAPI metadata: %q %+v", spec.OpenAPI, spec.Info)
	}
	var control struct {
		Routes map[string]struct {
			Name   string
			Status int
		}
	}
	readJSON(t, "../internal/controlplane/contract.json", &control)
	seen := map[string]string{}
	for path, item := range spec.Paths {
		for method, op := range item {
			switch method {
			case "get", "put", "post", "delete", "options", "head", "patch", "trace":
			default:
				continue
			}
			key := strings.ToUpper(method) + " " + path
			route, ok := control.Routes[key]
			if !ok || op.OperationID == "" || op.OperationID != route.Name {
				t.Errorf("%s: operationId %q, expected %q", key, op.OperationID, route.Name)
			}
			if previous, dup := seen[op.OperationID]; dup {
				t.Errorf("%s and %s share operationId %q", previous, key, op.OperationID)
			}
			seen[op.OperationID] = key
			if _, ok := op.Responses[strconv.Itoa(route.Status)]; !ok {
				t.Errorf("%s: missing response %d", key, route.Status)
			}
			delete(control.Routes, key)
		}
	}
	if len(seen) == 0 {
		t.Fatal("empty OpenAPI paths")
	}
	for key := range control.Routes {
		t.Errorf("undocumented route %s", key)
	}
}

func TestOpenAPIComponentReferences(t *testing.T) {
	var doc map[string]any
	readJSON(t, "openapi-v1.json", &doc)
	var walk func(any)
	walk = func(node any) {
		switch v := node.(type) {
		case map[string]any:
			for key, value := range v {
				if key == "$ref" {
					ref, ok := value.(string)
					if !ok || !strings.HasPrefix(ref, "#/components/") {
						t.Errorf("expected component reference, got %v", value)
						continue
					}
					var target any = doc
					for _, part := range strings.Split(ref[2:], "/") {
						obj, _ := target.(map[string]any)
						target = obj[part]
					}
					if target == nil {
						t.Errorf("unresolved %s", ref)
					}
				}
				walk(value)
			}
		case []any:
			for _, child := range v {
				walk(child)
			}
		}
	}
	walk(doc)
}
