package identity

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// AdminWorkspace represents an enabled workspace membership for an admin user.
type AdminWorkspace struct {
	ID        string
	Name      string
	Role      string
	CreatedAt time.Time
}

// ListAdminWorkspaces returns enabled workspaces accessible to the given admin user.
func (s *Store) ListAdminWorkspaces(ctx context.Context, actor string) ([]AdminWorkspace, error) {
	if s == nil || s.pool == nil || !validID(actor) {
		return nil, ErrInvalid
	}
	rows, err := s.pool.Query(ctx, `SELECT w.workspace_id,w.name,m.role,w.created_at
 FROM identity_workspace_members m JOIN identity_admin_users u USING(user_id)
 JOIN identity_workspaces w USING(workspace_id)
 WHERE m.user_id=$1 AND u.enabled AND w.enabled ORDER BY w.workspace_id`, actor)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[AdminWorkspace])
}

// ListAdminScopes returns workspace/project scopes where actor holds workspace admin or superadmin.
func (s *Store) ListAdminScopes(ctx context.Context, actor string) ([]Scope, error) {
	if s == nil || s.pool == nil || !validID(actor) {
		return nil, ErrInvalid
	}
	rows, err := s.pool.Query(ctx, `SELECT p.workspace_id,p.project_id
 FROM identity_workspace_members m JOIN identity_admin_users u USING(user_id)
 JOIN identity_workspaces w USING(workspace_id) JOIN catalog_projects p USING(workspace_id)
 WHERE m.user_id=$1 AND m.role IN ('workspace admin','superadmin') AND u.enabled AND w.enabled ORDER BY 1,2`, actor)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Scope])
}

// LookupAPIKeyClient resolves the owning client ID for an API key within a workspace.
func (s *Store) LookupAPIKeyClient(ctx context.Context, workspaceID, keyID string) (string, error) {
	if s == nil || s.pool == nil || !validID(workspaceID) || !validID(keyID) {
		return "", ErrInvalid
	}
	var clientID string
	err := s.pool.QueryRow(ctx, `SELECT client_id FROM identity_api_keys WHERE workspace_id=$1 AND key_id=$2`, workspaceID, keyID).Scan(&clientID)
	return clientID, err
}
