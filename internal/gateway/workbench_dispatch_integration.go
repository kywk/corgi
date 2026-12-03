//go:build pw06_integration

package gateway

import (
	"maps"
	"slices"
	"time"
)

type WorkbenchTaskTarget = WorkbenchTarget

// The build constraint allows this branch to run before PW05 and PW07 land.
// Enable in the combined build, then drop the standalone wire key and this constraint.
type workbenchDispatchOwners struct{}

func init() {
	defaultWorkbenchDispatchSource = workbenchDispatchOwners{}
}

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
	revision int64, admitted time.Time) (CompanyAgentSnapshot, error) {
	config, err := op.resolveWorkbenchAttempt(scope, target, agentID, revision, admitted)
	if err == nil && config.PublicationRevision != revision {
		return CompanyAgentSnapshot{}, errVersion
	}
	return config.Snapshot, err
}

func (workbenchDispatchOwners) binding(op *operation, scope Scope, legacyProjectID, modelID string) (workbenchDispatchModel, error) {
	model, err := scanModel(op.row(`SELECT `+modelFields+` FROM gateway_models WHERE project_id=$1 AND id=$2`, legacyProjectID, modelID))
	if err != nil {
		return workbenchDispatchModel{}, err
	}
	if model.ProviderModel == nil || !model.Enabled || !model.CredentialConfigured || model.Fallback != nil ||
		!slices.Equal(model.Routes, []string{routeGateway}) {
		return workbenchDispatchModel{}, errPolicy
	}
	ref := *model.ProviderModel
	if err := op.requireProviderModel(scope, ref); err != nil {
		return workbenchDispatchModel{}, err
	}
	return workbenchDispatchModel{ProviderID: ref.ProviderID, ModelID: ref.ModelID, Version: model.Version}, nil
}
