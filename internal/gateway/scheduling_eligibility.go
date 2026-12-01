package gateway

import (
	"slices"

	"github.com/whippet/corgi/internal/agentresources"
)

const reasonAgentResourcesNotReady = "agent_resources_not_ready"

// schedulingProject keeps live scheduling data within one transaction.
type schedulingProject struct {
	project  Project
	occupied *int
	nodes    []Node
	models   map[string]schedulingModel
	hardCost *bool
}

func (v *schedulingProject) loadSchedulingModels(op *operation) error {
	if v.models != nil {
		return nil
	}
	var err error
	v.models, err = op.schedulingModels(v.project)
	return err
}

func (v *schedulingProject) projectBlocker(op *operation, requests int64) (string, error) {
	if v.project.Policy.MaxConcurrency == 0 {
		return reasonProjectConcurrency, nil
	}
	if v.occupied == nil {
		occupied, err := op.projectOccupied(v.project.ID)
		if err != nil {
			return "", err
		}
		v.occupied = &occupied
	}
	if *v.occupied >= v.project.Policy.MaxConcurrency {
		return reasonProjectConcurrency, nil
	}
	if !budgetFits(v.project, requests) {
		return reasonModelBudget, nil
	}
	return "", nil
}

// Both scans prefilter scope, capability and pool before evaluating the node.
func (v *schedulingProject) nodeBlocker(op *operation, node Node, modelID string, resources *agentresources.Manifest) (string, error) {
	var model schedulingModel
	if modelID != "" {
		if err := v.loadSchedulingModels(op); err != nil {
			return "", err
		}
		model = v.models[modelID]
		if len(model.routes) != 0 && !slices.Contains(model.routes, node.ModelRoute) {
			return reasonNoNode, nil
		}
		if !node.readyForModel(v.project.ID, modelID, model) {
			return reasonModelNotReady, nil
		}
	}
	if v.hardCost == nil {
		hard, err := op.hasHardCostBudget(v.project.ID)
		if err != nil {
			return "", err
		}
		v.hardCost = &hard
	}
	eligible, err := op.costRouteEligible(v.project.ID, modelID, model.version, node, *v.hardCost)
	if err != nil {
		return "", err
	}
	if !eligible {
		return errCostRoute.Code, nil
	}
	if !node.AgentResourceCapabilities.Supports(v.project.ID, resources) {
		return reasonAgentResourcesNotReady, nil
	}
	if node.AvailableSlots == 0 {
		return reasonCapacity, nil
	}
	return "", nil
}
