package gateway

import (
	"encoding/json"
	"net/http"
)

const workbenchRehearsalFields = `workspace_id,project_id,id,target_type,target_id,publication_revision,
	strategy,fault,status,reason_code,requested_by,created_at`

func (r *workbenchRehearsalSummary) scanFields() []any {
	r.Kind = "rehearsal"
	return []any{&r.WorkspaceID, &r.ProjectID, &r.ID, &r.Target.Type, &r.Target.ID, &r.PublicationRevision,
		&r.Strategy, &r.Fault, &r.Status, &r.ReasonCode, &r.RequestedBy, &r.CreatedAt}
}

func scanWorkbenchRehearsal(row scanner) (workbenchRehearsalRun, error) {
	var run workbenchRehearsalRun
	var raw []byte
	if err := row.Scan(append(run.scanFields(), &raw)...); err != nil {
		return run, missing(err)
	}
	asUTC(&run.CreatedAt)
	return run, json.Unmarshal(raw, &run.Candidates)
}

func getWorkbenchRehearsal(op *operation) (reply, error) {
	scope, _, err := op.workbenchRehearsalScope(false)
	if err != nil {
		return reply{}, err
	}
	if _, err := eventQueryValues(op.request.URL.RawQuery); err != nil {
		return reply{}, err
	}
	id := op.request.PathValue("run_id")
	if !validID(id) {
		return reply{}, invalid("Invalid rehearsal run ID")
	}
	run, err := scanWorkbenchRehearsal(op.row(`SELECT `+workbenchRehearsalFields+`,candidates FROM gateway_workbench_rehearsal_runs
		WHERE workspace_id=$1 AND project_id=$2 AND id=$3`, scope.WorkspaceID, scope.ProjectID, id))
	return respond(http.StatusOK, run), err
}

func listWorkbenchRehearsals(op *operation) (reply, error) {
	scope, _, err := op.workbenchRehearsalScope(false)
	if err != nil {
		return reply{}, err
	}
	query, err := eventQueryValues(op.request.URL.RawQuery, "limit", "before_run_id")
	if err != nil {
		return reply{}, err
	}
	limit, err := releasePageLimit(op)
	if err != nil {
		return reply{}, err
	}
	cursor := query.Get("before_run_id")
	if query.Has("before_run_id") && !validID(cursor) {
		return reply{}, invalid("Invalid rehearsal run cursor")
	}
	rows, err := op.rows(`SELECT `+workbenchRehearsalFields+` FROM gateway_workbench_rehearsal_runs
		WHERE workspace_id=$1 AND project_id=$2 AND ($3='' OR (created_at,id)<(
			SELECT created_at,id FROM gateway_workbench_rehearsal_runs WHERE workspace_id=$1 AND project_id=$2 AND id=$3))
		ORDER BY created_at DESC,id DESC LIMIT $4`, scope.WorkspaceID, scope.ProjectID, cursor, limit+1)
	if err != nil {
		return reply{}, err
	}
	runs, err := collect(rows, func(row scanner) (workbenchRehearsalSummary, error) {
		var run workbenchRehearsalSummary
		err := row.Scan(run.scanFields()...)
		asUTC(&run.CreatedAt)
		return run, err
	})
	if err != nil {
		return reply{}, err
	}
	out := struct {
		Runs   []workbenchRehearsalSummary `json:"runs"`
		Before string                      `json:"next_before_run_id,omitempty"`
	}{Runs: runs}
	if len(runs) > limit {
		out.Runs, out.Before = runs[:limit], runs[limit-1].ID
	}
	return respond(http.StatusOK, out), nil
}
