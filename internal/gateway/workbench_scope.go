package gateway

import "context"

func validWorkbenchScope(scope Scope) bool {
	return validID(scope.ProjectID) && validID(scope.WorkspaceID)
}

// WorkbenchConsumerIdentity is supplied by trusted code after verifying a
// replacement credential and its original user. Scope is fixed by that
// credential; SourceKeyID identifies the legacy key from which it was derived.
type WorkbenchConsumerIdentity struct {
	Scope       Scope
	SourceKeyID string
	UserID      string
}

// workbenchConsumerScope checks the verified credential still exists and fixes
// the actor's scope to its (workspace, project). Ticket 04 replaces this with its scope resolver.
func (op *operation) workbenchConsumerScope(identity WorkbenchConsumerIdentity) (Scope, Project, error) {
	if !validID(identity.SourceKeyID) || !validID(identity.UserID) {
		return Scope{}, Project{}, errUnauthenticated
	}
	if !validWorkbenchScope(identity.Scope) {
		return Scope{}, Project{}, errNotFound
	}
	var found bool
	err := op.row(`SELECT EXISTS (SELECT 1 FROM gateway_keys WHERE id=$1 AND workspace_id=$2 AND project_id=$3
		AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>$4))`,
		identity.SourceKeyID, identity.Scope.WorkspaceID, identity.Scope.ProjectID, op.now).Scan(&found)
	if err != nil {
		return Scope{}, Project{}, err
	}
	if !found {
		return Scope{}, Project{}, errUnauthenticated
	}
	op.actor.Identity = Identity{WorkspaceID: identity.Scope.WorkspaceID, ProjectID: identity.Scope.ProjectID, UserID: identity.UserID}
	p, err := op.workspace(identity.Scope.WorkspaceID, false)
	return identity.Scope, p, err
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
