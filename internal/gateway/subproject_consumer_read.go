package gateway

import (
	"crypto/rand"
	"time"

	"github.com/lib/pq"
)

type consumerSubprojectSummary struct {
	ID          string `json:"id"`
	Parent      string `json:"parentProjectId"`
	External    string `json:"externalProjectId"`
	Name        string `json:"name"`
	Status      string `json:"status"`
	Revision    int64  `json:"revision"`
	Configured  int    `json:"configured"`
	Available   int    `json:"available"`
	Total       int    `json:"total"`
	Permissions struct {
		Access  bool `json:"access"`
		Create  bool `json:"createSubproject"`
		Rename  bool `json:"rename"`
		Archive bool `json:"archive"`
	} `json:"permissions"`
	names []string
}

type consumerSubprojectFilter struct {
	id, external, status, after string
	limit                       int
}

// SP1 stores unconfigured projections as suspended to block all execution.
// A suspended parent takes precedence over the pending configuration state.
// The gate has locked the parent grant. Filter access before pagination and
// intersect independently approved requirements at their exact content hash.
// A restricted caller must also see the pinned parent publication. Never
// expose its binding or treat it as a child assignment.
const consumerSubprojectQuery = `WITH visible AS (
 SELECT s.project_id,s.external_id,p.name,s.revision,s.creator_access_client_id,
 CASE WHEN s.archived_at IS NOT NULL OR p.status='archived' THEN 'ARCHIVED'
      WHEN parent.status='suspended' THEN 'SUSPENDED'
      ELSE 'PENDING_CONFIGURATION' END AS state
 FROM gateway_subprojects s
 JOIN gateway_subproject_epochs e ON (e.project_id,e.epoch,e.workspace_id)=(s.project_id,s.epoch,s.workspace_id) AND e.ended_at IS NULL
 JOIN gateway_projects p ON (p.workspace_id,p.id)=(s.workspace_id,s.project_id)
 JOIN gateway_projects parent ON (parent.workspace_id,parent.id)=(s.parent_workspace_id,s.parent_project_id)
 JOIN gateway_subproject_access a ON (a.source_workspace_id,a.access_client_id,a.project_id)=($1,$3,s.project_id)
 WHERE s.parent_workspace_id=$1 AND s.parent_project_id=$2 AND NOT a.denied AND (a.derived OR a.independent)
 AND ($4='' OR s.project_id=$4) AND ($5='' OR s.external_id=$5) AND s.project_id>$6
 FOR SHARE OF s,a,p,e
), page AS (
 SELECT * FROM visible WHERE ($7='' OR state=$7) ORDER BY project_id LIMIT $8
), approved AS (
 SELECT r.access_client_id,r.name,v.requirement_hash,v.requirement_id,v.revision
 FROM gateway_agent_requirements r
 JOIN gateway_requirement_revisions v ON (v.workspace_id,v.project_id,v.access_client_id,v.requirement_id)=
 (r.workspace_id,r.project_id,r.access_client_id,r.id)
 JOIN gateway_registration_candidates c ON (c.workspace_id,c.project_id,c.access_client_id,c.id,c.behavior_hash)=
 (v.workspace_id,v.project_id,v.access_client_id,v.candidate_id,v.requirement_hash)
 WHERE r.workspace_id=$1 AND r.project_id=$2
 AND (r.access_client_id=$3 OR r.access_client_id IN (SELECT creator_access_client_id FROM page))
 AND c.kind='agent' AND c.status IN ('approved','enabled','disabled')
), requirements AS (
 SELECT owner.access_client_id,array_agg(DISTINCT owner.name::text ORDER BY owner.name::text) AS names
 FROM approved owner JOIN approved reader ON reader.access_client_id=$3
 AND reader.name=owner.name AND reader.requirement_hash=owner.requirement_hash
 WHERE '*'=ANY($9::text[]) OR EXISTS (
 SELECT FROM gateway_binding_revisions b
 JOIN gateway_publications pub ON (pub.workspace_id,pub.project_id,pub.id)=(b.workspace_id,b.project_id,b.publication_id)
 WHERE b.workspace_id=$1 AND b.project_id=$2 AND b.access_client_id=$3
 AND b.requirement_id=reader.requirement_id AND b.requirement_revision=reader.revision
 AND b.status IN ('approved','enabled','disabled') AND pub.alias=ANY($9::text[]))
 GROUP BY owner.access_client_id
)
SELECT p.project_id,p.external_id,p.name,p.state,p.revision,r.names
FROM page p LEFT JOIN requirements r ON r.access_client_id=p.creator_access_client_id ORDER BY p.project_id`

func (op *operation) readConsumerSubprojects(f consumerSubprojectFilter) ([]consumerSubprojectSummary, error) {
	if op.actor.keyID == "" || !op.actor.hasConsumerAction("discover") {
		return nil, errForbidden
	}
	rows, err := op.rows(consumerSubprojectQuery, op.regArgs(f.id, f.external, f.after, f.status, f.limit, pq.Array(op.actor.consumerTargets))...)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (consumerSubprojectSummary, error) {
		var s consumerSubprojectSummary
		err := row.Scan(&s.ID, &s.External, &s.Name, &s.Status, &s.Revision, pq.Array(&s.names))
		s.Parent = op.actor.ProjectID
		s.Permissions.Access = true
		s.Total = len(s.names)
		return s, err
	})
}

func (op *operation) consumerSubprojectByID(id string) (consumerSubprojectSummary, error) {
	items, err := op.readConsumerSubprojects(consumerSubprojectFilter{id: id, limit: 1})
	if err != nil {
		return consumerSubprojectSummary{}, err
	}
	if len(items) == 0 {
		return consumerSubprojectSummary{}, errProjectInaccessible
	}
	return items[0], nil
}

func consumerSubprojectDetail(op *operation) (reply, error) {
	id := op.request.PathValue("childId")
	if op.request.URL.RawQuery != "" || !consumerProjectID.MatchString(id) {
		return reply{}, invalid("Invalid child request")
	}
	item, err := op.consumerSubprojectByID(id)
	if err != nil {
		return reply{}, err
	}
	agents := make([]crObject, 0, item.Total)
	now := op.now.UTC()
	until := now.Add(10 * time.Second)
	for _, name := range item.names {
		agents = append(agents, crObject{"name": name, "enabled": false, "online": "unknown", "available": false, "ready": false,
			"reason": "agent_not_configured", "observedAt": now, "onlineValidUntil": until, "statusValidUntil": until,
			"error": crObject{"code": "agent_not_configured", "message": "Agent not configured", "retryable": false, "actionRequired": "admin", "traceId": rand.Text()}})
	}
	return respond(200, struct {
		consumerSubprojectSummary
		Agents []crObject `json:"agents"`
	}{item, agents}), nil
}

func parseConsumerSubprojectPage(op *operation) (consumerSubprojectFilter, []any, error) {
	var f consumerSubprojectFilter
	q, err := eventQueryValues(op.request.URL.RawQuery, "externalProjectId", "status", "cursor", "limit")
	if err != nil {
		return f, nil, err
	}
	f.external, f.status = q.Get("externalProjectId"), q.Get("status")
	limit, err := eventPageLimit(q)
	if err != nil || limit > 100 || (q.Has("cursor") && q.Get("cursor") == "") ||
		(q.Has("externalProjectId") && !consumerExternalProjectID.MatchString(f.external)) {
		return f, nil, invalid("Invalid subproject query")
	}
	if q.Has("status") {
		switch f.status {
		case "ARCHIVED", "SUSPENDED", "AVAILABLE", "PARTIALLY_AVAILABLE", "PENDING_CONFIGURATION", "UNAVAILABLE":
		default:
			return f, nil, invalid("Invalid subproject status")
		}
	}
	a := op.actor
	binding := op.regArgs("subprojects", a.keyLineageID, a.keyID, a.consumerTargets, f.external, f.status, limit)
	cursor, err := op.readProjectResourceCursor(q.Get("cursor"), binding)
	if err != nil {
		return f, nil, err
	}
	f.after, f.limit = cursor.first, limit+1
	return f, binding, nil
}

func consumerSubprojectList(op *operation) (reply, error) {
	if !op.actor.hasConsumerAction("discover") {
		return reply{}, errForbidden
	}
	f, binding, err := parseConsumerSubprojectPage(op)
	if err != nil {
		return reply{}, err
	}
	items, err := op.readConsumerSubprojects(f)
	if err != nil {
		return reply{}, err
	}
	var next any
	if len(items) == f.limit {
		items = items[:len(items)-1]
		last := items[len(items)-1].ID
		next, err = op.projectResourceCursor(projectResourcePosition{last, op.actor.ProjectID}, binding)
		if err != nil {
			return reply{}, err
		}
	}
	return respond(200, crObject{"subprojects": items, "nextCursor": next}), nil
}
