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

func TestOpenAPIV1MatchesRoutes(t *testing.T) {
	data, err := os.ReadFile("openapi-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}

	routes := registeredV1Routes(t)
	operationIDs := make(map[string]string)
	for path, item := range spec.Paths {
		for _, method := range []string{"get", "put", "post", "delete", "options", "head", "patch", "trace"} {
			raw, exists := item[method]
			if !exists {
				continue
			}
			route := strings.ToUpper(method) + " " + path
			var operation struct {
				ID      string `json:"operationId"`
				Planned bool   `json:"x-corgi-planned"`
			}
			if err := json.Unmarshal(raw, &operation); err != nil {
				t.Errorf("%s: %v", route, err)
				continue
			}
			_, registered := routes[route]
			switch {
			case operation.Planned && !agentResourcePolicyRoutes[route]:
				t.Errorf("%s: only P0 Agent resource policy routes may use x-corgi-planned", route)
			case operation.Planned && registered:
				t.Errorf("%s: remove x-corgi-planned from the registered route", route)
			case !operation.Planned && !registered:
				t.Errorf("OpenAPI documents an unregistered route: %s", route)
			}
			delete(routes, route)
			if operation.ID == "" {
				t.Errorf("%s: missing operationId", route)
				continue
			}
			if other, exists := operationIDs[operation.ID]; exists {
				t.Errorf("%s and %s share operationId %q", other, route, operation.ID)
			}
			operationIDs[operation.ID] = route
		}
	}
	for route := range routes {
		t.Errorf("OpenAPI is missing a registered route: %s", route)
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
