package report

import (
	"cmp"
	"net/url"
	"slices"
	"strings"
	"time"

	m "github.com/whippet/corgi/internal/monitoring"
)

type Group struct {
	Key             string `json:"key"`
	Name            string `json:"name"`
	WorkspaceID     string `json:"workspaceId,omitempty"`
	ProjectID       string `json:"projectId,omitempty"`
	SourceProjectID string `json:"sourceProjectId,omitempty"`
	AgentID         string `json:"agentId,omitempty"`
	GroupID         string `json:"groupId,omitempty"`
	Target          string `json:"target,omitempty"`
}

type Row struct {
	Group
	m.Comparison
}

func groupKey(parts ...string) string {
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

func (q Query) taskGroup(t m.TaskFact) Group {
	g := Group{WorkspaceID: t.WorkspaceID, ProjectID: t.ProjectID, Name: t.ProjectID}
	g.Key = groupKey(t.WorkspaceID, t.ProjectID)
	switch q.group {
	case "target":
		g.SourceProjectID, g.Target, g.Name = t.SourceProjectID, t.Target, t.Target
		g.Key = groupKey(t.WorkspaceID, t.ProjectID, t.SourceProjectID, t.Target)
	case "group":
		g.ProjectID = ""
		g.SourceProjectID, g.GroupID, g.Name = t.SourceProjectID, t.GroupID, t.GroupID
		g.Key = groupKey(t.WorkspaceID, t.SourceProjectID, t.GroupID)
	}
	return g
}

func (q Query) upstream(k m.AgentKey, v m.Versions) Group {
	g := Group{WorkspaceID: k.WorkspaceID, SourceProjectID: k.SourceProjectID, AgentID: k.AgentID,
		Name: k.AgentID, Key: groupKey(k.WorkspaceID, k.SourceProjectID, k.AgentID)}
	switch q.group {
	case "agentVersion":
		g.Name = v.Agent
	case "skillVersion":
		g.Name = v.Skill
	case "harnessVersion":
		g.Name = v.Harness
	default:
		return g
	}
	g.Key += "/" + url.PathEscape(g.Name)
	return g
}

// grouping collects the facts of each row.
type grouping struct {
	base m.Facts
	rows map[Group]*m.Facts
}

func (g grouping) at(key Group) *m.Facts {
	if g.rows[key] == nil {
		g.rows[key] = &m.Facts{UpdatedAt: g.base.UpdatedAt, CompleteSince: g.base.CompleteSince}
	}
	return g.rows[key]
}

func (q Query) groups(f m.Facts) map[Group]*m.Facts {
	g := grouping{f, map[Group]*m.Facts{}}
	if one(q.group, "project target group") {
		q.groupByEntry(g)
	} else {
		q.groupByUpstream(g)
	}
	return g.rows
}

func (q Query) groupByEntry(g grouping) {
	entries := map[m.TaskKey]Group{}
	for _, t := range g.base.Tasks {
		if q.group == "group" && t.GroupID == "" {
			continue
		}
		key := q.taskGroup(t)
		entries[t.TaskKey] = key
		if q.inPeriods(t.AcceptedAt) || q.inPeriods(t.CompletedAt) {
			b := g.at(key)
			b.Tasks = append(b.Tasks, t)
		}
	}
	for _, a := range g.base.Attempts {
		if key, ok := entries[a.TaskKey]; ok && q.attempted(a) {
			b := g.at(key)
			b.Attempts = append(b.Attempts, a)
		}
	}
}

func (q Query) groupByUpstream(g grouping) {
	for _, a := range g.base.Attempts {
		if q.attempted(a) {
			b := g.at(q.upstream(a.Agent, a.Versions))
			b.Attempts = append(b.Attempts, a)
		}
	}
	if q.group != "agent" {
		return
	}
	for _, c := range g.base.Capacity {
		if c.Overlaps(q.Window) || c.Overlaps(q.Previous) {
			b := g.at(q.upstream(c.Agent, m.Versions{}))
			b.Capacity = append(b.Capacity, c)
		}
	}
}

func (q Query) attempted(a m.AttemptFact) bool {
	return q.inPeriods(a.DispatchedAt) || q.inPeriods(a.EndedAt)
}

func (q Query) rows(f m.Facts) ([]Row, error) {
	rows := []Row{}
	groups := q.groups(f)
	bySeries := q.op == series || q.report == "series"
	if bySeries && q.tooManyBuckets(len(groups)) {
		return nil, ErrInvalid
	}
	for g, b := range groups {
		if !bySeries {
			rows = append(rows, Row{g, m.Compare(q.Window, q.Previous, *b)})
			continue
		}
		buckets, err := q.seriesRows(g, *b)
		if err != nil {
			return nil, err
		}
		rows = append(rows, buckets...)
	}
	field, descending := strings.CutPrefix(q.sort, "-")
	slices.SortFunc(rows, func(a, b Row) int {
		n := q.compareRows(field, a, b)
		if descending {
			n = -n
		}
		return cmp.Or(n, a.Current.Window.Start.Compare(b.Current.Window.Start), cmp.Compare(a.Key, b.Key))
	})
	return rows, nil
}

// tooManyBuckets checks dimensions before allocating either series or the
// hourly heatmap. Series materializes full summary pairs, including empty buckets.
func (q Query) tooManyBuckets(groups int) bool {
	const maxBuckets = 100000
	grain := map[string]time.Duration{"minute": time.Minute, "hour": time.Hour, "day": 24 * time.Hour}[q.grain]
	limit := time.Duration(maxBuckets / max(1, groups))
	current, previous := q.Window.End.Sub(q.Window.Start), q.Previous.End.Sub(q.Previous.Start)
	return limit == 0 || current/grain >= limit || previous/grain >= limit || current >= maxBuckets*time.Hour
}

// seriesRows aligns calendar buckets by ordinal. Unmatched current buckets have
// no prior exposure, represented by an empty interval at the prior end.
func (q Query) seriesRows(g Group, f m.Facts) ([]Row, error) {
	zone := q.now.Location().String()
	current, err := m.Series(q.Window, q.grain, zone, f)
	if err != nil {
		return nil, err
	}
	previous, err := m.Series(q.Previous, q.grain, zone, f)
	if err != nil {
		return nil, err
	}
	rows := make([]Row, 0, len(current))
	for i, c := range current {
		var p m.Summary
		if i < len(previous) {
			p = previous[i]
		} else {
			p = m.Summarize(m.Window{Start: q.Previous.End, End: q.Previous.End}, m.Facts{UpdatedAt: f.UpdatedAt,
				CompleteSince: f.CompleteSince})
		}
		rows = append(rows, Row{g, m.Comparison{Current: c, Previous: p}})
	}
	return rows, nil
}

func compareOptional[T cmp.Ordered](a, b *T) int {
	if a == nil && b == nil {
		return 0
	}
	if a == nil {
		return -1
	}
	if b == nil {
		return 1
	}
	return cmp.Compare(*a, *b)
}

func validRowSort(field string) bool {
	return field == "start" || rowText[field] != nil || rowCounts[field] != nil || metrics[field] != nil
}

var rowText = map[string]func(Row) string{
	"name":            func(r Row) string { return r.Name },
	"key":             func(r Row) string { return r.Key },
	"workspaceId":     func(r Row) string { return r.WorkspaceID },
	"projectId":       func(r Row) string { return r.ProjectID },
	"target":          func(r Row) string { return r.Target },
	"agentId":         func(r Row) string { return r.AgentID },
	"groupId":         func(r Row) string { return r.GroupID },
	"sourceProjectId": func(r Row) string { return r.SourceProjectID },
}

var rowCounts = map[string]func(m.Summary) float64{
	"externalCalls":       func(s m.Summary) float64 { return float64(s.ExternalCalls) },
	"delegations":         func(s m.Summary) float64 { return float64(s.Delegations) },
	"attempts":            func(s m.Summary) float64 { return float64(s.Attempts) },
	"completed":           func(s m.Summary) float64 { return float64(s.Completed) },
	"completedPerHour":    func(s m.Summary) float64 { return s.CompletedPerHour },
	"consecutiveFailures": func(s m.Summary) float64 { return float64(s.ConsecutiveFailures) },
}

var metrics = map[string]func(m.Summary) *float64{
	"busyRate":         func(s m.Summary) *float64 { return s.Capacity.BusyRate },
	"retryRate":        func(s m.Summary) *float64 { return s.RetryRate.Value },
	"reassignmentRate": func(s m.Summary) *float64 { return s.ReassignmentRate.Value },
	"firstSuccessRate": func(s m.Summary) *float64 { return s.FirstSuccessRate.Value },
	"successRate":      func(s m.Summary) *float64 { return s.Service.Success.Value },
	"failureRate":      func(s m.Summary) *float64 { return s.Service.Failure.Value },
	"averageMs":        func(s m.Summary) *float64 { return s.Response.AverageMS },
	"p95Ms":            func(s m.Summary) *float64 { return s.Response.P95MS },
}

func (q Query) compareRows(field string, a, b Row) int {
	if text := rowText[field]; text != nil {
		return cmp.Compare(text(a), text(b))
	}
	if count := rowCounts[field]; count != nil {
		return cmp.Compare(count(a.Current), count(b.Current))
	}
	if metric := metrics[field]; metric != nil {
		return compareOptional(metric(q.measured(a.Current)), metric(q.measured(b.Current)))
	}
	if field == "start" {
		return a.Current.Window.Start.Compare(b.Current.Window.Start)
	}
	return 0
}

// measured moves the results shown for the current grouping to where metrics
// read them.
func (q Query) measured(s m.Summary) m.Summary {
	switch q.group {
	case "project":
	case "target", "group":
		s.Service = s.Target
	default:
		s.Service, s.Response = s.Agent, s.AttemptDuration
	}
	return s
}
