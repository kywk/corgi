package gateway

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/whippet/corgi/internal/modelmeter"
)

var (
	errCostBudget = &apiError{409, "model_cost_budget_exhausted", "Project model cost budget exhausted"}
	errCostRoute  = &apiError{403, "model_cost_route_unavailable", "Route cannot be accounted for under the Project cost budget"}
)

const (
	ledgerReserved = "reserved"
	ledgerStarted  = "started"
	ledgerPending  = "pending"
	ledgerSettled  = "settled"
	ledgerReleased = "released"
	modelNotSent   = "not_sent"
)

// A lease attempt and logical request identify the v1 receipt. Each physical
// route execution adds a sequence and binds a server-approved route key.
type modelRouteAttempt struct {
	RequestID string
	Sequence  int
	RouteKey  string
}

func (k modelRouteAttempt) valid() bool {
	return k.Sequence > 0 && k.Sequence <= math.MaxInt32 && validID(k.RequestID) && validID(k.RouteKey)
}

func primaryRouteAttempt(requestID string) modelRouteAttempt {
	return modelRouteAttempt{RequestID: requestID, Sequence: 1, RouteKey: primaryModelRoute}
}

type modelReservationOptions struct {
	providerID      string
	requestHash     []byte
	requestedOutput int64
	unbounded       bool
	nodeAccounting  bool
	bindingDigest   string
	routeDeadline   *time.Time
}

type modelLedgerEntry struct {
	ProviderID, State, Outcome, Reason, RouteKey string
	Price                                        *modelPrice
	ReservedAt                                   time.Time
	Usage                                        modelmeter.Usage
	WireHash, DispatchTokenHash                  []byte
	RouteDeadline                                *time.Time
	RouteBinding                                 string
	changed                                      bool
}

func (op *operation) modelLedger(attemptID string, key modelRouteAttempt) (modelLedgerEntry, error) {
	var entry modelLedgerEntry
	var price []byte
	err := op.row(`SELECT provider_id,state,COALESCE(outcome,''),reason_code,route_key,price_snapshot,reserved_at,input_tokens,output_tokens,
		wire_hash,dispatch_token_hash,route_deadline,route_binding_sha256
		FROM gateway_model_ledger WHERE attempt_id=$1 AND request_id=$2 AND route_attempt=$3`,
		attemptID, key.RequestID, key.Sequence).Scan(&entry.ProviderID, &entry.State, &entry.Outcome, &entry.Reason, &entry.RouteKey,
		&price, &entry.ReservedAt, &entry.Usage.InputTokens, &entry.Usage.OutputTokens, &entry.WireHash, &entry.DispatchTokenHash,
		&entry.RouteDeadline, &entry.RouteBinding)
	if err != nil {
		return entry, err
	}
	if entry.RouteKey != key.RouteKey {
		return entry, errConflict
	}
	if price != nil {
		err = json.Unmarshal(price, &entry.Price)
	}
	if entry.RouteDeadline != nil {
		asUTC(entry.RouteDeadline)
	}
	return entry, err
}

func initialModelStatus(route string) string {
	if route == routeNodeDirect {
		return modelReserved
	}
	return modelPending
}

// reserveManagedModel, startManagedModel and reconcileManagedModel run under
// the shared Gateway transaction lock. Dispatch is valid only after commit.
func (op *operation) reserveManagedModel(a attemptState, t taskState, key modelRouteAttempt, opts modelReservationOptions) (modelLedgerEntry, bool, error) {
	if !key.valid() || len(opts.requestHash) != 32 || opts.requestedOutput < 0 {
		return modelLedgerEntry{}, false, invalid("Invalid model route attempt")
	}
	if a.ModelRoute != routeGateway && a.ModelRoute != routeNodeDirect {
		return modelLedgerEntry{}, false, errCostRoute
	}
	receipt, err := op.modelReceipt(a.ID, key.RequestID)
	newRequest := errors.Is(err, sql.ErrNoRows)
	switch {
	case newRequest && key.Sequence != 1:
		return modelLedgerEntry{}, false, errState
	case err != nil && !newRequest:
		return modelLedgerEntry{}, false, err
	case !newRequest && !bytes.Equal(opts.requestHash, receipt.hash):
		return modelLedgerEntry{}, false, errConflict
	case !newRequest:
		prior, err := op.modelLedger(a.ID, key)
		if !errors.Is(err, sql.ErrNoRows) {
			if err == nil && prior.RouteBinding != "" && prior.RouteBinding != opts.bindingDigest {
				return prior, false, errConflict
			}
			return prior, false, err
		}
		var sequence int
		var state, outcome string
		err = op.row(`SELECT route_attempt,state,COALESCE(outcome,'') FROM gateway_model_ledger WHERE attempt_id=$1 AND request_id=$2
			ORDER BY route_attempt DESC LIMIT 1`, a.ID, key.RequestID).Scan(&sequence, &state, &outcome)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			// An old v1 receipt has no dispatch ledger. Its request ID stays taken.
			return modelLedgerEntry{}, false, nil
		case err != nil:
			return modelLedgerEntry{}, false, err
		case sequence != key.Sequence-1 || state != ledgerReleased || outcome != modelNotSent:
			return modelLedgerEntry{}, false, errState
		}
	}
	if err := op.checkAttemptPolicy(a, t); err != nil {
		return modelLedgerEntry{}, false, err
	}
	if newRequest {
		if err := op.checkModelBudget(a, t.WorkspaceID, t.ProjectID); err != nil {
			return modelLedgerEntry{}, false, err
		}
	}
	providerID := opts.providerID
	if providerID == "" {
		ref, _, err := op.taskProviderModel(t)
		if err != nil {
			return modelLedgerEntry{}, false, err
		}
		providerID = ref.ProviderID
	}
	hard, err := op.hasHardCostBudget(t.WorkspaceID, t.ProjectID)
	if err != nil {
		return modelLedgerEntry{}, false, err
	}
	price, err := op.modelPrice(providerID, t.ModelID, a.ModelVersion, a.ModelRoute, key.RouteKey)
	if err != nil {
		return modelLedgerEntry{}, false, err
	}
	if opts.unbounded || a.ModelRoute == routeNodeDirect && (!opts.nodeAccounting || price != nil && opts.bindingDigest != price.BindingDigest) {
		price = nil
	}
	budget, err := op.costPriceUsable(t.WorkspaceID, t.ProjectID, providerID, t.ModelID, a.ModelVersion, a.ModelRoute, key.RouteKey, price, hard)
	if err != nil {
		return modelLedgerEntry{}, false, err
	}
	var currency, cost, snapshot any
	if price != nil {
		if opts.requestedOutput != 0 {
			price.OutputTokens = min(price.OutputTokens, opts.requestedOutput)
		}
		ceiling := price.cost(price.InputTokens, price.OutputTokens)
		if err := op.checkCostCapacity(t.WorkspaceID, t.ProjectID, price.Currency, budget, op.now, ceiling); err != nil {
			return modelLedgerEntry{}, false, err
		}
		raw, err := json.Marshal(price)
		if err != nil {
			return modelLedgerEntry{}, false, err
		}
		currency, cost, snapshot = price.Currency, ceiling, string(raw)
	}
	status := initialModelStatus(a.ModelRoute)
	if newRequest {
		if err := op.recordModelCall(a.ID, key.RequestID, opts.requestHash, status); err != nil {
			return modelLedgerEntry{}, false, err
		}
	} else if err := op.updateManagedReceipt(a.ID, key, status, nil); err != nil {
		return modelLedgerEntry{}, false, err
	}
	start, end := budget.window(op.now)
	var routeBinding string
	if opts.routeDeadline != nil && a.ModelRoute == routeNodeDirect {
		routeBinding = opts.bindingDigest
	}
	_, err = op.exec(`INSERT INTO gateway_model_ledger
		(attempt_id,request_id,route_attempt,route_key,workspace_id,project_id,provider_id,model_id,model_version,model_route,
		 reserved_at,period_start,period_end,currency,price_snapshot,reserved_cost_micros,state,reason_code,route_deadline,route_binding_sha256)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,'reserved','awaiting_dispatch',$17,$18)`,
		a.ID, key.RequestID, key.Sequence, key.RouteKey, t.WorkspaceID, t.ProjectID, providerID, t.ModelID, a.ModelVersion, a.ModelRoute,
		op.now, start, end, currency, snapshot, cost, opts.routeDeadline, routeBinding)
	entry := modelLedgerEntry{ProviderID: providerID, State: ledgerReserved, Reason: "awaiting_dispatch", Price: price, ReservedAt: op.now,
		RouteKey: key.RouteKey, RouteDeadline: opts.routeDeadline, RouteBinding: routeBinding}
	return entry, err == nil, err
}

func (op *operation) startManagedModel(a attemptState, t taskState, key modelRouteAttempt, wireHash []byte) (modelLedgerEntry, string, error) {
	if !key.valid() || len(wireHash) != 32 {
		return modelLedgerEntry{}, "", invalid("Invalid model route attempt or wire digest")
	}
	entry, err := op.modelLedger(a.ID, key)
	if err != nil {
		return entry, "", missing(err)
	}
	if entry.WireHash != nil && !bytes.Equal(entry.WireHash, wireHash) {
		return entry, "", errConflict
	}
	if entry.State != ledgerReserved {
		return entry, "", nil
	}
	if err := op.checkAttemptPolicy(a, t); err != nil {
		return entry, "", err
	}
	if entry.RouteDeadline != nil && !op.now.Before(*entry.RouteDeadline) {
		return entry, "", errState
	}
	hard, err := op.hasHardCostBudget(t.WorkspaceID, t.ProjectID)
	if err != nil {
		return entry, "", err
	}
	budget, err := op.costPriceUsable(t.WorkspaceID, t.ProjectID, entry.ProviderID, t.ModelID, a.ModelVersion, a.ModelRoute, key.RouteKey, entry.Price, hard)
	if err != nil {
		return entry, "", err
	}
	if entry.Price != nil {
		// A later dispatch keeps its original hold, even across the UTC boundary.
		if err := op.checkCostCapacity(t.WorkspaceID, t.ProjectID, entry.Price.Currency, budget, entry.ReservedAt, 0); err != nil {
			return entry, "", err
		}
	}
	token, err := randomID("dispatch-")
	if err != nil {
		return entry, "", err
	}
	entry.State, entry.Reason = ledgerStarted, "provider_in_flight"
	_, err = op.exec(`UPDATE gateway_model_ledger SET state=$4,reason_code=$5,started_at=$6,dispatch_token_hash=$7,wire_hash=$8
		WHERE attempt_id=$1 AND request_id=$2 AND route_attempt=$3`,
		a.ID, key.RequestID, key.Sequence, entry.State, entry.Reason, op.now, tokenHash(token), wireHash)
	return entry, token, err
}

type modelObservation struct {
	Status  string           `json:"status"`
	Usage   modelmeter.Usage `json:"usage"`
	Failure string           `json:"-"`
}

func (o modelObservation) valid() bool {
	switch o.Status {
	case modelSucceeded, modelFailed, modelUnknown:
		return o.Failure == "" && o.Usage.Valid()
	case modelNotSent:
		return (o.Failure == "" || fallbackReason(o.Failure)) &&
			!o.Usage.Invalid && o.Usage.InputTokens == nil && o.Usage.OutputTokens == nil
	}
	return false
}

// reconcileManagedModel accepts new evidence for unresolved calls without
// admitting another dispatch. Fields already observed cannot be overwritten.
func (op *operation) reconcileManagedModel(attemptID string, key modelRouteAttempt, observation modelObservation,
	response json.RawMessage, dispatchToken string, verifiedNotSent bool) (modelLedgerEntry, error) {
	if !observation.valid() {
		return modelLedgerEntry{}, invalid("Invalid model outcome or usage")
	}
	entry, err := op.modelLedger(attemptID, key)
	if err != nil {
		return entry, missing(err)
	}
	if entry.State == ledgerReleased && observation.Status != modelNotSent ||
		entry.State == ledgerReserved && (observation.Status != modelNotSent || observation.Failure == modelmeter.ProviderConnectFailed) {
		return entry, errState
	}
	if entry.Outcome == modelSucceeded || entry.Outcome == modelFailed {
		if observation.Status != entry.Outcome && observation.Status != modelUnknown {
			return entry, errConflict
		}
		observation.Status = entry.Outcome
	}
	if contradicts(entry.Usage.InputTokens, observation.Usage.InputTokens) || contradicts(entry.Usage.OutputTokens, observation.Usage.OutputTokens) {
		return entry, errConflict
	}
	if entry.State == ledgerSettled || entry.State == ledgerReleased {
		if observation.Usage.Invalid || observation.Failure != "" && observation.Failure != entry.Reason {
			return entry, errConflict
		}
		return entry, nil
	}
	if observation.Status == modelNotSent && entry.State != ledgerReserved {
		if entry.Usage.InputTokens != nil || entry.Usage.OutputTokens != nil {
			return entry, errConflict
		}
		if !verifiedNotSent && (dispatchToken == "" || !bytes.Equal(tokenHash(dispatchToken), entry.DispatchTokenHash)) {
			return entry, errState
		}
	}
	if observation.Usage.InputTokens != nil {
		entry.Usage.InputTokens = observation.Usage.InputTokens
	}
	if observation.Usage.OutputTokens != nil {
		entry.Usage.OutputTokens = observation.Usage.OutputTokens
	}
	invalidUsage := observation.Usage.Invalid || entry.Reason == "usage_invalid" && !observation.Usage.Complete()
	entry.Outcome = observation.Status
	entry.State, entry.Reason = ledgerPending, "usage_unreported"
	var amount *int64
	switch {
	case entry.Outcome == modelNotSent:
		entry.State, entry.Reason = ledgerReleased, modelNotSent
		if observation.Failure != "" {
			entry.Reason = observation.Failure
		}
	case entry.Price != nil && outsideLimits(entry.Usage, entry.Price.Limits):
		entry.Reason = "usage_out_of_bounds"
	case invalidUsage:
		entry.Reason = "usage_invalid"
	case entry.Outcome == modelUnknown:
		entry.Reason = "outcome_unknown"
	case entry.Usage.Complete():
		entry.State, entry.Reason = ledgerSettled, "price_unavailable"
		if entry.Price != nil {
			estimate := entry.Price.cost(*entry.Usage.InputTokens, *entry.Usage.OutputTokens)
			amount = &estimate
			entry.Reason = "estimated"
		}
	}
	updated, err := op.exec(`UPDATE gateway_model_ledger SET state=$4,outcome=$5,reason_code=$6,input_tokens=$7,
		output_tokens=$8,estimated_cost_micros=$9,reconciled_at=$10
		WHERE attempt_id=$1 AND request_id=$2 AND route_attempt=$3 AND
			(state,outcome,reason_code,input_tokens,output_tokens,estimated_cost_micros) IS DISTINCT FROM ($4,$5,$6,$7,$8,$9)`,
		attemptID, key.RequestID, key.Sequence, entry.State, entry.Outcome, entry.Reason,
		entry.Usage.InputTokens, entry.Usage.OutputTokens, amount, op.now)
	if err != nil {
		return entry, err
	}
	count, err := updated.RowsAffected()
	if err != nil {
		return entry, err
	}
	entry.changed = count != 0
	status := entry.Outcome
	if status == modelNotSent {
		status = modelFailed
	}
	return entry, op.updateManagedReceipt(attemptID, key, status, response)
}

func contradicts(prior, reported *int64) bool {
	return prior != nil && reported != nil && *prior != *reported
}

func outsideLimits(usage modelmeter.Usage, limits modelmeter.Limits) bool {
	return usage.InputTokens != nil && *usage.InputTokens > limits.InputTokens ||
		usage.OutputTokens != nil && *usage.OutputTokens > limits.OutputTokens
}

func (op *operation) updateManagedReceipt(attemptID string, key modelRouteAttempt, status string, response json.RawMessage) error {
	_, err := op.exec(`UPDATE gateway_model_calls c SET status=$4,response=COALESCE($5,response)
		WHERE c.attempt_id=$1 AND c.request_id=$2 AND NOT EXISTS (SELECT 1 FROM gateway_model_ledger l
			WHERE l.attempt_id=c.attempt_id AND l.request_id=c.request_id AND l.route_attempt>$3)`,
		attemptID, key.RequestID, key.Sequence, status, []byte(response))
	return err
}

// The ID selection is supplied by the cancelling, expiring or finishing
// operation, so the release and task transition share a transaction.
func interruptModelLedger(attempts string) string {
	return `interrupted_model_routes AS (
		UPDATE gateway_model_ledger l SET
			state=CASE WHEN l.state='reserved' THEN 'released' ELSE 'pending' END,
			outcome=CASE WHEN l.state='reserved' THEN 'not_sent' ELSE 'unknown' END,
			reason_code=CASE WHEN l.state='reserved' THEN 'not_sent' ELSE 'outcome_unknown' END,
			reconciled_at=$1
		WHERE l.state IN ('reserved','started') AND l.attempt_id IN (` + attempts + `)
		RETURNING l.attempt_id,l.request_id,l.outcome
	), interrupted_model_receipts AS (
		UPDATE gateway_model_calls c SET status='failed'
		FROM interrupted_model_routes r WHERE c.attempt_id=r.attempt_id AND c.request_id=r.request_id
		AND r.outcome='not_sent' AND c.status IN ('pending','reserved')
	)`
}

func (op *operation) interruptManagedModels(attemptID string) error {
	_, err := op.exec(`WITH `+interruptModelLedger(`SELECT $2::text`)+` SELECT 1`, op.now, attemptID)
	return err
}
