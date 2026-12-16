package gateway

import "database/sql"

// Freeze every route's immutable rate version, including the absence of a
// rate. A later backdated price must not change the accepted task's cost.
// Fixed agent fees already live on the snapshot or the remote reservation.
func (op *operation) childPrices(member invocationSelection) (string, error) {
	if member.remote || member.Snapshot.ModelRoute == routeExternal {
		return "{}", nil
	}
	m := member.Model
	var prices string
	err := op.row(`SELECT coalesce(jsonb_object_agg(route_key,version),'{}') FROM (
 SELECT DISTINCT ON (route_key) route_key,version FROM gateway_model_prices
 WHERE provider_id=$1 AND model_id=$2 AND model_version=$3 AND model_route=$4 AND effective_at<=$5
 ORDER BY route_key,effective_at DESC) rates`, m.ProviderID, m.ModelID, m.Version, member.Snapshot.ModelRoute, op.now).Scan(&prices)
	return prices, err
}

func (op *operation) taskModelPrice(task string, ref ProviderModelRef, version int64, route, routeKey string) (*modelPrice, error) {
	p, err := scanModelPrice(op.row(`SELECT `+modelPriceFields+` FROM gateway_model_prices
 WHERE provider_id=$1 AND model_id=$2 AND model_version=$3 AND model_route=$4 AND route_key=$5
 AND (SELECT CASE WHEN t.subproject_execution THEN gateway_model_prices.version=(t.subproject_prices->>$5)::bigint ELSE effective_at<=$6 END
 FROM gateway_tasks t WHERE t.id=$7)
 ORDER BY effective_at DESC LIMIT 1`, ref.ProviderID, ref.ModelID, version, route, routeKey, op.now, task))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return p, err
}

// admitBinding holds the per-project admission lock. Count pending work
// until claim transfers its request count to model_reserved. A rejected
// or cancelled queue entry drops out without a second accounting write.
func (op *operation) admitInvocation(p Project, pub invocationPublication, member invocationSelection) error {
	if err := op.admitBinding(p, pub); err != nil {
		return err
	}
	if !p.subproject || member.remote || member.Snapshot.ModelRequests == 0 {
		return nil
	}
	var pending int64
	if err := op.row(`SELECT coalesce(sum(model_requests),0) FROM gateway_tasks
 WHERE workspace_id=$1 AND project_id=$2 AND status='queued' AND cancel_requested_at IS NULL`, p.WorkspaceID, p.ID).Scan(&pending); err != nil {
		return err
	}
	if !budgetFits(p, pending) {
		return errBudget
	}
	p.ModelRequestsReserved += pending
	if !budgetFits(p, member.Snapshot.ModelRequests) {
		return errBudget
	}
	return nil
}
