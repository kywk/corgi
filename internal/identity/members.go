package identity

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/platform/audit"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/platform/explain"
)

// Roles that a workspace member can hold. A member without administrative
// rights still needs a row before it can receive a project role.
const (
	RoleSuperadmin     = "superadmin"
	RoleWorkspaceAdmin = "workspace admin"
	RoleAudit          = "audit"
	RoleMember         = "member"
	RoleProjectAdmin   = "project admin"
)

// ErrProtected refuses a change that could lock administrators out.
var ErrProtected = errors.New("protected administrator")

type ProjectRole struct {
	ProjectID string `json:"projectId"`
	Role      string `json:"role"`
}

type Member struct {
	UserID   string        `json:"userId"`
	Login    string        `json:"login"`
	Enabled  bool          `json:"enabled"`
	Role     string        `json:"role"`
	Projects []ProjectRole `json:"projects"`
}

// MemberChange names who acts on whom. Nil Projects keeps the project roles.
type MemberChange struct {
	WorkspaceID string        `json:"-"`
	Actor       string        `json:"-"`
	UserID      string        `json:"-"`
	Role        string        `json:"role"`
	Projects    []ProjectRole `json:"projects"`
}

const memberSelect = `SELECT m.user_id,u.login,u.enabled,m.role,
 coalesce((SELECT jsonb_agg(jsonb_build_object('projectId',r.project_id,'role',r.role) ORDER BY r.project_id)
  FROM identity_project_roles r WHERE r.workspace_id=m.workspace_id AND r.user_id=m.user_id),'[]')
 FROM identity_workspace_members m JOIN identity_admin_users u USING(user_id) WHERE m.workspace_id=$1`

func (s *Store) Members(ctx context.Context, workspace string) ([]Member, error) {
	rows, err := s.pool.Query(ctx, memberSelect+" ORDER BY u.login", workspace)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Member])
}

func readMember(ctx context.Context, tx pgx.Tx, workspace, user string) (Member, error) {
	rows, err := tx.Query(ctx, memberSelect+" AND m.user_id=$2", workspace, user)
	if err != nil {
		return Member{}, err
	}
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Member])
}

// PutMember adds a member or replaces its roles.
func (s *Store) PutMember(ctx context.Context, q MemberChange) (Member, error) {
	var out Member
	err := database.WithTx(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		before, err := q.guard(ctx, tx)
		if err != nil {
			return err
		}
		var known bool
		if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM identity_admin_users WHERE user_id=$1)", q.UserID).Scan(&known); err != nil {
			return err
		}
		if !known {
			return explain.New(pgx.ErrNoRows, explain.AdminAccountNotFound, nil)
		}
		if err = setRole(ctx, tx, q.UserID, Assignment{Scope{q.WorkspaceID, ""}, q.Role}); err != nil {
			return err
		}
		if err = q.saveProjects(ctx, tx); err != nil {
			return err
		}
		if err = requireSuperadminLeft(ctx, tx); err != nil {
			return err
		}
		if out, err = readMember(ctx, tx, q.WorkspaceID, q.UserID); err != nil {
			return err
		}
		return q.record(ctx, tx, map[string]any{"previousRole": before, "role": out.Role, "projects": out.Projects})
	})
	return out, err
}

func (s *Store) DeleteMember(ctx context.Context, q MemberChange) error {
	return database.WithTx(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		before, err := q.guard(ctx, tx)
		if err != nil {
			return err
		}
		if before == "" {
			return pgx.ErrNoRows
		}
		for _, sql := range []string{
			"DELETE FROM identity_project_roles WHERE workspace_id=$1 AND user_id=$2",
			"DELETE FROM identity_workspace_members WHERE workspace_id=$1 AND user_id=$2",
		} {
			if _, err = tx.Exec(ctx, sql, q.WorkspaceID, q.UserID); err != nil {
				return err
			}
		}
		if err = requireSuperadminLeft(ctx, tx); err != nil {
			return err
		}
		return q.record(ctx, tx, map[string]any{"previousRole": before})
	})
}

// guard returns the current role of the target, or an empty string.
func (q MemberChange) guard(ctx context.Context, tx pgx.Tx) (string, error) {
	if q.Actor == q.UserID {
		return "", explain.New(ErrProtected, explain.CannotChangeOwnRole, nil)
	}
	if err := lockSuperadmins(ctx, tx); err != nil {
		return "", err
	}
	roles := map[string]string{}
	rows, err := tx.Query(ctx, "SELECT user_id,role FROM identity_workspace_members WHERE workspace_id=$1 AND user_id IN ($2,$3) FOR UPDATE", q.WorkspaceID, q.Actor, q.UserID)
	if err != nil {
		return "", err
	}
	var user, role string
	if _, err = pgx.ForEachRow(rows, []any{&user, &role}, func() error { roles[user] = role; return nil }); err != nil {
		return "", err
	}
	before := roles[q.UserID]
	if (q.Role == RoleSuperadmin || before == RoleSuperadmin) && roles[q.Actor] != RoleSuperadmin {
		return "", explain.New(ErrDenied, explain.SuperadminOnly, nil)
	}
	return before, nil
}

func (q MemberChange) saveProjects(ctx context.Context, tx pgx.Tx) error {
	if q.Projects == nil {
		return nil
	}
	if _, err := tx.Exec(ctx, "DELETE FROM identity_project_roles WHERE workspace_id=$1 AND user_id=$2", q.WorkspaceID, q.UserID); err != nil {
		return err
	}
	data, err := json.Marshal(q.Projects)
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO identity_project_roles(workspace_id,project_id,user_id,role)
 SELECT p.workspace_id,p.project_id,$2,x->>'role' FROM jsonb_array_elements($3::jsonb) x
 JOIN catalog_projects p ON p.workspace_id=$1 AND p.project_id=x->>'projectId'`, q.WorkspaceID, q.UserID, string(data))
	if err == nil && tag.RowsAffected() != int64(len(q.Projects)) {
		return explain.New(ErrInvalid, explain.ProjectOutsideWorkspace, nil)
	}
	return err
}

func (q MemberChange) record(ctx context.Context, tx pgx.Tx, details map[string]any) error {
	return audit.Record(ctx, tx, audit.Change{WorkspaceID: q.WorkspaceID, Subject: q.UserID, Details: details})
}

// lockSuperadmins serializes changes that could remove the last superadmin.
func lockSuperadmins(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('identity_superadmin'))")
	return err
}

// usableSuperadmin matches a superadmin who can still sign in.
const usableSuperadmin = `SELECT EXISTS(SELECT FROM identity_workspace_members m JOIN identity_admin_users u USING(user_id)
 JOIN identity_workspaces w USING(workspace_id) WHERE m.role='superadmin' AND u.enabled AND w.enabled)`

func requireSuperadminLeft(ctx context.Context, tx pgx.Tx) error {
	var left bool
	err := tx.QueryRow(ctx, usableSuperadmin).Scan(&left)
	if err == nil && !left {
		return explain.New(ErrProtected, explain.LastSuperadmin, nil)
	}
	return err
}
