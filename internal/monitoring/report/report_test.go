package report

import (
	"encoding/csv"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	m "github.com/whippet/corgi/internal/monitoring"
)

var now = time.Date(2026, 12, 26, 16, 0, 0, 0, time.UTC)

func fixture() m.Facts {
	key := m.TaskKey{WorkspaceID: "w", ProjectID: "p", TaskID: "t"}
	other := key
	other.ProjectID = "other"
	agent := m.AgentKey{WorkspaceID: "w", SourceProjectID: "src", AgentID: "a"}
	start := now.Add(-24 * time.Hour)
	task := m.TaskFact{TaskKey: key, SourceProjectID: "src", Target: " =1,2", GroupID: "g",
		AcceptedAt: start.Add(-time.Hour), CompletedAt: start.Add(time.Hour), Outcome: m.Success}
	first := m.AttemptFact{TaskKey: key, Agent: agent, AttemptID: "1", First: true, DispatchedAt: task.AcceptedAt,
		EndedAt: start, Outcome: m.Failure, Reason: "@code"}
	agent.AgentID = "b"
	next := m.AttemptFact{TaskKey: key, Agent: agent, AttemptID: "2", Reassigned: true, DispatchedAt: start,
		EndedAt: task.CompletedAt, Outcome: m.Success, Versions: m.Versions{Agent: "v2"}}
	return m.Facts{UpdatedAt: now, Tasks: []m.TaskFact{task, {TaskKey: other, AcceptedAt: now}}, Attempts: []m.AttemptFact{next, first}}
}

func query(t *testing.T, op, raw, name string) Query {
	t.Helper()
	v, err := url.ParseQuery(raw)
	if err != nil {
		t.Fatal(err)
	}
	id := ""
	if op == detail {
		id = "t"
	}
	q, err := Parse(op, v, id, name, now)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func build(t *testing.T, q Query, f m.Facts) map[string]any {
	t.Helper()
	body, err := q.Build(f, nil)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestQueryBoundaries(t *testing.T) {
	for _, c := range [][2]string{
		{tasks, "projectId=p"}, {tasks, "limit=201"}, {tasks, "unit=attempt&timeBasis=completedAt"},
		{tasks, "cursor=-1"}, {live, "from=2026-12-26T00:00:00Z"}, {series, "previousFrom=2026-12-26T00:00:00Z"},
		{summary, "workspaceId=w&workspaceId=x"}, {summary, "from=2026-12-26T16:00:00Z"}, {summary, "sort=-bogus"},
	} {
		v, _ := url.ParseQuery(c[1])
		if _, err := Parse(c[0], v, "", "", now); err != ErrInvalid {
			t.Errorf("accepted %s", c[1])
		}
	}
	q := query(t, series, "previousFrom=2026-12-01T00:00:00Z&previousBefore=2026-12-01T01:00:00Z", "")
	if !q.Range.Start.Equal(q.Previous.Start) || !q.Range.End.Equal(now) {
		t.Fatal(q.Range)
	}
	body := build(t, q, fixture())
	rows := body["rows"].([]Row)
	if len(rows) != 24 || rows[0].Current.Attempts != 1 || rows[1].Current.Completed != 1 ||
		rows[1].Previous.Agent.Success.Value != nil || len(body["weekly"].([]m.HeatCell)) != 24 {
		t.Fatal("incorrect calendar buckets")
	}
}

func TestRerouteAttributionAndPaging(t *testing.T) {
	f := fixture()
	body := build(t, query(t, summary, "groupBy=agentVersion&sort=-attempts", ""), f)
	rows := body["rows"].([]Row)
	if len(rows) != 2 || rows[0].Name != "v2" || rows[1].Name != "unknown" ||
		rows[1].Current.Agent.Failure.Numerator != 1 || rows[1].Previous.Attempts != 1 ||
		rows[1].Current.Completed != 0 {
		t.Fatal("incorrect upstream attribution")
	}
	if body["current"].(m.Summary).Service.Success.Numerator != 1 || body["previous"].(m.Summary).ExternalCalls != 1 {
		t.Fatal("task attribution")
	}
	raw := "unit=attempt&timeBasis=endedAt&limit=1"
	first := build(t, query(t, tasks, raw, ""), f)
	second := build(t, query(t, tasks, raw+"&cursor="+first["nextCursor"].(string), ""), f)
	if first["items"].([]TaskRecord)[0].Attempts[0].AttemptID != "2" ||
		second["items"].([]TaskRecord)[0].Attempts[0].AttemptID != "1" || second["nextCursor"] != nil {
		t.Fatal("page boundary")
	}
	q := query(t, tasks, raw+"&outcome=failure&agentVersion=unknown&type=worker", "")
	q.AgentTypes = map[m.AgentKey]string{f.Attempts[1].Agent: "worker"}
	items := build(t, q, f)["items"].([]TaskRecord)
	if len(items) != 1 || len(items[0].Attempts) != 1 || items[0].Task.Outcome != m.Success ||
		items[0].Attempts[0].Outcome != m.Failure {
		t.Fatal("lost failed attempt")
	}
}

func TestDetailUsesFullKey(t *testing.T) {
	f := fixture()
	f.Tasks[0].ParentTaskID = "parent"
	for _, p := range []string{"p", "other"} {
		f.Tasks = append(f.Tasks, m.TaskFact{TaskKey: m.TaskKey{WorkspaceID: "w", ProjectID: p, TaskID: "child"}, ParentTaskID: "t"})
	}
	q := query(t, detail, "workspaceId=w&projectId=p", "")
	b := build(t, q, f)
	if b["parent"] != nil || b["task"].(m.TaskFact).ParentTaskID != "" || len(b["children"].([]m.TaskKey)) != 1 ||
		b["attempts"].([]m.AttemptFact)[0].AttemptID != "1" {
		t.Fatal("incorrect task links")
	}
	events := b["timeline"].([]Event)
	if len(events) != 6 || events[0].Kind != "accepted" || events[5].Kind != "completed" {
		t.Fatal(events)
	}
	if _, err := q.Build(m.Facts{}, nil); err != ErrNotFound {
		t.Fatal(err)
	}
}

func TestLiveAndGroupEvidence(t *testing.T) {
	f := fixture()
	a, b := f.Attempts[0].Agent, f.Attempts[1].Agent
	q := query(t, live, "groupId=g", "")
	q.Members = []m.AgentKey{a}
	body, err := q.Build(f, []m.Snapshot{{Agent: a}, {Agent: b}})
	if err != nil {
		t.Fatal(err)
	}
	l := body["live"].(m.Live)
	if len(l.Agents) != 1 || l.Dispatched == nil || len(l.Recent) != 3 {
		t.Fatal("live scope")
	}
	q = query(t, insights, "groupId=g", "")
	if !q.Range.Start.Equal(now.Add(-8 * 24 * time.Hour)) {
		t.Fatal(q.Range)
	}
	q.Members = []m.AgentKey{a, b}
	f.Capacity = []m.CapacityInterval{{Window: q.Window, Agent: a, Complete: true, Online: true, Slots: 1},
		{Window: q.Window, Agent: b, Complete: true, Online: true, Slots: 1, Occupied: 1}}
	hasSpread := func() bool {
		return slices.ContainsFunc(build(t, q, f)["items"].([]m.Insight), func(i m.Insight) bool { return i.Code == "group_imbalance" })
	}
	if !hasSpread() {
		t.Fatal("missing spread")
	}
	f.Capacity = f.Capacity[:1]
	if hasSpread() {
		t.Fatal("partial group")
	}
}

func TestCSVFilteredAndEscaped(t *testing.T) {
	for _, name := range []string{"tasks", "failureReasons", "projects", "agents", "series"} {
		q := query(t, export, "workspaceId=w&projectId=p&unit=attempt&timeBasis=endedAt&outcome=failure", name)
		b := build(t, q, fixture())
		rows, err := csv.NewReader(strings.NewReader(b["csv"].(string))).ReadAll()
		if err != nil || len(rows) < 2 {
			t.Fatalf("%s: %v", name, err)
		}
		if name == "tasks" && (len(rows) != 2 || !slices.Contains(rows[1], "' =1,2") || !slices.Contains(rows[1], "'@code")) {
			t.Fatal(rows)
		}
		if name == "failureReasons" && !slices.Contains(rows[1], "'@code") {
			t.Fatal(rows)
		}
	}
}
