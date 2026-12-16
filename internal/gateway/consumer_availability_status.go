package gateway

import "database/sql"

var errTargetInaccessible = &apiError{404, "target_inaccessible", "Target inaccessible"}

// Publication switches guard admission independently of the binding snapshot.
// Empty action checks availability within the grant without requiring invoke.
func (op *operation) checkPublishedAvailability(alias, action string) error {
	a := op.actor
	if !publicationAlias.MatchString(alias) || !a.allowsTarget(alias) {
		return errTargetInaccessible
	}
	var active, enabled, published, eligible bool
	err := op.row(`SELECT j.status='active',COALESCE(sw.enabled,true),p.enabled,`+eligiblePublicationMember+publicationScope+`
 AND j.status<>'archived'`, a.WorkspaceID, a.ProjectID, alias).Scan(&active, &enabled, &published, &eligible)
	if err == sql.ErrNoRows {
		return errTargetInaccessible
	}
	if err != nil {
		return err
	}
	var code string
	switch {
	case !active:
		code = "project_suspended"
	case action != "" && !a.allows(action, alias):
		code = "action_denied"
	case !enabled:
		code = "target_disabled"
	case !published:
		code = "unpublished"
	case !eligible:
		code = "no_eligible_member"
	default:
		return nil
	}
	return &apiError{403, code, "Published target unavailable"}
}
