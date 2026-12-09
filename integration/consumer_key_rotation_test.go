package integration

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"
)

func TestGA3KeyRotationBrowser(t *testing.T) {
	adminDir, python := os.Getenv("GATEWAY_TEST_ROTATION_ADMIN_DIR"), os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if adminDir == "" || python == "" {
		t.Skip("set GATEWAY_TEST_ROTATION_ADMIN_DIR and GATEWAY_TEST_BROWSER_PYTHON")
	}
	raw, err := os.ReadFile("../examples/embedded/key-rotation.json")
	if err != nil {
		t.Fatal(err)
	}
	var example struct {
		OverlapDays int `json:"overlap_days"`
	}
	if json.Unmarshal(raw, &example) != nil || example.OverlapDays < 1 || example.OverlapDays > 90 {
		t.Fatal("invalid embedded Key rotation example")
	}
	base := governanceTestGateway(t, governanceTestConfig(t), adminDir, "ga3-operator")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	key := issueConsumerEventKey(t, ctx, base).Key.ID
	ga10API(t, ctx, base, "PATCH", "/v1/admin/projects/"+ga10Project+"/keys/"+key, keyBackfillExample(t), 200, nil)
	command := exec.CommandContext(ctx, python, "testdata/consumer-key-rotation-browser.py", base, ga10Project, key,
		strconv.Itoa(example.OverlapDays))
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("GA3 browser failed: %s", output)
	}
	t.Log(string(output))
}
