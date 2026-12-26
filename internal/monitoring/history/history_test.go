package history

import (
	"fmt"
	"net/url"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	m "github.com/whippet/corgi/internal/monitoring"
	"github.com/whippet/corgi/internal/monitoring/rollup"
)

func TestWeightedSummaryMatchesFacts(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	w := m.Window{Start: start, End: start.Add(time.Hour)}
	var f m.Facts
	var a aggregate
	queue := int64(7)
	us := int64(1250)
	for i, o := range []m.Outcome{m.Success, m.QueueTimeout, m.Cancelled, m.GatewayError, m.Unknown} {
		n := 1
		if i == 0 {
			n = 96
		}
		b := bin{at: start, samples: n, dimensions: dimensions{External: i != 2, Outcome: o, First: i == 0, Retry: i != 0, Reassigned: i == 2}}
		if i != 4 {
			b.duration = &us
			b.Queue = &queue
		}
		for _, basis := range []string{"accepted", "completed", "dispatched", "ended"} {
			b.basis = basis
			a.add(b)
		}
		for range n {
			task := m.TaskFact{AcceptedAt: start, CompletedAt: start.Add(time.Duration(us) * time.Microsecond), Outcome: o, QueueMS: b.Queue}
			if i == 4 {
				task.AcceptedAt, task.CompletedAt = start.Add(time.Second), start
			}
			if !b.External {
				task.ParentTaskID = "parent"
			}
			f.Tasks = append(f.Tasks, task)
			f.Attempts = append(f.Attempts, m.AttemptFact{DispatchedAt: task.AcceptedAt, EndedAt: task.CompletedAt, Outcome: o, First: b.First, Retry: b.Retry, Reassigned: b.Reassigned})
		}
		us += 1250
	}
	got, want := a.summary(w, start), m.Summarize(w, f)
	want.UpdatedAt = start
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestAuthorizedSeries(t *testing.T) {
	dsn := os.Getenv("CORGI_HISTORY_TEST_DSN")
	if dsn == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("history_test_%d", time.Now().UnixNano())
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(sql string) {
		t.Helper()
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE SCHEMA " + schema)
	defer exec("DROP SCHEMA " + schema + " CASCADE")
	for _, name := range []string{"V3__monitoring_facts.sql", "V4__monitoring_capacity.sql", "V5__monitoring_rollups.sql"} {
		sql, err := os.ReadFile("../../../db/migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		exec("BEGIN;" + string(sql) + "COMMIT;")
	}
	exec(`CREATE TABLE catalog_projects(workspace_id text,project_id text,parent_project_id text);
 CREATE TABLE catalog_upstream_agents(workspace_id text,project_id text,agent_id text);
 CREATE TABLE catalog_agent_group_members(workspace_id text,project_id text,agent_id text,group_id text);
 INSERT INTO catalog_projects VALUES ('w','p',null),('w','hidden','p'),('other','p',null);
 INSERT INTO catalog_upstream_agents VALUES ('w','p','a');
 INSERT INTO monitoring_task_facts(workspace_id,project_id,source_project_id,task_id,accepted_at,completed_at,outcome,target,revision,status,reason,attribution,evidence)
 SELECT workspace_id,project_id,'p','t','2026-01-01 23:59+08','2026-01-02 00:03+08','success','x','r','done','','','' FROM catalog_projects;
 INSERT INTO monitoring_attempt_facts(workspace_id,project_id,source_project_id,task_id,agent_id,dispatched_at,ended_at,outcome,attempt_id,reason,attribution,evidence,is_first,retry,reassigned)
 SELECT 'w','p','p','t','a','2026-01-02 00:00+08','2026-01-02 00:01+08'::timestamptz+i*interval '1 minute',
 CASE WHEN i=2 THEN 'success' ELSE 'failure' END,i,'','','',i=1,i>1,false FROM unnest(array[1,2,3,65]) i;
 INSERT INTO monitoring_capacity_intervals VALUES ('w','p','a','2026-01-02 00:00+08','2026-01-02 01:00+08',true,2,1,true);`)
	loc, _ := time.LoadLocation(zone)
	start := time.Date(2026, 1, 2, 0, 0, 0, 0, loc)
	current := m.Window{Start: start, End: start.Add(2 * time.Hour)}
	previous := m.Window{Start: start.Add(-time.Hour), End: start}
	type scope struct{ WorkspaceID, ProjectID string }
	grants := []scope{{"w", ""}}
	v := url.Values{"granularity": {"day"}}
	query := func(want bool) map[string]any {
		t.Helper()
		body, used, err := Series(ctx, db, grants, v, current, previous)
		if err != nil || used != want {
			t.Fatalf("used=%v err=%v", used, err)
		}
		return body
	}
	query(false)
	if _, err := rollup.ProcessBatch(ctx, db, 1000); err != nil {
		t.Fatal(err)
	}
	// A clean bucket still carries the last rebuild time of other projects.
	grants = []scope{{"other", ""}, {"w", "p"}}
	query(false)
	v.Set("workspaceId", "w")
	v.Set("projectId", "p")
	query(false)
	grants = []scope{{"w", ""}}
	body := query(true)
	rows := body["rows"].([]row)
	splits := body["breakdowns"].([]m.Breakdown)
	if len(rows) != 1 || rows[0].Previous.ExternalCalls != 1 || rows[0].Current.Completed != 1 ||
		rows[0].Current.ConsecutiveFailures != 2 || len(splits) != 1 || splits[0].Current.ConsecutiveFailures != 2 ||
		body["daily"].([]m.HeatCell)[0].BusyRate == nil {
		t.Fatalf("unexpected single-project comparison %+v", body)
	}
	v.Del("projectId")
	v.Set("granularity", "hour")
	body = query(true)
	heat := body["daily"].([]m.HeatCell)
	if len(body["rows"].([]row)) != 4 || heat[0].BusyRate == nil || *heat[0].BusyRate != .5 || heat[1].BusyRate != nil {
		t.Fatalf("unexpected full comparison %+v", body)
	}
	v.Set("groupBy", "skillVersion")
	body = query(true)
	rows = body["rows"].([]row)
	if len(rows) != 2 || rows[0].Name != "unknown" || rows[0].AgentID != "a" || rows[0].Current.Completed != 0 || rows[0].Current.ConsecutiveFailures != 1 || rows[1].Current.ConsecutiveFailures != 1 {
		t.Fatalf("unexpected version rows %+v", rows)
	}
	v.Set("agentId", "a")
	query(false)
	v.Del("agentId")
	current.End = current.End.Add(-time.Second)
	query(false)
}
