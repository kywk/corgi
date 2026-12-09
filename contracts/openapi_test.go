package contracts

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"strconv"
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

// TestOpenAPIV1Document 驗證單軌契約文件本身：每個操作有唯一 operationId，
// 不存在過渡字首與契約先行的規劃區，且路徑參數與範圍欄位只使用單軌名稱。
func TestOpenAPIV1Document(t *testing.T) {
	operations, spec := openAPIOperations(t)
	if len(operations) == 0 {
		t.Fatal("OpenAPI documents no operations")
	}
	ids := make(map[string]string)
	for route, id := range operations {
		if id == "" {
			t.Errorf("%s: missing operationId", route)
			continue
		}
		if other, exists := ids[id]; exists {
			t.Errorf("%s and %s share operationId %q", other, route, id)
		}
		ids[id] = route
		_, path, _ := strings.Cut(route, " ")
		for _, forbidden := range []string{"/v1/admin/workbench", "/v1/workbench", "/v1/admin/projects", "{workbench_", "/heartbeat", "/v1/agents"} {
			if strings.Contains(path, forbidden) {
				t.Errorf("%s uses a removed route form %q", route, forbidden)
			}
		}
	}
	for key := range spec {
		if strings.HasPrefix(key, "x-corgi-planned") {
			t.Errorf("OpenAPI must not carry %s: the contract describes current behavior only", key)
		}
	}
	for _, required := range []string{
		"GET /v1/targets", "POST /v1/tasks", "GET /v1/tasks/{id}",
		"POST /v1/admin/workspaces", "GET /v1/admin/workspaces/{workspace_id}",
		"POST /v1/admin/workspaces/{workspace_id}/projects",
		"POST /v1/admin/workspaces/{workspace_id}/projects/{project_id}/keys",
	} {
		if _, ok := operations[required]; !ok {
			t.Errorf("OpenAPI is missing %s", required)
		}
	}
}

// TestOpenAPIV1MatchesRoutes 比對 OpenAPI paths 與 Gateway 註冊的路由。
// 契約先行：Gateway 尚在依本契約改寫，路由比對由 ticket 16 恢復為嚴格模式
// （移除下方的 t.Skip 即可）。
func TestOpenAPIV1MatchesRoutes(t *testing.T) {
	t.Skip("契約先行：Gateway 路由尚未依單軌契約改寫，由 ticket 16 恢復嚴格比對")
	operations, _ := openAPIOperations(t)
	routes := registeredV1Routes(t)
	for route := range operations {
		if _, registered := routes[route]; !registered {
			t.Errorf("OpenAPI documents an unregistered route: %s", route)
		}
	}
	for route := range routes {
		if _, documented := operations[route]; !documented {
			t.Errorf("OpenAPI is missing a registered route: %s", route)
		}
	}
}

func registeredV1Routes(t *testing.T) map[string]string {
	t.Helper()
	packages, err := parser.ParseDir(token.NewFileSet(), "../internal/gateway", func(info fs.FileInfo) bool {
		return !strings.HasSuffix(info.Name(), "_test.go")
	}, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	gateway := packages["gateway"]
	if gateway == nil {
		t.Fatal("could not find gateway source files")
	}

	routes := make(map[string]string)
	for _, file := range gateway.Files {
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			selector, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (selector.Sel.Name != "route" && selector.Sel.Name != "HandleFunc" && selector.Sel.Name != "Handle" && selector.Sel.Name != "agentResourceRoute") {
				return true
			}
			literal, ok := call.Args[0].(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return true
			}
			pattern, err := strconv.Unquote(literal.Value)
			if err != nil {
				t.Fatal(err)
			}
			if _, path, ok := strings.Cut(pattern, " "); ok && strings.HasPrefix(path, "/v1/") {
				var role string
				if selector.Sel.Name == "route" && len(call.Args) > 1 {
					switch value := call.Args[1].(type) {
					case *ast.Ident:
						role = value.Name
					case *ast.BasicLit:
						role = value.Value
					}
				}
				routes[pattern] = role
			}
			return true
		})
	}
	if len(routes) == 0 {
		t.Fatal("could not find any registered v1 routes")
	}
	return routes
}
