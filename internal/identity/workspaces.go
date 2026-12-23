package identity

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrWorkspaceInUse blocks archiving while projects are still open.
var ErrWorkspaceInUse = errors.New("archive every project before the workspace")

// AdminWorkspace is a workspace as seen by one of its administrators.
type AdminWorkspace struct {
	ID, Name, Role string
	Enabled        bool
	CreatedAt      time.Time
}

const adminWorkspaces = `SELECT w.workspace_id,w.name,m.role,w.enabled,w.created_at
 FROM identity_workspace_members m JOIN identity_admin_users u USING(user_id)
 JOIN identity_workspaces w USING(workspace_id)
 WHERE m.user_id=$1 AND u.enabled`

// ListAdminWorkspaces returns the actor's workspaces, archived ones included.
func (s *Store) ListAdminWorkspaces(ctx context.Context, actor string) ([]AdminWorkspace, error) {
	if s == nil || s.pool == nil || !validID(actor) {
		return nil, ErrInvalid
	}
	rows, err := s.pool.Query(ctx, adminWorkspaces+" ORDER BY w.workspace_id", actor)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[AdminWorkspace])
}

type querier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func adminWorkspace(ctx context.Context, db querier, actor, id string) (AdminWorkspace, error) {
	rows, err := db.Query(ctx, adminWorkspaces+" AND w.workspace_id=$2", actor, id)
	if err != nil {
		return AdminWorkspace{}, err
	}
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[AdminWorkspace])
}

// AdminWorkspace reads one workspace, archived or not.
func (s *Store) AdminWorkspace(ctx context.Context, actor, id string) (AdminWorkspace, error) {
	return adminWorkspace(ctx, s.pool, actor, id)
}

// RequireWorkspaceRole also accepts archived workspaces, which RequireRole
// rejects, so that they can be viewed and restored.
func (s *Store) RequireWorkspaceRole(ctx context.Context, actor, id string, roles ...string) error {
	w, err := s.AdminWorkspace(ctx, actor, id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !slices.Contains(roles, w.Role) {
		return ErrDenied
	}
	return err
}

// RequireSuperadmin accepts a superadmin of any workspace.
func (s *Store) RequireSuperadmin(ctx context.Context, actor string) error {
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM identity_workspace_members m JOIN identity_admin_users u USING(user_id)
 WHERE m.user_id=$1 AND m.role='superadmin' AND u.enabled)`, actor).Scan(&ok)
	if err == nil && !ok {
		return ErrDenied
	}
	return err
}

// CreateWorkspace adds a workspace whose only member is its creator.
func CreateWorkspace(ctx context.Context, tx pgx.Tx, actor, id, name string) (AdminWorkspace, error) {
	if !validID(id) || !validID(name) {
		return AdminWorkspace{}, ErrInvalid
	}
	if _, err := tx.Exec(ctx, "INSERT INTO identity_workspaces(workspace_id,name) VALUES($1,$2)", id, name); err != nil {
		return AdminWorkspace{}, err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO identity_workspace_members(workspace_id,user_id,role) VALUES($1,$2,'superadmin')", id, actor); err != nil {
		return AdminWorkspace{}, err
	}
	return adminWorkspace(ctx, tx, actor, id)
}

func RenameWorkspace(ctx context.Context, tx pgx.Tx, actor, id, name string) (AdminWorkspace, error) {
	if !validID(name) {
		return AdminWorkspace{}, ErrInvalid
	}
	if _, err := tx.Exec(ctx, "UPDATE identity_workspaces SET name=$2 WHERE workspace_id=$1", id, name); err != nil {
		return AdminWorkspace{}, err
	}
	return adminWorkspace(ctx, tx, actor, id)
}

// SetWorkspaceEnabled archives or restores a workspace. The row lock also
// serializes with project creation, which takes the same lock.
func SetWorkspaceEnabled(ctx context.Context, tx pgx.Tx, actor, id string, on bool) (AdminWorkspace, error) {
	if _, err := tx.Exec(ctx, "SELECT FROM identity_workspaces WHERE workspace_id=$1 FOR UPDATE", id); err != nil {
		return AdminWorkspace{}, err
	}
	var open bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM catalog_projects WHERE workspace_id=$1 AND archived_at IS NULL)", id).Scan(&open); err != nil {
		return AdminWorkspace{}, err
	}
	if open && !on {
		return AdminWorkspace{}, ErrWorkspaceInUse
	}
	if err := lockSuperadmins(ctx, tx); err != nil {
		return AdminWorkspace{}, err
	}
	if _, err := tx.Exec(ctx, "UPDATE identity_workspaces SET enabled=$2 WHERE workspace_id=$1", id, on); err != nil {
		return AdminWorkspace{}, err
	}
	if err := requireSuperadminLeft(ctx, tx); err != nil {
		return AdminWorkspace{}, err
	}
	return adminWorkspace(ctx, tx, actor, id)
}
