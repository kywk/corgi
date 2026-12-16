package gateway

import (
	"database/sql"
	"slices"

	"github.com/lib/pq"
)

// The caller verifies the source grant, action and project state. Only the
// mapped execution identity may consume a pin, never the source credential.
type subprojectBinding struct {
	Name, Alias, LocalClient, RequirementID, Reason, PublicationID string
	RequirementRevision, PublicationRevision                       int64
	Pin                                                            reviewPin
	Enabled                                                        bool

	sourceID, candidate, hash, frozenHash string
	declaration                           crObject
	configuredEnabled                     bool
	frozenRevision                        int64
	missing                               []string
}

// The creator defines the set of names. Every declaration, version, pin
// and local consumer comes from the requesting client's own approval.
const inheritedBindings = `SELECT r.name,m.local_access_client_id,h.inherited_id,h.revision,
 h.requirement_id,c.id,c.behavior_hash,c.declaration,
 coalesce(b.binding_id,''),coalesce(b.revision,0),coalesce(b.publication_id,''),coalesce(b.publication_revision,0),
 coalesce(pub.alias,''),coalesce(b.status='enabled' AND b.is_default,false),
 coalesce(b.candidate_hash::text,''),coalesce(b.requirement_revision,0)
 FROM gateway_subprojects s
 JOIN gateway_subproject_epochs e ON (e.project_id,e.workspace_id,e.epoch)=(s.project_id,s.workspace_id,s.epoch) AND e.ended_at IS NULL
 JOIN gateway_subproject_mappings m ON (m.source_workspace_id,m.access_client_id,m.project_id,m.epoch,m.workspace_id)=
 (s.parent_workspace_id,$3,s.project_id,s.epoch,s.workspace_id)
 JOIN gateway_inherited_requirements h ON (h.workspace_id,h.project_id,h.access_client_id)=
 (s.parent_workspace_id,s.parent_project_id,$3) AND NOT h.removed
 JOIN gateway_agent_requirements r ON (r.workspace_id,r.project_id,r.access_client_id,r.id)=
 (h.workspace_id,h.project_id,h.access_client_id,h.requirement_id)
 JOIN gateway_requirement_revisions v ON (v.workspace_id,v.project_id,v.access_client_id,v.requirement_id,v.revision)=
 (h.workspace_id,h.project_id,h.access_client_id,h.requirement_id,h.revision)
 JOIN gateway_registration_candidates c ON (c.workspace_id,c.project_id,c.access_client_id,c.id,c.behavior_hash)=
 (v.workspace_id,v.project_id,v.access_client_id,v.candidate_id,v.requirement_hash)
 LEFT JOIN LATERAL (
 SELECT x.binding_id,x.binding_revision FROM gateway_subproject_bindings x
 WHERE (x.workspace_id,x.local_access_client_id,x.parent_workspace_id,x.parent_project_id)=
 (s.workspace_id,m.local_access_client_id,s.parent_workspace_id,s.parent_project_id)
 AND (x.project_id,x.epoch,x.access_client_id,x.inherited_id)=(s.project_id,s.epoch,$3,h.inherited_id)
 ORDER BY x.child_revision DESC LIMIT 1
 ) pin ON true
 LEFT JOIN gateway_binding_revisions b ON (b.workspace_id,b.project_id,b.access_client_id,b.binding_id,b.revision)=
 (s.workspace_id,s.project_id,m.local_access_client_id,pin.binding_id,pin.binding_revision)
 LEFT JOIN gateway_publications pub ON (pub.workspace_id,pub.project_id,pub.id)=(b.workspace_id,b.project_id,b.publication_id)
 WHERE s.workspace_id=$1 AND s.project_id=$2
 AND (s.creator_access_client_id=$3 OR EXISTS (
 SELECT FROM gateway_inherited_requirements origin
 JOIN gateway_agent_requirements req ON (req.workspace_id,req.project_id,req.access_client_id,req.id)=
 (origin.workspace_id,origin.project_id,origin.access_client_id,origin.requirement_id)
 JOIN gateway_requirement_revisions rev ON (rev.workspace_id,rev.project_id,rev.access_client_id,rev.requirement_id,rev.revision)=
 (origin.workspace_id,origin.project_id,origin.access_client_id,origin.requirement_id,origin.revision)
 JOIN gateway_registration_candidates approved ON (approved.workspace_id,approved.project_id,approved.access_client_id,approved.id,approved.behavior_hash)=
 (rev.workspace_id,rev.project_id,rev.access_client_id,rev.candidate_id,rev.requirement_hash)
 WHERE (origin.workspace_id,origin.project_id,origin.access_client_id)=
 (s.parent_workspace_id,s.parent_project_id,s.creator_access_client_id)
 AND NOT origin.removed AND req.name=r.name AND approved.full_name=req.name AND approved.kind='agent'
 AND approved.status IN ('approved','enabled','disabled') FOR SHARE OF origin,approved))
 AND c.kind='agent' AND c.full_name=r.name AND c.status IN ('approved','enabled','disabled')
 AND ('*'=ANY($4::text[]) OR ((pub.alias IS NULL OR pub.alias=ANY($4::text[])) AND EXISTS (
 SELECT FROM gateway_binding_revisions src JOIN gateway_publications p
 ON (p.workspace_id,p.project_id,p.id)=(src.workspace_id,src.project_id,src.publication_id)
 WHERE (src.workspace_id,src.project_id,src.access_client_id,src.requirement_id,src.requirement_revision)=
 (h.workspace_id,h.project_id,h.access_client_id,h.requirement_id,h.revision)
 AND src.status IN ('approved','enabled','disabled') AND p.alias=ANY($4::text[]))))
 ORDER BY r.name FOR SHARE OF s,e,h,c`

func (op *operation) subprojectBindings(workspace, child, client string, targets []string) ([]subprojectBinding, error) {
	rows, err := op.rows(inheritedBindings, workspace, child, client, pq.Array(targets))
	if err != nil {
		return nil, err
	}
	items, err := collect(rows, func(row scanner) (subprojectBinding, error) {
		var b subprojectBinding
		var raw []byte
		err := row.Scan(&b.Name, &b.LocalClient, &b.RequirementID, &b.RequirementRevision, &b.sourceID, &b.candidate, &b.hash, &raw,
			&b.Pin.ID, &b.Pin.Revision, &b.PublicationID, &b.PublicationRevision, &b.Alias, &b.configuredEnabled, &b.frozenHash, &b.frozenRevision)
		if err == nil {
			b.declaration, err = regObject(raw)
		}
		b.missing = []string{}
		b.Reason = "agent_not_configured"
		return b, err
	})
	if err != nil {
		return nil, err
	}
	for i := range items {
		b := &items[i]
		if b.Pin.ID == "" {
			continue
		}
		local := op.bindingScope(workspace, child, b.LocalClient)
		plan, err := local.subprojectPlan(*b, b.PublicationID, b.PublicationRevision)
		if err != nil {
			return nil, err
		}
		b.missing = plan.Missing
		// A newer declaration may be compatible. Compare the reconstructed
		// execution ceiling, resource hashes, members and policy at the frozen version.
		plan.RequirementRevision = b.frozenRevision
		if len(b.missing) == 0 && plan.hash() != b.frozenHash {
			b.missing = []string{"binding_review_required"}
		}
		b.Enabled = b.configuredEnabled && len(b.missing) == 0
		if b.Enabled {
			b.Reason = ""
		} else if len(b.missing) == 0 {
			b.Reason = "target_disabled"
		}
	}
	return items, nil
}

func (op *operation) bindingScope(w, child, local string) *operation {
	q := *op
	q.actor.WorkspaceID, q.actor.ProjectID, q.actor.accessClientID = w, child, local
	q.event.WorkspaceID, q.event.ProjectID = w, child
	return &q
}

// Reuse the registration closure and publication review, with no caller
// supplied declaration, parent publication preference or registration rights.
func (op *operation) subprojectPlan(b subprojectBinding, id string, rev int64) (reviewPlan, error) {
	p := reviewPlan{Requirement: b.sourceID, RequirementRevision: b.RequirementRevision,
		Item: regItem{resourceKey: resourceKey{"agent", b.Name}, hash: b.hash, declaration: without(b.declaration, "bindingId", "bindingRevision")}}
	var enabled bool
	err := op.row(`SELECT p.enabled FROM gateway_publications p JOIN gateway_publication_revisions r
 ON (r.workspace_id,r.project_id,r.publication_id,r.revision)=(p.workspace_id,p.project_id,p.id,p.current_revision)
 WHERE p.workspace_id=$1 AND p.project_id=$2 AND p.id=$3 AND p.current_revision=$4 AND r.agent_id IS NOT NULL FOR SHARE OF p`, op.actor.WorkspaceID, op.actor.ProjectID, id, rev).Scan(&enabled)
	if err != nil && err != sql.ErrNoRows {
		return p, err
	}
	if !enabled {
		p.Missing = []string{"publication"}
		return p, nil
	}
	project, err := op.project(op.actor.WorkspaceID, op.actor.ProjectID)
	if err != nil {
		return p, err
	}
	governance, err := op.agentResourceGovernance(project.ID)
	if err != nil {
		return p, err
	}
	closure := reviewClosure{op: op, seen: map[resourceKey]reviewResource{}, active: map[resourceKey]bool{}, missing: []string{}, tools: []string{}, caps: []string{}}
	if err := closure.visit(p.Item.declaration); err != nil {
		return p, err
	}
	p.Missing, p.Resources, p.Tools, p.Caps = closure.missing, closure.pins, reviewSet(closure.tools), reviewSet(closure.caps)
	skills, harnesses, hashes := []crObject{}, []crObject{}, []string{}
	for _, r := range p.Resources {
		hashes = append(hashes, r.Hash)
		if r.Kind == "skill" {
			skills = append(skills, r.ref())
		} else {
			harnesses = append(harnesses, r.ref())
		}
	}
	if len(p.Resources) > 0 {
		same, err := op.parentResourcesMatch(b, hashes)
		if err != nil {
			return p, err
		}
		if !same {
			p.Missing = append(p.Missing, "resource_version")
		}
	}
	p.Contract = crObject{"skills": skills, "harnesses": harnesses, "capabilities": p.Caps, "requiredTools": p.Tools}
	p.Policy = crObject{"policyRevision": project.PolicyVersion, "requiredTools": p.Tools, "governance": governance, "resourceHashes": hashes, "dispatchPolicy": "require-online"}
	plans, err := op.publicationPlans(p, project)
	if err != nil {
		return p, err
	}
	for _, plan := range plans {
		if plan.ID == id && plan.Revision == rev {
			return plan, nil
		}
	}
	p.Missing = append(p.Missing, "publication")
	return p, nil
}

func (op *operation) parentResourcesMatch(b subprojectBinding, hashes []string) (bool, error) {
	var approved []string
	err := op.row(`SELECT ARRAY(SELECT jsonb_array_elements_text(src.policy_snapshot->'resourceHashes'))
 FROM gateway_subprojects s JOIN gateway_subproject_mappings m
 ON (m.workspace_id,m.project_id,m.epoch,m.local_access_client_id)=(s.workspace_id,s.project_id,s.epoch,$5)
 JOIN gateway_binding_revisions src ON
 (src.workspace_id,src.project_id,src.access_client_id)=(s.parent_workspace_id,s.parent_project_id,m.access_client_id)
 WHERE s.workspace_id=$1 AND s.project_id=$2 AND m.source_workspace_id=s.parent_workspace_id AND src.requirement_id=$3 AND src.requirement_revision=$4
 AND src.status IN ('approved','enabled','disabled','revoked','retired')
 ORDER BY src.created_at DESC,src.revision DESC LIMIT 1 FOR SHARE OF src`, op.actor.WorkspaceID, op.actor.ProjectID, b.sourceID, b.RequirementRevision, b.LocalClient).Scan(pq.Array(&approved))
	if err == sql.ErrNoRows {
		return false, nil
	}
	return slices.Equal(hashes, approved), err
}
