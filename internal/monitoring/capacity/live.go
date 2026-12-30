// Package capacity samples upstream capacity independently of dispatch.
// Query callers must authorize full upstream visibility before supplying keys.
package capacity

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/whippet/corgi/internal/scheduler/outbound"
)

type AgentKey struct{ WorkspaceID, SourceProjectID, AgentID string }

type Store struct {
	DB      *pgxpool.Pool
	Runtime interface {
		RuntimeStates(context.Context, string, string, []string) (map[string]outbound.RuntimeState, error)
	}
}

type Snapshot struct {
	Agent                             AgentKey
	Connected, Dispatchable, Complete bool
	Slots, Occupied                   int
	Utilization                       *float64
}

type sample struct {
	Snapshot
	mode    string
	enabled bool
}

type queryer interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

// Zip the three arrays to avoid authorizing a Cartesian product.
const requested = `unnest($1::text[], $2::text[], $3::text[]) AS k(workspace_id,source_project_id,agent_id)`

func scope(keys []AgentKey) []any {
	var ws, projects, ids []string
	seen := map[AgentKey]bool{}
	for _, k := range keys {
		if seen[k] {
			continue
		}
		seen[k] = true
		ws = append(ws, k.WorkspaceID)
		projects = append(projects, k.SourceProjectID)
		ids = append(ids, k.AgentID)
	}
	return []any{ws, projects, ids}
}

// Live reads current evidence only. Complete=false means unknown, even if a
// configured capacity is available. A failed runtime batch may be partial.
func (s Store) Live(ctx context.Context, keys []AgentKey) ([]Snapshot, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	rows, err := s.read(ctx, s.DB, scope(keys))
	if err != nil {
		return nil, err
	}
	out := make([]Snapshot, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Snapshot)
	}
	return out, nil
}

func (s Store) read(ctx context.Context, db queryer, args []any) ([]sample, error) {
	query := `SELECT a.workspace_id,a.project_id,a.agent_id,a.connection_mode,a.enabled AND p.enabled AND w.enabled,a.capacity,
 count(t.attempt_id)
 FROM catalog_upstream_agents a
 JOIN catalog_projects p ON (p.workspace_id,p.project_id)=(a.workspace_id,a.project_id)
 JOIN identity_workspaces w ON w.workspace_id=a.workspace_id `
	if args != nil {
		query += `JOIN ` + requested + ` ON (a.workspace_id,a.project_id,a.agent_id)=(k.workspace_id,k.source_project_id,k.agent_id)`
	}
	// Join only active attempts so a full observation can use the partial index.
	query += `
 LEFT JOIN scheduler_task_attempts t ON a.connection_mode='direct'
 AND (t.workspace_id,t.publication_project_id,t.agent_id)=(a.workspace_id,a.project_id,a.agent_id)
 AND t.finished_at IS NULL
 GROUP BY a.workspace_id,a.project_id,a.agent_id,p.enabled,w.enabled
 ORDER BY a.workspace_id,a.project_id,a.agent_id`
	rows, err := db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	records, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (sample, error) {
		var r sample
		err := row.Scan(&r.Agent.WorkspaceID, &r.Agent.SourceProjectID, &r.Agent.AgentID, &r.mode, &r.enabled, &r.Slots, &r.Occupied)
		return r, err
	})
	if err != nil {
		return nil, err
	}
	for group := records; len(group) > 0; {
		k := group[0].Agent
		n := slices.IndexFunc(group, func(r sample) bool {
			return r.Agent.WorkspaceID != k.WorkspaceID || r.Agent.SourceProjectID != k.SourceProjectID
		})
		if n < 0 {
			n = len(group)
		}
		s.resolveProject(ctx, k, group[:n])
		group = group[n:]
	}
	return records, ctx.Err()
}

// resolveProject reads the sessions of one project's outbound Agents together.
func (s Store) resolveProject(ctx context.Context, project AgentKey, group []sample) {
	var ids []string
	for _, r := range group {
		if r.mode == "outbound" {
			ids = append(ids, r.Agent.AgentID)
		}
	}
	var states map[string]outbound.RuntimeState
	var err error
	if len(ids) > 0 && s.Runtime != nil {
		states, err = s.Runtime.RuntimeStates(ctx, project.WorkspaceID, project.SourceProjectID, ids)
	}
	for i := range group {
		st, ok := states[group[i].Agent.AgentID]
		group[i].resolve(st, ok, s.Runtime != nil && err == nil)
	}
}

func (r *sample) resolve(st outbound.RuntimeState, found, readable bool) {
	// Direct has no session. Enabled is logical availability, not a health probe.
	r.Connected = r.enabled
	if r.mode == "outbound" {
		r.Connected = found
		if !found && !readable {
			return
		}
		if found {
			if st.MaxSlots <= 0 || st.AvailableSlots < 0 || st.AvailableSlots > st.MaxSlots {
				return
			}
			r.Slots = st.MaxSlots
			r.Occupied = st.MaxSlots - st.AvailableSlots
		}
	}
	if r.Slots <= 0 || r.Occupied < 0 || r.Occupied > r.Slots {
		return
	}
	r.Complete = true
	if r.Connected && r.enabled {
		r.Dispatchable = r.Occupied < r.Slots
		u := float64(r.Occupied) / float64(r.Slots)
		r.Utilization = &u
	}
}
