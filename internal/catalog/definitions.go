package catalog

import (
	"context"
	"encoding/json"
	"github.com/jackc/pgx/v5"
	"strings"
)

type Agent struct {
	Scope
	AgentID, Name string
	Capabilities  map[string]string
}

type RemoteAgent struct {
	Agent
	Endpoint, CredentialRef string
	Card                    json.RawMessage
}

type ManagedAgent struct {
	Agent
	Instructions string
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

func (s Store) createAgent(ctx context.Context, a Agent, kind string, detail func(pgx.Tx) error) error {
	if a.AgentID == "" || strings.TrimSpace(a.Name) == "" {
		return ErrInvalid
	}
	return s.write(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "INSERT INTO catalog_agents(workspace_id,project_id,agent_id,name,kind) VALUES($1,$2,$3,$4,$5)", a.WorkspaceID, a.ProjectID, a.AgentID, a.Name, kind)
		if err != nil {
			return err
		}
		for k, v := range a.Capabilities {
			if _, err = tx.Exec(ctx, "INSERT INTO catalog_agent_capabilities(workspace_id,project_id,agent_id,capability,value) VALUES($1,$2,$3,$4,$5)", a.WorkspaceID, a.ProjectID, a.AgentID, k, v); err != nil {
				return err
			}
		}
		return detail(tx)
	})
}

func (s Store) CreateRemoteAgent(ctx context.Context, a RemoteAgent) error {
	if a.Endpoint == "" || !json.Valid(a.Card) {
		return ErrInvalid
	}
	return s.createAgent(ctx, a.Agent, "remote", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "INSERT INTO catalog_remote_agents(workspace_id,project_id,agent_id,endpoint,credential_ref) VALUES($1,$2,$3,$4,nullif($5,''))", a.WorkspaceID, a.ProjectID, a.AgentID, a.Endpoint, a.CredentialRef)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO catalog_remote_agent_versions(workspace_id,project_id,agent_id,agent_card) VALUES($1,$2,$3,$4)", a.WorkspaceID, a.ProjectID, a.AgentID, a.Card)
		return err
	})
}

func (s Store) CreateManagedAgent(ctx context.Context, a ManagedAgent) error {
	return s.createAgent(ctx, a.Agent, "managed", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "INSERT INTO catalog_managed_agents(workspace_id,project_id,agent_id,instructions) VALUES($1,$2,$3,$4)", a.WorkspaceID, a.ProjectID, a.AgentID, a.Instructions)
		return err
	})
}

func (s Store) CreateGroup(ctx context.Context, g AgentGroup) error {
	if g.GroupID == "" || len(g.Priorities) == 0 {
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
		return nil
	})
}

func (s Store) SetAgentEnabled(ctx context.Context, q Scope, id string, on bool) error {
	tag, err := s.Pool.Exec(ctx, "UPDATE catalog_agents SET enabled=$4 WHERE workspace_id=$1 AND project_id=$2 AND agent_id=$3", q.WorkspaceID, q.ProjectID, id, on)
	return changed(tag.RowsAffected(), err)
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
 ON CONFLICT(workspace_id,project_id,agent_id,resource_id) DO UPDATE SET version=excluded.version`, b.WorkspaceID, b.ProjectID, b.ResourceID, b.AgentID, b.Version)
	return changed(tag.RowsAffected(), err)
}

// CreateTarget freezes the initial member versions. Governance enables it after review.
func (s Store) CreateTarget(ctx context.Context, t PublishedTarget) error {
	if strings.TrimSpace(t.Alias) == "" || t.Alias == "." || t.Alias == ".." || !json.Valid(t.Card) || (t.AgentID == "") == (t.GroupID == "") {
		return ErrInvalid
	}
	return s.write(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO catalog_published_targets(workspace_id,project_id,alias,agent_id,group_id,enabled) VALUES($1,$2,$3,nullif($4,''),nullif($5,''),false)`, t.WorkspaceID, t.ProjectID, t.Alias, t.AgentID, t.GroupID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO catalog_publication_versions(workspace_id,project_id,alias,revision,agent_card) VALUES($1,$2,$3,1,$4)", t.WorkspaceID, t.ProjectID, t.Alias, t.Card)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO catalog_publication_members(workspace_id,project_id,alias,agent_id,revision,agent_version)
 SELECT workspace_id,project_id,$3,agent_id,1,version FROM catalog_agents WHERE workspace_id=$1 AND project_id=$2 AND
 (agent_id=nullif($4,'') OR agent_id IN (SELECT agent_id FROM catalog_agent_group_members WHERE workspace_id=$1 AND project_id=$2 AND group_id=nullif($5,'')))`, t.WorkspaceID, t.ProjectID, t.Alias, t.AgentID, t.GroupID)
		return changed(tag.RowsAffected(), err)
	})
}
