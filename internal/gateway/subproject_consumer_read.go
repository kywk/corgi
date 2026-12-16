package gateway

import "github.com/lib/pq"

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
	workspace string
	agents    []crObject
}

type consumerSubprojectFilter struct {
	id, external, status, after string
	limit                       int
	externalIDs                 []string
}

// Lock only visible current projections. A status filter depends on live
// resource evidence, so scan in bounded pages until enough matches exist.
const consumerSubprojectQuery = `SELECT s.workspace_id,s.project_id,s.external_id,p.name,s.revision,
 a.can_rename AND s.creator_access_client_id=$3, a.can_archive
 FROM gateway_subprojects s
 JOIN gateway_subproject_epochs e ON (e.project_id,e.epoch,e.workspace_id)=(s.project_id,s.epoch,s.workspace_id) AND e.ended_at IS NULL
 JOIN gateway_projects p ON (p.workspace_id,p.id)=(s.workspace_id,s.project_id) AND p.is_subproject
 JOIN gateway_subproject_access a ON (a.source_workspace_id,a.access_client_id,a.project_id)=($1,$3,s.project_id)
 ` + currentSubprojectMapping + ` WHERE s.parent_workspace_id=$1 AND s.parent_project_id=$2
 AND NOT a.denied AND (a.derived OR a.independent)
 AND ($4='' OR s.project_id=$4) AND ($5='' OR s.external_id=$5) AND s.project_id>$6
 AND ($8::text[] IS NULL OR s.external_id=ANY($8))
 ORDER BY s.project_id LIMIT $7 FOR SHARE`

func (op *operation) readConsumerSubprojects(f consumerSubprojectFilter) ([]consumerSubprojectSummary, error) {
	a := op.actor
	if a.keyID == "" || a.parentProjectID != "" || !a.hasConsumerAction("discover") {
		return nil, errForbidden
	}
	items := make([]consumerSubprojectSummary, 0, f.limit)
	for {
		rows, err := op.rows(consumerSubprojectQuery, op.regArgs(f.id, f.external, f.after, f.limit, pq.Array(f.externalIDs))...)
		if err != nil {
			return nil, err
		}
		page, err := collect(rows, func(row scanner) (consumerSubprojectSummary, error) {
			var s consumerSubprojectSummary
			err := row.Scan(&s.workspace, &s.ID, &s.External, &s.Name, &s.Revision, &s.Permissions.Rename, &s.Permissions.Archive)
			s.Parent = a.ProjectID
			s.Permissions.Access = true
			return s, err
		})
		if err != nil {
			return nil, err
		}
		for _, s := range page {
			snapshot, err := op.subprojectAvailability(s.workspace, s.ID, a.accessClientID, a.consumerTargets)
			if err != nil {
				return nil, err
			}
			if f.status != "" && f.status != snapshot.Status {
				continue
			}
			s.setAvailability(snapshot)
			if f.id != "" {
				s.agents = snapshot.Agents
			}
			items = append(items, s)
			if len(items) == f.limit {
				return items, nil
			}
		}
		if len(page) < f.limit {
			return items, nil
		}
		f.after = page[len(page)-1].ID
	}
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
	return respond(200, struct {
		consumerSubprojectSummary
		Agents []crObject `json:"agents"`
	}{item, item.agents}), nil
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

func (s *consumerSubprojectSummary) setAvailability(snapshot subprojectSnapshot) {
	s.Status, s.Total, s.Configured, s.Available = snapshot.Status, snapshot.Total, snapshot.Configured, snapshot.Available
	if s.Status == "ARCHIVED" {
		s.Permissions.Rename, s.Permissions.Archive = false, false
	}
}

func consumerSubprojectStatuses(op *operation) (reply, error) {
	if !op.actor.hasConsumerAction("discover") {
		return reply{}, errForbidden
	}
	m, err := subprojectBody(op.request, 1)
	if err != nil {
		return reply{}, err
	}
	values := array(m, "externalProjectIds")
	if len(values) < 1 || len(values) > 100 {
		return reply{}, invalid("Expected 1 to 100 external project IDs")
	}
	ids := make([]string, len(values))
	for i, v := range values {
		ids[i], _ = v.(string)
		if !consumerExternalProjectID.MatchString(ids[i]) {
			return reply{}, invalid("Invalid external project ID")
		}
	}
	// Read each visible child once, in lock order, without opening a session.
	items, err := op.readConsumerSubprojects(consumerSubprojectFilter{externalIDs: ids, limit: len(ids)})
	if err != nil {
		return reply{}, err
	}
	visible := make(map[string]consumerSubprojectSummary, len(items))
	for _, item := range items {
		visible[item.External] = item
	}
	results := make([]crObject, len(ids))
	for i, id := range ids {
		row := crObject{"index": i}
		if item, ok := visible[id]; ok {
			row["subproject"] = item
		} else {
			row["error"] = errProjectInaccessible
		}
		results[i] = row
	}
	return respond(200, crObject{"results": results}), nil
}
