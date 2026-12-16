package gateway

import (
	"database/sql"
)

// The external ID is scoped by the source workspace and parent. Resolving
// the canonical child ID alone never confers access.
func (op *operation) handshakeSubproject(m, selector crObject) (crObject, error) {
	child, _ := projectRef(m["ref"])
	if selector != nil {
		parent, slug := projectRef(selector["parent"])
		err := op.row(`SELECT s.project_id FROM gateway_subprojects s
 JOIN gateway_projects p ON (p.workspace_id,p.id)=(s.parent_workspace_id,s.parent_project_id)
 JOIN gateway_consumers c ON (c.workspace_id,c.project_id)=(p.workspace_id,p.id) `+activeClientJoin+`
 WHERE c.lineage_id=$5 AND c.access_client_id=$6 AND c.enabled AND p.status<>'archived'
 AND 'discover'=ANY(`+effectiveActions+`)
 AND s.parent_workspace_id=$1 AND ($2='' OR p.id=$2) AND ($3='' OR p.slug=$3)
 AND s.external_id=$4 FOR SHARE OF c,cp,p`, op.actor.WorkspaceID, parent, slug, selector["externalProjectId"], op.actor.keyLineageID, op.actor.accessClientID).Scan(&child)
		if err == sql.ErrNoRows {
			return nil, errProjectInaccessible
		}
		if err != nil {
			return nil, err
		}
	}
	a, err := op.resolveSubprojectConsumer(op.actor, child)
	if err != nil {
		return nil, err
	}
	if m["source"] != "discover" {
		return nil, invalid("Subprojects require discovery")
	}
	if client := m["accessClient"]; client != nil && client != a.accessClientID {
		return nil, errClientMismatch
	}
	if !a.hasConsumerAction("discover") {
		return nil, errRegistrationDenied
	}
	op.actor = a // handshakeProject restores the original key between items.
	s, err := op.subprojectAvailability(a.WorkspaceID, child, a.accessClientID, a.consumerTargets)
	if err != nil {
		return nil, err
	}
	return crObject{"revision": max(s.revision, 1), "name": s.name, "slug": s.slug, "id": child, "parentProjectId": a.parentProjectID, "accessClient": a.accessClientID,
		"available": s.Available > 0, "agents": s.Agents, "missing": []crObject{},
		"permissions": crObject{"access": true, "createSubproject": false, "actions": a.consumerActions}}, nil
}
