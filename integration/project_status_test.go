package integration

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestGA7ProjectStatusBrowser(t *testing.T) {
	adminDir, python := os.Getenv("GATEWAY_TEST_PROJECT_STATUS_ADMIN_DIR"), os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if adminDir == "" || python == "" {
		t.Skip("set GATEWAY_TEST_PROJECT_STATUS_ADMIN_DIR and GATEWAY_TEST_BROWSER_PYTHON")
	}
	base := governanceTestGateway(t, governanceTestConfig(t), adminDir, "ga7-operator")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	key := issueConsumerEventKey(t, ctx, base).Key.ID
	command := exec.CommandContext(ctx, python, "testdata/project-status-browser.py", base, ga10Project, key,
		"../examples/embedded/project-status.json")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("GA7 browser failed: %s", output)
	}
	t.Log(string(output))
}
