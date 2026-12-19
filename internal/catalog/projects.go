// Package catalog owns project-scoped definitions and read-only consumer discovery.
package catalog

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/whippet/corgi/internal/platform/database"
)

type Store struct{ Pool *pgxpool.Pool }

type Scope struct{ WorkspaceID, ProjectID string }

type Project struct {
	Scope
	ParentWorkspaceID, ParentProjectID, ExternalProjectID, Slug, Name string
	Enabled                                                           bool
	Version                                                           int64
	ArchivedAt                                                        *time.Time
}

var ErrInvalid = errors.New("invalid catalog definition or state")
var slugPattern = regexp.MustCompile("^[a-z0-9]+(-[a-z0-9]+)*$")
var externalPattern = regexp.MustCompile("^[A-Za-z0-9_.-]{1,128}$")

func (p Project) PolicyScope() Scope {
	if p.ParentProjectID != "" {
		w := p.ParentWorkspaceID
		if w == "" {
			w = p.WorkspaceID
		}
		return Scope{w, p.ParentProjectID}
	}
	return p.Scope
}

func (p Project) Subproject(id, external, slug, name string) (Project, error) {
	if p.ParentProjectID != "" || p.ExternalProjectID != "" || p.ArchivedAt != nil || id == p.ProjectID || !externalPattern.MatchString(external) {
		return Project{}, ErrInvalid
	}
	child := Project{Scope: Scope{p.WorkspaceID, id}, ParentWorkspaceID: p.WorkspaceID, ParentProjectID: p.ProjectID, ExternalProjectID: external, Slug: slug, Name: name}
	return child, child.validate()
}

func (p Project) validate() error {
	if strings.TrimSpace(p.Name) == "" || strings.TrimSpace(p.ProjectID) == "" || p.ProjectID == "." || p.ProjectID == ".." || len(p.Slug) < 3 || len(p.Slug) > 63 || !slugPattern.MatchString(p.Slug) {
		return ErrInvalid
	}
	return nil
}

func (s Store) write(ctx context.Context, f func(pgx.Tx) error) error {
	return database.WithTx(ctx, s.Pool, pgx.TxOptions{}, f)
}

func changed(n int64, err error) error {
	if err == nil && n == 0 {
		return pgx.ErrNoRows
	}
	return err
}

func insertProject(ctx context.Context, tx pgx.Tx, p Project) error {
	if err := p.validate(); err != nil {
		return err
	}
	// Serialize namespace checks within this workspace only.
	var id string
	if err := tx.QueryRow(ctx, "SELECT workspace_id FROM identity_workspaces WHERE workspace_id=$1 FOR UPDATE", p.WorkspaceID).Scan(&id); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO catalog_projects(workspace_id,project_id,parent_project_id,external_project_id,slug,name,enabled)
 SELECT $1,$2,nullif($3,''),nullif($4,''),$5,$6,$7 WHERE NOT EXISTS
 (SELECT FROM catalog_projects WHERE workspace_id=$1 AND (slug=$2 OR project_id=$5))`, p.WorkspaceID, p.ProjectID, p.ParentProjectID, p.ExternalProjectID, p.Slug, p.Name, p.Enabled)
	return changed(tag.RowsAffected(), err)
}

func (s Store) CreateProject(ctx context.Context, p Project) error {
	if p.ParentProjectID != "" || p.ExternalProjectID != "" || p.ArchivedAt != nil {
		return ErrInvalid
	}
	return s.write(ctx, func(tx pgx.Tx) error { return insertProject(ctx, tx, p) })
}

const projectColumns = "workspace_id,project_id,coalesce(parent_project_id,''),coalesce(external_project_id,''),slug,name,enabled,version,archived_at"

func scanProject(row pgx.Row) (Project, error) {
	var p Project
	err := row.Scan(&p.WorkspaceID, &p.ProjectID, &p.ParentProjectID, &p.ExternalProjectID, &p.Slug, &p.Name, &p.Enabled, &p.Version, &p.ArchivedAt)
	return p, err
}

// Walk completed transfers back to the original child. Never copy policy rows.
const lineageSQL = `WITH RECURSIVE lineage AS (
 SELECT workspace_id,project_id,parent_project_id,external_project_id FROM catalog_projects WHERE workspace_id=$1 AND project_id=$2
 UNION
 SELECT p.workspace_id,p.project_id,p.parent_project_id,p.external_project_id FROM lineage l
 JOIN catalog_project_transfers t ON t.transfer_id=l.project_id AND t.destination_workspace_id=l.workspace_id AND t.status='completed'
 JOIN catalog_projects p ON p.workspace_id=t.workspace_id AND p.project_id=t.project_id WHERE l.external_project_id IS NOT NULL
)
`

func (s Store) Project(ctx context.Context, w, ref string) (Project, error) {
	p, err := scanProject(s.Pool.QueryRow(ctx, "SELECT "+projectColumns+" FROM catalog_projects WHERE workspace_id=$1 AND (project_id=$2 OR slug=$2)", w, ref))
	if err == nil && p.ExternalProjectID != "" && p.ParentProjectID == "" {
		err = s.Pool.QueryRow(ctx, lineageSQL+"SELECT workspace_id,parent_project_id FROM lineage WHERE parent_project_id IS NOT NULL", w, p.ProjectID).Scan(&p.ParentWorkspaceID, &p.ParentProjectID)
	}
	return p, err
}

func lockProject(ctx context.Context, tx pgx.Tx, q Scope) (Project, error) {
	return scanProject(tx.QueryRow(ctx, "SELECT "+projectColumns+" FROM catalog_projects WHERE workspace_id=$1 AND project_id=$2 AND archived_at IS NULL FOR UPDATE", q.WorkspaceID, q.ProjectID))
}

func (s Store) CreateSubproject(ctx context.Context, parent Scope, id, external, slug, name string) error {
	return s.write(ctx, func(tx pgx.Tx) error {
		p, err := lockProject(ctx, tx, parent)
		if err != nil {
			return err
		}
		child, err := p.Subproject(id, external, slug, name)
		if err != nil {
			return err
		}
		return insertProject(ctx, tx, child)
	})
}

func (s Store) SetProjectEnabled(ctx context.Context, q Scope, enabled bool) error {
	tag, err := s.Pool.Exec(ctx, "UPDATE catalog_projects SET enabled=$3,version=version+1 WHERE workspace_id=$1 AND project_id=$2 AND archived_at IS NULL", q.WorkspaceID, q.ProjectID, enabled)
	return changed(tag.RowsAffected(), err)
}

func archive(ctx context.Context, tx pgx.Tx, q Scope) error {
	tag, err := tx.Exec(ctx, `UPDATE catalog_projects SET enabled=false,archived_at=now(),version=version+1
 WHERE workspace_id=$1 AND project_id=$2 AND archived_at IS NULL AND NOT EXISTS
 (WITH RECURSIVE children AS (
 SELECT workspace_id,project_id,archived_at FROM catalog_projects WHERE workspace_id=$1 AND parent_project_id=$2
 UNION
 SELECT p.workspace_id,p.project_id,p.archived_at FROM children c
 JOIN catalog_project_transfers t ON t.workspace_id=c.workspace_id AND t.project_id=c.project_id AND t.status='completed'
 JOIN catalog_projects p ON p.workspace_id=t.destination_workspace_id AND p.project_id=t.transfer_id
 ) SELECT FROM children WHERE archived_at IS NULL)`, q.WorkspaceID, q.ProjectID)
	return changed(tag.RowsAffected(), err)
}

func (s Store) Archive(ctx context.Context, q Scope) error {
	return s.write(ctx, func(tx pgx.Tx) error {
		if _, err := lockProject(ctx, tx, q); err != nil {
			return err
		}
		return archive(ctx, tx, q)
	})
}

// Transfer requires prior authorization in both workspaces. V1 has no destination
// project FK, so the transfer ID doubles as the new project ID. History and
// credentials stay at the source. A transferred child retains its policy origin.
func (s Store) Transfer(ctx context.Context, src, dst Scope, actor string) error {
	if src.WorkspaceID == dst.WorkspaceID || strings.TrimSpace(actor) == "" {
		return ErrInvalid
	}
	return s.write(ctx, func(tx pgx.Tx) error {
		p, err := lockProject(ctx, tx, src)
		if err != nil {
			return err
		}
		if err = archive(ctx, tx, src); err != nil {
			return err
		}
		p.Scope = dst
		p.Enabled = false
		p.ParentProjectID = ""
		if err = insertProject(ctx, tx, p); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO catalog_project_transfers(transfer_id,workspace_id,project_id,destination_workspace_id,requested_by,status) VALUES($1,$2,$3,$4,$5,'completed')`, dst.ProjectID, src.WorkspaceID, src.ProjectID, dst.WorkspaceID, actor)
		return err
	})
}
