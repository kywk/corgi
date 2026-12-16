package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestSubprojectBrowser(t *testing.T) {
	python := os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if python == "" {
		t.Skip("set GATEWAY_TEST_BROWSER_PYTHON with Playwright and build ui/admin")
	}
	cfg := governanceTestConfig(t)
	h := bootstrapHarness(t, cfg, workspace)
	defer h.stop()
	p := h.createProject(t, workspace, "testing", "default", []string{modelID}, nil)
	key := h.admin.issueKey(t, "browser-subproject", p)
	login, closeDirectory := reviewDirectory(t, cfg, workspace)
	defer closeDirectory()
	path := projectPath(workspace, p.id) + "/subprojects"
	session := registrationBrowserSession(t, login("reviewer"), path)
	input, err := json.Marshal(object{"session": session, "workspace": workspace, "project": p.id, "client": key.Key.AccessClient})
	if err != nil {
		t.Fatal(err)
	}
	run := func(phase string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, python, "-I", "-B", "../ui/scripts/subproject.py", phase)
		cmd.Stdin = bytes.NewReader(input)
		cmd.Env = append(os.Environ(), "GATEWAY_TEST_DATABASE_URL=", "FLYWAY_PASSWORD=")
		if out, err := cmd.CombinedOutput(); err != nil {
			for _, cookie := range session["cookies"].([]object) {
				out = bytes.ReplaceAll(out, []byte(cookie["value"].(string)), []byte("[redacted]"))
			}
			t.Fatalf("%s: %v\n%s", phase, err, out)
		}
	}
	run("enable")
	req, err := http.NewRequestWithContext(t.Context(), "POST", h.admin.base+"/v1/projects/testing/subprojects", strings.NewReader(`{"externalProjectId":"WS-001","name":"結帳流程測試"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+key.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "browser-create")
	res, err := h.admin.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	expect(t, "browser-enabled creation", res.StatusCode, 201)
	run("inspect")
	caller := h.admin
	caller.token = key.Token
	result := readJSON[struct{ Subprojects []object }](t, caller.want(t, 200, "GET", "/v1/projects/testing/subprojects", nil))
	expect(t, "closing creation preserves access", len(result.Subprojects), 1)
}
