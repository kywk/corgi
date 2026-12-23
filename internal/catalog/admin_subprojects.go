package catalog

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/audit"
)

type AdminChild struct {
	Subproject
	Client  string
	Created time.Time
}

type ChildOverview struct {
	Revision               int64
	Limit, Active, Pending int
	Clients                []identity.ParentClient
	Children               []AdminChild
}

func (s Store) AdminSubprojects(ctx context.Context, q Scope, creators []string) (ChildOverview, error) {
	var o ChildOverview
	err := s.Pool.QueryRow(ctx, `SELECT version,subproject_limit FROM catalog_projects WHERE workspace_id=$1 AND project_id=$2 AND parent_project_id IS NULL`, q.WorkspaceID, q.ProjectID).Scan(&o.Revision, &o.Limit)
	if err != nil {
		return o, err
	}
	o.Clients, err = identity.New(s.Pool).ParentClients(ctx, identity.Scope(q), creators)
	if err != nil {
		return o, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+childFields+`,coalesce(child.creator_client_id,'ac_system'),child.created_at
 FROM catalog_projects child WHERE child.workspace_id=$1 AND child.parent_project_id=$2 ORDER BY child.project_id`, q.WorkspaceID, q.ProjectID)
	if err != nil {
		return o, err
	}
	defer rows.Close()
	for rows.Next() {
		var a AdminChild
		a.Subproject, err = scanSubproject(rows, SubprojectCaller{}, &a.Client, &a.Created)
		if err != nil {
			return o, err
		}
		o.Children = append(o.Children, a)
		if a.ArchivedAt == nil {
			o.Active++
		}
		if a.Status() == "PENDING_CONFIGURATION" {
			o.Pending++
		}
	}
	return o, rows.Err()
}

type ChildChange struct {
	Revision     int64
	Name, Reason string
	Archive      bool
}

func (s Store) ChangeChild(ctx context.Context, q Scope, c ChildChange) (Subproject, error) {
	if c.Archive && strings.TrimSpace(c.Reason) == "" || !c.Archive && strings.TrimSpace(c.Name) == "" {
		return Subproject{}, ErrInvalid
	}
	var x Subproject
	err := s.write(ctx, func(tx pgx.Tx) error {
		var err error
		x, err = scanSubproject(tx.QueryRow(ctx, `UPDATE catalog_projects child SET version=version+1,
 name=CASE WHEN $4 THEN name ELSE $5 END,enabled=enabled AND NOT $4,archived_at=CASE WHEN $4 THEN now() END
 WHERE workspace_id=$1 AND project_id=$2 AND parent_project_id IS NOT NULL AND archived_at IS NULL AND version=$3
 RETURNING `+childFields, q.WorkspaceID, q.ProjectID, c.Revision, c.Archive, c.Name), SubprojectCaller{})
		if err == pgx.ErrNoRows {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		return recordChild(ctx, tx, x, c.Reason)
	})
	return x, err
}

func recordChild(ctx context.Context, tx pgx.Tx, x Subproject, reason string) error {
	details := map[string]any{"name": x.Name, "parentProjectId": x.ParentProjectID, "externalProjectId": x.ExternalProjectID, "revision": x.Version}
	if reason != "" {
		details["reason"] = reason
	}
	return audit.Record(ctx, tx, audit.Change{WorkspaceID: x.WorkspaceID, ProjectID: x.ProjectID, Subject: x.ProjectID, Details: details})
}

type ChildPolicy struct {
	Revision         int64
	Limit            *int
	AccessClient     string
	CreateSubproject *bool
	Audit            func(pgx.Tx) error
}

func (s Store) ChangeChildPolicy(ctx context.Context, q Scope, c ChildPolicy) (int64, error) {
	if (c.AccessClient == "") != (c.CreateSubproject == nil) || c.Limit != nil && *c.Limit < 1 || c.Audit == nil {
		return 0, ErrInvalid
	}
	var revision int64
	err := s.write(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE catalog_projects SET version=version+1,subproject_limit=coalesce($4,subproject_limit)
 WHERE workspace_id=$1 AND project_id=$2 AND parent_project_id IS NULL AND archived_at IS NULL AND version=$3 RETURNING version`, q.WorkspaceID, q.ProjectID, c.Revision, c.Limit).Scan(&revision)
		if err == pgx.ErrNoRows {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if c.CreateSubproject != nil {
			g := identity.ProjectGrant{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ClientID: c.AccessClient}
			if err = identity.SetChildCreator(ctx, tx, g, *c.CreateSubproject); err != nil {
				return err
			}
		}
		return c.Audit(tx)
	})
	return revision, err
}

func (s Store) ChildAccess(ctx context.Context, q Scope) ([]identity.ChildGrant, error) {
	p, err := s.Project(ctx, q.WorkspaceID, q.ProjectID)
	if err != nil {
		return nil, err
	}
	if p.ProjectID != q.ProjectID || p.ParentProjectID == "" {
		return nil, ErrInvalid
	}
	return identity.New(s.Pool).ChildGrants(ctx, identity.Scope(q))
}

type GrantChange struct {
	identity.ChildGrant
	Reason string `json:"reason"`
}

func (s Store) ChangeChildAccess(ctx context.Context, q Scope, c GrantChange) (identity.ChildGrant, error) {
	var result identity.ChildGrant
	if c.ID == "" && c.WorkspaceID != q.WorkspaceID {
		return result, ErrInvalid
	}
	c.WorkspaceID, c.ProjectID = q.WorkspaceID, q.ProjectID
	err := s.write(ctx, func(tx pgx.Tx) error {
		p, err := lockProject(ctx, tx, q)
		if err != nil {
			return err
		}
		if p.ParentProjectID == "" {
			return ErrInvalid
		}
		if c.ID == "" && p.Version != c.Revision {
			return ErrConflict
		}
		if c.ID == "" {
			if _, err = tx.Exec(ctx, "UPDATE catalog_projects SET version=version+1 WHERE workspace_id=$1 AND project_id=$2", q.WorkspaceID, q.ProjectID); err != nil {
				return err
			}
		}
		result, err = identity.WriteChildGrant(ctx, tx, c.ChildGrant, c.Reason)
		if err == pgx.ErrNoRows {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		return audit.Record(ctx, tx, audit.Change{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, Subject: result.ClientID,
			Details: map[string]any{"grantId": result.ID, "independent": result.Independent, "denied": result.Denied,
				"rename": result.Rename, "archive": result.Archive, "revision": result.Revision, "reason": c.Reason}})
	})
	return result, err
}

func lockChildCreation(ctx context.Context, tx pgx.Tx, c SubprojectCaller) error {
	if _, err := lockProject(ctx, tx, Scope{c.WorkspaceID, c.ProjectID}); err != nil {
		return err
	}
	g := identity.ProjectGrant{WorkspaceID: c.WorkspaceID, ProjectID: c.ProjectID, ClientID: c.ClientID}
	allowed, err := identity.LockChildCreator(ctx, tx, g, c.CanCreate)
	if err == pgx.ErrNoRows || err == nil && !allowed {
		return ErrDenied
	}
	return err
}
