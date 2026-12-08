package integration

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"testing"
	"time"
)

func keyBackfillExample(t *testing.T) json.RawMessage {
	t.Helper()
	body, err := os.ReadFile("../examples/embedded/key-metadata-backfill.json")
	if err != nil || !json.Valid(body) {
		t.Fatal("read Key metadata backfill example")
	}
	return body
}

func TestGA6ConsumerKeyAdminBrowser(t *testing.T) {
	adminDir, python := os.Getenv("GATEWAY_TEST_KEY_METADATA_ADMIN_DIR"), os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if adminDir == "" || python == "" {
		t.Skip("set GATEWAY_TEST_KEY_METADATA_ADMIN_DIR and GATEWAY_TEST_BROWSER_PYTHON")
	}
	base := governanceTestGateway(t, governanceTestConfig(t), adminDir, "ga6-operator")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	key := issueConsumerEventKey(t, ctx, base).Key.ID
	command := exec.CommandContext(ctx, python, "testdata/consumer-key-metadata-browser.py", base, ga10Project, key,
		"../examples/embedded/key-issue.json", "../examples/embedded/key-metadata-backfill.json")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("GA6 browser failed: %s", output)
	}
	t.Log(string(output))
}
