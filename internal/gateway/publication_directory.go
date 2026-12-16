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

// Both projections use the same reviewed revision, independent switches and
// member eligibility. Keep disabled rows for the consumer status projection.
const publicationProjection = ` FROM gateway_publications p
 JOIN gateway_workspaces w ON w.id=p.workspace_id AND w.status='active'
 JOIN gateway_publication_revisions r ON (r.workspace_id,r.project_id,r.publication_id,r.revision)=
 (p.workspace_id,p.project_id,p.id,p.current_revision)
 JOIN gateway_contract_versions c ON (c.workspace_id,c.project_id,c.contract_id,c.version)=
 (r.workspace_id,r.project_id,r.contract_id,r.contract_version)
 CROSS JOIN LATERAL (SELECT CASE WHEN r.agent_id IS NULL THEN 'group' ELSE 'agent' END,
 COALESCE(r.agent_id,r.group_id)) t(kind,id)
 LEFT JOIN gateway_target_availability sw ON (sw.workspace_id,sw.project_id,sw.target_kind,sw.target_id)=
 (p.workspace_id,p.project_id,t.kind,t.id)
`

const publicationProject = ` j ON j.workspace_id=p.workspace_id AND j.id=p.project_id
 WHERE p.workspace_id=$1 AND p.project_id=$2 AND ($3='' OR p.alias=$3)
`

const publicationScope = publicationProjection + " JOIN " + managedProjectRows + publicationProject

const eligiblePublicationMember = `EXISTS (SELECT FROM gateway_publication_members m
 JOIN gateway_agent_grants g USING(workspace_id,agent_id)
 JOIN gateway_company_agents a ON a.id=m.agent_id
 JOIN gateway_project_agents x USING(workspace_id,project_id,agent_id)
 LEFT JOIN gateway_remote_agents d ON d.agent_id=m.agent_id
 LEFT JOIN gateway_target_availability ms ON (ms.workspace_id,ms.project_id,ms.target_kind,ms.target_id)=
 (m.workspace_id,m.project_id,'agent',m.agent_id)
 WHERE (m.workspace_id,m.project_id,m.publication_id,m.revision)=
 (r.workspace_id,r.project_id,r.publication_id,r.revision)
 AND COALESCE(ms.enabled,true) AND g.enabled AND a.enabled AND a.deleted_at IS NULL
 AND a.capability=c.semantics->>'capability'
 AND NOT EXISTS (SELECT FROM gateway_release_revisions removed
 WHERE (removed.workspace_id,removed.project_id,removed.agent_id)=(m.workspace_id,m.project_id,m.agent_id)
 AND removed.revision>m.assignment_revision AND removed.settings IS NULL)
 AND ((m.kind='managed' AND x.company_revision=m.company_revision)
 OR (m.kind='remote' AND NOT d.incompatible AND d.approved_revision=m.remote_revision AND x.remote_revision=m.remote_revision)))`

// effectivePublications requires a previously authorized scope. An empty alias
// lists all effective entries; a missing or out-of-scope alias yields no rows.
func (op *operation) effectivePublications(s Scope, alias string) ([]EffectivePublication, error) {
	return op.reviewedPublications(s, alias, false)
}

// Result delivery still checks the live contract and target grants. A
// suspended or archived child only closes admission of new work.
func (op *operation) reviewedPublications(s Scope, alias string, childResult bool) ([]EffectivePublication, error) {
	scope := publicationScope
	if childResult {
		// Delivery rechecks the original task's publication, even after transfer.
		scope = publicationProjection + " JOIN gateway_projects" + publicationProject
	}
	rows, err := op.rows(`SELECT p.alias,p.tool_name,r.revision,
 t.kind,t.id,
 to_jsonb(c)-'workspace_id'-'project_id'
`+scope+`
 AND (j.status='active' OR ($4 AND j.is_subproject)) AND p.enabled AND COALESCE(sw.enabled,true) AND `+eligiblePublicationMember+`
 ORDER BY p.alias`, s.WorkspaceID, s.ProjectID, alias, childResult)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (EffectivePublication, error) {
		var entry EffectivePublication
		var raw []byte
		if err := row.Scan(&entry.Alias, &entry.ToolName, &entry.Revision, &entry.Target.Type, &entry.Target.ID, &raw); err != nil {
			return entry, err
		}
		base := "v1/projects/" + s.ProjectID + "/agents/" + entry.Alias
		entry.CardPath = base + "/.well-known/agent-card.json"
		entry.HTTPPath = base + "/http"
		entry.JSONRPCPath = base + "/a2a"
		return entry, json.Unmarshal(raw, &entry.Contract)
	})
}
