package gateway

import "slices"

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

const schedulingKeyLimitFields = `COALESCE(t.source_lineage_id,t.key_lineage_id,''),COALESCE(k.max_concurrency,0)`
const schedulingKeyLimitJoin = ` LEFT JOIN gateway_key_lineages k ON k.workspace_id=COALESCE(t.source_workspace_id,t.workspace_id) AND k.lineage_id=COALESCE(t.source_lineage_id,t.key_lineage_id) AND COALESCE(t.source_key_id,t.key_id) IS NOT NULL`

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
	if v.project.subproject {
		return errPolicy.Code, nil
	}
	return v.capacityBlocker(op, requests)
}

func (v *schedulingProject) capacityBlocker(op *operation, requests int64) (string, error) {
	if v.project.Policy.MaxConcurrency == 0 {
		return reasonProjectConcurrency, nil
	}
	if v.occupied == nil {
		occupied, err := op.projectOccupied(Scope{WorkspaceID: v.project.WorkspaceID, ProjectID: v.project.ID})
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
	// Child tasks carry the accepted source lineage. Internal jobs and
	// anonymous probes cannot use the execution-only consumer.
	if v.project.subproject && key.lineageID == "" {
		return errPolicy.Code, nil
	}
	return v.capacityBlocker(op, requests)
}

func (v *schedulingProject) lineageOccupancy(op *operation, id string) (int64, error) {
	// Claims hold the same database scheduling lock while checking the
	// lineage and inserting the attempt, including across instances.
	if count, ok := v.lineageOccupied[id]; ok {
		return count, nil
	}
	var count int64
	err := op.row(`SELECT count(*) FROM gateway_tasks t JOIN gateway_attempts a ON a.task_id=t.id
		WHERE t.workspace_id=$1 AND t.project_id=$2 AND COALESCE(t.source_lineage_id,t.key_lineage_id)=$3 AND a.kind='managed' AND a.reclaimed_at IS NULL`, v.project.WorkspaceID, v.project.ID, id).Scan(&count)
	if err == nil {
		if v.lineageOccupied == nil {
			v.lineageOccupied = make(map[string]int64)
		}
		v.lineageOccupied[id] = count
	}
	return count, err
}

// Both scans prefilter scope, capability and pool before evaluating the node.
func (v *schedulingProject) nodeBlocker(op *operation, node Node, workspaceID, modelID string, resources resourceSchedulingRequirements) (string, error) {
	var model schedulingModel
	if modelID != "" {
		if err := v.loadSchedulingModels(op); err != nil {
			return "", err
		}
		model = v.models[modelID]
	}
	return v.nodeBlockerWithModel(op, node, workspaceID, modelID, model, resources)
}

func (v *schedulingProject) nodeBlockerWithModel(op *operation, node Node, workspaceID, modelID string, model schedulingModel, resources resourceSchedulingRequirements) (string, error) {
	if modelID != "" {
		if len(model.routes) != 0 && !slices.Contains(model.routes, node.ModelRoute) {
			return reasonNoNode, nil
		}
		if !node.readyForModel(v.project.WorkspaceID, v.project.ID, modelID, model) {
			return reasonModelNotReady, nil
		}
	}
	if v.hardCost == nil {
		hard, err := op.hasHardCostBudget(v.project.WorkspaceID, v.project.ID)
		if err != nil {
			return "", err
		}
		v.hardCost = &hard
	}
	eligible, err := op.costRouteEligible(v.project.WorkspaceID, v.project.ID, model.providerID, modelID, model.version, node, *v.hardCost)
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
