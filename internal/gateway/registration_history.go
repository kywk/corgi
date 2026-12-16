package gateway

import (
	"database/sql"
	"time"
)

// Combined approvals also write version decisions. Only standalone management
// outcomes carry status. Match the exact approved version, never a name.
func (q *reviewRequest) history() ([]crObject, error) {
	canTest := q.can("registration.test", q.scope)
	rows, err := q.rows(`WITH decisions AS (
 SELECT item_id,actor_id,created_at,action,expected_revision,outcome
 FROM gateway_registration_decisions WHERE `+regScope+` AND registration_id=$4
 ), events AS (
 SELECT item_id,actor_id,created_at,action,expected_revision,'item' AS target,outcome->>'evidenceId' AS evidence,outcome->>'dispatchPolicy' AS dispatch FROM decisions
 UNION ALL
 SELECT d.item_id,b.actor_id,b.created_at,b.action,b.binding_revision,'binding',b.evidence_id,NULL
 FROM decisions d JOIN gateway_binding_decisions b
 ON b.workspace_id=$1 AND b.project_id=$2 AND b.access_client_id=$3
 AND b.binding_id=d.outcome->>'bindingId' AND b.binding_revision=(d.outcome->>'bindingRevision')::bigint
 WHERE d.action='approve' AND (b.outcome ? 'status' OR b.action='retire')
 UNION ALL
 SELECT DISTINCT d.item_id,r.actor_id,r.created_at,r.action,r.resource_revision,'resource',NULL,NULL
 FROM decisions d JOIN gateway_registration_resource_revisions v
 ON v.workspace_id=$1 AND v.project_id=$2 AND v.source_client_id=$3
 AND v.resource_id=d.outcome->>'candidateId' AND v.revision=(d.outcome->>'candidateRevision')::bigint
 JOIN gateway_registration_items i ON i.workspace_id=$1 AND i.project_id=$2 AND i.access_client_id=$3
 AND i.registration_id=$4 AND i.id=d.item_id AND i.candidate_id=v.candidate_id
 JOIN gateway_registration_resource_decisions r ON (r.workspace_id,r.project_id,r.resource_id,r.resource_revision)
 =(v.workspace_id,v.project_id,v.resource_id,v.revision)
 WHERE d.action='approve' AND r.outcome ? 'status' AND r.created_at>=d.created_at
 )
 SELECT item_id,actor_id,created_at,action,expected_revision,target,evidence,dispatch
 FROM events ORDER BY created_at,item_id,action,actor_id`, q.regArgs(q.reg)...)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (crObject, error) {
		var item, actor, action, target string
		var at time.Time
		var revision int64
		var ev, dispatch sql.NullString
		if err := row.Scan(&item, &actor, &at, &action, &revision, &target, &ev, &dispatch); err != nil {
			return nil, err
		}
		x := crObject{"itemId": item, "actorId": actor, "createdAt": at.UTC(), "action": action, "target": target, "revision": revision}
		if dispatch.Valid {
			x["dispatchPolicy"] = dispatch.String
		}
		if ev.Valid && canTest {
			x["evidenceId"] = ev.String
		}
		return x, nil
	})
}

func (q *reviewRequest) bindingDefaults(x crObject) error {
	if x["bindingId"] == nil {
		return nil
	}
	var current bool
	var id sql.NullString
	var revision sql.NullInt64
	err := q.row(`SELECT b.is_default,d.binding_id,d.revision FROM gateway_binding_revisions b
 LEFT JOIN gateway_binding_revisions d ON (d.workspace_id,d.project_id,d.access_client_id,d.publication_id)
 =(b.workspace_id,b.project_id,b.access_client_id,b.publication_id) AND d.is_default AND d.status='enabled'
 WHERE b.workspace_id=$1 AND b.project_id=$2 AND b.access_client_id=$3 AND b.binding_id=$4 AND b.revision=$5`,
		q.regArgs(x["bindingId"], x["bindingRevision"])...).Scan(&current, &id, &revision)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	x["isDefault"] = current
	if id.Valid {
		x["defaultBinding"] = reviewPin{id.String, revision.Int64}
	}
	return nil
}

func (q *reviewRequest) reviewHistory(out crObject, items []crObject) error {
	history, err := q.history()
	if err != nil {
		return err
	}
	out["history"] = history
	if !q.can("registration.test", q.scope) {
		return nil
	}
	trials, err := q.savedTrials("")
	if err != nil {
		return err
	}
	out["trials"] = trials
	byID := map[string]crObject{}
	for _, x := range items {
		byID[regString(x, "itemId")] = x
	}
	// A first approval advances the item once without changing its evidence.
	approved := map[string]string{}
	for _, event := range history {
		id := regString(event, "itemId")
		if event["action"] == "approve" && reviewNumber(event, "revision")+1 == reviewNumber(byID[id], "revision") {
			approved[id] = regString(event, "evidenceId")
		}
	}
	// A failed retry supersedes a previous pass. Keep older evidence in history.
	for _, trial := range trials {
		for _, result := range trial["results"].([]crObject) {
			id := regString(result, "itemId")
			x := byID[id]
			if x == nil {
				continue
			}
			delete(byID, id)
			if result["passed"] != true || trial["evidenceId"] == nil || !trial["expiresAt"].(time.Time).After(q.now) ||
				reviewNumber(result, "policyRevision") != q.project.PolicyVersion {
				continue
			}
			switch x["status"] {
			case "testing":
				if result["itemRevision"] != x["revision"] && approved[id] != trial["evidenceId"] {
					continue
				}
			case "approved", "enabled", "disabled":
			default:
				continue
			}
			x["evidenceId"] = trial["evidenceId"]
			x["evidenceExpiresAt"] = trial["expiresAt"]
		}
	}
	return nil
}
