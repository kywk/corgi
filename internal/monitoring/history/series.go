// Package history serves exact comparisons from authorized hourly rollups.
package history

import (
	"cmp"
	"context"
	"iter"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	m "github.com/whippet/corgi/internal/monitoring"
)

const zone = "Asia/Taipei"

type dimensions struct {
	External          bool
	Target, Revision  string
	Group             string `json:"group_id"`
	Agent             string `json:"agent_id"`
	Version           string `json:"agent_version"`
	Skill             string `json:"skill_version"`
	Harness           string `json:"harness_version"`
	Outcome           m.Outcome
	Reason            string
	First             bool `json:"is_first"`
	Retry, Reassigned bool
	Queue             *int64 `json:"queue_ms"`
}

type bin struct {
	dimensions
	workspace, project, source, basis string
	at                                time.Time
	samples                           int
	duration                          *int64
}

type group struct {
	Key             string `json:"key"`
	Name            string `json:"name"`
	WorkspaceID     string `json:"workspaceId"`
	ProjectID       string `json:"projectId,omitempty"`
	SourceProjectID string `json:"sourceProjectId,omitempty"`
	AgentID         string `json:"agentId,omitempty"`
	GroupID         string `json:"groupId,omitempty"`
	Target          string `json:"target,omitempty"`
}

func (b bin) entry(by string) group {
	g := group{WorkspaceID: b.workspace, ProjectID: b.project, Name: b.project}
	parts := []string{b.workspace, b.project}
	switch by {
	case "agentVersion", "skillVersion", "harnessVersion":
		k := b.split()
		g.ProjectID, g.SourceProjectID, g.AgentID = "", b.source, b.Agent
		switch by {
		case "agentVersion":
			g.Name = k.Versions.Agent
		case "skillVersion":
			g.Name = k.Versions.Skill
		case "harnessVersion":
			g.Name = k.Versions.Harness
		}
		parts = []string{b.workspace, b.source, b.Agent, g.Name}
	case "target":
		g.SourceProjectID, g.Target, g.Name = b.source, b.Target, b.Target
		parts = append(parts, b.source, b.Target)
	case "group":
		g.ProjectID = ""
		g.SourceProjectID, g.GroupID, g.Name = b.source, b.Group, b.Group
		parts = []string{b.workspace, b.source, b.Group}
	}
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	g.Key = strings.Join(parts, "/")
	return g
}

func (b bin) split() m.BreakdownKey {
	return m.BreakdownKey{Agent: m.AgentKey{WorkspaceID: b.workspace, SourceProjectID: b.source, AgentID: b.Agent},
		ProjectID: b.project, Target: b.Target, Revision: b.Revision,
		Versions: m.Versions{Agent: b.Version, Skill: b.Skill, Harness: b.Harness}.Evidenced()}
}

type period struct {
	window         m.Window
	buckets, hours []m.Summary
	rows           map[group]map[int]*aggregate
	splits         map[m.BreakdownKey]*aggregate
}

func newPeriod(w m.Window, grain string) (*period, error) {
	hours, err := m.Series(w, "hour", zone, m.Facts{})
	if err != nil {
		return nil, err
	}
	buckets := hours
	if grain == "day" {
		buckets, err = m.Series(w, grain, zone, m.Facts{})
	}
	return &period{window: w, buckets: buckets, hours: hours, rows: map[group]map[int]*aggregate{}, splits: map[m.BreakdownKey]*aggregate{}}, err
}

func newPeriods(current, previous m.Window, grain string) (c, p *period, err error) {
	if c, err = newPeriod(current, grain); err != nil {
		return nil, nil, err
	}
	p, err = newPeriod(previous, grain)
	return c, p, err
}

func (p *period) each(b bin, by string, create bool, visit func(*aggregate)) {
	if b.at.Before(p.window.Start) || !b.at.Before(p.window.End) {
		return
	}
	if create && b.basis == "completed" {
		p.hours[int(b.at.Sub(p.window.Start)/time.Hour)].Completed += b.samples
	}
	attempt := b.basis == "ended" || b.basis == "dispatched"
	if !attempt && strings.HasSuffix(by, "Version") {
		return
	}
	if by != "group" || b.Group != "" {
		if a := p.row(b, by, create); a != nil {
			visit(a)
		}
	}
	if attempt {
		if a := p.splitOf(b, create); a != nil {
			visit(a)
		}
	}
}

// row returns nil when the aggregate is missing and create is false.
func (p *period) row(b bin, by string, create bool) *aggregate {
	g := b.entry(by)
	i := sort.Search(len(p.buckets), func(i int) bool { return p.buckets[i].Window.End.After(b.at) })
	if create && p.rows[g][i] == nil {
		if p.rows[g] == nil {
			p.rows[g] = map[int]*aggregate{}
		}
		p.rows[g][i] = &aggregate{}
	}
	return p.rows[g][i]
}

// splitOf returns nil when the aggregate is missing and create is false.
func (p *period) splitOf(b bin, create bool) *aggregate {
	k := b.split()
	if create && p.splits[k] == nil {
		p.splits[k] = &aggregate{}
	}
	return p.splits[k]
}

func (p *period) aggregates() iter.Seq[*aggregate] {
	return func(yield func(*aggregate) bool) {
		for _, buckets := range p.rows {
			for _, a := range buckets {
				if !yield(a) {
					return
				}
			}
		}
		for _, a := range p.splits {
			if !yield(a) {
				return
			}
		}
	}
}

type row struct {
	group
	m.Comparison
}

func (p *period) summary(g group, i int, updated time.Time) m.Summary {
	if i >= len(p.buckets) {
		return m.Summarize(m.Window{Start: p.window.End, End: p.window.End}, m.Facts{UpdatedAt: updated})
	}
	return p.rows[g][i].summary(p.buckets[i].Window, updated)
}

func response(v url.Values, c, p *period, updated time.Time) map[string]any {
	rows := []row{}
	splits := []m.Breakdown{}
	for _, period := range []*period{c, p} {
		for g := range period.rows {
			if period == p && c.rows[g] != nil {
				continue
			}
			for i := range c.buckets {
				rows = append(rows, row{g, m.Comparison{Current: c.summary(g, i, updated), Previous: p.summary(g, i, updated)}})
			}
		}
		for k := range period.splits {
			if period == p && c.splits[k] != nil {
				continue
			}
			splits = append(splits, m.Breakdown{BreakdownKey: k, Comparison: m.Comparison{
				Current: c.splits[k].summary(c.window, updated), Previous: p.splits[k].summary(p.window, updated)}})
		}
	}
	slices.SortFunc(rows, func(a, b row) int {
		return cmp.Or(a.Current.Window.Start.Compare(b.Current.Window.Start), cmp.Compare(a.Key, b.Key))
	})
	slices.SortFunc(splits, func(a, b m.Breakdown) int {
		return cmp.Or(cmp.Compare(a.Agent.WorkspaceID, b.Agent.WorkspaceID), cmp.Compare(a.ProjectID, b.ProjectID),
			cmp.Compare(a.Agent.SourceProjectID, b.Agent.SourceProjectID), cmp.Compare(a.Agent.AgentID, b.Agent.AgentID),
			cmp.Compare(a.Target, b.Target), cmp.Compare(a.Revision, b.Revision), cmp.Compare(a.Versions.Agent, b.Versions.Agent),
			cmp.Compare(a.Versions.Skill, b.Versions.Skill), cmp.Compare(a.Versions.Harness, b.Versions.Harness))
	})
	scope := map[string]string{}
	for k := range v {
		if v.Get(k) != "" {
			scope[k] = v.Get(k)
		}
	}
	meta := map[string]any{"scope": scope, "timezone": zone, "window": c.window, "unit": "mixed", "timeBasis": "mixed", "updatedAt": updated, "missingReason": "unknown_rollup_coverage"}
	return map[string]any{"rows": rows, "breakdowns": splits, "daily": m.Heatmap(c.hours, false), "weekly": m.Heatmap(c.hours, true), "meta": meta}
}

// answerable lists the values rollups can serve. Nil accepts any single value.
var answerable = map[string][]string{
	"workspaceId": nil, "projectId": nil, "sourceProjectId": nil, "groupId": nil, "target": nil,
	"from": nil, "before": nil, "previousFrom": nil, "previousBefore": nil,
	"groupBy":     {"", "project", "target", "group", "agentVersion", "skillVersion", "harnessVersion"},
	"granularity": {"", "hour", "day"},
	"sort":        {"", "start"},
}

func supported(v url.Values, w ...m.Window) bool {
	if v.Get("projectId") != "" && v.Get("workspaceId") == "" {
		return false
	}
	for k := range v {
		values, known := answerable[k]
		if !known || len(v[k]) != 1 || values != nil && !slices.Contains(values, v.Get(k)) {
			return false
		}
	}
	return !slices.ContainsFunc(w, func(p m.Window) bool {
		return p.Start.IsZero() || !p.Start.Before(p.End) || !wholeHour(p.Start) || !wholeHour(p.End)
	})
}

func wholeHour(t time.Time) bool { return t.Equal(t.Truncate(time.Hour)) }

// Series takes the same validated values and Taipei windows as report.Parse.
// A false result without error requires the full authorized fact reader.
// As with the writer, pre-migration data requires an initial rollup rebuild.
func Series[S ~struct{ WorkspaceID, ProjectID string }](ctx context.Context, db *pgxpool.Pool, scopes []S, v url.Values, current, previous m.Window) (map[string]any, bool, error) {
	if !supported(v, current, previous) {
		return nil, false, nil
	}
	var workspaces, projects []string
	for _, scope := range scopes {
		s := struct{ WorkspaceID, ProjectID string }(scope)
		if strings.TrimSpace(s.WorkspaceID) == "" || v.Get("workspaceId") != "" && v.Get("workspaceId") != s.WorkspaceID {
			continue
		}
		// Dirty flags and rebuild timestamps cover the whole workspace.
		// Even filtered rows would reveal when another project changed.
		if s.ProjectID != "" {
			return nil, false, nil
		}
		workspaces = append(workspaces, s.WorkspaceID)
		projects = append(projects, s.ProjectID)
	}
	if len(workspaces) == 0 {
		return nil, false, nil
	}
	args := []any{workspaces, projects, v.Get("projectId"), v.Get("sourceProjectId"), v.Get("groupId"), v.Get("target"), current.Start, current.End, previous.Start, previous.End}
	var body map[string]any
	err := pgx.BeginTxFunc(ctx, db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		body, err = read(ctx, tx, args, v, current, previous)
		return err
	})
	if err != nil {
		return nil, false, err
	}
	return body, body != nil, nil
}
