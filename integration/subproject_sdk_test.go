package integration

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Run the published examples against the same live parent, credential and
// business identifier. Each language must find the child created by the first.
func TestSubprojectLiveSDK(t *testing.T) {
	if os.Getenv("CORGI_TEST_LIVE_SDK") != "1" {
		t.Skip("set CORGI_TEST_LIVE_SDK=1 to run the subproject examples")
	}
	cfg := governanceTestConfig(t)
	h := bootstrapHarness(t, cfg, workspace)
	defer h.stop()
	const slug = "testing"
	p := h.createProject(t, workspace, slug, "default", []string{modelID}, nil)
	key := h.admin.issueKey(t, "sdk-subproject", p)
	path := projectPath(workspace, p.id)
	login, closeDirectory := reviewDirectory(t, cfg, workspace)
	defer closeDirectory()
	login("reviewer").want(t, 200, "PATCH", path+"/subproject-policy", object{"revision": 1, "accessClient": key.Key.AccessClient, "createSubproject": true})
	caller := h.admin
	caller.token = key.Token
	var id string
	for _, lang := range []string{"go", "java", "node"} {
		t.Run(lang, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, "bash", "examples/subproject/"+lang+"/run.sh")
			cmd.Dir = ".."
			cmd.Env = append(os.Environ(), "GATEWAY_TEST_DATABASE_URL=", "FLYWAY_PASSWORD=", "CORGI_ENDPOINT="+caller.base, "CORGI_API_KEY="+key.Token, "CORGI_PARENT="+slug, "CORGI_EXTERNAL_ID=WS-001")
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s", err, bytes.ReplaceAll(out, []byte(key.Token), []byte("[redacted]")))
			}
			if bytes.Contains(out, []byte(key.Token)) {
				t.Fatal("example printed the credential")
			}
			page := readJSON[struct {
				Subprojects []struct{ ID, ExternalProjectID, ParentProjectID, Status string }
			}](t, caller.want(t, 200, "GET", "/v1/projects/"+p.id+"/subprojects", nil))
			if len(page.Subprojects) != 1 {
				t.Fatalf("expected one child, got %d", len(page.Subprojects))
			}
			c := page.Subprojects[0]
			if id == "" {
				id = c.ID
			}
			if !strings.HasPrefix(id, "prj_") || c.ID != id || !bytes.Contains(out, []byte(id)) || c.ExternalProjectID != "WS-001" || c.ParentProjectID != p.id || c.Status != "PENDING_CONFIGURATION" {
				t.Fatalf("inconsistent example result: %+v", c)
			}
		})
	}
}
