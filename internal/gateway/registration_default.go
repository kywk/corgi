package gateway

// A default is an explicit routing decision. Enabling a second revision
// cannot divert a standard-protocol caller from the reviewed default.
func (q *reviewRequest) defaultBinding(pin reviewPin, action string) (crObject, error) {
	set := action == "set_default"
	result, err := q.exec(`UPDATE gateway_binding_revisions b SET is_default=$6
 WHERE `+regScope+` AND binding_id=$4 AND revision=$5 AND status='enabled'
 AND is_default<>$6 AND (NOT $6 OR NOT EXISTS(
 SELECT FROM gateway_binding_revisions other
 WHERE (other.workspace_id,other.project_id,other.access_client_id,other.publication_id)
 =(b.workspace_id,b.project_id,b.access_client_id,b.publication_id) AND other.is_default))`,
		q.regArgs(pin.ID, pin.Revision, set)...)
	if err != nil {
		return nil, err
	}
	if n, err := result.RowsAffected(); err != nil {
		return nil, err
	} else if n != 1 {
		return nil, errReviewConflict
	}
	impact, err := q.reviewImpact(pin.ID, pin.Revision, false)
	if err != nil {
		return nil, err
	}
	out := crObject{"revision": pin.Revision, "status": "enabled", "impact": impact}
	if err = q.bindingDecision(pin, action, q.input, out); err != nil {
		return nil, err
	}
	_, err = q.advanceAvailability(q.scope.WorkspaceID)
	return out, err
}
