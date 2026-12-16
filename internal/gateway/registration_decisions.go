package gateway

import (
	"errors"
	"slices"
	"strings"

	"github.com/lib/pq"
)

func (q *reviewRequest) transition(i regItem, state string) error {
	res, err := q.exec("UPDATE gateway_registration_items SET status=$7,revision=revision+1 WHERE "+regScope+" AND registration_id=$4 AND id=$5 AND revision=$6", q.regArgs(q.reg, i.id, i.revision, state)...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errReviewConflict
	}
	_, err = q.exec("UPDATE gateway_registration_candidates SET status=$5,revision=revision+1 WHERE "+regScope+" AND id=$4", q.regArgs(i.candidate, state)...)
	return err
}
func (q *reviewRequest) record(i regItem, s crObject, action string, out crObject) error {
	_, err := q.exec(`INSERT INTO gateway_registration_decisions(workspace_id,project_id,access_client_id,registration_id,item_id,actor_id,operation_id,expected_revision,action,reason,outcome)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, q.regArgs(q.reg, i.id, q.actor.Actor.ID, q.operationID, i.revision, action, s["reason"], reviewJSON(out))...)
	return err
}

// Topological order is independent of request order. Savepoints keep a
// rejected component from rolling back an unrelated successful decision.
func (q *reviewRequest) ordered() ([]crObject, error) {
	selections := map[string]crObject{}
	keys := map[resourceKey]regItem{}
	for _, i := range q.items {
		keys[i.resourceKey] = i
	}
	for _, raw := range array(q.input, "items") {
		s := raw.(crObject)
		id := regString(s, "itemId")
		if selections[id] != nil || strings.TrimSpace(regString(s, "reason")) == "" {
			return nil, invalid("Duplicate item or empty reason")
		}
		selections[id] = s
	}
	var ordered []crObject
	var add func(regItem)
	add = func(i regItem) {
		s := selections[i.id]
		if s == nil {
			return
		}
		delete(selections, i.id)
		if i.kind == "skill" || i.kind == "harness" {
			add(keys[resourceKey{"namespace", namespaceOf(i.name)}])
		}
		for _, field := range []string{"requiredSkills", "harnesses"} {
			kind := "skill"
			if field == "harnesses" {
				kind = "harness"
			}
			for _, raw := range array(i.declaration, field) {
				name, _ := reviewRef(raw)
				add(keys[resourceKey{kind, name}])
			}
		}
		ordered = append(ordered, s)
	}
	for _, i := range q.items {
		add(i)
	}
	if len(selections) > 0 {
		return nil, errNotFound
	}
	return ordered, nil
}
func (q *reviewRequest) decisions() (crObject, error) {
	order, err := q.ordered()
	if err != nil {
		return nil, err
	}
	var failed error
	success := false
	out := []crObject{}
	for _, s := range order {
		if _, err = q.exec("SAVEPOINT review_item"); err != nil {
			return nil, err
		}
		i, err := q.selected(s)
		var view crObject
		if err == nil {
			view, err = q.decideItem(i, s)
		}
		if err != nil {
			var fault *apiError
			if !errors.As(err, &fault) {
				return nil, err
			}
			if failed == nil {
				failed = err
			}
			if _, err = q.exec("ROLLBACK TO SAVEPOINT review_item"); err != nil {
				return nil, err
			}
			view = reviewItemView(i)
			view["error"] = regProblem(fault.Code)
		} else {
			success = true
		}
		if _, err = q.exec("RELEASE SAVEPOINT review_item"); err != nil {
			return nil, err
		}
		out = append(out, view)
	}
	if !success {
		return nil, failed
	}
	return crObject{"registrationId": q.reg, "items": out}, nil
}
func (q *reviewRequest) decideItem(i regItem, s crObject) (crObject, error) {
	action := regString(s, "action")
	if s["dispatchPolicy"] != nil && (i.kind != "agent" || (action != "approve" && action != "approve_and_enable")) {
		return nil, invalid("Dispatch policy requires agent approval")
	}
	state := ""
	out := crObject{}
	switch action {
	case "review":
		if i.status != "pending_review" && i.status != "submitted" {
			return nil, errReviewConflict
		}
		state = "reviewing"
	case "reject", "request_changes":
		if i.status != "reviewing" && i.status != "testing" {
			return nil, errReviewConflict
		}
		state = "rejected"
		if action == "request_changes" {
			state = "changes_requested"
		}
	case "reopen":
		if i.status != "rejected" {
			return nil, errReviewConflict
		}
		state = "reviewing"
	case "assign_namespace":
		if i.kind != "namespace" || !slices.Contains([]string{"pending_review", "reviewing"}, i.status) {
			return nil, errReviewConflict
		}
		if err := q.assignNamespace(i, s); err != nil {
			return nil, err
		}
		state = "enabled"
		out = without(s, "reason")
	case "derive":
		if !slices.Contains([]string{"agent", "skill", "harness"}, i.kind) || !slices.Contains([]string{"reviewing", "testing"}, i.status) {
			return nil, errReviewConflict
		}
		plans, err := q.plans(i, s)
		if err != nil {
			return nil, err
		}
		out = plans[0].projectDraft()
		state = "reviewing"
		if i.kind != "agent" {
			id, err := q.deriveResource(i)
			if err != nil {
				return nil, err
			}
			out["managedResourceId"] = id
			out["draftRevision"] = 1
			state = "changes_requested"
		}
	case "approve", "approve_and_enable":
		if i.status != "testing" || i.kind == "namespace" {
			return nil, errReviewConflict
		}
		return q.approve(i, s)
	default:
		return nil, invalid("Invalid decision")
	}
	if err := q.record(i, s, action, out); err != nil {
		return nil, err
	}
	if err := q.transition(i, state); err != nil {
		return nil, err
	}
	i.status = state
	i.revision++
	view := reviewItemView(i)
	if id := out["managedResourceId"]; id != nil {
		view["suggestion"] = id
	}
	return view, nil
}
func (q *reviewRequest) assignNamespace(i regItem, s crObject) error {
	if !q.can("resource.manage", q.scope) {
		return errRegistrationDenied
	}
	if exists, _, _, err := q.namespaceRights(i.name); err != nil {
		return err
	} else if exists {
		return errReviewConflict
	}
	res, err := q.exec("INSERT INTO gateway_registration_namespaces(workspace_id,project_id,name,owner_id) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING", q.scope.WorkspaceID, q.scope.ProjectID, i.name, s["ownerId"])
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errReviewConflict
	}
	for _, client := range reviewSet(reviewStrings(s, "submitters")) {
		res, err := q.exec(`INSERT INTO gateway_namespace_grants(workspace_id,project_id,namespace,access_client_id,can_submit,can_reference)
 SELECT workspace_id,project_id,$3,access_client_id,true,true FROM gateway_access_client_projects WHERE workspace_id=$1 AND project_id=$2 AND access_client_id=$4 AND enabled`, q.scope.WorkspaceID, q.scope.ProjectID, i.name, client)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return errNotFound
		}
	}
	return nil
}
func (q *reviewRequest) deriveResource(i regItem) (string, error) {
	if !q.can("resource.manage", q.scope) || !q.can("resource.export", q.scope) {
		return "", errRegistrationDenied
	}
	var text string
	if err := q.row(`SELECT convert_from(b.content,'UTF8') FROM gateway_registration_candidates c JOIN gateway_agent_resource_blobs b ON b.sha256=c.text_sha256 WHERE `+regScope+" AND id=$4", q.regArgs(i.candidate)...).Scan(&text); err != nil {
		return "", missing(err)
	}
	id, err := randomID("agent-resource-")
	if err != nil {
		return "", err
	}
	settings := AgentResourceSettings{Slug: strings.TrimPrefix(i.name, namespaceOf(i.name)+"."), Name: i.name, TextBody: text, RequiredTools: reviewStrings(i.declaration, "requiredTools"), ContentFormat: "text/plain"}
	if err := settings.validate(i.kind); err != nil {
		return "", err
	}
	if _, err := q.exec("INSERT INTO gateway_agent_resources(id,workspace_id,project_id,kind,created_at) VALUES($1,$2,$3,$4,$5)", id, q.scope.WorkspaceID, q.scope.ProjectID, i.kind, q.now); err != nil {
		return "", err
	}
	draft := storedAgentResourceDraft{AgentResourceDraft: AgentResourceDraft{ResourceID: id, DraftVersion: 1, Author: q.actor.Actor, ReviewRequired: true}, editorIDs: []string{}}
	draft.replaceSettings(settings, "registration", q.now)
	return id, q.saveAgentResourceDraft(draft)
}

func (q *reviewRequest) reviewers(i regItem, hash, evidence string) ([]string, error) {
	rows, err := q.rows(`SELECT actor_id,outcome->>'config',ARRAY(SELECT jsonb_array_elements_text(outcome->'groups'))
 FROM gateway_registration_decisions WHERE `+regScope+` AND registration_id=$4 AND item_id=$5 AND action='approve'
 AND outcome->>'hash'=$6 AND outcome->>'evidenceId'=$7 ORDER BY created_at`, q.regArgs(q.reg, i.id, hash, evidence)...)
	if err != nil {
		return nil, err
	}
	type approval struct {
		id, config string
		groups     []string
	}
	a, err := collect(rows, func(s scanner) (approval, error) {
		var x approval
		err := s.Scan(&x.id, &x.config, pq.Array(&x.groups))
		return x, err
	})
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, v := range a {
		ok, err := q.reviewAuthorityActive(v.id, "registration.decide", q.scope, "", v.config, v.groups)
		if err != nil {
			return nil, err
		}
		if ok && v.config != "" && !slices.Contains(ids, v.id) {
			ids = append(ids, v.id)
		}
	}
	return ids, nil
}
func (q *reviewRequest) approve(i regItem, s crObject) (crObject, error) {
	enable := s["action"] == "approve_and_enable"
	gate := Gate("resource.manage")
	if i.kind == "agent" || i.kind == "retirement" {
		gate = "binding.manage"
	}
	if (enable || i.kind == "retirement") && !q.can(gate, q.scope) {
		return nil, errRegistrationDenied
	}
	if q.project.Status != "active" {
		return nil, errRegistrationDenied
	}
	var editor bool
	err := q.row("SELECT EXISTS(SELECT FROM gateway_registration_decisions WHERE "+regScope+" AND registration_id=$4 AND item_id=$5 AND actor_id=$6 AND action='derive')", q.regArgs(q.reg, i.id, q.actor.Actor.ID)...).Scan(&editor)
	if err != nil {
		return nil, err
	}
	if editor {
		return nil, errRegistrationDenied
	}
	ev, p, err := q.evidence(i, s, false)
	if err != nil {
		return nil, err
	}
	auth, err := q.captureAgentResourcePolicyAuthority()
	if err != nil {
		return nil, err
	}
	hash := p.hash()
	ids, err := q.reviewers(i, hash, ev.id)
	if err != nil {
		return nil, err
	}
	if slices.Contains(ids, q.actor.Actor.ID) {
		return nil, errRegistrationDenied
	}
	out := crObject{"hash": hash, "evidenceId": ev.id, "config": auth.LDAPConfigID, "groups": append([]string{}, auth.LDAPGroups...), "candidateId": p.ID, "candidateRevision": p.Revision}
	if i.kind == "agent" {
		out["dispatchPolicy"] = p.Policy["dispatchPolicy"]
	}
	if p.Dual && len(ids) == 0 {
		if err := q.record(i, s, "approve", out); err != nil {
			return nil, err
		}
		if err := q.transition(i, "testing"); err != nil {
			return nil, err
		}
		i.revision++
		v := reviewItemView(i)
		v["suggestion"] = "second_review_required"
		return v, nil
	}
	state := "approved"
	if enable {
		state = "enabled"
	}
	var pin reviewPin
	switch i.kind {
	case "agent":
		pin, err = q.freezeBinding(p)
		if err != nil {
			return nil, err
		}
		out["bindingId"] = pin.ID
		out["bindingRevision"] = pin.Revision
		if err = q.bindingEvidence(pin, ev, p); err != nil {
			return nil, err
		}
		if err = q.bindingDecision(pin, "approve", s, out); err != nil {
			return nil, err
		}
		if enable {
			if err = q.setBinding(pin, state); err != nil {
				return nil, err
			}
			if err = q.bindingDecision(pin, "enable", s, out); err != nil {
				return nil, err
			}
		}
	case "retirement":
		pin = reviewPin{i.name, reviewNumber(i.declaration, "bindingRevision")}
		state = "retired"
		if err = q.setBinding(pin, state); err != nil {
			return nil, err
		}
		if err = q.updateApproved(pin, false, state); err != nil {
			return nil, err
		}
		if err = q.bindingDecision(pin, "retire", s, out); err != nil {
			return nil, err
		}
	case "skill", "harness":
		var existing string
		if err = q.row("SELECT status FROM gateway_registration_resource_revisions WHERE workspace_id=$1 AND project_id=$2 AND resource_id=$3 AND revision=$4 FOR UPDATE", q.scope.WorkspaceID, q.scope.ProjectID, p.ID, p.Revision).Scan(&existing); err != nil {
			return nil, missing(err)
		}
		if existing == "disabled" || existing == "retired" || existing == "revoked" {
			return nil, errReviewConflict
		}
		if existing == "enabled" {
			state = "enabled"
		}
		if err = q.setResource(p.ID, p.Revision, state); err != nil {
			return nil, err
		}
		if err = q.resourceDecision(p.ID, p.Revision, "approve", s, out); err != nil {
			return nil, err
		}
		if enable {
			if err = q.resourceDecision(p.ID, p.Revision, "enable", s, out); err != nil {
				return nil, err
			}
		}
	}
	if err = q.record(i, s, "approve", out); err != nil {
		return nil, err
	}
	if enable && i.kind != "retirement" {
		if err = q.record(i, s, "enable", out); err != nil {
			return nil, err
		}
	}
	if err = q.transition(i, state); err != nil {
		return nil, err
	}
	if _, err = q.advanceAvailability(q.scope.WorkspaceID); err != nil {
		return nil, err
	}
	i.status = state
	i.revision++
	v := reviewItemView(i)
	if pin.ID != "" {
		v["bindingId"] = pin.ID
		v["bindingRevision"] = pin.Revision
	} else {
		v["suggestion"] = p.ID
	}
	return v, nil
}
func (q *reviewRequest) bindingEvidence(pin reviewPin, ev reviewEvidence, p reviewPlan) error {
	_, err := q.exec(`INSERT INTO gateway_binding_evidence(workspace_id,project_id,access_client_id,binding_id,binding_revision,id,candidate_hash,case_versions,policy_snapshot,actor_id,passed,result,expires_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,true,$11,$12) ON CONFLICT DO NOTHING`, q.regArgs(pin.ID, pin.Revision, ev.id, p.hash(), reviewJSON(ev.cases), reviewJSON(p.Policy), ev.actor, reviewJSON(ev.result[p.Item.id]), ev.expires)...)
	return err
}
