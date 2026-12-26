package controlplane

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	m "github.com/whippet/corgi/internal/monitoring"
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

func TestMonitoringReportResponses(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	window := m.Window{Start: now.Add(-time.Hour), End: now}
	previous := m.Window{Start: window.Start.Add(-time.Hour), End: window.Start}
	meta := map[string]any{
		"scope": map[string]string{"workspaceId": "demo"}, "timezone": "UTC",
		"window": window, "unit": "mixed", "timeBasis": "mixed", "updatedAt": now,
	}
	key := m.TaskKey{WorkspaceID: "demo", ProjectID: "project", TaskID: "task"}
	agent := m.AgentKey{WorkspaceID: "demo", SourceProjectID: "project", AgentID: "agent"}
	task := m.TaskFact{TaskKey: key, AcceptedAt: window.Start, QueuedAt: window.Start, Deadline: now, Outcome: m.Unknown}
	attempt := m.AttemptFact{TaskKey: key, AttemptID: "attempt", Agent: agent, DispatchedAt: window.Start, Outcome: m.Unknown}
	facts := m.Facts{Tasks: []m.TaskFact{task}, Attempts: []m.AttemptFact{attempt}, UpdatedAt: now}
	live := m.Current(now, time.Minute, []m.Snapshot{{Agent: agent}}, facts)
	// Report collections are arrays even when the metric values are null.
	live.Running = []m.AttemptFact{}
	comparison := m.Compare(window, previous, facts)
	rows := []map[string]any{{"key": "project", "name": "Project", "current": comparison.Current, "previous": comparison.Previous}}
	hourly := []m.Summary{comparison.Current}
	insights := m.Insights(window, facts, false)
	for i := range insights {
		if insights[i].Tasks == nil {
			insights[i].Tasks = []m.TaskKey{}
		}
	}
	for path, body := range map[string]map[string]any{
		"live": {"live": live},
		"summary": {
			"current": comparison.Current, "previous": comparison.Previous,
			"rows": rows, "breakdowns": m.ByAgent(window, previous, facts, true, true),
		},
		"series": {"rows": rows, "daily": m.Heatmap(hourly, false), "weekly": m.Heatmap(hourly, true)},
		"tasks":  {"items": []map[string]any{{"task": task, "attempts": []m.AttemptFact{}}}},
		"tasks/{taskId}": {
			"task": task, "attempts": facts.Attempts, "children": []m.TaskKey{},
			"timeline": []map[string]any{{"at": window.Start, "kind": "dispatched", "attemptId": attempt.AttemptID}},
		},
		"insights": {"items": insights},
	} {
		t.Run(path, func(t *testing.T) {
			op := routes()["GET /v1/admin/monitoring/"+path]
			if op.output == nil {
				t.Fatal("missing response schema")
			}
			body["meta"] = meta
			if err := op.respond(httptest.NewRecorder(), body); err != nil {
				t.Fatal(err)
			}
		})
	}

	live.Dispatched = nil
	op := routes()["GET /v1/admin/monitoring/live"]
	if err := op.respond(httptest.NewRecorder(), map[string]any{"meta": meta, "live": live}); err == nil {
		t.Error("accepted null dispatched list")
	}
}
