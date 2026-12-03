package gateway

import (
	"fmt"
	"net/url"
)

type operationsScope struct {
	Scope
	workbench *Scope
}

// Existing routes take legacy scope IDs. Explicit Workbench IDs select only
// confirmed pairs that the current Gateway grants can read.
func (op *operation) queryOperationsScope(q url.Values) (operationsScope, error) {
	if !q.Has("workbench_project_id") && !q.Has("workbench_workspace_id") {
		scope, err := op.queryScope()
		return operationsScope{Scope: scope}, err
	}
	selected := Scope{ProjectID: q.Get("workbench_project_id"), WorkspaceID: q.Get("workbench_workspace_id")}
	if q.Has("project_id") || q.Has("workspace_id") ||
		q.Has("workbench_project_id") && (len(q["workbench_project_id"]) != 1 || !validID(selected.ProjectID)) ||
		q.Has("workbench_workspace_id") && (len(q["workbench_workspace_id"]) != 1 || !validID(selected.WorkspaceID)) {
		return operationsScope{}, invalid("Provide one valid operations scope")
	}
	scope := operationsScope{workbench: &selected}
	args := []any{}
	access := op.operationsScopeFilter(scope, "m.legacy_project_id", "m.legacy_workspace_id", &args)
	var workspaceID string
	err := op.row(`SELECT m.workspace_id FROM gateway_workbench_scope_mappings m WHERE `+access+` LIMIT 1`, args...).Scan(&workspaceID)
	if err != nil {
		return operationsScope{}, missing(err)
	}
	selected.WorkspaceID = workspaceID
	return scope, nil
}

func (op *operation) operationsScopeFilter(scope operationsScope, project, workspace string, args *[]any) string {
	allowed := op.scopeFilter(project, workspace, args)
	if scope.workbench == nil {
		return allowed
	}
	*args = append(*args, scope.workbench.ProjectID, scope.workbench.WorkspaceID)
	return allowed + fmt.Sprintf(` AND EXISTS (SELECT 1 FROM gateway_workbench_scope_mappings mapped
		WHERE mapped.legacy_project_id=%s AND mapped.legacy_workspace_id=%s
		AND ($%d='' OR mapped.project_id=$%d) AND ($%d='' OR mapped.workspace_id=$%d))`,
		project, workspace, len(*args)-1, len(*args)-1, len(*args), len(*args))
}
