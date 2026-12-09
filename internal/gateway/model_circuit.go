package gateway

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/whippet/corgi/internal/modelmeter"
)

const modelCircuitScope = "workspace_id=$1 AND project_id=$2 AND provider_id=$3 AND model_id=$4 AND model_version=$5 AND model_route=$6 AND route_key=$7 AND node_id=$8"

func modelCircuitArgs(ref ProviderModelRef, a attemptState, t taskState, key modelRouteAttempt) []any {
	var nodeID string
	if a.ModelRoute == routeNodeDirect {
		nodeID = a.NodeID
	}
	return []any{t.WorkspaceID, t.ProjectID, ref.ProviderID, ref.ModelID, a.ModelVersion, a.ModelRoute, key.RouteKey, nodeID}
}

func modelProbeID(a attemptState, key modelRouteAttempt) string {
	return a.ID + "/" + key.RequestID + "/" + strconv.Itoa(key.Sequence)
}

// The dispatch transaction claims the due probe across Gateway instances.
// If the probe disappears, its deadline plus one cooldown makes it eligible
// for a new request without redispatching the lost logical request.
func (op *operation) admitModelProbe(ref ProviderModelRef, a attemptState, t taskState, key modelRouteAttempt, until time.Time) (bool, error) {
	args := modelCircuitArgs(ref, a, t, key)
	var retryAfter time.Time
	err := op.row("SELECT retry_after FROM gateway_model_circuits WHERE "+modelCircuitScope, args...).Scan(&retryAfter)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil || op.now.Before(retryAfter) {
		return false, err
	}
	_, err = op.exec("UPDATE gateway_model_circuits SET retry_after=$9,probe_id=$10 WHERE "+modelCircuitScope,
		append(args, until, modelProbeID(a, key))...)
	return err == nil, err
}

func (op *operation) startRoutedModel(a attemptState, t taskState, key modelRouteAttempt, wireHash []byte) (modelLedgerEntry, string, error) {
	entry, token, err := op.startManagedModel(a, t, key, wireHash)
	if err != nil || token == "" || entry.RouteDeadline == nil {
		return entry, token, err
	}
	policy, err := op.attemptFallback(entry.ProviderModelRef, a)
	if err != nil {
		return entry, "", err
	}
	if policy == nil {
		return entry, "", errPolicy
	}
	admitted, err := op.admitModelProbe(entry.ProviderModelRef, a, t, key, entry.RouteDeadline.Add(policy.cooldown()))
	if err != nil || admitted {
		return entry, token, err
	}
	// The token stays inside this transaction. A replay of Start sees only
	// the released receipt and can never acquire a permit on this route.
	entry, err = op.reconcileManagedModel(a.ID, key,
		modelObservation{Status: modelNotSent, Failure: modelmeter.RouteCoolingDown}, nil, "", true)
	return entry, "", err
}

func (op *operation) reconcileRoutedModel(a attemptState, t taskState, key modelRouteAttempt, observation modelObservation,
	response json.RawMessage, token string, verifiedNotSent bool) (modelLedgerEntry, error) {
	entry, err := op.reconcileManagedModel(a.ID, key, observation, response, token, verifiedNotSent)
	if err != nil || entry.RouteDeadline == nil || !entry.changed {
		return entry, err
	}
	args := modelCircuitArgs(entry.ProviderModelRef, a, t, key)
	probe := modelProbeID(a, key)
	switch {
	case observation.Failure == modelmeter.ProviderConnectFailed:
		policy, err := op.attemptFallback(entry.ProviderModelRef, a)
		if err != nil || policy == nil {
			return entry, err
		}
		_, err = op.exec(`INSERT INTO gateway_model_circuits (workspace_id,project_id,provider_id,model_id,model_version,model_route,route_key,node_id,retry_after)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
			ON CONFLICT (workspace_id,project_id,provider_id,model_id,model_version,model_route,route_key,node_id) DO UPDATE SET
			retry_after=excluded.retry_after,probe_id=''
			WHERE gateway_model_circuits.probe_id IN ('',$10)`, append(args, op.now.Add(policy.cooldown()), probe)...)
		return entry, err
	case observation.Status == modelSucceeded || observation.Status == modelFailed:
		_, err = op.exec("DELETE FROM gateway_model_circuits WHERE "+modelCircuitScope+" AND probe_id=$9", append(args, probe)...)
		return entry, err
	}
	return entry, nil
}
