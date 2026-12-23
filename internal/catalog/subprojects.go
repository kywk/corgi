package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/whippet/corgi/internal/platform/database"
)

var ErrDenied = errors.New("catalog: access denied")

type SubprojectCaller struct {
	WorkspaceID string
	ClientID    string
	ProjectID   string
	KeyID       string
	Aliases     map[string]bool
	CanCreate   bool
}

type SubprojectFilter struct {
	ExternalProjectID string
	Status            string
	Cursor            string
	Limit             int
}

type SubprojectAgentStatus struct {
	Alias     string `json:"alias"`
	Enabled   bool   `json:"enabled"`
	Available bool   `json:"available"`
}

type Subproject struct {
	Project
	Rename  bool
	Archive bool
	Agents  []SubprojectAgentStatus
}

func (s Subproject) Status() string {
	state, _, _ := s.availability()
	return state
}

func (s Subproject) availability() (state string, configured, available int) {
	for _, a := range s.Agents {
		if a.Enabled {
			configured++
			if a.Available {
				available++
			}
		}
	}
	state = "AVAILABLE"
	switch {
	case s.ArchivedAt != nil:
		state = "ARCHIVED"
	case !s.Enabled:
		state = "SUSPENDED"
	case configured == 0:
		state = "PENDING_CONFIGURATION"
	case available == 0:
		state = "UNAVAILABLE"
	case available < configured:
		state = "PARTIALLY_AVAILABLE"
	}
	return state, configured, available
}

func (p Project) Subproject(id, external, slug, name string) (Project, error) {
	if p.ParentProjectID != "" || p.ExternalProjectID != "" || p.ArchivedAt != nil || id == p.ProjectID || !externalPattern.MatchString(external) {
		return Project{}, ErrInvalid
	}
	child := Project{Scope: Scope{p.WorkspaceID, id}, ParentWorkspaceID: p.WorkspaceID, ParentProjectID: p.ProjectID, ExternalProjectID: external, Slug: slug, Name: name}
	return child, child.validate()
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

type SubprojectStore struct{ Pool *pgxpool.Pool }

func (s Store) Subprojects() SubprojectStore { return SubprojectStore{Pool: s.Pool} }

const childFields = `child.workspace_id,child.project_id,coalesce(child.parent_project_id,''),coalesce(child.external_project_id,''),child.slug,child.name,child.enabled,child.version,child.archived_at,` + ChildAgentsSQL
const visibleChild = ` FROM catalog_projects child JOIN identity_effective_grants g USING(workspace_id,project_id)
 WHERE child.workspace_id=$1 AND child.parent_project_id=$2 AND g.client_id=$3`

func scanVisibleChild(row pgx.Row, c SubprojectCaller) (Subproject, error) {
	var rename, archive bool
	x, err := scanSubproject(row, c, &rename, &archive)
	x.Rename = x.Rename && rename
	x.Archive = x.Archive && archive
	return x, err
}
func scanSubproject(row pgx.Row, c SubprojectCaller, extra ...any) (Subproject, error) {
	var x Subproject
	fields := []any{&x.WorkspaceID, &x.ProjectID, &x.ParentProjectID, &x.ExternalProjectID, &x.Slug, &x.Name, &x.Enabled, &x.Version, &x.ArchivedAt, &x.Agents}
	err := row.Scan(append(fields, extra...)...)
	if c.Aliases != nil {
		visible := x.Agents[:0]
		for _, a := range x.Agents {
			if c.Aliases[a.Alias] {
				visible = append(visible, a)
			}
		}
		x.Agents = visible
	}
	x.Rename = x.ArchivedAt == nil
	x.Archive = x.Rename
	return x, err
}

func (s SubprojectStore) Get(ctx context.Context, c SubprojectCaller, id string) (Subproject, error) {
	return scanVisibleChild(s.Pool.QueryRow(ctx, "SELECT "+childFields+",g.can_rename,g.can_archive"+visibleChild+" AND child.project_id=$4", c.WorkspaceID, c.ProjectID, c.ClientID, id), c)
}

func (s SubprojectStore) List(ctx context.Context, c SubprojectCaller, f SubprojectFilter) ([]Subproject, string, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	rows, err := s.Pool.Query(ctx, "SELECT "+childFields+",g.can_rename,g.can_archive"+visibleChild+` AND child.project_id>$4 AND ($5='' OR child.external_project_id=$5)
 ORDER BY child.project_id LIMIT CASE WHEN $6='' THEN $7::int END`, c.WorkspaceID, c.ProjectID, c.ClientID, f.Cursor, f.ExternalProjectID, f.Status, f.Limit+1)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var list []Subproject
	for rows.Next() {
		x, err := scanVisibleChild(rows, c)
		if err != nil {
			return nil, "", err
		}
		if f.Status != "" && x.Status() != f.Status {
			continue
		}
		list = append(list, x)
		if len(list) > f.Limit {
			break
		}
	}
	err = rows.Err()
	if len(list) > f.Limit {
		return list[:f.Limit], list[f.Limit-1].ProjectID, err
	}
	return list, "", err
}

func deterministicSubprojectIDs(c SubprojectCaller, key string) (id, slug string) {
	data, _ := json.Marshal([]string{c.WorkspaceID, c.ProjectID, c.ClientID, key})
	sum := sha256.Sum256(data)
	slug = fmt.Sprintf("sub-%x", sum[:16])
	id = fmt.Sprintf("prj_%x-%x-4%03x-8%03x-%x", sum[:4], sum[4:6], uint16(sum[6]&15)<<8|uint16(sum[7]), uint16(sum[8]&15)<<8|uint16(sum[9]), sum[10:16])
	return id, slug
}

func grantSubprojectAccess(ctx context.Context, tx pgx.Tx, c SubprojectCaller, id string) error {
	tag, err := tx.Exec(ctx, `WITH granted AS (
 INSERT INTO identity_project_grants(workspace_id,client_id,project_id,derived,independent)
 SELECT workspace_id,client_id,$4,true,false FROM identity_project_grants
 WHERE workspace_id=$1 AND client_id=$2 AND project_id=$3 FOR SHARE
 RETURNING workspace_id,client_id,project_id
)
 INSERT INTO identity_api_key_projects(workspace_id,client_id,key_id,project_id)
 SELECT g.workspace_id,g.client_id,k.key_id,g.project_id FROM granted g
 JOIN identity_api_key_projects k USING(workspace_id,client_id)
 WHERE k.project_id=$3 AND k.key_id=$5 FOR SHARE OF k`, c.WorkspaceID, c.ClientID, c.ProjectID, id, c.KeyID)
	if err == nil && tag.RowsAffected() != 1 {
		return ErrDenied
	}
	return err
}

func (s SubprojectStore) Create(ctx context.Context, c SubprojectCaller, key, external, name string) (Subproject, bool, error) {
	var result Subproject
	if !c.CanCreate || key == "" {
		return result, false, ErrDenied
	}
	id, slug := deterministicSubprojectIDs(c, key)
	parent := Project{Scope: Scope{WorkspaceID: c.WorkspaceID, ProjectID: c.ProjectID}}
	if _, err := parent.Subproject(id, external, slug, name); err != nil {
		return result, false, err
	}
	created := false
	err := database.WithTx(ctx, s.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := lockChildCreation(ctx, tx, c); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO catalog_projects(workspace_id,project_id,parent_project_id,external_project_id,slug,name,creator_client_id)
 SELECT workspace_id,$3,project_id,$4,$5,$6,$7 FROM catalog_projects WHERE workspace_id=$1 AND project_id=$2 AND enabled AND archived_at IS NULL AND parent_project_id IS NULL AND subproject_limit>(SELECT count(*) FROM catalog_projects WHERE workspace_id=$1 AND parent_project_id=$2 AND archived_at IS NULL) ON CONFLICT DO NOTHING`, c.WorkspaceID, c.ProjectID, id, external, slug, name, c.ClientID)
		if err != nil {
			return err
		}
		created = tag.RowsAffected() == 1
		if created {
			if err := grantSubprojectAccess(ctx, tx, c, id); err != nil {
				return err
			}
		}
		result, err = scanVisibleChild(tx.QueryRow(ctx, "SELECT "+childFields+",g.can_rename,g.can_archive"+visibleChild+" AND child.project_id=$4", c.WorkspaceID, c.ProjectID, c.ClientID, id), c)
		if err == pgx.ErrNoRows || err == nil && (result.Name != name || result.ExternalProjectID != external) {
			return ErrConflict
		}
		if err != nil || !created {
			return err
		}
		return recordChild(ctx, tx, result, "")
	})
	return result, created, err
}

func (s SubprojectStore) Rename(ctx context.Context, c SubprojectCaller, id string, v int64, name string) (Subproject, error) {
	if strings.TrimSpace(name) == "" {
		return Subproject{}, ErrInvalid
	}
	return s.update(ctx, c, id, ChildChange{Revision: v, Name: name})
}

func (s SubprojectStore) Archive(ctx context.Context, c SubprojectCaller, id string, v int64, reason string) (Subproject, error) {
	return s.update(ctx, c, id, ChildChange{Revision: v, Reason: reason, Archive: true})
}

func (s SubprojectStore) update(ctx context.Context, c SubprojectCaller, id string, u ChildChange) (Subproject, error) {
	var x Subproject
	err := database.WithTx(ctx, s.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var err error
		x, err = scanVisibleChild(tx.QueryRow(ctx, `UPDATE catalog_projects child SET version=version+1,name=CASE WHEN $6 THEN name ELSE $7 END,
 enabled=enabled AND NOT $6, archived_at=CASE WHEN $6 THEN now() END
 FROM identity_effective_grants g
 WHERE child.workspace_id=$1 AND child.parent_project_id=$2 AND child.project_id=$4 AND child.version=$5 AND child.archived_at IS NULL
 AND g.workspace_id=$1 AND g.client_id=$3 AND g.project_id=$4 AND CASE WHEN $6 THEN g.can_archive ELSE g.can_rename END
 RETURNING `+childFields+",g.can_rename,g.can_archive", c.WorkspaceID, c.ProjectID, c.ClientID, id, u.Revision, u.Archive, u.Name), c)
		if err == pgx.ErrNoRows {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		return recordChild(ctx, tx, x, u.Reason)
	})
	return x, err
}
