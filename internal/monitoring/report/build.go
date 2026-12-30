package report

import (
	"maps"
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
	body, err := q.body(f, snapshots, &meta)
	if err != nil {
		return nil, err
	}
	body["meta"] = meta
	return body, nil
}

func (q Query) body(f m.Facts, snapshots []m.Snapshot, meta *Meta) (map[string]any, error) {
	switch q.op {
	case live:
		return q.liveBody(f, snapshots), nil
	case insights:
		return q.insightsBody(f), nil
	case tasks:
		return q.tasksBody(f, meta), nil
	case summary, series:
		return q.rowsBody(f, meta)
	case export:
		return q.exportBody(f, meta)
	}
	return nil, ErrInvalid
}

func (q Query) liveBody(f m.Facts, snapshots []m.Snapshot) map[string]any {
	l := m.Current(q.now, time.Minute, snapshots, f)
	l.Agents = list(l.Agents)
	l.TimeoutRisk = list(l.TimeoutRisk)
	l.ActiveTasks = list(l.ActiveTasks)
	l.Dispatched = list(l.Dispatched)
	l.Running = list(l.Running)
	return map[string]any{"live": l}
}

func (q Query) insightsBody(f m.Facts) map[string]any {
	items := m.Insights(q.Window, f, q.AgentID != "" || q.Type != "" || q.byVersion())
	if i := q.imbalance(f); i != nil {
		items = append(items, *i)
	}
	for j := range items {
		items[j].Tasks = list(items[j].Tasks)
	}
	return map[string]any{"items": list(items)}
}

func (q Query) tasksBody(f m.Facts, meta *Meta) map[string]any {
	meta.Unit, meta.TimeBasis = q.unit, q.basis
	records := q.records(f)
	start := min(q.offset, len(records))
	end := min(start+q.limit, len(records))
	page := records[start:end]
	q.attachAttempts(page, f.Attempts)
	body := map[string]any{"items": page}
	if end < len(records) {
		body["nextCursor"] = decimal(end)
	}
	return body
}

func (q Query) rowsBody(f m.Facts, meta *Meta) (map[string]any, error) {
	rows, err := q.rows(f)
	if err != nil {
		return nil, err
	}
	body := map[string]any{"rows": rows, "breakdowns": m.ByAgent(q.Window, q.Previous, f, true, true)}
	if q.op == summary {
		c := m.Compare(q.Window, q.Previous, f)
		body["current"], body["previous"] = c.Current, c.Previous
		if meta.MissingReason == "" {
			meta.MissingReason = c.Current.Capacity.MissingReason
		}
		return body, nil
	}
	hourly, err := m.Series(q.Window, "hour", meta.Timezone, f)
	if err != nil {
		return nil, err
	}
	body["daily"], body["weekly"] = list(m.Heatmap(hourly, false)), list(m.Heatmap(hourly, true))
	return body, nil
}

func (q Query) exportBody(f m.Facts, meta *Meta) (map[string]any, error) {
	switch q.report {
	case "tasks":
		meta.Unit, meta.TimeBasis = q.unit, q.basis
	case "failureReasons":
		meta.Unit, meta.TimeBasis = "attempt", "endedAt"
	}
	csv, err := q.csv(f, *meta)
	if err != nil {
		return nil, err
	}
	return map[string]any{"csv": csv, "fileName": "monitoring-" + q.report + ".csv"}, nil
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
