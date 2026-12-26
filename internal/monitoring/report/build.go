package report

import (
	"maps"
	"slices"
	"time"

	m "github.com/whippet/corgi/internal/monitoring"
)

type Meta struct {
	Scope         map[string]string    `json:"scope"`
	Timezone      string               `json:"timezone"`
	Window        m.Window             `json:"window"`
	Unit          string               `json:"unit"`
	TimeBasis     string               `json:"timeBasis"`
	UpdatedAt     time.Time            `json:"updatedAt"`
	CompleteSince map[string]time.Time `json:"completeSince,omitempty"`
	MissingReason string               `json:"missingReason,omitempty"`
}

func list[T any](v []T) []T {
	if v == nil {
		return []T{}
	}
	return v
}

// Build consumes deduplicated, authorized inputs without modifying their slices.
func (q Query) Build(f m.Facts, snapshots []m.Snapshot) (map[string]any, error) {
	meta := Meta{Scope: q.scope, Timezone: q.now.Location().String(), Window: q.Window, Unit: "mixed", TimeBasis: "mixed",
		UpdatedAt: f.UpdatedAt, CompleteSince: maps.Clone(f.CompleteSince)}
	for key, at := range meta.CompleteSince {
		if !at.IsZero() {
			meta.CompleteSince[key] = at.In(q.now.Location())
		}
	}
	if meta.UpdatedAt.IsZero() {
		meta.MissingReason = "unknown_update_time"
	} else {
		meta.UpdatedAt = meta.UpdatedAt.In(q.now.Location())
	}
	if q.op == detail {
		return q.taskDetail(f, meta)
	}
	f, snapshots = q.filter(f, snapshots)
	body := map[string]any{}
	switch q.op {
	case live:
		l := m.Current(q.now, time.Minute, snapshots, f)
		l.Agents = list(l.Agents)
		l.TimeoutRisk = list(l.TimeoutRisk)
		l.ActiveTasks = list(l.ActiveTasks)
		l.Dispatched = list(l.Dispatched)
		l.Running = list(l.Running)
		body["live"] = l
	case insights:
		items := m.Insights(q.Window, f, q.AgentID != "" || q.Type != "" || q.byVersion())
		if i := q.imbalance(f); i != nil {
			items = append(items, *i)
		}
		for j := range items {
			items[j].Tasks = list(items[j].Tasks)
		}
		body["items"] = list(items)
	case tasks:
		meta.Unit, meta.TimeBasis = q.unit, q.basis
		records := q.records(f)
		start := min(q.offset, len(records))
		end := min(start+q.limit, len(records))
		body["items"] = records[start:end]
		if end < len(records) {
			body["nextCursor"] = decimal(end)
		}
	case summary, series:
		rows, err := q.rows(f)
		if err != nil {
			return nil, err
		}
		body["rows"] = rows
		body["breakdowns"] = m.ByAgent(q.Window, q.Previous, f, true, true)
		if q.op == summary {
			c := m.Compare(q.Window, q.Previous, f)
			body["current"], body["previous"] = c.Current, c.Previous
			if meta.MissingReason == "" {
				meta.MissingReason = c.Current.Capacity.MissingReason
			}
		} else {
			hourly, err := m.Series(q.Window, "hour", meta.Timezone, f)
			if err != nil {
				return nil, err
			}
			body["daily"], body["weekly"] = list(m.Heatmap(hourly, false)), list(m.Heatmap(hourly, true))
		}
	case export:
		if q.report == "tasks" {
			meta.Unit, meta.TimeBasis = q.unit, q.basis
		}
		if q.report == "failureReasons" {
			meta.Unit, meta.TimeBasis = "attempt", "endedAt"
		}
		csv, err := q.csv(f, meta)
		if err != nil {
			return nil, err
		}
		body["csv"], body["fileName"] = csv, "monitoring-"+q.report+".csv"
	default:
		return nil, ErrInvalid
	}
	body["meta"] = meta
	return body, nil
}

func matches(filter, value string) bool { return filter == "" || filter == value }

func (q Query) byVersion() bool {
	return q.scope["agentVersion"] != "" || q.scope["skillVersion"] != "" || q.scope["harnessVersion"] != ""
}

func (q Query) agent(k m.AgentKey) bool {
	return matches(q.WorkspaceID, k.WorkspaceID) && matches(q.SourceProjectID, k.SourceProjectID) &&
		matches(q.AgentID, k.AgentID) && matches(q.Type, q.AgentTypes[k])
}

func (q Query) inPeriods(at time.Time) bool {
	return contains(q.Window, at) || q.report != "failureReasons" && contains(q.Previous, at)
}

func (q Query) filter(src m.Facts, snapshots []m.Snapshot) (m.Facts, []m.Snapshot) {
	f := m.Facts{UpdatedAt: src.UpdatedAt, CompleteSince: src.CompleteSince}
	s := q.scope
	selected := map[m.TaskKey]bool{}
	for _, t := range src.Tasks {
		if !matches(q.WorkspaceID, t.WorkspaceID) || !matches(q.ProjectID, t.ProjectID) ||
			!matches(q.SourceProjectID, t.SourceProjectID) || !matches(q.GroupID, t.GroupID) ||
			!matches(s["target"], t.Target) || !matches(s["taskId"], t.TaskID) {
			continue
		}
		if !validOutcome(t.Outcome) {
			t.Outcome = m.Unknown
		}
		if q.unit == "task" && !matches(s["outcome"], string(t.Outcome)) {
			continue
		}
		if q.op == export && q.report != "tasks" && s["timeBasis"] != "" && q.unit == "task" {
			at := t.AcceptedAt
			if q.basis == "completedAt" {
				at = t.CompletedAt
			}
			if !q.inPeriods(at) {
				continue
			}
		}
		selected[t.TaskKey] = false
		f.Tasks = append(f.Tasks, t)
	}
	matched := map[m.AgentKey]bool{}
	// Attempt-only evidence is usable unless a filter requires the task.
	needsTask := q.GroupID != "" || s["target"] != "" || q.SourceProjectID != "" ||
		(q.unit == "task" && (s["timeBasis"] != "" || s["outcome"] != ""))
	for _, a := range src.Attempts {
		if _, ok := selected[a.TaskKey]; (!ok && needsTask) || !q.agent(a.Agent) ||
			!matches(q.WorkspaceID, a.WorkspaceID) || !matches(q.ProjectID, a.ProjectID) || !matches(s["taskId"], a.TaskID) {
			continue
		}
		a.Versions = a.Versions.Evidenced()
		if !validOutcome(a.Outcome) {
			a.Outcome = m.Unknown
		}
		if !matches(s["agentVersion"], a.Versions.Agent) || !matches(s["skillVersion"], a.Versions.Skill) ||
			!matches(s["harnessVersion"], a.Versions.Harness) || !matches(s["attemptId"], a.AttemptID) ||
			!matches(s["reason"], a.Reason) || q.unit == "attempt" && !matches(s["outcome"], string(a.Outcome)) {
			continue
		}
		if q.op == export && q.report != "tasks" && s["timeBasis"] != "" && q.unit == "attempt" {
			at := a.DispatchedAt
			if q.basis == "endedAt" {
				at = a.EndedAt
			}
			if !q.inPeriods(at) {
				continue
			}
		}
		selected[a.TaskKey] = true
		matched[a.Agent] = true
		f.Attempts = append(f.Attempts, a)
	}
	if q.AgentID != "" || q.Type != "" || q.byVersion() || s["attemptId"] != "" || s["reason"] != "" || q.unit == "attempt" {
		f.Tasks = slices.DeleteFunc(f.Tasks, func(t m.TaskFact) bool { return !selected[t.TaskKey] })
	}
	// Capacity is whole-agent evidence. Never attribute it to a version or entry.
	visible := func(k m.AgentKey) bool {
		if !q.agent(k) {
			return false
		}
		if q.GroupID != "" && q.Members != nil && s["target"] == "" {
			return slices.Contains(q.Members, k)
		}
		if q.GroupID != "" || s["target"] != "" {
			return matched[k]
		}
		return q.ProjectID == "" || q.ProjectID == k.SourceProjectID || matched[k]
	}
	for _, c := range src.Capacity {
		if !q.byVersion() && s["target"] == "" && s["taskId"] == "" && s["attemptId"] == "" && s["reason"] == "" &&
			s["outcome"] == "" && visible(c.Agent) {
			f.Capacity = append(f.Capacity, c)
		}
	}
	var out []m.Snapshot
	for _, a := range snapshots {
		if visible(a.Agent) && (!q.byVersion() || matched[a.Agent]) {
			out = append(out, a)
		}
	}
	return f, out
}

func (q Query) imbalance(f m.Facts) *m.Insight {
	if q.GroupID == "" || q.AgentID != "" || len(q.Members) < 2 {
		return nil
	}
	members := map[m.AgentKey]*m.Facts{}
	for _, k := range q.Members {
		members[k] = &m.Facts{}
	}
	for _, a := range f.Attempts {
		if g := members[a.Agent]; g != nil {
			g.Attempts = append(g.Attempts, a)
		}
	}
	for _, c := range f.Capacity {
		if g := members[c.Agent]; g != nil {
			g.Capacity = append(g.Capacity, c)
		}
	}
	var groups []m.Facts
	for _, k := range q.Members {
		if g := members[k]; g != nil {
			groups = append(groups, *g)
			delete(members, k)
		}
	}
	return m.GroupImbalance(q.Window, groups, .30)
}
