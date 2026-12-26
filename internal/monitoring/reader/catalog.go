package reader

import (
	"context"

	"github.com/jackc/pgx/v5"
	m "github.com/whippet/corgi/internal/monitoring"
)

// Resolve grants before applying the requested project. A published agent can
// serve its own project and every child, including now-archived consumers.
const projectsSQL = `
WITH grants AS (SELECT * FROM unnest($1::text[], $2::text[]) g(workspace_id,project_id)),
allowed AS (
 SELECT DISTINCT p.workspace_id,p.project_id,p.parent_project_id,p.name
 FROM grants g JOIN catalog_projects p ON p.workspace_id=g.workspace_id
 AND (g.project_id='' OR p.project_id=g.project_id)
), selected AS (SELECT * FROM allowed WHERE $3='' OR project_id=$3)
SELECT p.workspace_id,p.project_id,p.name,
 EXISTS(SELECT FROM selected s WHERE s.workspace_id=p.workspace_id AND s.project_id=p.project_id),
 NOT EXISTS (
 SELECT FROM catalog_projects c WHERE c.workspace_id=p.workspace_id AND c.parent_project_id=p.project_id
 AND NOT EXISTS (SELECT FROM allowed a WHERE a.workspace_id=c.workspace_id AND a.project_id=c.project_id))
FROM allowed p WHERE EXISTS (SELECT FROM selected s WHERE s.workspace_id=p.workspace_id
 AND p.project_id IN (s.project_id,s.parent_project_id))`

const catalogSQL = `
WITH sources AS (SELECT * FROM unnest($1::text[], $2::text[]) s(workspace_id,project_id))
SELECT workspace_id,project_id,agent_id,name,role,
 EXISTS (SELECT FROM catalog_agent_group_members g WHERE g.workspace_id=a.workspace_id
 AND g.project_id=a.project_id AND g.agent_id=a.agent_id AND g.group_id=$3 AND $3<>'')
FROM sources JOIN catalog_upstream_agents a USING(workspace_id,project_id)
UNION ALL
SELECT workspace_id,project_id,group_id,name,'',false
FROM sources JOIN catalog_agent_groups USING(workspace_id,project_id)
WHERE $3='' OR group_id=$3
ORDER BY 1,2,3`

func (r *Result) catalog(ctx context.Context, tx pgx.Tx, grants projects, q Query) (projects, error) {
	var selected, sources projects
	full := map[Scope]bool{}
	rows, err := tx.Query(ctx, projectsSQL, grants.workspaces, grants.ids, q.ProjectID)
	if err != nil {
		return projects{}, err
	}
	var p Scope
	var name string
	var consumer, complete bool
	_, err = pgx.ForEachRow(rows, []any{&p.WorkspaceID, &p.ProjectID, &name, &consumer, &complete}, func() error {
		if consumer {
			selected.add(p)
			r.ProjectNames[p] = name
		}
		if q.SourceProjectID == "" || p.ProjectID == q.SourceProjectID {
			sources.add(p)
			full[p] = complete
		}
		return nil
	})
	if err != nil || len(sources.ids) == 0 {
		return selected, err
	}
	rows, err = tx.Query(ctx, catalogSQL, sources.workspaces, sources.ids, q.GroupID)
	if err != nil {
		return projects{}, err
	}
	var id, role string
	var member bool
	_, err = pgx.ForEachRow(rows, []any{&p.WorkspaceID, &p.ProjectID, &id, &name, &role, &member}, func() error {
		if role == "" {
			r.GroupNames[GroupKey{p.WorkspaceID, p.ProjectID, id}] = name
			return nil
		}
		k := m.AgentKey{WorkspaceID: p.WorkspaceID, SourceProjectID: p.ProjectID, AgentID: id}
		r.AgentNames[k] = name
		r.AgentTypes[k] = role
		if member {
			r.Members = append(r.Members, k)
		}
		if full[p] && (q.GroupID == "" || member) {
			r.Agents = append(r.Agents, k)
		}
		return nil
	})
	return selected, err
}
