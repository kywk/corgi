package gateway

import "net/url"

func (op *operation) operationsReadScope(q url.Values, action string) (Scope, error) {
	if q.Has("workbench_project_id") || q.Has("workbench_workspace_id") {
		return op.reportScope(q, action)
	}
	return op.queryScope()
}
