package gateway

import (
	"maps"
	"slices"
	"time"

	"github.com/lib/pq"
)

type workbenchDispatchOwners struct{}

func (workbenchDispatchOwners) catalog(op *operation, scope Scope) (int64, []workbenchTargetRoute, error) {
	catalog, err := op.workbenchPublishedCatalog(scope)
	if err != nil {
		return 0, nil, err
	}
	routes := make([]workbenchTargetRoute, 0, len(catalog.DirectAgentIDs)+len(catalog.Groups))
	for _, id := range catalog.DirectAgentIDs {
		routes = append(routes, workbenchTargetRoute{WorkbenchTaskTarget: WorkbenchTaskTarget{Type: "agent", ID: id}, Agents: []string{id}})
	}
	for _, id := range slices.Sorted(maps.Keys(catalog.Groups)) {
		group := catalog.Groups[id]
		routes = append(routes, workbenchTargetRoute{WorkbenchTaskTarget: WorkbenchTaskTarget{Type: "group", ID: id},
			Strategy: group.Strategy, Agents: group.AgentIDs})
	}
	return catalog.Revision, routes, nil
}

func (workbenchDispatchOwners) resolve(op *operation, scope Scope, target WorkbenchTaskTarget, agentID string,
	revision int64, admitted time.Time) (WorkbenchAttemptConfiguration, error) {
	config, err := op.resolveWorkbenchAttempt(scope, target, agentID, revision, admitted)
	if err == nil && revision != 0 && config.PublicationRevision != revision {
		return WorkbenchAttemptConfiguration{}, errVersion
	}
	return config, err
}

func (workbenchDispatchOwners) binding(op *operation, scope Scope, legacyProjectID, modelID string) (workbenchDispatchModel, error) {
	rows, err := op.rows(`SELECT m.provider_id,m.model_id,m.version,m.routes,`+currentModelFallback+`
		FROM gateway_workbench_eligible_models e
		JOIN gateway_workbench_provider_models m USING (provider_id,model_id)
		WHERE e.workspace_id=$1 AND e.model_id=$2 AND (e.available_until IS NULL OR e.available_until>$3)
		ORDER BY m.provider_id`, scope.WorkspaceID, modelID, op.now)
	if err != nil {
		return workbenchDispatchModel{}, err
	}
	defer rows.Close()
	type rowData struct {
		ref      ProviderModelRef
		version  int64
		routes   []string
		fallback []byte
	}
	var matches []rowData
	for rows.Next() {
		var item rowData
		if err := rows.Scan(&item.ref.ProviderID, &item.ref.ModelID, &item.version, pq.Array(&item.routes), &item.fallback); err != nil {
			return workbenchDispatchModel{}, err
		}
		matches = append(matches, item)
	}
	if err := rows.Err(); err != nil {
		return workbenchDispatchModel{}, err
	}
	if len(matches) != 1 {
		if _, err := op.project(scope.WorkspaceID, scope.ProjectID); err != nil {
			return workbenchDispatchModel{}, err
		}
		return workbenchDispatchModel{}, errPolicy
	}
	m := matches[0]
	if m.fallback != nil || !slices.Equal(m.routes, []string{routeGateway}) {
		return workbenchDispatchModel{}, errPolicy
	}
	if err := op.requireProviderModel(scope, m.ref); err != nil {
		return workbenchDispatchModel{}, err
	}
	return workbenchDispatchModel{ProviderID: m.ref.ProviderID, ModelID: m.ref.ModelID, Version: m.version}, nil
}
