package gateway

import (
	"database/sql"
	"errors"
)

// Bindings outlive their enabled revision. Check both namespaces, including
// disabled rows, without returning the owner of a conflicting name.
func (op *operation) checkPublicationBinding(s Scope, b publicationBinding) (bool, error) {
	var ok bool
	err := op.row(`SELECT NOT EXISTS (
 SELECT FROM gateway_publications p WHERE
 workspace_id=$1 AND project_id=$2 AND
 ((id=$3 AND alias<>$4) OR (id<>$3 AND (alias=$4 OR tool_name=$5))))
 AND NOT EXISTS (SELECT FROM gateway_contract_versions c WHERE
 workspace_id=$1 AND project_id=$2 AND contract_id=$6 AND version=$7
 AND to_jsonb(c)-'workspace_id'-'project_id' <> $8::jsonb)`,
		s.WorkspaceID, s.ProjectID, b.id(), b.Alias, b.Tool, b.Contract.ID, b.Contract.Version, string(b.Contract.json())).Scan(&ok)
	return ok, err
}

// The member slot trigger also checks the assignment and configuration pair.
// Include the grant revision in the review hash even after a revoke/regrant.
func (op *operation) checkPublicationMember(s Scope, id string, pin workbenchAgentPin) (int64, error) {
	var grant int64
	err := op.row(`SELECT g.revision FROM gateway_project_agents a
 JOIN gateway_agent_grants g USING(workspace_id,agent_id)
 JOIN gateway_company_agents c ON c.id=a.agent_id
 JOIN gateway_release_revisions v ON (v.workspace_id,v.project_id,v.agent_id)=(a.workspace_id,a.project_id,a.agent_id)
 LEFT JOIN gateway_remote_agents r ON r.agent_id=a.agent_id
 LEFT JOIN gateway_remote_revisions d ON d.agent_id=r.agent_id AND d.revision=r.approved_revision
 LEFT JOIN gateway_remote_approvals h ON h.agent_id=d.agent_id AND h.revision=d.revision
 WHERE a.workspace_id=$1 AND a.project_id=$2 AND a.agent_id=$3 AND v.revision=$4
 AND g.enabled AND c.enabled AND c.deleted_at IS NULL AND c.capability=$7
 AND NOT EXISTS (SELECT FROM gateway_release_revisions removed
 WHERE (removed.workspace_id,removed.project_id,removed.agent_id)=(a.workspace_id,a.project_id,a.agent_id)
 AND removed.revision>v.revision AND removed.settings IS NULL)
 AND ((a.kind='managed' AND a.company_revision=$5 AND v.settings->>'company_revision'=$5::bigint::text)
 OR (a.kind='remote' AND a.remote_revision=$6 AND v.settings->>'remote_revision'=$6::bigint::text
 AND NOT r.incompatible AND r.approved_revision=a.remote_revision AND h.review->'contract'=$8::jsonb
 AND d.timeout_seconds>= $9 AND (NOT $10::boolean OR d.capabilities @> '{"streaming":true}')))`,
		s.WorkspaceID, s.ProjectID, id, pin.AssignmentRevision, pin.CompanyRevision, pin.RemoteRevision, pin.Contract.capability(),
		string(pin.Contract.json()), pin.Contract.Timeout, pin.Contract.Capabilities["streaming"]).Scan(&grant)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return grant, err
}

func (op *operation) publishAliases(v ReleaseRevision, p *workbenchPublicationSettings) error {
	w, project := v.Target.WorkspaceID, v.Target.ProjectID
	// A publication change invalidates availability without resetting operational switches.
	if _, err := op.advanceAvailability(w); err != nil {
		return err
	}
	if _, err := op.exec(`UPDATE gateway_publications SET enabled=false WHERE workspace_id=$1 AND project_id=$2 AND enabled`, w, project); err != nil {
		return err
	}
	for _, b := range p.Aliases {
		c := b.Contract
		if _, err := op.exec(`INSERT INTO gateway_contracts(workspace_id,project_id,id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, w, project, c.ID); err != nil {
			return err
		}
		if _, err := op.exec(`INSERT INTO gateway_contract_versions
 (workspace_id,project_id,contract_id,version,input_schema,output_schema,semantics,capabilities,side_effects,idempotency,timeout_seconds,retention)
 SELECT $1,$2,$3,$4,j->'input_schema',j->'output_schema',j->'semantics',j->'capabilities',j->>'side_effects',j->>'idempotency',$5,j->'retention'
 FROM (SELECT $6::jsonb AS j) x ON CONFLICT DO NOTHING`, w, project, c.ID, c.Version, c.Timeout, string(c.json())); err != nil {
			return err
		}
		if _, err := op.exec(`INSERT INTO gateway_publications(workspace_id,project_id,id,alias,tool_name) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(workspace_id,project_id,id) DO UPDATE SET tool_name=excluded.tool_name`, w, project, b.id(), b.Alias, b.Tool); err != nil {
			return err
		}
		members := p.members(b.Target)
		strategy, enabled := "ordered", true
		var agent, group any
		if b.Target.Type == "agent" {
			agent = b.Target.ID
		} else {
			group = b.Target.ID
			g := p.Groups[b.Target.ID]
			strategy, enabled = g.Strategy, !g.Disabled
		}
		if _, err := op.exec(`INSERT INTO gateway_publication_revisions
 (workspace_id,project_id,publication_id,revision,contract_id,contract_version,agent_id,group_id,strategy,member_count,published_at,policy)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,jsonb_build_object('allow_failover',$12::boolean))`, w, project, b.id(), v.Revision, c.ID, c.Version, agent, group, strategy, len(members), v.PublishedAt, group != nil && p.Groups[b.Target.ID].AllowFailover); err != nil {
			return err
		}
		for i, id := range members {
			pin := p.Agents[id]
			kind := "managed"
			if pin.RemoteRevision > 0 {
				kind = "remote"
			}
			if _, err := op.exec(`INSERT INTO gateway_publication_members
 (workspace_id,project_id,publication_id,revision,agent_id,position,kind,assignment_revision,company_revision,remote_revision)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9::bigint,0),NULLIF($10::bigint,0))`, w, project, b.id(), v.Revision, id, i+1, kind, pin.AssignmentRevision, pin.CompanyRevision, pin.RemoteRevision); err != nil {
				return err
			}
		}
		if _, err := op.exec(`UPDATE gateway_publications SET current_revision=$4,enabled=$5 WHERE workspace_id=$1 AND project_id=$2 AND id=$3`, w, project, b.id(), v.Revision, enabled); err != nil {
			return err
		}
	}
	return nil
}
