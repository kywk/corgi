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

func (q Query) groups(f m.Facts) map[Group]*m.Facts {
	groups := map[Group]*m.Facts{}
	get := func(g Group) *m.Facts {
		if groups[g] == nil {
			groups[g] = &m.Facts{UpdatedAt: f.UpdatedAt, CompleteSince: f.CompleteSince}
		}
		return groups[g]
	}
	byEntry := one(q.group, "project target group")
	entries := map[m.TaskKey]Group{}
	if byEntry {
		for _, t := range f.Tasks {
			if q.group == "group" && t.GroupID == "" {
				continue
			}
			g := q.taskGroup(t)
			entries[t.TaskKey] = g
			if q.inPeriods(t.AcceptedAt) || q.inPeriods(t.CompletedAt) {
				b := get(g)
				b.Tasks = append(b.Tasks, t)
			}
		}
	}
	for _, a := range f.Attempts {
		if !q.inPeriods(a.DispatchedAt) && !q.inPeriods(a.EndedAt) {
			continue
		}
		g, ok := entries[a.TaskKey]
		if !byEntry {
			g = q.upstream(a.Agent, a.Versions)
		} else if !ok {
			continue
		}
		b := get(g)
		b.Attempts = append(b.Attempts, a)
	}
	if q.group == "agent" {
		for _, c := range f.Capacity {
			if c.Start.Before(q.Window.End) && c.End.After(q.Window.Start) ||
				c.Start.Before(q.Previous.End) && c.End.After(q.Previous.Start) {
				b := get(q.upstream(c.Agent, m.Versions{}))
				b.Capacity = append(b.Capacity, c)
			}
		}
	}
	return groups
}

func (q Query) rows(f m.Facts) ([]Row, error) {
	rows := []Row{}
	groups := q.groups(f)
	// Series materializes full summary pairs, including empty buckets. Check
	// dimensions before allocating either series or the hourly heatmap.
	if q.op == series || q.report == "series" {
		const maxBuckets = 100000
		grain := map[string]time.Duration{"minute": time.Minute, "hour": time.Hour, "day": 24 * time.Hour}[q.grain]
		limit := maxBuckets / max(1, len(groups))
		if limit == 0 || q.Window.End.Sub(q.Window.Start)/grain >= time.Duration(limit) ||
			q.Previous.End.Sub(q.Previous.Start)/grain >= time.Duration(limit) ||
			q.Window.End.Sub(q.Window.Start) >= maxBuckets*time.Hour {
			return nil, ErrInvalid
		}
	}
	for g, b := range groups {
		if q.op != series && q.report != "series" {
			rows = append(rows, Row{g, m.Compare(q.Window, q.Previous, *b)})
			continue
		}
		current, err := m.Series(q.Window, q.grain, q.now.Location().String(), *b)
		if err != nil {
			return nil, err
		}
		previous, err := m.Series(q.Previous, q.grain, q.now.Location().String(), *b)
		if err != nil {
			return nil, err
		}
		// Align calendar buckets by ordinal. Unmatched current buckets have no
		// prior exposure, represented by an empty interval at the prior end.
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
	}
	field := strings.TrimPrefix(q.sort, "-")
	slices.SortFunc(rows, func(a, b Row) int {
		n := q.compareRows(field, a, b)
		if strings.HasPrefix(q.sort, "-") {
			n = -n
		}
		return cmp.Or(n, a.Current.Window.Start.Compare(b.Current.Window.Start), cmp.Compare(a.Key, b.Key))
	})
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
	return one(field, "name key workspaceId projectId target agentId groupId sourceProjectId start externalCalls delegations attempts completed completedPerHour consecutiveFailures") ||
		metrics[field] != nil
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
	x, y := a.Current, b.Current
	switch field {
	case "name":
		return cmp.Compare(a.Name, b.Name)
	case "key":
		return cmp.Compare(a.Key, b.Key)
	case "workspaceId":
		return cmp.Compare(a.WorkspaceID, b.WorkspaceID)
	case "projectId":
		return cmp.Compare(a.ProjectID, b.ProjectID)
	case "target":
		return cmp.Compare(a.Target, b.Target)
	case "agentId":
		return cmp.Compare(a.AgentID, b.AgentID)
	case "groupId":
		return cmp.Compare(a.GroupID, b.GroupID)
	case "sourceProjectId":
		return cmp.Compare(a.SourceProjectID, b.SourceProjectID)
	case "start":
		return x.Window.Start.Compare(y.Window.Start)
	case "externalCalls":
		return cmp.Compare(x.ExternalCalls, y.ExternalCalls)
	case "delegations":
		return cmp.Compare(x.Delegations, y.Delegations)
	case "attempts":
		return cmp.Compare(x.Attempts, y.Attempts)
	case "completed":
		return cmp.Compare(x.Completed, y.Completed)
	case "completedPerHour":
		return cmp.Compare(x.CompletedPerHour, y.CompletedPerHour)
	case "consecutiveFailures":
		return cmp.Compare(x.ConsecutiveFailures, y.ConsecutiveFailures)
	}
	if metric := metrics[field]; metric != nil {
		if q.group == "target" || q.group == "group" {
			x.Service, y.Service = x.Target, y.Target
		} else if q.group != "project" {
			x.Service, y.Service = x.Agent, y.Agent
			x.Response, y.Response = x.AttemptDuration, y.AttemptDuration
		}
		return compareOptional(metric(x), metric(y))
	}
	return 0
}
