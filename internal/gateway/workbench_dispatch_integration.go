package gateway

import (
	"maps"
	"slices"
	"time"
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
	if admitted.IsZero() {
		enabled, err := op.dispatchTargetEnabled(scope, WorkbenchTarget{"agent", agentID})
		if err != nil {
			return WorkbenchAttemptConfiguration{}, err
		}
		if !enabled {
			return WorkbenchAttemptConfiguration{}, errNotFound
		}
	}
	config, err := op.resolveWorkbenchAttempt(scope, target, agentID, revision, admitted)
	if err == nil && revision != 0 && config.PublicationRevision != revision {
		return WorkbenchAttemptConfiguration{}, errVersion
	}
	return config, err
}

func (workbenchDispatchOwners) binding(op *operation, scope Scope, snapshot CompanyAgentSnapshot) (workbenchDispatchModel, error) {
	ref := ProviderModelRef{ProviderID: snapshot.ProviderID, ModelID: snapshot.ModelID}
	if !ref.valid() {
		return workbenchDispatchModel{}, errPolicy
	}
	switch snapshot.ModelRoute {
	case routeGateway, routeNodeDirect:
		if snapshot.ModelRequests < 1 {
			return workbenchDispatchModel{}, errPolicy
		}
	case routeExternal:
		if snapshot.ModelRequests != 0 {
			return workbenchDispatchModel{}, errPolicy
		}
	default:
		return workbenchDispatchModel{}, errPolicy
	}
	model, err := op.readyProviderModel(scope.WorkspaceID, ref, snapshot.ModelRoute)
	if err != nil {
		return workbenchDispatchModel{}, err
	}
	return workbenchDispatchModel{ProviderID: model.providerID, ModelID: model.modelID, Version: model.version}, nil
}
