package gateway

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAvailabilityRouteScope(t *testing.T) {
	g := &Gateway{mux: http.NewServeMux(), publicBase: "https://gateway.example"}
	g.routes()
	for _, endpoint := range []string{"/agents", "/agents/x/http/message:send", "/mcp", "/resources/leases", "/workflow-runs", "/linear-runs", "/tool-grants/t/consume"} {
		method := "POST"
		if endpoint == "/agents" {
			method = "GET"
		}
		pattern := func(path string) string { _, got := g.mux.Handler(httptest.NewRequest(method, path, nil)); return got }
		if got := pattern("/v1/projects/demo" + endpoint); got == "/" || got == "" {
			t.Errorf("missing scoped route %s", endpoint)
		}
		for _, old := range []string{endpoint, "/v1" + endpoint} {
			if got := pattern(old); got != "/" && got != "" {
				t.Errorf("unscoped %s: %s", old, got)
			}
		}
	}
}
