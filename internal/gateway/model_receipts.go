package gateway

import (
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/whippet/corgi/internal/modelmeter"
)

const (
	modelPending   = "pending"
	modelReserved  = "reserved"
	modelSucceeded = "succeeded"
	modelFailed    = "failed"
	modelUnknown   = "unknown"
)

type modelReceipt struct {
	hash     []byte
	status   string
	response json.RawMessage
}

func (op *operation) modelReceipt(attemptID, requestID string) (modelReceipt, error) {
	var receipt modelReceipt
	var response []byte
	err := op.row(`SELECT request_hash,status,response FROM gateway_model_calls WHERE attempt_id=$1 AND request_id=$2`,
		attemptID, requestID).Scan(&receipt.hash, &receipt.status, &response)
	receipt.response = response
	return receipt, err
}

func (op *operation) modelAttempt(version int64, requestID, route string) (attemptState, taskState, error) {
	if version <= 0 || !validID(requestID) {
		return attemptState{}, taskState{}, invalid("Invalid model request id or lease version")
	}
	op.event.RequestID = requestID
	a, t, err := op.ownedAttempt(version)
	op.event.ModelRoute = a.ModelRoute
	if err == nil && (t.ModelID == "" || a.ModelRoute != route) {
		op.taskEvent.policyDecision = "policy_denied"
		err = errPolicy
	}
	return a, t, err
}

func (op *operation) checkModelBudget(a attemptState, projectID string) error {
	if a.Used >= a.Reserved {
		return errBudget
	}
	// The current policy can lower the budget while attempts hold reservations.
	p, err := op.project(projectID)
	if err != nil {
		return err
	}
	var activeUsage int64
	if err := op.row(`SELECT COALESCE(sum(a.model_used),0) FROM gateway_attempts a
		JOIN gateway_tasks t ON t.id=a.task_id WHERE t.project_id=$1 AND a.reclaimed_at IS NULL`,
		p.ID).Scan(&activeUsage); err != nil {
		return err
	}
	if activeUsage >= p.Policy.ModelRequestBudget-p.ModelRequestsUsed {
		return errBudget
	}
	return nil
}

func (op *operation) recordModelCall(attemptID, requestID string, hash []byte, status string) error {
	if _, err := op.exec(`INSERT INTO gateway_model_calls (attempt_id,request_id,request_hash,status)
		VALUES ($1,$2,$3,$4)`, attemptID, requestID, hash, status); err != nil {
		return err
	}
	_, err := op.exec("UPDATE gateway_attempts SET model_used=model_used+1 WHERE id=$1", attemptID)
	return err
}

var modelDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

type modelReserveReply struct {
	RequestID      string             `json:"request_id"`
	Status         string             `json:"status"`
	Dispatch       bool               `json:"dispatch"`
	DispatchBefore *time.Time         `json:"dispatch_before,omitempty"`
	Accounting     int                `json:"accounting_version,omitempty"`
	RouteAttempt   int                `json:"route_attempt,omitempty"`
	LedgerState    string             `json:"ledger_state,omitempty"`
	Limits         *modelmeter.Limits `json:"limits,omitempty"`
	DispatchToken  string             `json:"dispatch_token,omitempty"`
}

type nodeModelRequest struct {
	Version   int64  `json:"lease_version"`
	RequestID string `json:"request_id"`
}

func reserveModelCall(op *operation) (reply, error) {
	var body struct {
		nodeModelRequest
		SHA256 string `json:"request_sha256"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if !modelDigest.MatchString(body.SHA256) {
		return reply{}, invalid("request_sha256 must be a lowercase SHA-256 digest")
	}
	a, t, err := op.modelAttempt(body.Version, body.RequestID, routeNodeDirect)
	if err != nil {
		return reply{}, err
	}
	hash, _ := hex.DecodeString(body.SHA256)
	key := primaryRouteAttempt(body.RequestID)
	optedIn := op.request.Header.Get(modelmeter.AccountingHeader) == "1"
	binding := op.request.Header.Get(modelmeter.BindingHeader)
	entry, created, err := op.reserveManagedModel(a, t, key, modelReservationOptions{
		requestHash: hash, nodeAccounting: optedIn, bindingDigest: binding,
	})
	if err != nil {
		return reply{}, err
	}
	receipt, err := op.modelReceipt(a.ID, body.RequestID)
	if err != nil {
		return reply{}, err
	}
	out := modelReserveReply{RequestID: body.RequestID, Status: receipt.status}
	if optedIn && entry.State != "" {
		out.Accounting, out.RouteAttempt, out.LedgerState = 1, key.Sequence, entry.State
		if entry.Price != nil {
			out.Limits = &entry.Price.Limits
		}
	}
	if created && !optedIn {
		// The original endpoint grants dispatch during reserve. Once granted,
		// an old node cannot tell Gateway that no bytes were sent.
		if _, _, err := op.startManagedModel(a, t, key, hash); err != nil {
			return reply{}, err
		}
		out.Dispatch, out.DispatchBefore = true, &a.ExpiresAt
	}
	op.event.Outcome = receipt.status
	return respond(200, out), nil
}

func startModelCall(op *operation) (reply, error) {
	var body struct {
		nodeModelRequest
		RouteAttempt int    `json:"route_attempt"`
		SHA256       string `json:"request_sha256"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.RouteAttempt != 1 || !modelDigest.MatchString(body.SHA256) ||
		op.request.Header.Get(modelmeter.AccountingHeader) != "1" {
		return reply{}, invalid("Invalid direct model dispatch request")
	}
	a, t, err := op.modelAttempt(body.Version, body.RequestID, routeNodeDirect)
	if err != nil {
		return reply{}, err
	}
	hash, _ := hex.DecodeString(body.SHA256)
	key := primaryRouteAttempt(body.RequestID)
	entry, token, err := op.startManagedModel(a, t, key, hash)
	if err != nil {
		return reply{}, err
	}
	receipt, err := op.modelReceipt(a.ID, body.RequestID)
	if err != nil {
		return reply{}, err
	}
	out := modelReserveReply{
		RequestID: body.RequestID, Status: receipt.status, Accounting: 1, RouteAttempt: key.Sequence,
		LedgerState: entry.State, Dispatch: token != "", DispatchToken: token,
	}
	if token != "" {
		out.DispatchBefore = &a.ExpiresAt
	}
	return respond(200, out), nil
}

func settleModelCall(op *operation) (reply, error) {
	var body struct {
		nodeModelRequest
		modelObservation
		RouteAttempt  int    `json:"route_attempt,omitempty"`
		DispatchToken string `json:"dispatch_token,omitempty"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	modern := op.request.Header.Get(modelmeter.AccountingHeader) == "1" && body.RouteAttempt == 1
	if !body.modelObservation.valid() ||
		!modern && (body.RouteAttempt != 0 || body.Status == modelNotSent ||
			body.Usage.InputTokens != nil || body.Usage.OutputTokens != nil || body.Usage.Invalid || body.DispatchToken != "") {
		return reply{}, invalid("Invalid model settlement")
	}
	a, _, err := op.modelAttempt(body.Version, body.RequestID, routeNodeDirect)
	if err != nil {
		return reply{}, err
	}
	receipt, err := op.modelReceipt(a.ID, body.RequestID)
	if err != nil {
		return reply{}, missing(err)
	}
	key := primaryRouteAttempt(body.RequestID)
	_, err = op.modelLedger(a.ID, key)
	switch {
	case errors.Is(err, sql.ErrNoRows) && !modern:
		switch receipt.status {
		case modelReserved:
			if err := op.updateManagedReceipt(a.ID, key, body.Status, nil); err != nil {
				return reply{}, err
			}
		case body.Status:
		default:
			return reply{}, errConflict
		}
	case err != nil:
		return reply{}, missing(err)
	default:
		if !modern && receipt.status != modelReserved && receipt.status != body.Status {
			return reply{}, errConflict
		}
		if _, err := op.reconcileManagedModel(a.ID, key, body.modelObservation, nil, body.DispatchToken, false); err != nil {
			return reply{}, err
		}
	}
	op.event.Outcome = body.Status
	return respond(200, map[string]string{"request_id": body.RequestID, "status": body.Status}), nil
}

func (op *operation) reclaimModelCalls(a attemptState, t taskState) error {
	if err := op.interruptManagedModels(a.ID); err != nil {
		return err
	}
	if a.Used == 0 {
		return nil
	}
	action := "model.result"
	if a.ModelRoute == routeNodeDirect {
		action = "model.settle"
	}
	var agentRevision, assignmentRevision int64
	if snapshot := t.AgentSnapshot; snapshot != nil {
		agentRevision, assignmentRevision = snapshot.AgentRevision, snapshot.AssignmentRevision
	}
	_, err := op.exec(`WITH unsettled AS (
		UPDATE gateway_model_calls SET status='unknown'
		WHERE attempt_id=$1 AND status IN ('pending','reserved') RETURNING request_id
	)
	INSERT INTO gateway_audit (`+modelAuditFields+`,agent_id,actor_kind,actor_id,model_id,model_version,lease_version,
		agent_revision,assignment_revision)
	SELECT $2::timestamptz,$3,'unknown',$4,$5,$6,$7,$1,$8,'',$9::bigint,request_id,$10,
		$11,'system','gateway',$12,$13,$14,$15,$16 FROM unsettled`,
		a.ID, op.now, action, t.ProjectID, t.WorkspaceID, t.UserID, t.ID, a.NodeID, t.PolicyVersion, a.ModelRoute,
		t.AgentID, t.ModelID, a.ModelVersion, a.LeaseVersion, agentRevision, assignmentRevision)
	return err
}
