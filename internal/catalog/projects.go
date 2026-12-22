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
	RateLimitRPS, MaxConcurrency                                      *int
	Enabled                                                           bool
	Version                                                           int64
	ArchivedAt                                                        *time.Time
	CreatedAt                                                         time.Time
}

type ProjectSummary struct {
	WorkspaceID    string     `json:"workspaceId"`
	ID             string     `json:"id"`
	Slug           string     `json:"slug"`
	Name           string     `json:"name"`
	Status         string     `json:"status,omitempty"`
	RateLimitRPS   *int       `json:"rateLimitRps,omitempty"`
	MaxConcurrency *int       `json:"maxConcurrency,omitempty"`
	CreatedAt      *time.Time `json:"createdAt,omitempty"`
	Version        int64      `json:"version,omitempty"`
}

type ProjectUpdate struct {
	Scope
	ExpectedVersion int64
	Name            *string
	Slug            *string
	RateLimitRPS    *int
	MaxConcurrency  *int
	Enabled         *bool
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

func (p Project) Status() string {
	if p.ArchivedAt != nil {
		return "archived"
	}
	if !p.Enabled {
		return "suspended"
	}
	return "active"
}

func (p Project) Summary() ProjectSummary {
	created := p.CreatedAt.UTC()
	return ProjectSummary{
		WorkspaceID: p.WorkspaceID, ID: p.ProjectID, Slug: p.Slug, Name: p.Name,
		Status: p.Status(), RateLimitRPS: p.RateLimitRPS, MaxConcurrency: p.MaxConcurrency,
		CreatedAt: &created, Version: p.Version,
	}
}

func normalizeLimit(v *int) (*int, error) {
	if v == nil || *v == 0 {
		return nil, nil
	}
	if *v < 0 {
		return nil, ErrInvalid
	}
	n := *v
	return &n, nil
}

func (p Project) validate() error {
	if strings.TrimSpace(p.Name) == "" || strings.TrimSpace(p.ProjectID) == "" || p.ProjectID == "." || p.ProjectID == ".." || len(p.Slug) < 3 || len(p.Slug) > 63 || !slugPattern.MatchString(p.Slug) {
		return ErrInvalid
	}
	if p.RateLimitRPS != nil && *p.RateLimitRPS < 0 || p.MaxConcurrency != nil && *p.MaxConcurrency < 0 {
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
	rps, err := normalizeLimit(p.RateLimitRPS)
	if err != nil {
		return err
	}
	conc, err := normalizeLimit(p.MaxConcurrency)
	if err != nil {
		return err
	}
	var id string
	if err := tx.QueryRow(ctx, "SELECT workspace_id FROM identity_workspaces WHERE workspace_id=$1 AND enabled FOR UPDATE", p.WorkspaceID).Scan(&id); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO catalog_projects(workspace_id,project_id,parent_project_id,external_project_id,slug,name,rate_limit_rps,max_concurrency,enabled)
 SELECT $1,$2,nullif($3,''),nullif($4,''),$5,$6,$7,$8,$9 WHERE NOT EXISTS
 (SELECT FROM catalog_projects WHERE workspace_id=$1 AND (slug=$2 OR project_id=$5))`,
		p.WorkspaceID, p.ProjectID, p.ParentProjectID, p.ExternalProjectID, p.Slug, p.Name, rps, conc, p.Enabled)
	return changed(tag.RowsAffected(), err)
}

func (s Store) CreateProject(ctx context.Context, p Project) error {
	if p.ParentProjectID != "" || p.ExternalProjectID != "" || p.ArchivedAt != nil {
		return ErrInvalid
	}
	return s.write(ctx, func(tx pgx.Tx) error { return insertProject(ctx, tx, p) })
}

const projectColumns = "workspace_id,project_id,coalesce(parent_project_id,''),coalesce(external_project_id,''),slug,name,rate_limit_rps,max_concurrency,enabled,version,archived_at,created_at"

func scanProject(row pgx.Row) (Project, error) {
	var p Project
	err := row.Scan(&p.WorkspaceID, &p.ProjectID, &p.ParentProjectID, &p.ExternalProjectID, &p.Slug, &p.Name, &p.RateLimitRPS, &p.MaxConcurrency, &p.Enabled, &p.Version, &p.ArchivedAt, &p.CreatedAt)
	return p, err
}

func (s Store) ListProjects(ctx context.Context, workspaceID string, menuOnly bool) ([]ProjectSummary, error) {
	if strings.TrimSpace(workspaceID) == "" {
		return nil, ErrInvalid
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+projectColumns+` FROM catalog_projects
 WHERE workspace_id=$1 AND parent_project_id IS NULL ORDER BY created_at ASC,project_id ASC`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProjectSummary{}
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		if menuOnly {
			out = append(out, ProjectSummary{WorkspaceID: p.WorkspaceID, ID: p.ProjectID, Slug: p.Slug, Name: p.Name})
		} else {
			out = append(out, p.Summary())
		}
	}
	return out, rows.Err()
}

func applyProjectUpdate(ctx context.Context, tx pgx.Tx, cur *Project, u ProjectUpdate) error {
	if u.Name != nil {
		if strings.TrimSpace(*u.Name) == "" {
			return ErrInvalid
		}
		cur.Name = *u.Name
	}
	if u.Slug != nil {
		if len(*u.Slug) < 3 || len(*u.Slug) > 63 || !slugPattern.MatchString(*u.Slug) {
			return ErrInvalid
		}
		if *u.Slug != cur.Slug {
			var dup bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM catalog_projects WHERE workspace_id=$1 AND (project_id=$2 OR slug=$2) AND project_id<>$3)`,
				u.WorkspaceID, *u.Slug, u.ProjectID).Scan(&dup); err != nil {
				return err
			}
			if dup {
				return ErrConflict
			}
			cur.Slug = *u.Slug
		}
	}
	if u.RateLimitRPS != nil {
		v, err := normalizeLimit(u.RateLimitRPS)
		if err != nil {
			return err
		}
		cur.RateLimitRPS = v
	}
	if u.MaxConcurrency != nil {
		v, err := normalizeLimit(u.MaxConcurrency)
		if err != nil {
			return err
		}
		cur.MaxConcurrency = v
	}
	if u.Enabled != nil {
		cur.Enabled = *u.Enabled
	}
	return nil
}

func (s Store) UpdateProject(ctx context.Context, u ProjectUpdate) (Project, error) {
	if strings.TrimSpace(u.WorkspaceID) == "" || strings.TrimSpace(u.ProjectID) == "" {
		return Project{}, ErrInvalid
	}
	var updated Project
	err := s.write(ctx, func(tx pgx.Tx) error {
		cur, err := scanProject(tx.QueryRow(ctx, "SELECT "+projectColumns+" FROM catalog_projects WHERE workspace_id=$1 AND project_id=$2 FOR UPDATE", u.WorkspaceID, u.ProjectID))
		if err != nil {
			return err
		}
		if cur.ArchivedAt != nil || u.ExpectedVersion > 0 && cur.Version != u.ExpectedVersion {
			return ErrConflict
		}
		if err := applyProjectUpdate(ctx, tx, &cur, u); err != nil {
			return err
		}
		updated, err = scanProject(tx.QueryRow(ctx, `UPDATE catalog_projects
 SET name=$3,slug=$4,rate_limit_rps=$5,max_concurrency=$6,enabled=$7,version=version+1
 WHERE workspace_id=$1 AND project_id=$2 AND archived_at IS NULL RETURNING `+projectColumns,
			u.WorkspaceID, u.ProjectID, cur.Name, cur.Slug, cur.RateLimitRPS, cur.MaxConcurrency, cur.Enabled))
		return err
	})
	return updated, err
}

func (s Store) ArchiveProject(ctx context.Context, q Scope, reason string) (Project, error) {
	if strings.TrimSpace(q.WorkspaceID) == "" || strings.TrimSpace(q.ProjectID) == "" || strings.TrimSpace(reason) == "" {
		return Project{}, ErrInvalid
	}
	var out Project
	err := s.write(ctx, func(tx pgx.Tx) error {
		cur, err := scanProject(tx.QueryRow(ctx, "SELECT "+projectColumns+" FROM catalog_projects WHERE workspace_id=$1 AND project_id=$2 FOR UPDATE", q.WorkspaceID, q.ProjectID))
		if err != nil {
			return err
		}
		if cur.ArchivedAt != nil {
			return ErrConflict
		}
		if err := archive(ctx, tx, q); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrConflict
			}
			return err
		}
		out, err = scanProject(tx.QueryRow(ctx, "SELECT "+projectColumns+" FROM catalog_projects WHERE workspace_id=$1 AND project_id=$2", q.WorkspaceID, q.ProjectID))
		return err
	})
	return out, err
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
