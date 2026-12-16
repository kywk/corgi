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

func TestSP12SubprojectAdmission(t *testing.T) {
	p := Project{projectStatusFields: projectStatusFields{Status: projectSuspended}}
	if err := p.checkWritable(); err != nil {
		t.Fatalf("ordinary suspended project must remain manageable: %v", err)
	}
	for _, status := range []string{projectSuspended, projectActive} {
		p.Status, p.subproject = status, true
		if p.checkWritable() != errState || p.checkCreation() == nil {
			t.Fatalf("child allowed ordinary writes or admission with status %s", status)
		}
		v := schedulingProject{project: p}
		if reason, err := v.taskBlocker(nil, 0, schedulingKeyLimit{}); err != nil || reason != errPolicy.Code {
			t.Fatalf("child dispatch with status %s: reason=%q err=%v", status, reason, err)
		}
	}
}
