package gateway

import (
	"database/sql"
	"errors"
	"slices"

	"github.com/lib/pq"
)

const reasonAgentResourcesNotReady = "agent_resources_not_ready"
const reasonKeyConcurrency = "key_concurrency_exhausted"

// schedulingProject keeps live scheduling data within one transaction.
type schedulingProject struct {
	project         Project
	occupied        *int
	lineageOccupied map[string]int64
	nodes           []Node
	models          map[string]schedulingModel
	hardCost        *bool
}

type schedulingKeyLimit struct {
	lineageID string
	limit     int64
}

const schedulingKeyLimitFields = `COALESCE(t.key_lineage_id,''),COALESCE(k.max_concurrency,0)`
const schedulingKeyLimitJoin = ` LEFT JOIN gateway_keys k ON k.id=t.key_id AND k.workspace_id=t.workspace_id AND k.project_id=t.project_id`

func (op *operation) taskKeyLimit(taskID string) (schedulingKeyLimit, error) {
	var key schedulingKeyLimit
	err := op.row(`SELECT `+schedulingKeyLimitFields+` FROM gateway_tasks t`+schedulingKeyLimitJoin+` WHERE t.id=$1`, taskID).
		Scan(&key.lineageID, &key.limit)
	return key, err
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
		occupied, err := op.projectOccupied(v.project.WorkspaceID, v.project.ID)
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

func (v *schedulingProject) taskBlocker(op *operation, requests int64, key schedulingKeyLimit) (string, error) {
	if key.limit > 0 && key.lineageID != "" {
		occupied, err := v.lineageOccupancy(op, key.lineageID)
		if err != nil {
			return "", err
		}
		if occupied >= key.limit {
			return reasonKeyConcurrency, nil
		}
	}
	return v.projectBlocker(op, requests)
}

func (v *schedulingProject) lineageOccupancy(op *operation, id string) (int64, error) {
	// Claims hold the same database scheduling lock while checking the
	// lineage and inserting the attempt, including across instances.
	if count, ok := v.lineageOccupied[id]; ok {
		return count, nil
	}
	var count int64
	err := op.row(`SELECT count(*) FROM gateway_tasks t JOIN gateway_attempts a ON a.task_id=t.id
		WHERE t.workspace_id=$1 AND t.project_id=$2 AND t.key_lineage_id=$3 AND a.reclaimed_at IS NULL`,
		v.project.WorkspaceID, v.project.ID, id).Scan(&count)
	if err == nil {
		if v.lineageOccupied == nil {
			v.lineageOccupied = make(map[string]int64)
		}
		v.lineageOccupied[id] = count
	}
	return count, err
}

func (op *operation) taskSchedulingModel(scope Scope, ref ProviderModelRef, dispatch bool) (schedulingModel, error) {
	var model schedulingModel
	if !ref.valid() {
		return model, nil
	}
	if dispatch {
		if op.gateway.workbenchDispatch == nil {
			return model, errWorkbenchDispatchUnavailable
		}
		binding, err := op.gateway.workbenchDispatch.binding(op, scope, ref)
		if workbenchCandidateDenied(err) {
			return model, nil
		}
		return schedulingModel{version: binding.Version, routes: []string{routeGateway}, enabled: true, credential: true}, err
	}
	err := op.row(`SELECT m.version,m.routes,(m.enabled AND m.present AND p.enabled AND g.enabled),
		(a.provider_id IS NOT NULL AND (a.available_until IS NULL OR a.available_until>$4))
		FROM gateway_provider_models m
		JOIN gateway_providers p ON p.id=m.provider_id
		JOIN gateway_provider_grants g ON g.provider_id=m.provider_id AND g.workspace_id=$1
		LEFT JOIN gateway_provider_availability a ON a.provider_id=m.provider_id
		WHERE m.provider_id=$2 AND m.model_id=$3`, scope.WorkspaceID, ref.ProviderID, ref.ModelID, op.now).
		Scan(&model.version, pq.Array(&model.routes), &model.enabled, &model.credential)
	if errors.Is(err, sql.ErrNoRows) {
		return schedulingModel{}, nil
	}
	return model, err
}

// Both scans prefilter scope, capability and pool before evaluating the node.
func (v *schedulingProject) nodeBlocker(op *operation, node Node, workspaceID, modelID string, model schedulingModel, resources resourceSchedulingRequirements) (string, error) {
	if modelID != "" {
		if len(model.routes) != 0 && !slices.Contains(model.routes, node.ModelRoute) {
			return reasonNoNode, nil
		}
		if !node.readyForModel(v.project.WorkspaceID, v.project.ID, modelID, model) {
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
	if reason := resources.blocker(op.gateway, node, v.project.ID, workspaceID); reason != "" {
		return reason, nil
	}
	if node.AvailableSlots == 0 {
		return reasonCapacity, nil
	}
	return "", nil
}
