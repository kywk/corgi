package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/whippet/corgi/internal/catalog"
	cp "github.com/whippet/corgi/internal/controlplane"
	"github.com/whippet/corgi/internal/governance"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/scheduler"
)

func (g gateway) listWorkspaces(ctx context.Context, c cp.Command) (any, error) {
	rows, err := g.pool.Query(ctx, `SELECT w.workspace_id,w.name,w.created_at,m.role
 FROM identity_workspace_members m JOIN identity_admin_users u USING(user_id)
 JOIN identity_workspaces w USING(workspace_id)
 WHERE m.user_id=$1 AND u.enabled AND w.enabled ORDER BY w.workspace_id`, c.Actor)
	if err != nil {
		return nil, err
	}
	menu := c.Query.Get("view") == "menu"
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (map[string]any, error) {
		var id, name, role string
		var created time.Time
		if err := row.Scan(&id, &name, &created, &role); err != nil {
			return nil, err
		}
		item := map[string]any{"id": id, "name": name}
		if !menu && (role == "workspace admin" || role == "superadmin") {
			item["status"] = "active"
			item["createdAt"] = created.UTC()
		}
		return item, nil
	})
	return map[string]any{"workspaces": items}, err
}

func (g gateway) scopes(ctx context.Context, actor string) ([]catalog.Scope, error) {
	rows, err := g.pool.Query(ctx, `SELECT p.workspace_id,p.project_id FROM identity_workspace_members m JOIN identity_admin_users u USING(user_id)
 JOIN identity_workspaces w USING(workspace_id) JOIN catalog_projects p USING(workspace_id)
 WHERE m.user_id=$1 AND m.role IN ('workspace admin','superadmin') AND u.enabled AND w.enabled ORDER BY 1,2`, actor)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[catalog.Scope])
}
func (g gateway) review(ctx context.Context, q catalog.Scope, id string) (governance.DualReview, json.RawMessage, error) {
	r := governance.DualReview{Target: governance.Target{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID}, ReviewID: id}
	var request json.RawMessage
	err := g.pool.QueryRow(ctx, `SELECT r.alias,r.revision,r.requested_by,r.status,
 jsonb_build_object('targetType',case a.kind when 'managed' then 'managedAgent' when 'remote' then 'remoteAgent' else 'group' end,
 'targetId',coalesce(t.agent_id,t.group_id),'action','publish','revision',r.revision,'reason','')
 FROM governance_publish_reviews r JOIN catalog_published_targets t USING(workspace_id,project_id,alias)
 LEFT JOIN catalog_agents a USING(workspace_id,project_id,agent_id)
 WHERE r.workspace_id=$1 AND r.project_id=$2 AND r.review_id=$3 AND r.revision=t.version`, q.WorkspaceID, q.ProjectID, id).Scan(&r.Alias, &r.Revision, &r.RequestedBy, &r.Status, &request)
	return r, request, err
}

type children struct{ pool *pgxpool.Pool }

const childFields = `child.workspace_id,child.project_id,child.parent_project_id,child.external_project_id,child.slug,child.name,child.enabled,child.version,child.archived_at,` + catalog.ChildAgentsSQL
const visible = ` FROM catalog_projects child JOIN identity_project_grants g USING(workspace_id,project_id)
 WHERE child.workspace_id=$1 AND child.parent_project_id=$2 AND g.client_id=$3`

func child(row pgx.Row, c cp.Caller) (cp.Child, error) {
	var x cp.Child
	err := row.Scan(&x.WorkspaceID, &x.ProjectID, &x.ParentProjectID, &x.ExternalProjectID, &x.Slug, &x.Name, &x.Enabled, &x.Version, &x.ArchivedAt, &x.Agents)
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
func (s children) Get(ctx context.Context, c cp.Caller, id string) (cp.Child, error) {
	return child(s.pool.QueryRow(ctx, "SELECT "+childFields+visible+" AND child.project_id=$4", c.WorkspaceID, c.ProjectID, c.ClientID, id), c)
}
func (s children) List(ctx context.Context, c cp.Caller, f cp.Filter) ([]cp.Child, string, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+childFields+visible+` AND child.project_id>$4 AND ($5='' OR child.external_project_id=$5)
 ORDER BY child.project_id LIMIT CASE WHEN $6='' THEN $7::int END`, c.WorkspaceID, c.ProjectID, c.ClientID, f.Cursor, f.ExternalProjectID, f.Status, f.Limit+1)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var list []cp.Child
	for rows.Next() {
		x, err := child(rows, c)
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
func (s children) Create(ctx context.Context, c cp.Caller, key, external, name string) (cp.Child, bool, error) {
	var result cp.Child
	if !c.CanCreate || key == "" {
		return result, false, identity.ErrDenied
	}
	data, _ := json.Marshal([]string{c.WorkspaceID, c.ProjectID, c.ClientID, key})
	sum := sha256.Sum256(data)
	slug := fmt.Sprintf("sub-%x", sum[:16])
	id := fmt.Sprintf("prj_%x-%x-4%03x-8%03x-%x", sum[:4], sum[4:6], uint16(sum[6]&15)<<8|uint16(sum[7]), uint16(sum[8]&15)<<8|uint16(sum[9]), sum[10:16])
	parent := catalog.Project{Scope: catalog.Scope{WorkspaceID: c.WorkspaceID, ProjectID: c.ProjectID}}
	if _, err := parent.Subproject(id, external, slug, name); err != nil {
		return result, false, err
	}
	created := false
	err := database.WithTx(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO catalog_projects(workspace_id,project_id,parent_project_id,external_project_id,slug,name)
 SELECT workspace_id,$3,project_id,$4,$5,$6 FROM catalog_projects WHERE workspace_id=$1 AND project_id=$2 AND enabled AND archived_at IS NULL AND parent_project_id IS NULL ON CONFLICT DO NOTHING`, c.WorkspaceID, c.ProjectID, id, external, slug, name)
		if err != nil {
			return err
		}
		created = tag.RowsAffected() == 1
		if created {
			tag, err := tx.Exec(ctx, `WITH granted AS (
 INSERT INTO identity_project_grants(workspace_id,client_id,project_id)
 SELECT workspace_id,client_id,$4 FROM identity_project_grants
 WHERE workspace_id=$1 AND client_id=$2 AND project_id=$3 FOR SHARE
 RETURNING workspace_id,client_id,project_id
)
 INSERT INTO identity_api_key_projects(workspace_id,client_id,key_id,project_id)
 SELECT g.workspace_id,g.client_id,k.key_id,g.project_id FROM granted g
 JOIN identity_api_key_projects k USING(workspace_id,client_id)
 WHERE k.project_id=$3 AND k.key_id=$5 FOR SHARE OF k`, c.WorkspaceID, c.ClientID, c.ProjectID, id, c.KeyID)
			if err == nil && tag.RowsAffected() != 1 {
				return identity.ErrDenied
			}
			if err != nil {
				return err
			}
		}
		result, err = child(tx.QueryRow(ctx, "SELECT "+childFields+visible+" AND child.project_id=$4", c.WorkspaceID, c.ProjectID, c.ClientID, id), c)
		if err == pgx.ErrNoRows || err == nil && (result.Name != name || result.ExternalProjectID != external) {
			return scheduler.ErrConflict
		}
		return err
	})
	return result, created, err
}
func (s children) Rename(ctx context.Context, c cp.Caller, id string, v int64, name string) (cp.Child, error) {
	return s.update(ctx, c, id, v, name, false)
}
func (s children) Archive(ctx context.Context, c cp.Caller, id string, v int64, _ string) (cp.Child, error) {
	return s.update(ctx, c, id, v, "", true)
}
func (s children) update(ctx context.Context, c cp.Caller, id string, v int64, name string, archive bool) (cp.Child, error) {
	x, err := child(s.pool.QueryRow(ctx, `UPDATE catalog_projects child SET version=version+1,name=CASE WHEN $6 THEN name ELSE $7 END,
 enabled=enabled AND NOT $6, archived_at=CASE WHEN $6 THEN now() END
 WHERE child.workspace_id=$1 AND child.parent_project_id=$2 AND child.project_id=$4 AND child.version=$5 AND child.archived_at IS NULL
 AND EXISTS(SELECT FROM identity_project_grants g WHERE g.workspace_id=$1 AND g.client_id=$3 AND g.project_id=$4) RETURNING `+childFields, c.WorkspaceID, c.ProjectID, c.ClientID, id, v, archive, name), c)
	if err == pgx.ErrNoRows {
		return x, scheduler.ErrConflict
	}
	return x, err
}
