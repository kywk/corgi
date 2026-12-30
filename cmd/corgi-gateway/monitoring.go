package main

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	cp "github.com/whippet/corgi/internal/controlplane"
	"github.com/whippet/corgi/internal/governance"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/monitoring/history"
	"github.com/whippet/corgi/internal/monitoring/reader"
	"github.com/whippet/corgi/internal/monitoring/report"
	"github.com/whippet/corgi/internal/platform/audit"
)

var monitoringOperations = []string{
	"getMonitoringLive", "getMonitoringSummary", "getMonitoringSeries",
	"listMonitoringTasks", "getMonitoringTask", "listMonitoringInsights", "exportMonitoring",
}

func (g gateway) monitoringScopes(ctx context.Context, c cp.Command) ([]reader.Scope, error) {
	roles, err := g.ids.Assignments(ctx, c.Actor)
	if err != nil {
		return nil, err
	}
	return monitoringGrants(roles, c.Query.Get("workspaceId"), c.Query.Get("projectId"))
}

// Even superadmin is a workspace assignment. Keep sibling grants for the
// reader's whole-agent capacity check, but never infer grants from a parent.
func monitoringGrants(roles []identity.Assignment, workspace, project string) ([]reader.Scope, error) {
	if project != "" && workspace == "" {
		return nil, identity.ErrInvalid
	}
	full := map[string]bool{}
	for _, r := range roles {
		if grantsWorkspace(r) {
			full[r.WorkspaceID] = true
		}
	}
	var scopes []reader.Scope
	matched := false
	for _, r := range roles {
		if r.WorkspaceID == "" || workspace != "" && workspace != r.WorkspaceID || !grantsScope(r, full[r.WorkspaceID]) {
			continue
		}
		scopes = append(scopes, reader.Scope{WorkspaceID: r.WorkspaceID, ProjectID: r.ProjectID})
		matched = matched || project == "" || r.ProjectID == "" || r.ProjectID == project
	}
	if !matched {
		return nil, identity.ErrDenied
	}
	return scopes, nil
}

func grantsWorkspace(r identity.Assignment) bool {
	return r.ProjectID == "" && (r.Role == identity.RoleSuperadmin || r.Role == identity.RoleWorkspaceAdmin || r.Role == identity.RoleAudit)
}

// grantsScope skips project assignments already covered by a full workspace.
func grantsScope(r identity.Assignment, full bool) bool {
	if full {
		return r.ProjectID == ""
	}
	return r.ProjectID != "" && r.Role == identity.RoleProjectAdmin
}

// Scopes have already been intersected with the requested workspace.
func monitoringWorkspace(scopes []reader.Scope) string {
	var workspace string
	for _, s := range scopes {
		if workspace != "" && workspace != s.WorkspaceID {
			return ""
		}
		workspace = s.WorkspaceID
	}
	return workspace
}

func (g gateway) monitoring(ctx context.Context, c cp.Command) (any, error) {
	var in struct{ Report string }
	if c.Operation == "exportMonitoring" && json.Unmarshal(c.Body, &in) != nil {
		return nil, identity.ErrInvalid
	}
	q, err := report.Parse(c.Operation, c.Query, c.Path["taskId"], in.Report, time.Now())
	if err != nil {
		return nil, monitoringError(err)
	}
	// Recheck at execution so the query and export use current grants.
	scopes, err := g.monitoringScopes(ctx, c)
	if err != nil {
		return nil, err
	}
	zone := g.cfg.WorkspaceTimezone(monitoringWorkspace(scopes))
	q, err = q.WithTimezone(zone)
	if err != nil {
		return nil, monitoringError(err)
	}
	if c.Operation == "getMonitoringSeries" && zone == "Asia/Taipei" {
		body, used, err := history.Series(ctx, g.pool, scopes, c.Query, q.Window, q.Previous)
		if err != nil {
			return nil, err
		}
		if used {
			return body, nil
		}
	}
	return g.monitoringReport(ctx, c, in.Report, scopes, q)
}

// monitoringReport builds the answer from facts and audits exports.
func (g gateway) monitoringReport(ctx context.Context, c cp.Command, name string, scopes []reader.Scope, q report.Query) (any, error) {
	data, err := g.readMonitoring(ctx, c.Operation, c.Path["taskId"], scopes, q)
	if err != nil {
		return nil, err
	}
	q.AgentTypes, q.Members = data.AgentTypes, data.Members
	snapshots, incomplete, err := g.monitoringCapacity(ctx, c.Operation, name, q, &data)
	if err != nil {
		return nil, err
	}
	body, err := q.Build(data.Facts, snapshots)
	if err != nil {
		return nil, monitoringError(err)
	}
	if rows, ok := body["rows"].([]report.Row); ok {
		monitoringNames(&data, rows, c.Query.Get("groupBy"), c.Query.Get("sort"))
	}
	if incomplete {
		markIncomplete(body, c.Operation == "getMonitoringLive")
	}
	if c.Operation != "exportMonitoring" {
		return body, nil
	}
	if err := nameExport(body, name, &data); err != nil {
		return nil, err
	}
	if err := g.auditMonitoring(ctx, c, scopes, q, name); err != nil {
		return nil, err
	}
	return body, nil
}

// readMonitoring hides projects outside the current grants as not found.
func (g gateway) readMonitoring(ctx context.Context, op, taskID string, scopes []reader.Scope, q report.Query) (reader.Result, error) {
	query := reader.Query{
		WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, SourceProjectID: q.SourceProjectID, GroupID: q.GroupID,
		Range: q.Range, TaskID: taskID, Active: op == "getMonitoringLive" || op == "listMonitoringInsights", Page: q.Page(),
	}
	if op == "getMonitoringLive" && g.engine != nil {
		query.TaskTimeout = g.engine.TaskTimeout
	}
	data, err := reader.Read(ctx, g.pool, scopes, query)
	if err != nil {
		return data, monitoringError(err)
	}
	if q.ProjectID != "" && op != "getMonitoringTask" {
		if _, ok := data.ProjectNames[reader.Scope{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID}]; !ok {
			return data, pgx.ErrNoRows
		}
	}
	return data, nil
}

// markIncomplete keeps an existing reason unless live capacity must win.
func markIncomplete(body map[string]any, override bool) {
	meta, ok := body["meta"].(report.Meta)
	if ok && (meta.MissingReason == "" || override) {
		meta.MissingReason = "incomplete_capacity"
		body["meta"] = meta
	}
}

func nameExport(body map[string]any, name string, data *reader.Result) error {
	if name != "agents" && name != "projects" && name != "series" {
		return nil
	}
	text, err := monitoringCSVNames(data, body["csv"].(string))
	if err != nil {
		return err
	}
	body["csv"] = text
	return nil
}

func monitoringError(err error) error {
	switch {
	case errors.Is(err, report.ErrInvalid), errors.Is(err, reader.ErrInvalid):
		return identity.ErrInvalid
	case errors.Is(err, reader.ErrForbidden):
		return identity.ErrDenied
	case errors.Is(err, report.ErrNotFound):
		return pgx.ErrNoRows
	}
	return err
}

// Record only the report type and time window, never raw filters or CSV data.
func (g gateway) auditMonitoring(ctx context.Context, c cp.Command, scopes []reader.Scope, q report.Query, name string) error {
	record := governance.Recorder(governance.Actor{Kind: governance.ActorHuman, ID: c.Actor}, c.Operation)
	return pgx.BeginFunc(ctx, g.pool, func(tx pgx.Tx) error {
		for _, s := range scopes {
			if q.ProjectID != "" {
				if s.ProjectID != "" && s.ProjectID != q.ProjectID {
					continue
				}
				s.ProjectID = q.ProjectID
			}
			change := audit.Change{
				WorkspaceID: s.WorkspaceID, ProjectID: s.ProjectID, Subject: name,
				Details: map[string]any{"from": q.Window.Start, "before": q.Window.End},
			}
			if err := record(ctx, tx, change); err != nil {
				return err
			}
		}
		return nil
	})
}
