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
	"github.com/whippet/corgi/internal/platform/audit"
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
	return s.write(ctx, func(tx pgx.Tx) error {
		if err := insertProject(ctx, tx, p); err != nil {
			return err
		}
		return recordProject(ctx, tx, p, "")
	})
}

func recordProject(ctx context.Context, tx pgx.Tx, p Project, reason string) error {
	details := map[string]any{"name": p.Name, "slug": p.Slug, "enabled": p.Enabled, "rateLimitRps": p.RateLimitRPS, "maxConcurrency": p.MaxConcurrency}
	if reason != "" {
		details["reason"] = reason
	}
	return audit.Record(ctx, tx, audit.Change{WorkspaceID: p.WorkspaceID, ProjectID: p.ProjectID, Subject: p.ProjectID, Details: details})
}

const projectColumns = "workspace_id,project_id,coalesce(parent_project_id,''),coalesce(external_project_id,''),slug,name,rate_limit_rps,max_concurrency,enabled,version,archived_at,created_at"

func scanProject(row pgx.Row) (Project, error) {
	var p Project
	err := row.Scan(&p.WorkspaceID, &p.ProjectID, &p.ParentProjectID, &p.ExternalProjectID, &p.Slug, &p.Name, &p.RateLimitRPS, &p.MaxConcurrency, &p.Enabled, &p.Version, &p.ArchivedAt, &p.CreatedAt)
	return p, err
}

// ListProjects returns every project of a workspace except subprojects.
func (s Store) ListProjects(ctx context.Context, workspaceID string) ([]Project, error) {
	if strings.TrimSpace(workspaceID) == "" {
		return nil, ErrInvalid
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+projectColumns+` FROM catalog_projects
 WHERE workspace_id=$1 AND parent_project_id IS NULL ORDER BY created_at ASC,project_id ASC`, workspaceID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Project, error) { return scanProject(row) })
}

func applyProjectUpdate(ctx context.Context, tx pgx.Tx, cur *Project, u ProjectUpdate) error {
	if u.Name != nil {
		if strings.TrimSpace(*u.Name) == "" {
			return ErrInvalid
		}
		cur.Name = *u.Name
	}
	if u.Slug != nil {
		if err := changeSlug(ctx, tx, cur, u); err != nil {
			return err
		}
	}
	if err := changeLimit(&cur.RateLimitRPS, u.RateLimitRPS); err != nil {
		return err
	}
	if err := changeLimit(&cur.MaxConcurrency, u.MaxConcurrency); err != nil {
		return err
	}
	replace(&cur.Enabled, u.Enabled)
	return nil
}

// replace keeps dst when the update leaves the field out.
func replace[T any](dst, value *T) {
	if value != nil {
		*dst = *value
	}
}

func changeSlug(ctx context.Context, tx pgx.Tx, cur *Project, u ProjectUpdate) error {
	slug := *u.Slug
	if len(slug) < 3 || len(slug) > 63 || !slugPattern.MatchString(slug) {
		return ErrInvalid
	}
	if slug == cur.Slug {
		return nil
	}
	var dup bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM catalog_projects WHERE workspace_id=$1 AND (project_id=$2 OR slug=$2) AND project_id<>$3)`,
		u.WorkspaceID, slug, u.ProjectID).Scan(&dup); err != nil {
		return err
	}
	if dup {
		return ErrConflict
	}
	cur.Slug = slug
	return nil
}

func changeLimit(dst **int, value *int) error {
	if value == nil {
		return nil
	}
	v, err := normalizeLimit(value)
	if err == nil {
		*dst = v
	}
	return err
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
		if err != nil {
			return err
		}
		return recordProject(ctx, tx, updated, "")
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
		if err != nil {
			return err
		}
		return recordProject(ctx, tx, out, reason)
	})
	return out, err
}

func (s Store) Project(ctx context.Context, w, ref string) (Project, error) {
	return scanProject(s.Pool.QueryRow(ctx, "SELECT "+projectColumns+" FROM catalog_projects WHERE workspace_id=$1 AND (project_id=$2 OR slug=$2)", w, ref))
}

func lockProject(ctx context.Context, tx pgx.Tx, q Scope) (Project, error) {
	return scanProject(tx.QueryRow(ctx, "SELECT "+projectColumns+" FROM catalog_projects WHERE workspace_id=$1 AND project_id=$2 AND archived_at IS NULL FOR UPDATE", q.WorkspaceID, q.ProjectID))
}

func (s Store) SetProjectEnabled(ctx context.Context, q Scope, enabled bool) error {
	tag, err := s.Pool.Exec(ctx, "UPDATE catalog_projects SET enabled=$3,version=version+1 WHERE workspace_id=$1 AND project_id=$2 AND archived_at IS NULL", q.WorkspaceID, q.ProjectID, enabled)
	return changed(tag.RowsAffected(), err)
}

// archive refuses while the project still has active children.
func archive(ctx context.Context, tx pgx.Tx, q Scope) error {
	tag, err := tx.Exec(ctx, `UPDATE catalog_projects SET enabled=false,archived_at=now(),version=version+1
 WHERE workspace_id=$1 AND project_id=$2 AND archived_at IS NULL AND NOT EXISTS
 (SELECT FROM catalog_projects WHERE workspace_id=$1 AND parent_project_id=$2 AND archived_at IS NULL)`, q.WorkspaceID, q.ProjectID)
	return changed(tag.RowsAffected(), err)
}
