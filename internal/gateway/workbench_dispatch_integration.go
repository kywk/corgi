package gateway

import (
	"database/sql"
	"errors"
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
	config, err := op.resolveWorkbenchAttempt(scope, target, agentID, revision, admitted)
	if err == nil && revision != 0 && config.PublicationRevision != revision {
		return WorkbenchAttemptConfiguration{}, errVersion
	}
	return config, err
}

func (workbenchDispatchOwners) binding(op *operation, scope Scope, ref ProviderModelRef) (workbenchDispatchModel, error) {
	if err := op.requireProviderModel(scope, ref); err != nil {
		return workbenchDispatchModel{}, err
	}
	var version int64
	err := op.row(`SELECT m.version
		FROM gateway_provider_models m
		WHERE m.provider_id=$1 AND m.model_id=$2
			AND m.routes=ARRAY['gateway']::text[] AND m.fallback IS NULL`,
		ref.ProviderID, ref.ModelID).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return workbenchDispatchModel{}, errPolicy
	}
	return workbenchDispatchModel{ProviderID: ref.ProviderID, ModelID: ref.ModelID, Version: version}, err
}
