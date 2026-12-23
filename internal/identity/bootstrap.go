package identity

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/platform/audit"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/platform/explain"
)

// FirstAdmin describes the superadmin of a new deployment. Issuer is the
// company directory in use, if any.
type FirstAdmin struct {
	User      AdminUser
	Workspace Workspace
	Issuer    string
}

// CreateFirstAdmin works only while nobody can administer the deployment. It
// then also re-enables an account or workspace that already exists.
func (s *Store) CreateFirstAdmin(ctx context.Context, q FirstAdmin) error {
	if !validID(q.User.ID) || !validID(q.User.Login) || !validID(q.Workspace.ID) || !validID(q.Workspace.Name) {
		return ErrInvalid
	}
	return database.WithTx(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := lockSuperadmins(ctx, tx); err != nil {
			return err
		}
		var usable bool
		if err := tx.QueryRow(ctx, usableSuperadmin).Scan(&usable); err != nil {
			return err
		}
		if usable {
			return explain.New(ErrProtected, "已有可登入的 superadmin，請由對方在管理台新增管理者。")
		}
		if _, err := tx.Exec(ctx, `INSERT INTO identity_workspaces(workspace_id,name,enabled) VALUES($1,$2,true)
 ON CONFLICT(workspace_id) DO UPDATE SET enabled=true`, q.Workspace.ID, q.Workspace.Name); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO identity_admin_users(user_id,login,enabled) VALUES($1,$2,true)
 ON CONFLICT(user_id) DO UPDATE SET enabled=true`, q.User.ID, q.User.Login); err != nil {
			return userConflict(err)
		}
		if err := setRole(ctx, tx, q.User.ID, Assignment{Scope{q.Workspace.ID, ""}, RoleSuperadmin}); err != nil {
			return err
		}
		link := UserUpdate{ID: q.User.ID, Directory: q.User.Directory}
		if err := link.linkDirectory(ctx, tx, q.Issuer); err != nil {
			return userConflict(err)
		}
		return audit.Record(ctx, tx, audit.Change{WorkspaceID: q.Workspace.ID, Subject: q.User.ID, Details: map[string]any{"role": RoleSuperadmin}})
	})
}
