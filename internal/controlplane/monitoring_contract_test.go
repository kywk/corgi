package controlplane

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestMonitoringExportJSONContract(t *testing.T) {
	op := routes()["POST /v1/admin/monitoring/exports"]
	if op.schema == nil || op.output == nil {
		t.Fatal("missing export request or response schema")
	}
	for _, report := range []string{"agents", "projects", "series", "tasks", "failureReasons"} {
		if err := op.schema.Validate(map[string]any{"report": report}); err != nil {
			t.Errorf("%s: %v", report, err)
		}
	}
	if op.schema.Validate(map[string]any{"report": "tasks", "includePayload": true}) == nil {
		t.Fatal("unexpected export option accepted")
	}

	const csv = "taskId,reason\r\nt1,\"a,b\"\r\n"
	const end = "2026-01-02T00:00:00Z"
	w := httptest.NewRecorder()
	err := op.respond(w, map[string]any{
		"meta": map[string]any{
			"scope": map[string]string{"workspaceId": "demo"}, "timezone": "Asia/Taipei",
			"window": map[string]string{"start": "2026-01-01T00:00:00Z", "end": end},
			"unit":   "task", "timeBasis": "completedAt", "updatedAt": end,
		},
		"fileName": "tasks.csv", "csv": csv,
	})
	if err != nil {
		t.Fatal(err)
	}
	var result struct{ CSV string }
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.CSV != csv {
		t.Fatalf("CSV did not round-trip through JSON: %v", err)
	}
}
