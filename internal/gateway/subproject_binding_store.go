package gateway

import (
	"database/sql"

	"github.com/lib/pq"
)

func (in spBindingRequest) enabled(change spBindingChange) bool {
	return change.Enabled && (in.batchID == "" || in.activate)
}

// Source identity and parent are immutable. Acquire them separately before
// locking the child, matching creation and policy changes.
func (op *operation) lockBindingSource(w, child string, apply bool) (string, error) {
	// Availability changes also take the workspace lock before project locks.
	lock := " FOR SHARE"
	if apply {
		lock = " FOR UPDATE"
	}
	if _, err := op.exec(`SELECT FROM gateway_workspaces
 WHERE id=$1 OR id=(SELECT parent_workspace_id FROM gateway_subprojects WHERE workspace_id=$1 AND project_id=$2)
 ORDER BY id`+lock, w, child); err != nil {
		return "", err
	}
	var parent string
	err := op.row(`SELECT p.id FROM gateway_subprojects s
 JOIN gateway_projects p ON (p.workspace_id,p.id)=(s.parent_workspace_id,s.parent_project_id)
 JOIN gateway_access_clients c ON (c.workspace_id,c.id)=(s.parent_workspace_id,s.creator_access_client_id)
 WHERE s.workspace_id=$1 AND s.project_id=$2 FOR SHARE OF c,p`, w, child).Scan(&parent)
	if err == sql.ErrNoRows {
		return "", errProjectInaccessible
	}
	return parent, err
}

func (op *operation) lockBindingAccess(w, child, client string) (int64, error) {
	// Lock the selected source mapping and the local execution grant used by publicationPlans.
	// The administrator's authority is separate from consumer access flags.
	var revision int64
	err := op.row(`SELECT a.revision FROM gateway_subprojects s
 JOIN gateway_subproject_mappings m ON (m.workspace_id,m.project_id,m.epoch)=(s.workspace_id,s.project_id,s.epoch)
 JOIN gateway_subproject_access a ON (a.source_workspace_id,a.project_id,a.access_client_id)=(m.source_workspace_id,m.project_id,m.access_client_id)
 JOIN gateway_access_clients c ON (c.workspace_id,c.id)=(m.workspace_id,m.local_access_client_id)
 JOIN gateway_consumers lc ON (lc.workspace_id,lc.project_id,lc.access_client_id,lc.id)=
 (m.workspace_id,m.project_id,m.local_access_client_id,m.consumer_id)
 JOIN gateway_access_client_projects cp ON (cp.workspace_id,cp.project_id,cp.access_client_id)=(m.workspace_id,m.project_id,m.local_access_client_id)
 WHERE m.workspace_id=$1 AND m.project_id=$2 AND m.source_workspace_id=s.parent_workspace_id AND m.access_client_id=$3
 AND NOT a.denied AND (a.independent OR (a.derived AND s.creator_access_client_id=$3))
 AND c.subproject_local AND c.enabled AND cp.enabled AND lc.enabled AND lc.lineage_id IS NULL
 FOR SHARE OF a,c,cp,lc`, w, child, client).Scan(&revision)
	if err == sql.ErrNoRows {
		return 0, errProjectInaccessible
	}
	if err != nil {
		return 0, err
	}
	// Lock publications in key order before inspecting existing and proposed pins.
	_, err = op.exec("SELECT FROM gateway_publications WHERE workspace_id=$1 AND project_id=$2 ORDER BY id FOR SHARE", w, child)
	return revision, err
}

// Release old defaults before assigning any new ones, so two names can swap
// publications atomically. Preserve every revision for accepted tasks.
func (op *operation) saveSubprojectBindings(in spBindingRequest, items []subprojectBinding, plans map[string]reviewPlan, activated bool) (bool, error) {
	w := op.event.WorkspaceID
	local := op.bindingScope(w, in.child, items[0].LocalClient)
	unchanged := []string{}
	enable := false
	for _, b := range items {
		if change, ok := in.changes[b.Name]; ok {
			enable = enable || in.enabled(change)
		} else if b.Pin.ID != "" {
			unchanged = append(unchanged, b.Pin.ID)
		}
	}
	_, err := local.exec(`UPDATE gateway_binding_revisions SET status='retired',is_default=false WHERE `+regScope+`
 AND status IN ('approved','enabled','disabled') AND NOT (binding_id=ANY($4::text[]))`, local.regArgs(pq.Array(unchanged))...)
	if err != nil {
		return false, err
	}
	for i := range items {
		b := &items[i]
		plan, ok := plans[b.Name]
		if !ok {
			continue
		}
		if err := local.saveSubprojectPin(b, plan, in.enabled(in.changes[b.Name]), in.revision+1); err != nil {
			return false, err
		}
	}
	var revision int64
	err = op.row(`UPDATE gateway_subprojects SET revision=revision+1,activated=activated OR $4
 WHERE workspace_id=$1 AND project_id=$2 AND revision=$3 RETURNING revision`, w, in.child, in.revision, enable).Scan(&revision)
	if err != nil {
		return false, err
	}
	if enable && !activated {
		project, err := op.project(w, in.child)
		if err != nil {
			return false, err
		}
		return true, op.changeProjectStatus(&project, projectActive, "subproject binding enabled")
	}
	_, err = op.advanceAvailability(w)
	return activated, err
}

// Materialize only the approved declaration needed by the existing local
// binding FKs. There is no child Manifest, review request or parent grant.
func (op *operation) saveSubprojectPin(b *subprojectBinding, plan reviewPlan, enabled bool, revision int64) error {
	_, err := op.exec(`INSERT INTO gateway_registration_candidates
 (workspace_id,project_id,access_client_id,id,kind,full_name,behavior_hash,declaration,status)
 VALUES($1,$2,$3,$4,'agent',$5,$6,$7,'approved') ON CONFLICT DO NOTHING`,
		op.regArgs(b.candidate, b.Name, b.hash, reviewJSON(plan.Item.declaration))...)
	if err != nil {
		return err
	}
	_, err = op.exec(`INSERT INTO gateway_agent_requirements(workspace_id,project_id,access_client_id,id,name)
 VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, op.regArgs(b.sourceID, b.Name)...)
	if err != nil {
		return err
	}
	_, err = op.exec(`INSERT INTO gateway_requirement_revisions(workspace_id,project_id,access_client_id,requirement_id,revision,candidate_id,requirement_hash)
 VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, op.regArgs(b.sourceID, b.RequirementRevision, b.candidate, b.hash)...)
	if err != nil {
		return err
	}
	pin, err := op.freezeBinding(plan)
	if err != nil {
		return err
	}
	_, err = op.exec(`UPDATE gateway_binding_revisions SET status=CASE WHEN $6 THEN 'enabled' ELSE 'disabled' END,is_default=$6
 WHERE `+regScope+` AND binding_id=$4 AND revision=$5`, op.regArgs(pin.ID, pin.Revision, enabled)...)
	if err != nil {
		return err
	}
	_, err = op.exec(`INSERT INTO gateway_subproject_bindings(workspace_id,project_id,epoch,local_access_client_id,
 parent_workspace_id,parent_project_id,access_client_id,requirement_id,requirement_revision,inherited_id,binding_id,binding_revision,child_revision)
 SELECT $1,$2,s.epoch,$3,s.parent_workspace_id,s.parent_project_id,m.access_client_id,$4,$5,$6,$7,$8,$9
 FROM gateway_subprojects s JOIN gateway_subproject_mappings m
 ON (m.workspace_id,m.project_id,m.epoch,m.local_access_client_id)=(s.workspace_id,s.project_id,s.epoch,$3)
 WHERE s.workspace_id=$1 AND s.project_id=$2`,
		op.regArgs(b.sourceID, b.RequirementRevision, b.RequirementID, pin.ID, pin.Revision, revision)...)
	if err != nil {
		return err
	}
	b.Pin, b.PublicationID, b.PublicationRevision, b.configuredEnabled = pin, plan.ID, plan.Revision, enabled
	return nil
}
