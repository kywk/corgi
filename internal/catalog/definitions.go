package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
)

var ErrConflict = errors.New("catalog conflict or referenced resource")

type Agent struct {
	Scope
	AgentID, Name string
	Capabilities  map[string]string
}

type AgentGroup struct {
	Scope
	GroupID, Name string
	Priorities    map[string]int
}

type AgentResource struct {
	Scope
	AgentID, ResourceID string
	Version             int64
}

type Resource struct {
	Scope
	ResourceID, Kind, Name, ObjectKey, SHA256 string
}

type ResourcePolicy struct {
	Scope
	ResourceID           string
	Enabled, Inheritable bool
	Version              int64
}

type Alias = string
type PublishedTarget struct {
	Scope
	Alias            Alias
	AgentID, GroupID string
	Card             json.RawMessage
}

func (s Store) CreateGroup(ctx context.Context, g AgentGroup) error {
	if g.GroupID == "" || g.GroupID == "." || g.GroupID == ".." || strings.TrimSpace(g.Name) == "" || len(g.Priorities) == 0 {
		return ErrInvalid
	}
	return s.write(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "INSERT INTO catalog_agent_groups(workspace_id,project_id,group_id,name) VALUES($1,$2,$3,$4)", g.WorkspaceID, g.ProjectID, g.GroupID, g.Name)
		if err != nil {
			return err
		}
		for id, priority := range g.Priorities {
			if _, err = tx.Exec(ctx, "INSERT INTO catalog_agent_group_members(workspace_id,project_id,group_id,agent_id,priority) VALUES($1,$2,$3,$4,$5)", g.WorkspaceID, g.ProjectID, g.GroupID, id, priority); err != nil {
				return err
			}
		}
		return ensureDraftTarget(ctx, tx, PublishedTarget{Scope: g.Scope, Alias: g.GroupID, GroupID: g.GroupID, Card: json.RawMessage(`{}`)})
	})
}

func (s Store) SetGroupEnabled(ctx context.Context, q Scope, id string, on bool) error {
	tag, err := s.Pool.Exec(ctx, "UPDATE catalog_agent_groups SET enabled=$4 WHERE workspace_id=$1 AND project_id=$2 AND group_id=$3", q.WorkspaceID, q.ProjectID, id, on)
	return changed(tag.RowsAffected(), err)
}

func (s Store) CreateResource(ctx context.Context, r Resource) error {
	return s.write(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "INSERT INTO catalog_resources(workspace_id,project_id,resource_id,kind,name) VALUES($1,$2,$3,$4,$5)", r.WorkspaceID, r.ProjectID, r.ResourceID, r.Kind, r.Name)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO catalog_resource_versions(workspace_id,project_id,resource_id,object_key,sha256) VALUES($1,$2,$3,$4,$5)", r.WorkspaceID, r.ProjectID, r.ResourceID, r.ObjectKey, r.SHA256)
		return err
	})
}

func (s Store) SetResourcePolicy(ctx context.Context, p ResourcePolicy) error {
	tag, err := s.Pool.Exec(ctx, `INSERT INTO catalog_resource_policies(workspace_id,project_id,resource_id,enabled,inheritable)
 SELECT workspace_id,project_id,$3,$4,$5 FROM catalog_projects WHERE workspace_id=$1 AND project_id=$2 AND parent_project_id IS NULL AND external_project_id IS NULL AND archived_at IS NULL
 ON CONFLICT(workspace_id,project_id,resource_id) DO UPDATE SET enabled=excluded.enabled,inheritable=excluded.inheritable,version=catalog_resource_policies.version+1`, p.WorkspaceID, p.ProjectID, p.ResourceID, p.Enabled, p.Inheritable)
	return changed(tag.RowsAffected(), err)
}

const policySQL = lineageSQL + `
SELECT r.workspace_id,r.project_id,r.resource_id,r.enabled,r.inheritable,r.version FROM lineage l
JOIN catalog_projects owner ON owner.workspace_id=l.workspace_id AND owner.project_id=coalesce(l.parent_project_id,l.project_id)
JOIN catalog_resource_policies r ON r.workspace_id=owner.workspace_id AND r.project_id=owner.project_id
WHERE EXISTS (SELECT FROM catalog_projects WHERE workspace_id=$1 AND project_id=$2 AND archived_at IS NULL) AND owner.archived_at IS NULL AND r.resource_id=$3 AND (l.external_project_id IS NULL OR (l.parent_project_id IS NOT NULL AND r.inheritable))`

func (s Store) Policy(ctx context.Context, q Scope, id string) (ResourcePolicy, error) {
	var p ResourcePolicy
	err := s.Pool.QueryRow(ctx, policySQL, q.WorkspaceID, q.ProjectID, id).Scan(&p.WorkspaceID, &p.ProjectID, &p.ResourceID, &p.Enabled, &p.Inheritable, &p.Version)
	return p, err
}

func (s Store) BindResource(ctx context.Context, b AgentResource) error {
	tag, err := s.Pool.Exec(ctx, `INSERT INTO catalog_agent_resources(workspace_id,project_id,resource_id,agent_id,version)
 SELECT $1,$2,$3,$4,$5 FROM (`+policySQL+`) policy WHERE policy.enabled
 AND EXISTS (SELECT FROM catalog_resources WHERE workspace_id=$1 AND project_id=$2 AND resource_id=$3 AND archive IS NULL FOR SHARE)
 ON CONFLICT(workspace_id,project_id,agent_id,resource_id) DO UPDATE SET version=excluded.version`, b.WorkspaceID, b.ProjectID, b.ResourceID, b.AgentID, b.Version)
	return changed(tag.RowsAffected(), err)
}

func ensureDraftTarget(ctx context.Context, tx pgx.Tx, t PublishedTarget) error {
	_, err := tx.Exec(ctx, `INSERT INTO catalog_published_targets(workspace_id,project_id,alias,agent_id,group_id,enabled)
 VALUES($1,$2,$3,nullif($4,''),nullif($5,''),false) ON CONFLICT DO NOTHING`, t.WorkspaceID, t.ProjectID, t.Alias, t.AgentID, t.GroupID)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO catalog_publication_versions(workspace_id,project_id,alias,revision,agent_card)
 VALUES($1,$2,$3,1,$4) ON CONFLICT DO NOTHING`, t.WorkspaceID, t.ProjectID, t.Alias, t.Card)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO catalog_publication_members(workspace_id,project_id,alias,agent_id,revision,agent_version)
 SELECT workspace_id,project_id,$3,agent_id,1,version FROM catalog_upstream_agents WHERE workspace_id=$1 AND project_id=$2 AND
 (agent_id=nullif($4,'') OR agent_id IN (SELECT agent_id FROM catalog_agent_group_members WHERE workspace_id=$1 AND project_id=$2 AND group_id=nullif($5,'')))
 ON CONFLICT DO NOTHING`, t.WorkspaceID, t.ProjectID, t.Alias, t.AgentID, t.GroupID)
	return err
}

func listDraftTargets(ctx context.Context, tx pgx.Tx, ref draftTargetRef, prevVer int64) ([]draftTargetRef, error) {
	rows, err := tx.Query(ctx, `SELECT t.alias, v.agent_card
 FROM catalog_published_targets t
 JOIN catalog_publication_versions v
   ON v.workspace_id=t.workspace_id AND v.project_id=t.project_id AND v.alias=t.alias AND v.revision=t.version
 WHERE t.workspace_id=$1 AND t.project_id=$2
   AND ($3='' OR t.alias=$3)
   AND (t.agent_id=nullif($4,'') OR t.group_id=nullif($5,''))
   AND t.version=$6 AND NOT t.enabled
   AND NOT EXISTS(
     SELECT 1 FROM governance_publish_reviews r
     WHERE r.workspace_id=t.workspace_id AND r.project_id=t.project_id AND r.alias=t.alias
       AND r.revision=t.version AND r.status IN ('pending','approved')
   )`, ref.WorkspaceID, ref.ProjectID, ref.Alias, ref.AgentID, ref.GroupID, prevVer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var targets []draftTargetRef
	for rows.Next() {
		item := ref
		if err := rows.Scan(&item.Alias, &item.AgentCard); err != nil {
			return nil, err
		}
		if len(ref.AgentCard) > 0 {
			item.AgentCard = ref.AgentCard
		}
		targets = append(targets, item)
	}
	return targets, rows.Err()
}

// CreateTarget freezes the initial member versions. Governance enables it after review.
func (s Store) CreateTarget(ctx context.Context, t PublishedTarget) error {
	if strings.TrimSpace(t.Alias) == "" || t.Alias == "." || t.Alias == ".." || !json.Valid(t.Card) || (t.AgentID == "") == (t.GroupID == "") {
		return ErrInvalid
	}
	return s.write(ctx, func(tx pgx.Tx) error {
		var curAgent, curGroup string
		var ver int64
		var enabled, reviewed bool
		err := tx.QueryRow(ctx, `SELECT coalesce(agent_id,''),coalesce(group_id,''),version,enabled,
 EXISTS(SELECT 1 FROM governance_publish_reviews r WHERE r.workspace_id=t.workspace_id AND r.project_id=t.project_id AND r.alias=t.alias AND r.revision=1)
 FROM catalog_published_targets t WHERE workspace_id=$1 AND project_id=$2 AND alias=$3 FOR UPDATE`,
			t.WorkspaceID, t.ProjectID, t.Alias).Scan(&curAgent, &curGroup, &ver, &enabled, &reviewed)
		if err == nil {
			if enabled || reviewed || ver != 1 || curAgent != t.AgentID || curGroup != t.GroupID {
				return ErrConflict
			}
			tag, err := tx.Exec(ctx, `UPDATE catalog_publication_versions SET agent_card=$4
 WHERE workspace_id=$1 AND project_id=$2 AND alias=$3 AND revision=1`, t.WorkspaceID, t.ProjectID, t.Alias, t.Card)
			if err != nil {
				return err
			}
			return changed(tag.RowsAffected(), err)
		}
		if err != pgx.ErrNoRows {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO catalog_published_targets(workspace_id,project_id,alias,agent_id,group_id,enabled) VALUES($1,$2,$3,nullif($4,''),nullif($5,''),false)`, t.WorkspaceID, t.ProjectID, t.Alias, t.AgentID, t.GroupID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO catalog_publication_versions(workspace_id,project_id,alias,revision,agent_card) VALUES($1,$2,$3,1,$4)", t.WorkspaceID, t.ProjectID, t.Alias, t.Card); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO catalog_publication_members(workspace_id,project_id,alias,agent_id,revision,agent_version)
 SELECT workspace_id,project_id,$3,agent_id,1,version FROM catalog_upstream_agents WHERE workspace_id=$1 AND project_id=$2 AND
 (agent_id=nullif($4,'') OR agent_id IN (SELECT agent_id FROM catalog_agent_group_members WHERE workspace_id=$1 AND project_id=$2 AND group_id=nullif($5,'')))`, t.WorkspaceID, t.ProjectID, t.Alias, t.AgentID, t.GroupID)
		return changed(tag.RowsAffected(), err)
	})
}
