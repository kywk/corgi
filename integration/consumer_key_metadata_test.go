package integration

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"
)

func TestGA6ConsumerKeyAdminBrowser(t *testing.T) {
	adminDir, python := os.Getenv("GATEWAY_TEST_KEY_METADATA_ADMIN_DIR"), os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if adminDir == "" || python == "" {
		t.Skip("set GATEWAY_TEST_KEY_METADATA_ADMIN_DIR and GATEWAY_TEST_BROWSER_PYTHON")
	}
	base := governanceTestGateway(t, governanceTestConfig(t), adminDir, "ga6-operator")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	p := ga8Project(t, ctx, base)
	other := governanceProject(t, ctx, base, "reports-secondary")
	revision := strconv.FormatInt(governanceRevision(t, base), 10)
	command := exec.CommandContext(ctx, python, "-B", "testdata/consumer-key-metadata-browser.py", base, p.id, other.id, revision,
		"../examples/embedded/key-issue.json")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("GA6 browser failed: %s", output)
	}
	t.Log(string(output))
}
