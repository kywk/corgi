package gateway

import (
	"context"
	"database/sql"
	"errors"
)

// WorkbenchScopeMapping records a confirmed one-to-one migration. The legacy
// Project contains the legacy Workspace. In Scope, the Workspace owns the Project.
type WorkbenchScopeMapping struct {
	LegacyScope Scope  `json:"legacy_scope"`
	Scope       Scope  `json:"scope"`
	Source      string `json:"source"`
	ConfirmedBy string `json:"confirmed_by"`
}

const workbenchMappingFields = `legacy_project_id,legacy_workspace_id,project_id,workspace_id,source,confirmed_by`

func scanWorkbenchMapping(row scanner) (WorkbenchScopeMapping, error) {
	var m WorkbenchScopeMapping
	err := row.Scan(&m.LegacyScope.ProjectID, &m.LegacyScope.WorkspaceID,
		&m.Scope.ProjectID, &m.Scope.WorkspaceID, &m.Source, &m.ConfirmedBy)
	return m, missing(err)
}

func validWorkbenchScope(scope Scope) bool {
	return validID(scope.ProjectID) && validID(scope.WorkspaceID)
}

// WorkbenchScopeForLegacy resolves the confirmed pair for trusted Gateway callers.
func (g *Gateway) WorkbenchScopeForLegacy(ctx context.Context, legacy Scope) (WorkbenchScopeMapping, error) {
	return scanWorkbenchMapping(g.db.QueryRowContext(ctx, `SELECT `+workbenchMappingFields+`
		FROM gateway_workbench_scope_mappings WHERE legacy_project_id=$1 AND legacy_workspace_id=$2`,
		legacy.ProjectID, legacy.WorkspaceID))
}

// LegacyScopeForWorkbench resolves the canonical v1 pair for trusted Gateway callers.
func (g *Gateway) LegacyScopeForWorkbench(ctx context.Context, scope Scope) (WorkbenchScopeMapping, error) {
	return scanWorkbenchMapping(g.db.QueryRowContext(ctx, `SELECT `+workbenchMappingFields+`
		FROM gateway_workbench_scope_mappings WHERE project_id=$1 AND workspace_id=$2`,
		scope.ProjectID, scope.WorkspaceID))
}

// WorkbenchConsumerIdentity is supplied by trusted code after verifying a
// replacement credential and its original user. Scope is fixed by that
// credential; SourceKeyID identifies the legacy key from which it was derived.
type WorkbenchConsumerIdentity struct {
	Scope       Scope
	SourceKeyID string
	UserID      string
}

func (op *operation) workbenchConsumerScope(identity WorkbenchConsumerIdentity) (Scope, Project, error) {
	if !validID(identity.SourceKeyID) || !validID(identity.UserID) {
		return Scope{}, Project{}, errUnauthenticated
	}
	if !validWorkbenchScope(identity.Scope) {
		return Scope{}, Project{}, errNotFound
	}
	var legacy Scope
	err := op.row(`SELECT COALESCE(s.legacy_project_id,''),COALESCE(s.legacy_workspace_id,'')
		FROM gateway_keys k LEFT JOIN gateway_workbench_consumer_key_sources s
			ON s.key_id=k.id AND s.project_id=$2 AND s.workspace_id=$3
		WHERE k.id=$1 AND k.role='project' AND k.revoked_at IS NULL AND (k.expires_at IS NULL OR k.expires_at>$4)`,
		identity.SourceKeyID, identity.Scope.ProjectID, identity.Scope.WorkspaceID, op.now).
		Scan(&legacy.ProjectID, &legacy.WorkspaceID)
	if errors.Is(err, sql.ErrNoRows) {
		return Scope{}, Project{}, errUnauthenticated
	}
	if err != nil {
		return Scope{}, Project{}, err
	}
	if legacy.ProjectID == "" {
		return Scope{}, Project{}, errNotFound
	}
	op.actor.Identity = Identity{Role: RoleProject, ProjectID: legacy.ProjectID,
		WorkspaceIDs: []string{legacy.WorkspaceID}, UserID: identity.UserID}
	p, err := op.workspace(legacy.WorkspaceID, false)
	return legacy, p, err
}

// WorkbenchAgents lists the v1 direct targets visible to a verified replacement
// credential, using its single confirmed Project and the current v1 policy.
func (g *Gateway) WorkbenchAgents(ctx context.Context, identity WorkbenchConsumerIdentity) ([]CompanyAgentSummary, error) {
	tx, now, err := g.transaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, gateway: g}
	legacy, p, err := op.workbenchConsumerScope(identity)
	if err != nil {
		return nil, err
	}
	return op.listCompanyAgents(p, legacy.WorkspaceID)
}

// WorkbenchTask reads the same task as v1 and presents its confirmed Workbench
// scope. The task's ID, result checks, policy version, and attempt stay canonical.
func (g *Gateway) WorkbenchTask(ctx context.Context, identity WorkbenchConsumerIdentity, taskID string) (Task, error) {
	tx, now, err := g.transaction(ctx)
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, gateway: g}
	legacy, p, err := op.workbenchConsumerScope(identity)
	if err != nil {
		return Task{}, err
	}
	t, err := scanTask(op.row(taskSelect+` WHERE t.id=$1 AND t.project_id=$2 AND t.workspace_id=$3 AND t.user_id=$4`,
		taskID, legacy.ProjectID, legacy.WorkspaceID, identity.UserID))
	if err != nil {
		return Task{}, err
	}
	view, err := op.consumerTaskView(t, p)
	if err != nil {
		return Task{}, err
	}
	view.ProjectID, view.WorkspaceID = identity.Scope.ProjectID, identity.Scope.WorkspaceID
	return view, nil
}
