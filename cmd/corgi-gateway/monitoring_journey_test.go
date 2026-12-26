package main

import (
	"encoding/csv"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/monitoring"
	"github.com/whippet/corgi/internal/monitoring/projector"
)

func TestMonitoringJourney(t *testing.T) {
	const (
		other  = "prj_22222222-2222-2222-2222-222222222222"
		base   = "/v1/admin/monitoring/"
		scope  = "?workspaceId=w&projectId=" + accessProject
		window = "&from=2026-12-20T00:00:00Z&before=2026-12-20T01:00:00Z"
		report = `{"report":"tasks"}`
	)
	ctx := t.Context()
	g, as := newConsoles(t, map[string]identity.Assignment{
		"reader": {Scope: identity.Scope{WorkspaceID: "w"}, Role: identity.RoleMember},
	})
	for id, slug := range map[string]string{accessProject: "primary", other: "sibling"} {
		if err := g.catalog.CreateProject(ctx, catalog.Project{
			Scope: catalog.Scope{WorkspaceID: "w", ProjectID: id},
			Slug:  slug, Name: slug, Enabled: true,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := g.ids.SetRole(ctx, "reader", identity.Assignment{
		Scope: identity.Scope{WorkspaceID: "w", ProjectID: accessProject}, Role: identity.RoleProjectAdmin,
	}); err != nil {
		t.Fatal(err)
	}

	// Both consumers use the same published agents. Filtering by source alone leaks the sibling.
	_, err := g.pool.Exec(ctx, `INSERT INTO monitoring_events
 (workspace_id,project_id,task_id,publication_project_id,alias,revision,accepted_at,evidence,
 source_seq,event_kind,status,occurred_at,attempt_id,agent_id,dispatched_at,finished_at,attribution,reason)
 SELECT 'w',p.id,p.task,$1,'review',1,t0,'agent',seq,kind,status,t0+sec*interval '1 second',
 attempt,agent,t0+sent*interval '1 second',t0+ended*interval '1 second',attr,reason
 FROM (VALUES ($1::text,'rerouted'),($2::text,'private-task')) p(id,task)
 CROSS JOIN (SELECT timestamptz '2026-12-20 00:10:00Z' AS t0) start_time
 CROSS JOIN (VALUES
 (1,'accepted','submitted',0,NULL,NULL,NULL,NULL,'none','accepted'),
 (2,'dispatched','working',1,'first','alpha',1,NULL,'none','dispatched'),
 (3,'retry','submitted',3,'first','alpha',1,3,'agent_failure','failed'),
 (4,'dispatched','working',4,'second','beta',4,NULL,'none','dispatched'),
 (5,'terminal','completed',6,'second','beta',4,6,'success','completed')
 ) e(seq,kind,status,sec,attempt,agent,sent,ended,attr,reason)`, accessProject, other)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := projector.ProcessBatch(ctx, g.pool, 10); err != nil {
		t.Fatal(err)
	}

	c := as["reader"]
	get := func(path string, dst any) {
		t.Helper()
		if err := json.Unmarshal(c.raw("GET", base+path), dst); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	var live struct{ Live monitoring.Live }
	get("live"+scope, &live)
	if live.Live.ActiveTasks == nil || len(live.Live.ActiveTasks) != 0 || len(live.Live.Running) != 0 {
		t.Fatalf("completed tasks still live or missing array: %+v", live.Live)
	}

	var summary struct {
		monitoring.Comparison
		Rows []struct {
			AgentID string
			Current monitoring.Summary
		}
	}
	get("summary"+scope+window+"&groupBy=agent", &summary)
	s := summary.Current
	if s.ExternalCalls != 1 || s.Service.Success.Numerator != 1 || s.Target.Success.Numerator != 1 ||
		s.Attempts != 2 || s.ReassignmentRate.Numerator != 1 {
		t.Fatalf("reroute counted incorrectly: %+v", s)
	}
	agents := map[string]monitoring.Results{}
	for _, row := range summary.Rows {
		agents[row.AgentID] = row.Current.Agent
	}
	if len(summary.Rows) != 2 || agents["alpha"].Failure.Numerator != 1 || agents["beta"].Success.Numerator != 1 {
		t.Fatalf("agent results: %+v", agents)
	}
	var series struct{ Rows []monitoring.Comparison }
	get("series"+scope+window+"&granularity=hour", &series)
	if len(series.Rows) != 1 || series.Rows[0].Current.Attempts != s.Attempts || series.Rows[0].Current.Completed != 1 {
		t.Fatalf("hour disagrees with summary: %+v", series)
	}

	var hints struct{ Items []monitoring.Insight }
	get("insights"+scope+window, &hints)
	if !slices.ContainsFunc(hints.Items, func(i monitoring.Insight) bool { return i.Code == "insufficient_samples" && i.Samples == 1 }) {
		t.Fatalf("expected one service sample: %+v", hints.Items)
	}

	type record struct {
		Task     monitoring.TaskFact
		Attempts []monitoring.AttemptFact
	}
	var page struct {
		Meta  struct{ Unit, TimeBasis string }
		Items []record
	}
	get("tasks"+scope+window+"&unit=attempt&timeBasis=endedAt&outcome=failure&agentId=alpha", &page)
	if page.Meta.Unit != "attempt" || page.Meta.TimeBasis != "endedAt" || len(page.Items) != 1 {
		t.Fatalf("failed attempt search: %+v", page)
	}
	item := page.Items[0]
	if item.Task.TaskID != "rerouted" || item.Task.Outcome != monitoring.Success ||
		len(item.Attempts) != 1 || item.Attempts[0].AttemptID != "first" || item.Attempts[0].Outcome != monitoring.Failure {
		t.Fatalf("lost failure or final result: %+v", item)
	}
	var detail struct {
		record
		Timeline []json.RawMessage
	}
	get("tasks/"+item.Task.TaskID+scope, &detail)
	a := detail.Attempts
	if detail.Task.TaskKey != item.Task.TaskKey || len(a) != 2 || a[0].AttemptID != item.Attempts[0].AttemptID ||
		a[0].Agent.AgentID != "alpha" || a[0].Outcome != monitoring.Failure ||
		a[1].AttemptID != "second" || a[1].Agent.AgentID != "beta" || !a[1].Reassigned || a[1].Outcome != monitoring.Success || len(detail.Timeline) == 0 {
		t.Fatalf("broken handoff: %+v", detail)
	}

	export := c.call("POST", base+"exports"+scope+window, report, 200)
	data, _ := export["csv"].(string)
	rows, err := csv.NewReader(strings.NewReader(data)).ReadAll()
	if err != nil || len(rows) != 3 {
		t.Fatalf("expected CSV header and two attempts, got %d rows: %v", len(rows), err)
	}
	for i, want := range []struct{ attempt, agent, outcome, reason string }{
		{"first", "alpha", "failure", "failed"},
		{"second", "beta", "success", "completed"},
	} {
		for field, value := range map[string]string{
			"unit": "task", "timeBasis": "acceptedAt", "workspaceId": "w",
			"projectId": accessProject, "taskId": item.Task.TaskID, "taskOutcome": "success",
			"attemptId": want.attempt, "sourceProjectId": accessProject, "agentId": want.agent,
			"attemptOutcome": want.outcome, "reason": want.reason,
		} {
			col := slices.Index(rows[0], field)
			if col < 0 {
				t.Fatalf("missing CSV column %q", field)
			}
			if got := rows[i+1][col]; got != value {
				t.Errorf("CSV attempt %d %s = %q, want %q", i+1, field, got, value)
			}
		}
	}
	var total, matched int
	err = g.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (
 WHERE workspace_id='w' AND project_id=$1 AND actor_kind='human' AND actor='reader' AND subject='tasks')
 FROM governance_audit_logs WHERE action='exportMonitoring'`, accessProject).Scan(&total, &matched)
	if err != nil || total != 1 || matched != 1 {
		t.Fatalf("export audits: total=%d matched=%d: %v", total, matched, err)
	}

	const denied = "?workspaceId=w&projectId=" + other
	c.call("GET", base+"summary"+denied+window, "", 403)
	c.call("GET", base+"tasks/private-task"+denied, "", 403)
	c.call("POST", base+"exports"+denied+window, report, 403)

	const empty = scope + "&from=2026-12-19T00:00:00Z&before=2026-12-19T01:00:00Z"
	var noTasks struct{ Items []record }
	get("tasks"+empty, &noTasks)
	if noTasks.Items == nil || len(noTasks.Items) != 0 {
		t.Fatalf("expected empty task array: %+v", noTasks)
	}
	var noData monitoring.Comparison
	get("summary"+empty, &noData)
	if rate := noData.Current.Service.Success; rate.Denominator != 0 || rate.Value != nil {
		t.Fatalf("expected undefined success rate: %+v", rate)
	}
}
