package contracts

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// openAPIOperations 回傳 OpenAPI paths 內每個操作的「方法 路徑」與 operationId。
func openAPIOperations(t *testing.T) (map[string]string, map[string]json.RawMessage) {
	t.Helper()
	data, err := os.ReadFile("openapi-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec map[string]json.RawMessage
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}
	var paths map[string]map[string]json.RawMessage
	if err := json.Unmarshal(spec["paths"], &paths); err != nil {
		t.Fatal(err)
	}
	operations := make(map[string]string)
	for path, item := range paths {
		for _, method := range []string{"get", "put", "post", "delete", "options", "head", "patch", "trace"} {
			raw, exists := item[method]
			if !exists {
				continue
			}
			route := strings.ToUpper(method) + " " + path
			var operation struct {
				ID string `json:"operationId"`
			}
			if err := json.Unmarshal(raw, &operation); err != nil {
				t.Errorf("%s: %v", route, err)
				continue
			}
			operations[route] = operation.ID
		}
	}
	return operations, spec
}

func TestOpenAPIV1MatchesRoutes(t *testing.T) {
	ops, _ := openAPIOperations(t)
	raw, err := os.ReadFile("../internal/controlplane/contract.json")
	if err != nil {
		t.Fatal(err)
	}
	var generated struct {
		Routes map[string]struct{ Name string }
	}
	if err = json.Unmarshal(raw, &generated); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for path, id := range ops {
		if id == "" || seen[id] || generated.Routes[path].Name != id {
			t.Errorf("invalid or stale route %s %s", path, id)
		}
		seen[id] = true
	}
	if len(ops) == 0 || len(ops) != len(generated.Routes) {
		t.Fatal("route count mismatch")
	}
}
