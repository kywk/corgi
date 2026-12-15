package gateway

import (
	"crypto/rand"
	"database/sql"
	"strings"
)

// Publish the derivative under the original logical name, but never edit
// the application or resolve a floating reference to a managed substitute.
func (op *operation) publishReviewDerivative(r storedAgentResource, d storedAgentResourceDraft, revision int64) error {
	if r.ProjectID == "" {
		return nil
	}
	var client, name string
	var declaration []byte
	err := op.row(`SELECT c.access_client_id,c.full_name,c.declaration FROM gateway_registration_decisions a
 JOIN gateway_registration_items i ON (i.workspace_id,i.project_id,i.access_client_id,i.registration_id,i.id)=(a.workspace_id,a.project_id,a.access_client_id,a.registration_id,a.item_id)
 JOIN gateway_registration_candidates c ON (c.workspace_id,c.project_id,c.access_client_id,c.id)=(i.workspace_id,i.project_id,i.access_client_id,i.candidate_id)
 WHERE a.workspace_id=$1 AND a.project_id=$2 AND a.action='derive' AND a.outcome->>'managedResourceId'=$3`, r.workspaceID, r.ProjectID, r.ResourceID).Scan(&client, &name, &declaration)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if d.Settings.Package != nil {
		return errReviewConflict
	}
	scoped := *op
	scoped.actor.WorkspaceID = r.workspaceID
	scoped.actor.ProjectID = r.ProjectID
	scoped.actor.accessClientID = client
	decl, err := regObject(declaration)
	if err != nil {
		return err
	}
	delete(decl, "version")
	if len(d.Settings.RequiredTools) > 0 {
		decl["requiredTools"] = d.Settings.RequiredTools
	} else {
		delete(decl, "requiredTools")
	}
	decl["content"] = d.Settings.TextBody
	body, err := regObject([]byte(reviewJSON(decl)))
	if err != nil {
		return err
	}
	hash := regDigest(without(body, "name", "kind", "version", "contentHash"))
	if hash == "" {
		return errReviewConflict
	}
	delete(decl, "content")
	decl["contentHash"] = hash
	item := regItem{resourceKey: resourceKey{r.Kind, name}, id: "managed", candidate: "candidate_" + rand.Text(), hash: hash, declaration: decl}
	pin, err := scoped.proposedResource(item)
	if err != nil {
		return missing(err)
	}
	if pin.Status != "" {
		return errReviewConflict
	}
	if _, err = op.exec("INSERT INTO gateway_agent_resource_blobs(sha256,size_bytes,content) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", d.TextSHA256, d.TextSizeBytes, []byte(d.Settings.TextBody)); err != nil {
		return err
	}
	res, err := op.exec(`INSERT INTO gateway_registration_candidates(workspace_id,project_id,access_client_id,id,kind,full_name,behavior_hash,declaration,text_sha256,status)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,'enabled') ON CONFLICT DO NOTHING`, scoped.regArgs(item.candidate, r.Kind, name, hash, reviewJSON(decl), d.TextSHA256)...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errReviewConflict
	}
	ns := namespaceOf(name)
	if _, err = op.exec(`INSERT INTO gateway_registration_resources(workspace_id,project_id,id,namespace,kind,name)
 VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, r.workspaceID, r.ProjectID, pin.ID, ns, r.Kind, strings.TrimPrefix(name, ns+".")); err != nil {
		return err
	}
	_, err = op.exec(`INSERT INTO gateway_registration_resource_revisions(workspace_id,project_id,source_client_id,resource_id,revision,candidate_id,content_hash,managed_resource_id,managed_revision,status)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,'enabled')`, scoped.regArgs(pin.ID, pin.Revision, item.candidate, hash, r.ResourceID, revision)...)
	return err
}
