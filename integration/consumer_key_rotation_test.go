package integration

import (
	"context"
	"database/sql"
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
		OverlapDays int `json:"overlapDays"`
	}
	if json.Unmarshal(raw, &example) != nil || example.OverlapDays < 1 || example.OverlapDays > 90 {
		t.Fatal("invalid embedded Key rotation example")
	}
	cfg := governanceTestConfig(t)
	base := governanceTestGateway(t, cfg, adminDir, "ga3-operator")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	key := setupGovernanceKey(t, ctx, base).Key
	command := exec.CommandContext(ctx, python, "testdata/consumer-key-rotation-browser.py", base, key.WorkspaceID, key.Grants[0].ProjectID, key.ID, key.LineageID,
		strconv.Itoa(example.OverlapDays))
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("GA3 browser failed: %s", output)
	}
	t.Log(string(output))
	// The Workspace list exposes only the current credential per lineage.
	db, err := sql.Open("postgres", cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var revokeAfter, createdAt time.Time
	err = db.QueryRowContext(ctx, `SELECT old.revoke_after, successor.created_at
		FROM gateway_keys old JOIN gateway_keys successor ON successor.supersedes_key_id = old.id
		WHERE old.id=$1 AND old.lineage_id=$2 AND successor.lineage_id=old.lineage_id`,
		key.ID, key.LineageID).Scan(&revokeAfter, &createdAt)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "persisted rotation overlap", revokeAfter.Sub(createdAt), time.Duration(example.OverlapDays)*24*time.Hour)
}
