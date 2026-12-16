package gateway

import (
	"database/sql"
	"encoding/json"

	"github.com/lib/pq"
)

var errBindingRevision = &apiError{409, "revision_conflict", "Binding revision unavailable"}

// The adapter validates the request against Resolve before Send starts a
// second transaction. Never admit against a different default in that gap.
func (pub invocationPublication) pinToken() string {
	return crHash(reviewJSON([]any{pub.scope, pub.epoch, pub.pin}))
}

// A standard transport can only select an explicit default. Replays and
// continuations resolve against the original principal's task instead.
func (op *operation) resolveInvocation(m invocationMessage, action, prior string) (invocationPublication, error) {
	var pub invocationPublication
	a := op.actor
	if a.consumerID == "" || a.principalID == "" || a.accessClientID == "" {
		return pub, errForbidden
	}
	var child subprojectBinding
	var err error
	if a.parentProjectID != "" {
		child, err = op.childBinding(m, action)
		if err != nil {
			return pub, err
		}
	}
	task := m.TaskID
	if task == "" {
		task = prior
	}
	pin := m.Binding
	if task != "" {
		var original reviewPin
		var alias, name string
		err := op.row(`SELECT t.binding_id,t.binding_revision,p.alias,r.name FROM gateway_task_binding_pins t
 JOIN gateway_publications p ON (p.workspace_id,p.project_id,p.id)=(t.workspace_id,t.project_id,t.publication_id)
 JOIN gateway_agent_bindings b ON (b.workspace_id,b.project_id,b.access_client_id,b.id)=(t.workspace_id,t.project_id,t.access_client_id,t.binding_id)
 JOIN gateway_agent_requirements r ON (r.workspace_id,r.project_id,r.access_client_id,r.id)=(b.workspace_id,b.project_id,b.access_client_id,b.requirement_id)
 WHERE t.workspace_id=$1 AND t.project_id=$2 AND t.access_client_id=$3 AND t.consumer_id=$4 AND t.principal_id=$5 AND t.task_id=$6`, op.invocationArgs(a.consumerID, a.principalID, task)...).Scan(&original.ID, &original.Revision, &alias, &name)
		if err != nil {
			return pub, missing(err)
		}
		if m.Alias != "" && m.Alias != alias {
			if prior != "" {
				return pub, errConflict
			}
			return pub, errNotFound
		}
		if pin.ID != "" && (pin != original || m.Name != name) {
			return pub, errBindingRevision
		}
		pin = original
		m.Alias = alias
	}
	if m.Name != "" && task == "" {
		err := op.row(`SELECT p.alias FROM gateway_binding_revisions b
 JOIN gateway_agent_requirements r ON (r.workspace_id,r.project_id,r.access_client_id,r.id)=(b.workspace_id,b.project_id,b.access_client_id,b.requirement_id)
 JOIN gateway_publications p ON (p.workspace_id,p.project_id,p.id)=(b.workspace_id,b.project_id,b.publication_id)
 WHERE b.workspace_id=$1 AND b.project_id=$2 AND b.access_client_id=$3 AND b.binding_id=$4 AND r.name=$5
 AND ('*'=ANY($7::text[]) OR p.alias=ANY($7::text[])) ORDER BY b.revision=$6 DESC LIMIT 1`, op.invocationArgs(pin.ID, m.Name, pin.Revision, pq.Array(a.consumerTargets))...).Scan(&m.Alias)
		if err != nil {
			return pub, missing(err)
		}
	}
	pub, err = op.invocationTarget(m.Alias, action)
	if err != nil {
		return pub, err
	}
	var raw []byte
	var status string
	var count int
	err = op.row(`SELECT b.binding_id,b.revision,b.publication_revision,b.dispatch_policy,b.status,to_jsonb(c)-'workspace_id'-'project_id',
 ARRAY(SELECT bm.agent_id FROM gateway_binding_members bm JOIN gateway_publication_members live
 ON (live.workspace_id,live.project_id,live.publication_id,live.revision,live.agent_id)=(bm.workspace_id,bm.project_id,bm.publication_id,$7,bm.agent_id)
 WHERE (bm.workspace_id,bm.project_id,bm.access_client_id,bm.binding_id,bm.binding_revision)=
 (b.workspace_id,b.project_id,b.access_client_id,b.binding_id,b.revision) ORDER BY bm.position),
 (SELECT count(*) FROM gateway_binding_revisions other WHERE other.workspace_id=$1 AND other.project_id=$2 AND other.access_client_id=$3
 AND other.publication_id=$4 AND other.is_default AND other.status='enabled')
 FROM gateway_binding_revisions b JOIN gateway_publication_revisions r ON
 (r.workspace_id,r.project_id,r.publication_id,r.revision)=(b.workspace_id,b.project_id,b.publication_id,b.publication_revision)
 JOIN gateway_contract_versions c ON (c.workspace_id,c.project_id,c.contract_id,c.version)=(r.workspace_id,r.project_id,r.contract_id,r.contract_version)
 WHERE b.workspace_id=$1 AND b.project_id=$2 AND b.access_client_id=$3 AND b.publication_id=$4
 AND CASE WHEN $5='' THEN b.is_default AND b.status='enabled' ELSE b.binding_id=$5 AND b.revision=$6 END
 FOR SHARE OF b`, op.invocationArgs(pub.id, pin.ID, pin.Revision, pub.Revision)...).Scan(&pub.pin.ID, &pub.pin.Revision, &pub.Revision, &pub.dispatchPolicy, &status, &raw, pq.Array(&pub.members), &count)
	if err == sql.ErrNoRows {
		if pin.ID != "" {
			return pub, errBindingRevision
		}
		return pub, errForbidden
	}
	if err != nil {
		return pub, err
	}
	if pin.ID == "" && count != 1 {
		return pub, errConflict
	}
	if status != "enabled" && !(task != "" && status == "retired") {
		return pub, errBindingRevision
	}
	if a.parentProjectID != "" {
		if pub.Target.Type != "agent" || len(pub.members) != 1 || pub.members[0] != pub.Target.ID ||
			child.Pin != pub.pin || child.PublicationID != pub.id || child.PublicationRevision != pub.Revision ||
			child.Alias != pub.Alias || status != "enabled" {
			return pub, errChildUnconfigured
		}
		pub.epoch = a.subprojectEpoch
		pub.dispatchPolicy = "require-online"
		pub.inheritedID, pub.inheritedRevision = child.RequirementID, child.RequirementRevision
	}
	if len(pub.members) == 0 {
		return pub, errNotFound
	}
	pub.Contract = PublicationContract{}
	if err = json.Unmarshal(raw, &pub.Contract); err != nil {
		return pub, err
	}
	if err = op.checkInvocationResources(pub.pin, task != ""); err != nil {
		return pub, err
	}
	if m.ManifestHash != "" {
		err = op.checkInvocationManifest(m, pub.pin)
	}
	return pub, err
}

func (op *operation) checkInvocationResources(pin reviewPin, existing bool) error {
	rows, err := op.rows(`SELECT v.status FROM gateway_binding_resources br
 JOIN gateway_registration_resource_revisions v ON (v.workspace_id,v.project_id,v.resource_id,v.revision)=
 (br.workspace_id,br.project_id,br.project_resource_id,br.resource_revision)
 WHERE br.workspace_id=$1 AND br.project_id=$2 AND br.access_client_id=$3 AND br.binding_id=$4 AND br.binding_revision=$5
 ORDER BY v.resource_id FOR SHARE OF v`, op.invocationArgs(pin.ID, pin.Revision)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		if err = rows.Scan(&status); err != nil {
			return err
		}
		if status != "enabled" && !(existing && status == "retired") {
			return errBindingRevision
		}
	}
	return rows.Err()
}

func (op *operation) checkInvocationManifest(m invocationMessage, pin reviewPin) error {
	var raw, contract, pins []byte
	var b consumerBinding
	err := op.row(`SELECT m.manifest_index,r.requirement_hash,b.contract_snapshot,
 coalesce((SELECT jsonb_object_agg(rr.kind||':'||rr.namespace||'.'||rr.name,v.content_hash)
 FROM gateway_binding_resources br JOIN gateway_registration_resources rr ON
 (rr.workspace_id,rr.project_id,rr.id)=(br.workspace_id,br.project_id,br.project_resource_id)
 JOIN gateway_registration_resource_revisions v ON
 (v.workspace_id,v.project_id,v.resource_id,v.revision)=(rr.workspace_id,rr.project_id,rr.id,br.resource_revision)
 WHERE (br.workspace_id,br.project_id,br.access_client_id,br.binding_id,br.binding_revision)=($1,$2,$3,$5,$6)),'{}')
 FROM gateway_client_manifests m JOIN gateway_binding_revisions b USING(workspace_id,project_id,access_client_id)
 JOIN gateway_requirement_revisions r ON (r.workspace_id,r.project_id,r.access_client_id,r.requirement_id,r.revision)=
 (b.workspace_id,b.project_id,b.access_client_id,b.requirement_id,b.requirement_revision)
 WHERE m.workspace_id=$1 AND m.project_id=$2 AND m.access_client_id=$3 AND m.manifest_hash=$4
 AND b.binding_id=$5 AND b.revision=$6`, op.invocationArgs(m.ManifestHash, pin.ID, pin.Revision)...).Scan(&raw, &b.hash, &contract, &pins)
	if err != nil {
		return missing(err)
	}
	index, err := regObject(raw)
	if err != nil {
		return err
	}
	if b.contract, err = regObject(contract); err != nil {
		return err
	}
	if b.resources, err = regObject(pins); err != nil {
		return err
	}
	resources := map[string]crObject{}
	for _, v := range array(index, "resources") {
		r, ok := v.(crObject)
		if !ok {
			return errBindingRevision
		}
		resources[regString(r, "kind")+":"+regString(r, "name")] = r
	}
	for _, v := range array(index, "agents") {
		d, ok := v.(crObject)
		if !ok || d["name"] != m.Name || !b.matchesResources(d, resources) {
			continue
		}
		if d["bindingId"] == nil {
			if d["requirementHash"] == b.hash {
				return nil
			}
		} else if d["bindingId"] == pin.ID && reviewNumber(d, "bindingRevision") == pin.Revision && (d["requirementHash"] == b.hash || b.matchesExport(d) || b.hash == regDigest(without(d, "bindingId", "bindingRevision", "requirementHash"))) {
			return nil
		}
	}
	return errBindingRevision
}
