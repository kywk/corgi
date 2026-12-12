package gateway

import "encoding/json"

// EffectivePublication is the management projection. Consumers must filter by
// identity and action before projecting an alias into a Card or MCP tool.
type EffectivePublication struct {
	Target      WorkbenchTarget     `json:"target"`
	Alias       string              `json:"alias"`
	ToolName    string              `json:"tool_name"`
	Revision    int64               `json:"revision"`
	Contract    PublicationContract `json:"contract"`
	CardPath    string              `json:"card_path"`
	HTTPPath    string              `json:"http_path"`
	JSONRPCPath string              `json:"jsonrpc_path"`
}

// effectivePublications requires a previously authorized scope. An empty alias
// lists all effective entries; a missing or out-of-scope alias yields no rows.
func (op *operation) effectivePublications(s Scope, alias string) ([]EffectivePublication, error) {
	rows, err := op.rows(`SELECT p.alias,p.tool_name,r.revision,
 CASE WHEN r.agent_id IS NULL THEN 'group' ELSE 'agent' END,coalesce(r.agent_id,r.group_id),
 to_jsonb(c)-'workspace_id'-'project_id'
 FROM gateway_publications p
 JOIN gateway_workspaces w ON w.id=p.workspace_id AND w.status='active'
 JOIN gateway_projects j ON j.workspace_id=p.workspace_id AND j.id=p.project_id AND j.status='active'
 JOIN gateway_publication_revisions r ON (r.workspace_id,r.project_id,r.publication_id,r.revision)=
 (p.workspace_id,p.project_id,p.id,p.current_revision)
 JOIN gateway_contract_versions c ON (c.workspace_id,c.project_id,c.contract_id,c.version)=
 (r.workspace_id,r.project_id,r.contract_id,r.contract_version)
 WHERE p.workspace_id=$1 AND p.project_id=$2 AND p.enabled AND ($3='' OR p.alias=$3)
 AND EXISTS (SELECT FROM gateway_publication_members m
 JOIN gateway_agent_grants g USING(workspace_id,agent_id)
 JOIN gateway_company_agents a ON a.id=m.agent_id
 JOIN gateway_project_agents x USING(workspace_id,project_id,agent_id)
 LEFT JOIN gateway_remote_agents d ON d.agent_id=m.agent_id
 WHERE (m.workspace_id,m.project_id,m.publication_id,m.revision)=
 (r.workspace_id,r.project_id,r.publication_id,r.revision)
 AND g.enabled AND a.enabled AND a.deleted_at IS NULL AND a.capability=c.semantics->>'capability'
 AND (m.kind='managed' OR (NOT d.incompatible AND d.approved_revision=m.remote_revision AND x.remote_revision=m.remote_revision)))
 ORDER BY p.alias`, s.WorkspaceID, s.ProjectID, alias)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (EffectivePublication, error) {
		var entry EffectivePublication
		var raw []byte
		if err := row.Scan(&entry.Alias, &entry.ToolName, &entry.Revision, &entry.Target.Type, &entry.Target.ID, &raw); err != nil {
			return entry, err
		}
		base := "agents/" + entry.Alias
		entry.CardPath = base + "/.well-known/agent-card.json"
		entry.HTTPPath = base + "/http"
		entry.JSONRPCPath = base + "/a2a"
		return entry, json.Unmarshal(raw, &entry.Contract)
	})
}
