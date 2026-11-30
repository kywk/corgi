package gateway

import (
	"bytes"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"time"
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
	RequestID      string     `json:"request_id"`
	Status         string     `json:"status"`
	Dispatch       bool       `json:"dispatch"`
	DispatchBefore *time.Time `json:"dispatch_before,omitempty"`
}

func reserveModelCall(op *operation) (reply, error) {
	var body struct {
		Version   int64  `json:"lease_version"`
		RequestID string `json:"request_id"`
		SHA256    string `json:"request_sha256"`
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
	receipt, err := op.modelReceipt(a.ID, body.RequestID)
	if err == nil {
		if !bytes.Equal(hash, receipt.hash) {
			return reply{}, errConflict
		}
		op.event.Outcome = receipt.status
		return respond(200, modelReserveReply{RequestID: body.RequestID, Status: receipt.status}), nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return reply{}, err
	}
	// Receipt replay only reads prior state. New dispatch requires a live lease.
	if err := op.checkAttemptPolicy(a, t); err != nil {
		return reply{}, err
	}
	if err := op.checkModelBudget(a, t.ProjectID); err != nil {
		return reply{}, err
	}
	if err := op.recordModelCall(a.ID, body.RequestID, hash, modelReserved); err != nil {
		return reply{}, err
	}
	op.event.Outcome = modelReserved
	return respond(200, modelReserveReply{
		RequestID: body.RequestID, Status: modelReserved, Dispatch: true, DispatchBefore: &a.ExpiresAt,
	}), nil
}

func settleModelCall(op *operation) (reply, error) {
	var body struct {
		Version   int64  `json:"lease_version"`
		RequestID string `json:"request_id"`
		Status    string `json:"status"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	switch body.Status {
	case modelSucceeded, modelFailed, modelUnknown:
	default:
		return reply{}, invalid("Invalid model settlement status")
	}
	a, _, err := op.modelAttempt(body.Version, body.RequestID, routeNodeDirect)
	if err != nil {
		return reply{}, err
	}
	receipt, err := op.modelReceipt(a.ID, body.RequestID)
	if err != nil {
		return reply{}, missing(err)
	}
	switch receipt.status {
	case modelReserved:
		if _, err := op.exec(`UPDATE gateway_model_calls SET status=$3
			WHERE attempt_id=$1 AND request_id=$2`, a.ID, body.RequestID, body.Status); err != nil {
			return reply{}, err
		}
	case body.Status:
	default:
		return reply{}, errConflict
	}
	op.event.Outcome = body.Status
	return respond(200, map[string]string{"request_id": body.RequestID, "status": body.Status}), nil
}

func (op *operation) reclaimModelCalls(a attemptState, t taskState) error {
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
