package identity

import (
	"strings"

	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"github.com/jackc/pgx/v5/pgconn"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store mutation methods are for trusted provisioning and authorized callers.
type Store struct {
	pool *pgxpool.Pool
	// SessionTTL limits an admin login. Zero means 8 hours.
	SessionTTL time.Duration
}

func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

var (
	ErrDenied  = errors.New("identity: access denied")
	ErrInvalid = errors.New("identity: invalid input")
)

func checked(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrDenied
	}
	return err
}

func digest(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// validID accepts names used as identifiers, including those of other systems.
func validID(s string) bool {
	return s != "" && strings.TrimSpace(s) == s && !strings.ContainsRune(s, 0)
}

func secret() string { return rand.Text() + rand.Text() }

type Workspace struct {
	ID, Name string
	Enabled  bool
}

type AccessClient struct {
	WorkspaceID, ClientID, Name string
	Enabled                     bool
}

type Scope struct{ WorkspaceID, ProjectID string }

type ProjectGrant struct{ WorkspaceID, ClientID, ProjectID string }

func (s *Store) PutWorkspace(ctx context.Context, w Workspace) error {
	if !validID(w.ID) || !validID(w.Name) {
		return ErrInvalid
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO identity_workspaces(workspace_id,name,enabled) VALUES($1,$2,$3)
 ON CONFLICT(workspace_id) DO UPDATE SET name=excluded.name, enabled=excluded.enabled`, w.ID, w.Name, w.Enabled)
	return err
}

func (s *Store) PutClient(ctx context.Context, c AccessClient) error {
	if !validID(c.WorkspaceID) || !validID(c.ClientID) || !validID(c.Name) {
		return ErrInvalid
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO identity_access_clients(workspace_id,client_id,name,enabled) VALUES($1,$2,$3,$4)
 ON CONFLICT(workspace_id,client_id) DO UPDATE SET name=excluded.name, enabled=excluded.enabled`, c.WorkspaceID, c.ClientID, c.Name, c.Enabled)
	return err
}

type Assignment struct {
	Scope
	Role string
}

// An empty project denotes a workspace assignment. Callers supply the roles
// accepted for an action from their own policy, never from request input.
func (a Assignment) Allows(target Scope, roles ...string) bool {
	return validID(target.WorkspaceID) && a.WorkspaceID == target.WorkspaceID &&
		(a.ProjectID == "" || a.ProjectID == target.ProjectID) && validID(a.Role) && slices.Contains(roles, a.Role)
}

type Authorizer interface {
	RequireRole(context.Context, string, Scope, ...string) error
	RequireGrant(context.Context, ProjectGrant) error
}

var _ Authorizer = (*Store)(nil)

func (s *Store) SetRole(ctx context.Context, user string, a Assignment) error {
	if !validID(user) || !validID(a.WorkspaceID) || !validID(a.Role) {
		return ErrInvalid
	}
	return setRole(ctx, s.pool, user, a)
}

type executor interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func setRole(ctx context.Context, db executor, user string, a Assignment) error {
	if a.ProjectID == "" {
		_, err := db.Exec(ctx, `INSERT INTO identity_workspace_members(workspace_id,user_id,role) VALUES($1,$2,$3)
 ON CONFLICT(workspace_id,user_id) DO UPDATE SET role=excluded.role`, a.WorkspaceID, user, a.Role)
		return err
	}
	_, err := db.Exec(ctx, `INSERT INTO identity_project_roles(workspace_id,project_id,user_id,role) VALUES($1,$2,$3,$4)
 ON CONFLICT(workspace_id,project_id,user_id) DO UPDATE SET role=excluded.role`, a.WorkspaceID, a.ProjectID, user, a.Role)
	return err
}

func (s *Store) RequireRole(ctx context.Context, user string, target Scope, roles ...string) error {
	var member, project Assignment
	err := s.pool.QueryRow(ctx, `SELECT m.workspace_id,m.role,coalesce(r.project_id,''),coalesce(r.role,'')
 FROM identity_workspace_members m JOIN identity_admin_users u USING(user_id)
 JOIN identity_workspaces w USING(workspace_id)
 LEFT JOIN catalog_projects p ON p.workspace_id=m.workspace_id AND p.project_id=$3
 LEFT JOIN identity_project_roles r ON r.workspace_id=m.workspace_id AND r.user_id=m.user_id AND r.project_id=p.project_id
 WHERE m.user_id=$1 AND m.workspace_id=$2 AND u.enabled AND w.enabled
 AND ($3='' OR p.project_id IS NOT NULL)`, user, target.WorkspaceID, target.ProjectID).Scan(&member.WorkspaceID, &member.Role, &project.ProjectID, &project.Role)
	if err != nil {
		return checked(err)
	}
	project.WorkspaceID = member.WorkspaceID
	if member.Allows(target, roles...) || (target.ProjectID != "" && project.Allows(target, roles...)) {
		return nil
	}
	return ErrDenied
}

const activeGrant = ` FROM identity_effective_grants g
 JOIN identity_access_clients c USING(workspace_id,client_id)
 JOIN identity_workspaces w USING(workspace_id)
 JOIN catalog_projects p USING(workspace_id,project_id)
 WHERE g.workspace_id=$1 AND g.client_id=$2 AND g.project_id=$3
 AND coalesce((g.policy->>'enabled')::boolean,true) AND w.enabled AND c.enabled AND p.enabled AND p.archived_at IS NULL`

func (s *Store) RequireGrant(ctx context.Context, g ProjectGrant) error {
	var ok bool
	return checked(s.pool.QueryRow(ctx, "SELECT true"+activeGrant, g.WorkspaceID, g.ClientID, g.ProjectID).Scan(&ok))
}
