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
	var components struct {
		SecuritySchemes map[string]struct{ In string }
	}
	if err := json.Unmarshal(spec["components"], &components); err != nil {
		t.Fatal(err)
	}
	for name, scheme := range components.SecuritySchemes {
		if scheme.In == "header" {
			t.Errorf("%s: authentication must not depend on a custom header", name)
		}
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
		// 一般委派與取件只走標準協議，v1 僅提供目錄及各領域操作。
		parts := strings.Split(path, "/")
		if len(parts) < 3 || parts[1] != "v1" {
			t.Errorf("unexpected OpenAPI route %s", route)
			continue
		}
		switch parts[2] {
		case "admin", "nodes", "model-providers":
		case "handshake":
			if route != "POST /v1/handshake" {
				t.Errorf("unexpected handshake operation %s", route)
			}
		case "projects":
			if path != "/v1/projects" && (len(parts) < 4 || parts[3] != "{project}") {
				t.Errorf("missing project selector: %s", route)
			}
		default:
			t.Errorf("unexpected v1 route %s", route)
		}
		for _, forbidden := range []string{"/v1/admin/workbench", "/v1/workbench", "/v1/admin/projects", "{workbench_", "/heartbeat"} {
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
		"POST /v1/handshake", "GET /v1/projects", "GET /v1/projects/{project}", "GET /v1/projects/{project}/availability",
		"GET /v1/projects/{project}/agents", "POST /v1/projects/{project}/workflow-runs", "POST /v1/projects/{project}/linear-runs",
		"POST /v1/projects/{project}/resources/leases", "POST /v1/projects/{project}/tool-grants/{id}/consume",
		"POST /v1/admin/workspaces", "GET /v1/admin/workspaces/{workspace_id}",
		"POST /v1/admin/workspaces/{workspace_id}/projects",
		"POST /v1/admin/workspaces/{workspace_id}/api-keys",
		"GET /v1/admin/workspaces/{workspace_id}/api-keys/{lineage}",
		"PUT /v1/admin/workspaces/{workspace_id}/projects/{project_id}/availability",
		"PUT /v1/admin/workspaces/{workspace_id}/projects/{project_id}/publications/{alias}/availability",
	} {
		if _, ok := operations[required]; !ok {
			t.Errorf("OpenAPI is missing %s", required)
		}
	}
}

// TestOpenAPIV1MatchesRoutes 嚴格比對 OpenAPI paths 與 Gateway 註冊的路由。
func TestOpenAPIV1MatchesRoutes(t *testing.T) {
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
	t.Run("PlatformCaseMountResponses", testPlatformCaseMountResponses)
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

	// 路由常以區域 const 前綴串接（"PUT "+project+"/status"），先收集套件層與函式層的字串常數。
	globals := make(map[string]string)
	for _, file := range gateway.Files {
		for _, decl := range file.Decls {
			if gen, ok := decl.(*ast.GenDecl); ok && gen.Tok == token.CONST {
				collectStringConsts(t, gen, globals, globals)
			}
		}
	}
	routes := make(map[string]string)
	for _, file := range gateway.Files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			scope := make(map[string]string)
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				if stmt, ok := node.(*ast.DeclStmt); ok {
					if gen, ok := stmt.Decl.(*ast.GenDecl); ok && gen.Tok == token.CONST {
						collectStringConsts(t, gen, scope, globals)
					}
				}
				return true
			})
			collectRoutes(t, fn.Body, scope, globals, routes)
		}
	}
	if len(routes) == 0 {
		t.Fatal("could not find any registered v1 routes")
	}
	return routes
}

// collectStringConsts 把 const 區塊中可求值為字串的常數寫入 into；into 可與 globals 相同。
func collectStringConsts(t *testing.T, gen *ast.GenDecl, into, globals map[string]string) {
	t.Helper()
	for _, spec := range gen.Specs {
		value, ok := spec.(*ast.ValueSpec)
		if !ok || len(value.Names) != len(value.Values) {
			continue
		}
		for i, name := range value.Names {
			if text, ok := constString(t, value.Values[i], into, globals); ok {
				into[name.Name] = text
			}
		}
	}
}

// constString 求值字串字面值、已知常數與 + 串接；其餘回傳 false。
func constString(t *testing.T, expr ast.Expr, scope, globals map[string]string) (string, bool) {
	t.Helper()
	switch value := expr.(type) {
	case *ast.BasicLit:
		if value.Kind != token.STRING {
			return "", false
		}
		text, err := strconv.Unquote(value.Value)
		if err != nil {
			t.Fatal(err)
		}
		return text, true
	case *ast.Ident:
		if text, ok := scope[value.Name]; ok {
			return text, true
		}
		text, ok := globals[value.Name]
		return text, ok
	case *ast.ParenExpr:
		return constString(t, value.X, scope, globals)
	case *ast.BinaryExpr:
		if value.Op != token.ADD {
			return "", false
		}
		left, ok := constString(t, value.X, scope, globals)
		if !ok {
			return "", false
		}
		right, ok := constString(t, value.Y, scope, globals)
		return left + right, ok
	}
	return "", false
}

func collectRoutes(t *testing.T, body ast.Node, scope, globals map[string]string, routes map[string]string) {
	t.Helper()
	{
		ast.Inspect(body, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			selector, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch selector.Sel.Name {
			case "route", "HandleFunc", "Handle", "agentResourceRoute", "isolatedEvaluationRoute":
			default:
				return true
			}
			pattern, ok := constString(t, call.Args[0], scope, globals)
			if !ok {
				return true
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
				// ServeMux 的萬用字元須占滿路徑段，Gateway 另以 CutSuffix 驗證取消動作。
				if selector.Sel.Name == "HandleFunc" && pattern == "POST /v1/projects/{project}/requirements/{name}/tasks/{taskId}" {
					pattern += ":cancel"
				}
				routes[pattern] = role
			}
			return true
		})
	}
}
