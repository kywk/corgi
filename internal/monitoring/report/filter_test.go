package report

import (
	"encoding/csv"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	m "github.com/whippet/corgi/internal/monitoring"
)

func ms(n int64) *int64 { return &n }

// pair 的第二筆在每個可排序欄位都大於第一筆。
func pair() m.Facts {
	at := now.Add(-2 * time.Hour)
	var f m.Facts
	for i, id := range []string{"1", "2"} {
		step := time.Duration(i) * time.Minute
		task := m.TaskFact{TaskKey: m.TaskKey{WorkspaceID: "w" + id, ProjectID: "p" + id, TaskID: "t" + id},
			SourceProjectID: "s" + id, Target: "target" + id, GroupID: "g" + id, QueueMS: ms(int64(i)),
			AcceptedAt: at.Add(step), CompletedAt: at.Add(time.Minute + 3*step), Outcome: []m.Outcome{m.Failure, m.Success}[i]}
		f.Tasks = append(f.Tasks, task)
		f.Attempts = append(f.Attempts, m.AttemptFact{TaskKey: task.TaskKey, AttemptID: "a" + id,
			Agent:        m.AgentKey{WorkspaceID: task.WorkspaceID, SourceProjectID: task.SourceProjectID, AgentID: "agent" + id},
			DispatchedAt: task.AcceptedAt, StartedAt: task.AcceptedAt, EndedAt: task.CompletedAt, Outcome: task.Outcome, Reason: "r" + id, First: true})
	}
	return f
}

func recordIDs(t *testing.T, raw string, f m.Facts) string {
	t.Helper()
	var ids []string
	for _, r := range build(t, query(t, tasks, raw, ""), f)["items"].([]TaskRecord) {
		ids = append(ids, r.Task.TaskID)
	}
	return strings.Join(ids, ",")
}

func TestTaskSortFields(t *testing.T) {
	for unit, fields := range map[string]string{
		"task":    "taskId outcome target projectId workspaceId acceptedAt completedAt queueMs",
		"attempt": "taskId outcome attemptId agentId reason dispatchedAt startedAt endedAt",
	} {
		for _, field := range strings.Fields(fields) {
			for sign, want := range map[string]string{"": "t1,t2", "-": "t2,t1"} {
				if got := recordIDs(t, "unit="+unit+"&sort="+sign+field, pair()); got != want {
					t.Errorf("%s sort=%s%s: %s", unit, sign, field, got)
				}
			}
		}
	}
	f := pair()
	f.Tasks[0].QueueMS = nil
	if got := recordIDs(t, "sort=queueMs", f); got != "t1,t2" {
		t.Error("missing queue time must sort first:", got)
	}
}

func TestRowSortFields(t *testing.T) {
	f := pair()
	// 第二組多一次委派與連續失敗，讓計數欄位也有大小差異。
	extra := f.Tasks[1]
	extra.TaskID, extra.ParentTaskID = "t3", "t2"
	f.Tasks = append(f.Tasks, extra)
	for _, c := range []struct{ group, fields string }{
		{"project", "name key workspaceId projectId completed completedPerHour delegations attempts successRate averageMs p95Ms"},
		{"target", "target sourceProjectId successRate"},
		{"group", "groupId"},
		{"agent", "agentId successRate averageMs firstSuccessRate"},
	} {
		if c.group == "project" {
			f.Attempts = append(f.Attempts, m.AttemptFact{TaskKey: extra.TaskKey, AttemptID: "a3", Agent: f.Attempts[1].Agent,
				DispatchedAt: extra.AcceptedAt, EndedAt: extra.CompletedAt, Outcome: m.Success})
		}
		for _, field := range strings.Fields(c.fields) {
			for sign, want := range map[string]string{"": "w1,w2", "-": "w2,w1"} {
				var got []string
				for _, r := range build(t, query(t, summary, "groupBy="+c.group+"&sort="+sign+field, ""), f)["rows"].([]Row) {
					got = append(got, r.WorkspaceID)
				}
				if strings.Join(got, ",") != want {
					t.Errorf("%s sort=%s%s: %v", c.group, sign, field, got)
				}
			}
		}
	}
	for _, field := range []string{"failureRate", "consecutiveFailures"} {
		rows := build(t, query(t, summary, "groupBy=agent&sort=-"+field, ""), f)["rows"].([]Row)
		if rows[0].WorkspaceID != "w1" {
			t.Error(field, rows[0].WorkspaceID)
		}
	}
}

func TestTaskFilters(t *testing.T) {
	for raw, want := range map[string]string{
		"": "t2,t1", "workspaceId=w1": "t1", "workspaceId=w2&projectId=p2": "t2", "sourceProjectId=s1": "t1",
		"groupId=g2": "t2", "target=target1": "t1", "taskId=t2": "t2", "attemptId=a1": "t1", "agentId=agent2": "t2",
		"reason=r1": "t1", "outcome=success": "t2", "agentVersion=unknown": "t2,t1", "skillVersion=x": "",
	} {
		if got := recordIDs(t, raw, pair()); got != want {
			t.Errorf("%s: got %q want %q", raw, got, want)
		}
	}
	f := pair()
	f.Tasks[0].Outcome, f.Attempts[0].Outcome = "未定義", "未定義"
	if got := recordIDs(t, "outcome=unknown", f); got != "t1" {
		t.Error("unrecognized outcomes must be reported as unknown:", got)
	}
	if f.Tasks[0].Outcome != "未定義" || f.Attempts[0].Outcome != "未定義" {
		t.Error("Build changed its input")
	}
}

// 有嘗試、但任務不在授權範圍時，只有不需要任務條件的查詢能採用。
func TestAttemptWithoutTask(t *testing.T) {
	f := pair()
	f.Tasks = f.Tasks[:1]
	rows := func(raw string) int { return len(build(t, query(t, summary, raw, ""), f)["rows"].([]Row)) }
	if rows("groupBy=agent") != 2 || rows("groupBy=agent&target=target2") != 0 || rows("groupBy=project") != 1 {
		t.Fatal("orphan attempts")
	}
}

func TestCapacityVisibility(t *testing.T) {
	f := pair()
	a, b := f.Attempts[0].Agent, f.Attempts[1].Agent
	idle := m.AgentKey{WorkspaceID: "w1", SourceProjectID: "p1", AgentID: "idle"}
	for _, c := range []struct {
		raw     string
		members []m.AgentKey
		want    string
	}{
		{"", nil, "agent1 agent2 idle"},
		{"workspaceId=w1", nil, "agent1 idle"},
		// 限定專案時，自有 Agent 與實際執行過的 Agent 都算可見。
		{"workspaceId=w1&projectId=p1", nil, "agent1 idle"},
		{"groupId=g1", []m.AgentKey{a, idle}, "agent1 idle"},
		{"groupId=g1&target=target1", []m.AgentKey{a, idle}, "agent1"},
		{"agentVersion=unknown", nil, "agent1 agent2"},
	} {
		q := query(t, live, c.raw, "")
		q.Members = c.members
		body, err := q.Build(f, []m.Snapshot{{Agent: a}, {Agent: b}, {Agent: idle}})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range body["live"].(m.Live).Agents {
			got = append(got, s.Agent.AgentID)
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s: %v", c.raw, got)
		}
	}
	q := query(t, summary, "groupBy=agent", "")
	f.Capacity = []m.CapacityInterval{{Window: q.Window, Agent: a, Online: true, Slots: 2, Occupied: 1, Complete: true}}
	busy := func(raw string) bool {
		return build(t, query(t, summary, raw, ""), f)["current"].(m.Summary).Capacity.BusyRate != nil
	}
	if !busy("groupBy=agent") || busy("groupBy=agent&agentVersion=unknown") || busy("target=target1") {
		t.Fatal("capacity must not be attributed to a version or target")
	}
}

func TestExportTimeBasis(t *testing.T) {
	f := pair()
	f.Tasks[0].AcceptedAt = now.Add(-72 * time.Hour)
	f.Attempts[0].DispatchedAt, f.Attempts[0].Reason = now.Add(-72*time.Hour), "early"
	count := func(raw, name string) int {
		rows, err := csv.NewReader(strings.NewReader(build(t, query(t, export, raw, name), f)["csv"].(string))).ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		return len(rows) - 1
	}
	// agents 與 projects 每組列出本期和前期。
	for raw, want := range map[string]int{"timeBasis=acceptedAt": 2, "timeBasis=completedAt": 4, "": 4} {
		if got := count(raw, "projects"); got != want {
			t.Errorf("projects %s: %d want %d", raw, got, want)
		}
	}
	for raw, want := range map[string]int{"timeBasis=dispatchedAt": 0, "timeBasis=endedAt": 1} {
		if got := count(raw+"&outcome=failure", "failureReasons"); got != want {
			t.Errorf("failureReasons %s: %d want %d", raw, got, want)
		}
	}
}

func TestFailureReasonOrder(t *testing.T) {
	f := m.Facts{}
	for i, reason := range []string{"b", "a", "b"} {
		f.Attempts = append(f.Attempts, m.AttemptFact{AttemptID: fmt.Sprint(i), Reason: reason, Outcome: m.Failure, EndedAt: now.Add(-time.Hour)})
	}
	for order, want := range map[string][]string{"": {"a", "b"}, "count": {"a", "b"}, "-count": {"b", "a"}, "-reason": {"b", "a"}} {
		raw := ""
		if order != "" {
			raw = "sort=" + order
		}
		rows, err := csv.NewReader(strings.NewReader(build(t, query(t, export, raw, "failureReasons"), f)["csv"].(string))).ReadAll()
		if err != nil || !slices.Equal([]string{rows[1][6], rows[2][6]}, want) {
			t.Errorf("sort=%s: %v %v", order, rows, err)
		}
	}
}

func BenchmarkSummaryByAgent(b *testing.B) {
	var f m.Facts
	for i := range 40000 {
		at := now.Add(-time.Duration(i) * 4 * time.Second)
		key := m.TaskKey{WorkspaceID: "w", ProjectID: "p", TaskID: fmt.Sprintf("task-%06d", i)}
		f.Tasks = append(f.Tasks, m.TaskFact{TaskKey: key, SourceProjectID: "p", Target: "t", AcceptedAt: at, CompletedAt: at.Add(time.Second), Outcome: m.Success})
		f.Attempts = append(f.Attempts, m.AttemptFact{TaskKey: key, AttemptID: key.TaskID, Agent: m.AgentKey{WorkspaceID: "w", SourceProjectID: "p", AgentID: fmt.Sprint(i % 24)},
			DispatchedAt: at, EndedAt: at.Add(time.Second), Outcome: m.Success, First: true})
	}
	q, err := Parse(summary, map[string][]string{"groupBy": {"agent"}}, "", "", now)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := q.Build(f, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func TestPageOnlyWhenTaskRowsSuffice(t *testing.T) {
	for raw, want := range map[string]bool{
		"": true, "sort=acceptedAt": true, "timeBasis=completedAt": true, "outcome=failure&target=x&groupId=g": true,
		"sort=taskId": false, "sort=-completedAt": false, "unit=attempt": false, "agentId=a": false, "type=worker": false,
		"reason=r": false, "skillVersion=1": false, "taskId=t": false, "outcome=unknown": false,
		"cursor=9223372036854775807": false,
	} {
		if got := query(t, tasks, raw, "").Page() != nil; got != want {
			t.Errorf("%s: %v", raw, got)
		}
	}
	p := query(t, tasks, "limit=20&cursor=40", "").Page()
	if p.Limit != 61 || !p.Descending || p.Completed {
		t.Fatalf("%+v", p)
	}
	if query(t, export, "", "tasks").Page() != nil {
		t.Fatal("exports need every record")
	}
}

func TestOptionBoundaries(t *testing.T) {
	for _, raw := range []string{"limit=0", "limit=x", "cursor=0", "sort=agentId", "sort=-", "timeBasis=endedAt", "unit=x", "outcome=x"} {
		v, _ := url.ParseQuery(raw)
		if _, err := Parse(tasks, v, "", "", now); err != ErrInvalid {
			t.Errorf("accepted %s", raw)
		}
	}
}
