package gateway

import (
	"database/sql"
	"slices"
	"strings"
)

func (q *reviewRequest) bindingDecision(pin reviewPin, action string, s, out crObject) error {
	var ev any
	if action == "approve" || action == "enable" {
		ev = s["evidenceId"]
	}
	_, err := q.exec(`INSERT INTO gateway_binding_decisions(workspace_id,project_id,access_client_id,binding_id,binding_revision,evidence_id,actor_id,operation_id,expected_revision,action,reason,outcome)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, q.regArgs(pin.ID, pin.Revision, ev, q.actor.Actor.ID, q.operationID, s["expectedRevision"], action, s["reason"], reviewJSON(out))...)
	return err
}
func (q *reviewRequest) resourceDecision(id string, rev int64, action string, s, out crObject) error {
	_, err := q.exec(`INSERT INTO gateway_registration_resource_decisions(workspace_id,project_id,resource_id,resource_revision,actor_id,operation_id,expected_revision,action,reason,outcome)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, q.scope.WorkspaceID, q.scope.ProjectID, id, rev, q.actor.Actor.ID, q.operationID, s["expectedRevision"], action, s["reason"], reviewJSON(out))
	return err
}
func (q *reviewRequest) setBinding(pin reviewPin, state string) error {
	res, err := q.exec("UPDATE gateway_binding_revisions SET status=$6,is_default=false WHERE "+regScope+" AND binding_id=$4 AND revision=$5 AND status<>'revoked' AND (status<>'retired' OR $6='revoked')", q.regArgs(pin.ID, pin.Revision, state)...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errReviewConflict
	}
	return nil
}
func (q *reviewRequest) setResource(id string, revision int64, state string) error {
	res, err := q.exec(`UPDATE gateway_registration_resource_revisions SET status=$5 WHERE workspace_id=$1 AND project_id=$2 AND resource_id=$3 AND revision=$4 AND status<>'revoked' AND (status<>'retired' OR $5='revoked')`, q.scope.WorkspaceID, q.scope.ProjectID, id, revision, state)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errReviewConflict
	}
	return nil
}
func (q *reviewRequest) action() (crObject, error) {
	action := regString(q.input, "action")
	if strings.TrimSpace(regString(q.input, "reason")) == "" {
		return nil, invalid("Reason is required")
	}
	resource := q.gate == "resource.manage"
	id := q.request.PathValue("bindingId")
	if resource {
		id = q.request.PathValue("resourceId")
	}
	rev := reviewNumber(q.input, "expectedRevision")
	pin := reviewPin{id, rev}
	var state, dispatch string
	query := `SELECT access_client_id,status,dispatch_policy FROM gateway_binding_revisions WHERE workspace_id=$1 AND project_id=$2 AND binding_id=$3 AND revision=$4 FOR UPDATE`
	if resource {
		query = `SELECT source_client_id,status,'' FROM gateway_registration_resource_revisions WHERE workspace_id=$1 AND project_id=$2 AND resource_id=$3 AND revision=$4 FOR UPDATE`
	}
	err := q.row(query, q.scope.WorkspaceID, q.scope.ProjectID, id, rev).Scan(&q.actor.accessClientID, &state, &dispatch)
	if err == sql.ErrNoRows {
		var exists bool
		if err = q.row(`SELECT CASE WHEN $4 THEN EXISTS(SELECT FROM gateway_registration_resources WHERE workspace_id=$1 AND project_id=$2 AND id=$3) ELSE EXISTS(SELECT FROM gateway_agent_bindings WHERE workspace_id=$1 AND project_id=$2 AND id=$3) END`, q.scope.WorkspaceID, q.scope.ProjectID, id, resource).Scan(&exists); err != nil {
			return nil, err
		}
		if exists {
			return nil, errReviewConflict
		}
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	if !resource && (action == "set_default" || action == "clear_default") {
		if state != "enabled" {
			return nil, errReviewConflict
		}
		return q.defaultBinding(pin, action)
	}
	allowed := map[string][]string{"enable": {"approved", "disabled"}, "disable": {"enabled"}, "retire": {"enabled", "disabled"}, "revoke": {"enabled", "disabled", "retired"}}
	if !slices.Contains(allowed[action], state) {
		return nil, errReviewConflict
	}
	next := map[string]string{"enable": "enabled", "disable": "disabled", "retire": "retired", "revoke": "revoked"}[action]
	impact, err := q.reviewImpact(id, rev, resource)
	if err != nil {
		return nil, err
	}
	out := crObject{"revision": rev, "status": next, "impact": impact}
	if action == "enable" {
		if err = q.revalidate(pin, resource, dispatch); err != nil {
			return nil, err
		}
	}
	if resource {
		if err = q.setResource(id, rev, next); err != nil {
			return nil, err
		}
		err = q.resourceDecision(id, rev, action, q.input, out)
	} else {
		if err = q.setBinding(pin, next); err != nil {
			return nil, err
		}
		err = q.bindingDecision(pin, action, q.input, out)
	}
	if err != nil {
		return nil, err
	}
	if action == "revoke" {
		if err = q.revokeExecution(impact.Tasks); err != nil {
			return nil, err
		}
	}
	if err = q.updateApproved(pin, resource, next); err != nil {
		return nil, err
	}
	_, err = q.advanceAvailability(q.scope.WorkspaceID)
	return out, err
}

const approvedReview = ` FROM gateway_registration_decisions d WHERE d.workspace_id=$1 AND d.project_id=$2 AND d.access_client_id=$3 AND d.action='approve'
 AND CASE WHEN $6 THEN d.outcome->>'candidateId'=$4 AND (d.outcome->>'candidateRevision')::bigint=$5
 ELSE d.outcome->>'bindingId'=$4 AND (d.outcome->>'bindingRevision')::bigint=$5 END`

func (q *reviewRequest) updateApproved(pin reviewPin, resource bool, next string) error {
	_, err := q.exec(`WITH affected AS (UPDATE gateway_registration_items SET status=$7,revision=revision+1 WHERE `+regScope+` AND (registration_id,id) IN
 (SELECT d.registration_id,d.item_id`+approvedReview+`) RETURNING candidate_id)
 UPDATE gateway_registration_candidates SET status=$7,revision=revision+1 WHERE `+regScope+" AND id IN (SELECT candidate_id FROM affected)", q.regArgs(pin.ID, pin.Revision, resource, next)...)
	return err
}
func (q *reviewRequest) revalidate(pin reviewPin, resource bool, dispatch string) error {
	if q.project.Status != "active" {
		return errRegistrationDenied
	}
	var itemID, hash, evidence string
	err := q.row("SELECT d.registration_id,d.item_id,d.outcome->>'hash',d.outcome->>'evidenceId'"+approvedReview+" ORDER BY d.created_at DESC LIMIT 1", q.regArgs(pin.ID, pin.Revision, resource)...).Scan(&q.reg, &itemID, &hash, &evidence)
	if err == sql.ErrNoRows {
		return errReviewEvidence
	}
	if err != nil {
		return err
	}
	if err = q.load(); err != nil {
		return err
	}
	for _, i := range q.items {
		if i.id != itemID {
			continue
		}
		ev, p, err := q.evidence(i, q.input, true)
		if err != nil {
			return err
		}
		if !resource {
			p.Policy["dispatchPolicy"] = dispatch
		}
		if p.hash() != hash {
			return errReviewEvidence
		}
		ids, err := q.reviewers(i, hash, evidence)
		if err != nil {
			return err
		}
		if len(ids) == 0 || p.Dual && len(ids) < 2 {
			return errRegistrationDenied
		}
		if !resource {
			return q.bindingEvidence(pin, ev, p)
		}
		return nil
	}
	return errReviewEvidence
}
