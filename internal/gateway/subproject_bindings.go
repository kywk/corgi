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
		plan, err := local.subprojectPlan(*b, b.PublicationID, b.PublicationRevision, local.requireConfiguredAgentModel)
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
func (op *operation) subprojectPlan(b subprojectBinding, id string, rev int64, checkModel agentModelCheck) (reviewPlan, error) {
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
	closure := reviewClosure{op: op, inherited: &b, seen: map[resourceKey]reviewResource{}, active: map[resourceKey]bool{}, missing: []string{}, tools: []string{}, caps: []string{}}
	if err := closure.visit(p.Item.declaration); err != nil {
		return p, err
	}
	p.Missing, p.Resources, p.Tools, p.Caps = closure.missing, closure.pins, reviewSet(closure.tools), reviewSet(closure.caps)
	skills, harnesses, hashes := []crObject{}, []crObject{}, []string{}
	localHashes := []string{}
	var packages []reviewResource
	for _, r := range p.Resources {
		hashes = append(hashes, r.Hash)
		if r.Source == "override" {
			packages = append(packages, r)
		} else {
			localHashes = append(localHashes, r.Hash)
		}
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
	p.Policy = crObject{"policyRevision": project.PolicyVersion, "requiredTools": p.Tools, "governance": governance, "resourceHashes": localHashes, "dispatchPolicy": "require-online"}
	// The project policy already pins and loads these packages. Do not
	// create a second registration mount or import parent namespace grants.
	if len(packages) > 0 {
		p.Policy["inheritedResourceHashes"] = hashes
		p.Resources = slices.DeleteFunc(p.Resources, func(r reviewResource) bool { return r.Source == "override" })
	}
	plans, err := op.publicationPlans(p, project, checkModel)
	if err != nil {
		return p, err
	}
	for _, plan := range plans {
		if plan.ID == id && plan.Revision == rev {
			for _, r := range packages {
				if len(plan.Members) != 1 || !hasChildPackage(plan.snapshots[plan.Members[0]], r) {
					plan.Missing = append(plan.Missing, "dependency_unavailable:skill:"+r.Name)
				}
			}
			return plan, nil
		}
	}
	p.Missing = append(p.Missing, "publication")
	return p, nil
}

const parentBindingSource = `WITH src AS (SELECT src.* FROM gateway_subprojects s JOIN gateway_subproject_mappings m
 ON (m.workspace_id,m.project_id,m.epoch,m.local_access_client_id)=(s.workspace_id,s.project_id,s.epoch,$3)
 JOIN gateway_binding_revisions src ON
 (src.workspace_id,src.project_id,src.access_client_id)=(s.parent_workspace_id,s.parent_project_id,m.access_client_id)
 WHERE s.workspace_id=$1 AND s.project_id=$2 AND m.source_workspace_id=s.parent_workspace_id AND src.requirement_id=$4 AND src.requirement_revision=$5
 AND src.status IN ('approved','enabled','disabled','revoked','retired')
 ORDER BY src.created_at DESC,src.revision DESC LIMIT 1 FOR SHARE OF src)`

func (op *operation) parentResourcesMatch(b subprojectBinding, hashes []string) (bool, error) {
	var approved []string
	err := op.row(parentBindingSource+`SELECT ARRAY(SELECT jsonb_array_elements_text(src.policy_snapshot->'resourceHashes'))
 FROM src`, op.regArgs(b.sourceID, b.RequirementRevision)...).Scan(pq.Array(&approved))
	if err == sql.ErrNoRows {
		return false, nil
	}
	return slices.Equal(hashes, approved), err
}

// Match only an approved parent pin for this mapping and an explicit local
// override. The registration hash includes dependencies, while text_sha256
// identifies the actual package instructions.
func (op *operation) inheritedSkill(b subprojectBinding, k resourceKey, ref crObject) (reviewResource, error) {
	r := reviewResource{Name: k.name, Kind: k.kind, Source: "override", Status: "enabled"}
	var raw []byte
	var label string
	var matches int
	err := op.row(parentBindingSource+`
 SELECT o.resource_id,o.resource_revision,v.content_hash,c.declaration,coalesce(c.declaration->>'version',''),count(*) OVER ()
 FROM src JOIN gateway_binding_resources br ON (br.workspace_id,br.project_id,br.access_client_id,br.binding_id,br.binding_revision)=
 (src.workspace_id,src.project_id,src.access_client_id,src.binding_id,src.revision)
 JOIN gateway_registration_resources r ON (r.workspace_id,r.project_id,r.id)=(br.workspace_id,br.project_id,br.project_resource_id)
 JOIN gateway_namespace_grants g ON (g.workspace_id,g.project_id,g.namespace,g.access_client_id)=(r.workspace_id,r.project_id,r.namespace,br.access_client_id)
 JOIN gateway_registration_resource_revisions v ON (v.workspace_id,v.project_id,v.resource_id,v.revision)=(r.workspace_id,r.project_id,r.id,br.resource_revision)
 JOIN gateway_registration_candidates c ON (c.workspace_id,c.project_id,c.access_client_id,c.id)=(v.workspace_id,v.project_id,v.source_client_id,v.candidate_id)
 JOIN gateway_agent_resource_policy_project_overrides o ON (o.workspace_id,o.project_id)=($1,$2)
 JOIN gateway_agent_resource_policy_current cur ON (cur.resource_id,cur.revision)=(o.resource_id,o.policy_revision)
 JOIN gateway_agent_resource_versions a ON (a.resource_id,a.revision)=(o.resource_id,o.resource_revision)
 WHERE src.status IN ('approved','enabled','disabled') AND g.can_reference AND r.kind='skill' AND r.namespace||'.'||r.name=$6 AND v.status='enabled'
 AND v.managed_resource_id IS NULL AND ($7::bigint IS NULL OR v.revision=$7)
 AND a.settings->>'slug'=r.name AND a.text_sha256=c.text_sha256 AND a.settings#>>'{package,version}' IS NOT NULL
 AND (c.declaration->>'version' IS NULL OR a.settings#>>'{package,version}'=c.declaration->>'version')`, op.regArgs(b.sourceID, b.RequirementRevision, k.name, ref["revision"])...).Scan(&r.ID, &r.Revision, &r.Hash, &raw, &label, &matches)
	if err != nil {
		return r, err
	}
	if matches != 1 || !regVersionMatch(regString(ref, "version"), label) {
		return r, sql.ErrNoRows
	}
	r.Declaration, err = regObject(raw)
	return r, err
}

func hasChildPackage(s CompanyAgentSnapshot, r reviewResource) bool {
	if s.Resources == nil || s.ResourcePolicy == nil {
		return false
	}
	for _, d := range s.ResourcePolicy.Decisions {
		if !d.Included || d.PolicySource != "project_override" || d.ResourceID != r.ID || d.ResourceRevision != r.Revision {
			continue
		}
		for _, e := range s.Resources.Entries {
			if e.Kind == "skill" && e.Package != nil && e.Ref != nil && e.Ref.ResourceID == r.ID && e.Ref.Revision == r.Revision {
				return true
			}
		}
	}
	return false
}
