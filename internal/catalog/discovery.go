package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
)

// Access is supplied by the authenticated caller. A nil alias filter allows
// the entire granted project. An empty non-nil filter allows nothing.
type Access struct {
	WorkspaceID string
	Projects    map[string]bool
	Aliases     map[string]bool
}

type AvailableAgent struct {
	Alias                  string          `json:"alias"`
	Kind                   string          `json:"kind"`
	Status                 string          `json:"status"`
	AgentCardURL           string          `json:"agentCardUrl"`
	A2AHTTPURL             string          `json:"a2aHttpUrl"`
	A2AJSONRPCURL          string          `json:"a2aJsonRpcUrl"`
	MCPURL                 string          `json:"mcpUrl"`
	BusinessContractSchema json.RawMessage `json:"businessContractSchema"`
}

type candidate struct {
	Scope
	alias, kind string
	ready       bool
	schema      json.RawMessage
}

func directory(base string, access Access, items []candidate) ([]AvailableAgent, string, error) {
	out := make([]AvailableAgent, 0, len(items))
	for _, c := range items {
		if c.WorkspaceID != access.WorkspaceID || !access.Projects[c.ProjectID] || (access.Aliases != nil && !access.Aliases[c.alias]) {
			continue
		}
		project := strings.TrimRight(base, "/") + "/v1/projects/" + url.PathEscape(c.ProjectID)
		agent := project + "/agents/" + url.PathEscape(c.alias)
		status := "available"
		if !c.ready {
			status = "paused"
		}
		out = append(out, AvailableAgent{Alias: c.alias, Kind: c.kind, Status: status, AgentCardURL: agent + "/.well-known/agent-card.json", A2AHTTPURL: agent + "/http", A2AJSONRPCURL: agent + "/a2a", MCPURL: project + "/mcp", BusinessContractSchema: c.schema})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Alias < out[j].Alias })
	data, err := json.Marshal(out)
	if err != nil {
		return nil, "", err
	}
	return out, fmt.Sprintf(`"%x"`, sha256.Sum256(data)), nil
}

// A direct Agent stops serving when its endpoint moves away from the reviewed
// one. Other edits, such as a new name or capacity, keep the target available.
const targetReady = `coalesce(g.enabled,true) AND EXISTS (
 SELECT FROM catalog_publication_members m JOIN catalog_upstream_agents member USING(workspace_id,project_id,agent_id)
 JOIN catalog_upstream_agent_versions pinned ON (pinned.workspace_id,pinned.project_id,pinned.agent_id,pinned.version)=(m.workspace_id,m.project_id,m.agent_id,m.agent_version)
 WHERE m.workspace_id=t.workspace_id AND m.project_id=t.project_id AND m.alias=t.alias AND m.revision=v.revision
 AND member.enabled AND (member.connection_mode<>'direct' OR member.endpoint=pinned.endpoint))`
const targetTables = `FROM catalog_projects p JOIN identity_workspaces w USING(workspace_id)
 JOIN catalog_published_targets t USING(workspace_id,project_id)
 JOIN catalog_publication_versions v USING(workspace_id,project_id,alias)
 LEFT JOIN catalog_upstream_agents a ON a.workspace_id=t.workspace_id AND a.project_id=t.project_id AND a.agent_id=t.agent_id
 LEFT JOIN catalog_agent_groups g ON g.workspace_id=t.workspace_id AND g.project_id=t.project_id AND g.group_id=t.group_id
`
const targetEnabled = `w.enabled AND p.enabled AND p.archived_at IS NULL AND t.enabled AND v.revision=t.version
 AND EXISTS (SELECT FROM governance_publish_reviews r WHERE r.workspace_id=t.workspace_id AND r.project_id=t.project_id AND r.alias=t.alias AND r.revision=v.revision AND r.status='approved')`

// ChildAgentsSQL projects approved targets for an outer child row named child.
// A local publication takes precedence over an inherited alias.
const ChildAgentsSQL = `(SELECT coalesce(jsonb_agg(to_jsonb(active) ORDER BY alias),'[]'::jsonb)
 FROM (
 SELECT DISTINCT ON (t.alias) t.alias,true AS enabled,` + targetReady + ` AS available
 ` + targetTables + `
 WHERE p.workspace_id=child.workspace_id AND p.project_id IN (child.project_id,child.parent_project_id)
 AND ` + targetEnabled + `
 ORDER BY t.alias,(t.project_id=child.project_id) DESC
 ) active)`

// ListAvailableAgents resolves a slug within the caller's workspace. Grants
// are checked against canonical IDs, never against mutable slugs.
func (s Store) ListAvailableAgents(ctx context.Context, access Access, ref, base string) ([]AvailableAgent, string, error) {
	rows, err := s.Pool.Query(ctx, `SELECT DISTINCT ON (child.project_id,t.alias) child.workspace_id,child.project_id,t.alias,
 CASE a.connection_mode WHEN 'outbound' THEN 'managed' WHEN 'direct' THEN 'remote' ELSE 'group' END,
 `+targetReady+`,
 v.agent_card->'businessContractSchema'
 `+targetTables+` JOIN catalog_projects child ON child.workspace_id=p.workspace_id AND p.project_id IN (child.project_id,child.parent_project_id)
 WHERE child.workspace_id=$1 AND (child.project_id=$2 OR child.slug=$2)
 AND child.enabled AND child.archived_at IS NULL AND `+targetEnabled+`
 ORDER BY child.project_id,t.alias,(t.project_id=child.project_id) DESC`, access.WorkspaceID, ref)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var items []candidate
	for rows.Next() {
		var c candidate
		if err = rows.Scan(&c.WorkspaceID, &c.ProjectID, &c.alias, &c.kind, &c.ready, &c.schema); err != nil {
			return nil, "", err
		}
		items = append(items, c)
	}
	if err = rows.Err(); err != nil {
		return nil, "", err
	}
	return directory(base, access, items)
}
