// Package reader loads authorized monitoring facts from a single database snapshot.
package reader

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	m "github.com/whippet/corgi/internal/monitoring"
)

var (
	ErrForbidden = errors.New("monitoring scope denied")
	ErrInvalid   = errors.New("invalid monitoring query")
)

// Scope grants the entire workspace only when ProjectID is empty.
type Scope struct{ WorkspaceID, ProjectID string }

type Query struct {
	WorkspaceID, ProjectID, SourceProjectID, GroupID string
	Range                                            m.Window
	TaskTimeout                                      time.Duration // Reaper timeout for live reads only.
	Active                                           bool          // Include open work predating Range for live and insights.
	TaskID                                           string        // Detail only, requires both workspace and project.
	Page                                             *Page         // Lists only, loads the leading tasks of Range.
}

// Page asks for the first Limit tasks of each project in the report's total
// order, which always include the first Limit of the whole scope. Callers still
// apply the report filters, sort, and offset.
type Page struct {
	Completed, Descending bool // Clock that both selects and orders tasks.
	Target, Outcome       string
	Limit                 int
}

type GroupKey struct{ WorkspaceID, SourceProjectID, GroupID string }

type Result struct {
	Facts        m.Facts
	Agents       []m.AgentKey // Only these keys may be used for whole-agent capacity.
	AgentTypes   map[m.AgentKey]string
	Members      []m.AgentKey
	AgentNames   map[m.AgentKey]string
	ProjectNames map[Scope]string
	GroupNames   map[GroupKey]string
}

type projects struct{ workspaces, ids []string }

func (p *projects) add(s Scope) {
	p.workspaces = append(p.workspaces, s.WorkspaceID)
	p.ids = append(p.ids, s.ProjectID)
}

func authorize(scopes []Scope, q Query) (projects, error) {
	var grants projects
	matched := false
	for _, s := range scopes {
		if strings.TrimSpace(s.WorkspaceID) == "" || (q.WorkspaceID != "" && s.WorkspaceID != q.WorkspaceID) {
			continue
		}
		grants.add(s)
		if q.ProjectID == "" || s.ProjectID == "" || s.ProjectID == q.ProjectID {
			matched = true
		}
	}
	if !matched {
		return projects{}, ErrForbidden
	}
	if q.ProjectID != "" && q.WorkspaceID == "" {
		return projects{}, ErrInvalid
	}
	if q.TaskID != "" {
		if q.ProjectID == "" {
			return projects{}, ErrInvalid
		}
	} else if q.Range.Start.IsZero() || !q.Range.Start.Before(q.Range.End) {
		return projects{}, ErrInvalid
	}
	return grants, nil
}

// Read preserves every attempt for selected tasks, including earlier failures.
// Filter dimensions such as version and outcome only after reading the history.
func Read(ctx context.Context, db *pgxpool.Pool, scopes []Scope, q Query) (Result, error) {
	grants, err := authorize(scopes, q)
	if err != nil {
		return Result{}, err
	}
	r := Result{
		AgentTypes: map[m.AgentKey]string{}, AgentNames: map[m.AgentKey]string{},
		ProjectNames: map[Scope]string{}, GroupNames: map[GroupKey]string{},
		Members: []m.AgentKey{},
	}
	err = pgx.BeginTxFunc(ctx, db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if q.TaskID != "" {
			return r.loadFacts(ctx, tx, detailSQL, q.WorkspaceID, q.ProjectID, q.TaskID)
		}
		// A week of history exceeds the 4 MB default, which spills the sort to disk.
		if _, err := tx.Exec(ctx, "SET LOCAL work_mem = '64MB'"); err != nil {
			return err
		}
		selected, err := r.catalog(ctx, tx, grants, q)
		if err != nil {
			return err
		}
		if q.Page != nil {
			return r.loadPage(ctx, tx, selected, q)
		}
		keys := windowKeys
		if q.Active {
			keys += activeKeys
		}
		args := []any{selected.workspaces, selected.ids, q.Range.Start, q.Range.End, q.SourceProjectID, q.GroupID}
		facts := factsSQL
		if q.Active && q.TaskTimeout >= time.Microsecond {
			facts = factColumns + liveDeadline + factRows
			args = append(args, q.TaskTimeout.Microseconds())
		}
		return r.loadFacts(ctx, tx, windowSQL+keys+") k)"+facts+windowFilter, args...)
	})
	if err != nil {
		return Result{}, err
	}
	return r, nil
}
