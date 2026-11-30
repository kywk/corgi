package gateway

import (
	"encoding/json"
	"slices"
)

type nodeReadiness struct {
	ReadyModelIDs json.RawMessage `json:"ready_model_ids"`
	ReadyModels   json.RawMessage `json:"ready_models"`
}

func (n Node) parseReadiness(report nodeReadiness) ([]string, *string, error) {
	var modelIDs []string
	if report.ReadyModelIDs != nil {
		if err := json.Unmarshal(report.ReadyModelIDs, &modelIDs); err != nil ||
			(explicitNodeRoute(n.ModelRoute) && (modelIDs == nil || len(modelIDs) > 0)) {
			return nil, nil, invalid("Invalid ready_model_ids for node route")
		}
		if modelIDs != nil {
			var err error
			modelIDs, err = ids(modelIDs)
			if err != nil {
				return nil, nil, err
			}
		}
	}
	if report.ReadyModels == nil {
		return modelIDs, nil, nil
	}
	var models map[string][]string
	if err := json.Unmarshal(report.ReadyModels, &models); err != nil || models == nil ||
		(n.ModelRoute != routeNodeDirect && !(n.ModelRoute == routeExternal && len(models) == 0)) {
		return nil, nil, invalid("Invalid ready_models for node route")
	}
	for project, reported := range models {
		if !slices.Contains(n.ProjectIDs, project) || reported == nil {
			return nil, nil, invalid("Ready models require a node project and a model ID array")
		}
		normalized, err := ids(reported)
		if err != nil {
			return nil, nil, err
		}
		models[project] = normalized
	}
	raw, err := json.Marshal(models)
	encoded := string(raw)
	return modelIDs, &encoded, err
}

func explicitNodeRoute(route string) bool {
	return route == routeNodeDirect || route == routeExternal
}

func (n Node) acceptsTaskModel(modelID string) bool {
	switch n.ModelRoute {
	case routeGateway:
		return true
	case routeNodeDirect:
		return modelID != ""
	default:
		return modelID == ""
	}
}

func (n Node) reportedModels(project string) []string {
	switch n.ModelRoute {
	case routeGateway:
		return n.ReadyModelIDs
	case routeNodeDirect:
		if n.ReadyModels != nil {
			return (*n.ReadyModels)[project]
		}
	}
	return nil
}

func (n Node) readyForModel(project, id string, model schedulingModel) bool {
	return model.readyOn(n.ModelRoute) && slices.Contains(n.reportedModels(project), id)
}
