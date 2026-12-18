package gateway

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"regexp"
)

type spBindingChange struct {
	Name                string `json:"name"`
	PublicationID       string `json:"publicationId"`
	PublicationRevision int64  `json:"publicationRevision"`
	Enabled             bool   `json:"enabled"`
}
type spBindingRequest struct {
	child    string
	client   string
	revision int64
	changes  map[string]spBindingChange
	hash     string
	batchID  string
	activate bool
}

var spPreviewHash = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

type spBindingInput struct {
	spBindingRequest
	items []spBindingRequest
}

func spBindingDecode(r *http.Request, apply bool) (spBindingInput, error) {
	var in spBindingInput
	var raw json.RawMessage
	if err := decode(r, &raw, false); err != nil {
		return in, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	tree, err := jsonTree(decoder, 0)
	if err != nil {
		return in, invalid("Invalid binding fields")
	}
	obj, _ := tree.(crObject)
	if r.URL.RawQuery != "" {
		return in, invalid("Unexpected query parameters")
	}
	if _, batch := obj["items"]; batch {
		in.items, err = spBindingBatchDecode(obj, apply)
	} else {
		in.spBindingRequest, err = spBindingItem(obj, apply)
	}
	return in, err
}

func spBindingItem(obj crObject, apply bool) (spBindingRequest, error) {
	var in spBindingRequest
	var err error
	in.child = regString(obj, "projectId")
	revision, _ := obj["revision"].(json.Number)
	in.revision, err = revision.Int64()
	if err != nil || in.revision > 9007199254740991 {
		return in, invalid("Invalid revision")
	}
	rows := array(obj, "bindings")
	invalidBody := invalid("Invalid subproject binding request")
	if !consumerProjectID.MatchString(in.child) || in.revision < 1 || rows == nil || len(rows) > 100 {
		return in, invalidBody
	}
	if apply {
		in.hash = regString(obj, "previewHash")
		if len(rows) == 0 || !spPreviewHash.MatchString(in.hash) {
			return in, invalidBody
		}
		delete(obj, "previewHash")
	}
	if _, present := obj["accessClient"]; present {
		in.client = regString(obj, "accessClient")
		if !clientReferencePattern.MatchString(in.client) {
			return in, invalidBody
		}
		delete(obj, "accessClient")
	}
	if len(obj) != 3 {
		return in, invalidBody
	}
	in.changes = make(map[string]spBindingChange, len(rows))
	for _, row := range rows {
		item, _ := row.(crObject)
		name, id := regString(item, "name"), regString(item, "publicationId")
		number, _ := item["publicationRevision"].(json.Number)
		rev, e := number.Int64()
		enabled, ok := item["enabled"].(bool)
		if len(item) != 4 || !projectSlugPattern.MatchString(name) || !validID(id) || e != nil || rev < 1 || rev > 9007199254740991 || !ok || in.changes[name].Name != "" {
			return in, invalidBody
		}
		in.changes[name] = spBindingChange{name, id, rev, enabled}
	}
	return in, nil
}

func spBindingPreview(op *operation) (reply, error) { return op.manageSubprojectBindings(false) }
func spBindingApply(op *operation) (reply, error)   { return op.manageSubprojectBindings(true) }

func (op *operation) manageSubprojectBindings(apply bool) (reply, error) {
	w := op.request.PathValue("workspace_id")
	op.event.WorkspaceID = w
	if !spAdminCanWrite(op, w) {
		return reply{}, errForbidden
	}
	in, err := spBindingDecode(op.request, apply)
	if err != nil {
		return reply{}, err
	}
	if in.items != nil {
		// The route dispatches the rows only after this transaction releases its lock.
		op.event.Action = ""
		return reply{body: spBindingBatch{items: in.items, actor: op.actor.Actor.ID}}, nil
	}
	return op.manageBindingItem(in.spBindingRequest, apply)
}

func (op *operation) manageBindingItem(in spBindingRequest, apply bool) (reply, error) {
	w := op.event.WorkspaceID
	if op.revokedAction(op.gate.actions(), Scope{WorkspaceID: w, ProjectID: in.child}) {
		return reply{}, errProjectInaccessible
	}
	var client string
	var revision, epoch int64
	var activated, archived bool
	parent, err := op.lockBindingSource(w, in.child, apply)
	if err != nil {
		return reply{}, err
	}
	err = op.row(`SELECT s.creator_access_client_id,s.revision,s.epoch,s.activated,
 s.archived_at IS NOT NULL OR p.status='archived' OR w.status<>'active'
 FROM gateway_subprojects s JOIN gateway_projects p ON (p.workspace_id,p.id)=(s.workspace_id,s.project_id)
 JOIN gateway_workspaces w ON w.id=p.workspace_id
 JOIN gateway_subproject_epochs e ON (e.project_id,e.epoch,e.workspace_id)=(s.project_id,s.epoch,s.workspace_id)
 WHERE s.workspace_id=$1 AND s.project_id=$2 AND e.ended_at IS NULL AND p.is_subproject
 FOR UPDATE OF s,p`, w, in.child).Scan(&client, &revision, &epoch, &activated, &archived)
	if err == sql.ErrNoRows {
		return reply{}, errProjectInaccessible
	}
	if err != nil {
		return reply{}, err
	}
	op.event.ProjectID = in.child
	if in.batchID != "" && apply {
		op.event.Reason += " parent=" + parent
		op.event.PreviousRevision, op.event.Revision = revision, revision
	}
	if archived {
		return reply{}, errState
	}
	if in.revision != revision {
		return reply{}, errReviewConflict
	}
	if in.client != "" {
		client = in.client
	}
	op.event.TargetActorID = client
	grantRevision, err := op.lockBindingAccess(w, in.child, client)
	if err != nil {
		return reply{}, err
	}
	if in.batchID != "" && apply {
		if err := op.checkBindingRetry(in); err != nil {
			return reply{}, err
		}
	}
	items, err := op.subprojectBindings(w, in.child, client, []string{"*"})
	if err != nil {
		return reply{}, err
	}
	publications, err := op.bindingPublications(w, in.child)
	if err != nil {
		return reply{}, err
	}
	plans := map[string]reviewPlan{}
	hashes := map[string]string{}
	blocked := false
	used := map[string]bool{}
	for i := range items {
		b := &items[i]
		change, selected := in.changes[b.Name]
		id, on := b.PublicationID, b.configuredEnabled
		if selected {
			id, on = change.PublicationID, in.enabled(change)
			local := op.bindingScope(w, in.child, b.LocalClient)
			plan, err := local.subprojectPlan(*b, id, change.PublicationRevision, local.requireAgentModel)
			if err != nil {
				return reply{}, err
			}
			plans[b.Name] = plan
			b.missing = plan.Missing
			hashes[b.Name] = plan.hash()
		}
		if on && used[id] {
			return reply{}, errState
		}
		if on {
			used[id] = true
		}
		if selected && len(b.missing) > 0 {
			blocked = true
		}
	}
	if len(plans) != len(in.changes) {
		return reply{}, errState
	}
	view := bindingView(items, in.changes)
	hash := bindingPreviewHash(w, in.child, revision, activated, view, hashes)
	hash = crHash(reviewJSON([]any{hash, epoch, client, grantRevision}))
	out := crObject{"projectId": in.child, "revision": revision, "previewHash": hash, "bindings": view, "publications": publications}
	if in.batchID != "" {
		hash = crHash(reviewJSON([]any{hash, op.actor.Actor.ID, in.batchID, in.activate}))
		out["previewHash"], out["activated"] = hash, activated
	}
	if !apply {
		return respond(http.StatusOK, out), nil
	}
	if hash != in.hash {
		return reply{}, errReviewConflict
	}
	if blocked {
		return reply{}, errState
	}
	reason := op.event.Reason
	activated, err = op.saveSubprojectBindings(in, items, plans, activated)
	if err != nil {
		return reply{}, err
	}
	out["revision"] = revision + 1
	out["bindings"] = bindingView(items, nil)
	op.event.PreviousRevision, op.event.Revision = revision, revision+1
	op.event.ResourceID, op.event.Reason = in.child, hash
	if in.batchID != "" {
		out["activated"] = activated
		op.event.Reason = reason + " " + hash
	}
	if err = op.audit(op.event); err != nil {
		return reply{}, err
	}
	op.event.Action = ""
	var auditID string
	if err = op.row("SELECT currval(pg_get_serial_sequence('gateway_audit','id'))::text").Scan(&auditID); err != nil {
		return reply{}, err
	}
	out["auditId"] = auditID
	return respond(http.StatusOK, out), nil
}

func bindingPreviewHash(workspace, child string, revision int64, activated bool, view []crObject, hashes map[string]string) string {
	return crHash(reviewJSON([]any{workspace, child, revision, activated, view, hashes}))
}

func bindingView(items []subprojectBinding, changes map[string]spBindingChange) []crObject {
	view := make([]crObject, 0, len(items))
	for _, b := range items {
		skills := []string{}
		for _, ref := range array(b.declaration, "requiredSkills") {
			name, _ := reviewRef(ref)
			skills = append(skills, name)
		}
		row := crObject{"name": b.Name, "requirementId": b.RequirementID, "requirementRevision": b.RequirementRevision, "skills": skills, "enabled": b.configuredEnabled, "missing": b.missing}
		if b.Pin.ID != "" {
			row["bindingId"], row["bindingRevision"] = b.Pin.ID, b.Pin.Revision
			row["publicationId"], row["publicationRevision"] = b.PublicationID, b.PublicationRevision
		}
		if change, ok := changes[b.Name]; ok {
			row["proposed"] = change
		}
		view = append(view, row)
	}
	return view
}

func (op *operation) bindingPublications(w, child string) ([]crObject, error) {
	rows, err := op.rows(`SELECT p.id,p.current_revision,p.alias,r.agent_id,
 coalesce(c.settings->>'provider_id',''),coalesce(c.settings->>'model_id','')
 FROM gateway_publications p JOIN gateway_publication_revisions r ON
 (r.workspace_id,r.project_id,r.publication_id,r.revision)=(p.workspace_id,p.project_id,p.id,p.current_revision)
 JOIN gateway_publication_members m ON (m.workspace_id,m.project_id,m.publication_id,m.revision,m.agent_id)=
 (r.workspace_id,r.project_id,r.publication_id,r.revision,r.agent_id)
 LEFT JOIN gateway_release_revisions c ON c.workspace_id IS NULL AND c.project_id IS NULL
 AND c.agent_id=m.agent_id AND c.revision=m.company_revision
 WHERE p.workspace_id=$1 AND p.project_id=$2 AND p.enabled ORDER BY p.alias`, w, child)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (crObject, error) {
		var id, alias, target, provider, model string
		var rev int64
		err := row.Scan(&id, &rev, &alias, &target, &provider, &model)
		item := crObject{"publicationId": id, "publicationRevision": rev, "alias": alias, "agentId": target}
		if provider != "" && model != "" {
			item["providerId"], item["modelId"] = provider, model
		}
		return item, err
	})
}
