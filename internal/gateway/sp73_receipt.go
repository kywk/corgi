package gateway

import (
	"bytes"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"time"
)

var (
	errChildReceiptInvalid = &apiError{403, "receipt_invalid", "Execution receipt is invalid"}
	errChildReceiptExpired = &apiError{410, "receipt_expired", "Execution receipt has expired"}
)

const childReceiptTTL = 24 * time.Hour

// The caller has authorized T for read. Only the accepted managed finish
// and its atomically published answer can establish execution identity.
func (op *operation) childCompletion(taskID string) (crObject, time.Time, error) {
	var node, attempt, digest, input string
	var version int64
	var finished time.Time
	var hash, body []byte
	err := op.row(`SELECT a.node_id,a.id,a.lease_version,a.reclaimed_at,a.finish_hash,
 p.sha256,p.inline_body,CASE WHEN v.attempt_id IS NULL THEN p.sha256 ELSE s.input_sha256 END
 FROM gateway_tasks t
 JOIN gateway_attempts a ON a.task_id=t.id AND a.id=t.attempt_id AND a.kind='managed'
 JOIN gateway_artifact_parts p ON p.task_id=t.id AND p.artifact_id='answer' AND p.part_no=0 AND p.kind='data'
 LEFT JOIN gateway_agent_resource_verified_results v ON v.attempt_id=a.id
 LEFT JOIN gateway_agent_resource_step_evidence s ON s.attempt_id=a.id AND s.step_ordinal=1
 WHERE t.id=$1 AND t.subproject_epoch IS NOT NULL AND t.status='succeeded'
 AND a.reclaimed_at BETWEEN a.claimed_at AND a.expires_at
 AND a.finish_response->>'status'='succeeded' AND a.finish_response->>'task_id'=t.id
 AND a.finish_response->>'workspace_id'=t.workspace_id AND a.finish_response->>'project_id'=t.project_id
 AND a.finish_response#>>'{attempt,attempt_id}'=a.id AND a.finish_response#>>'{attempt,node_id}'=a.node_id
 AND a.finish_response#>>'{attempt,lease_version}'=a.lease_version::text
 AND (v.attempt_id IS NULL OR (v.task_id=t.id AND v.lease_version=a.lease_version
 AND v.policy_snapshot_digest=a.agent_resource_policy_snapshot_digest AND v.output_sha256=p.sha256
 AND s.input_sha256 IS NOT NULL))
 AND NOT (`+taskResourcePolicyEmergency+`) AND NOT (`+taskPinnedResourceRevoked+`)`, taskID).
		Scan(&node, &attempt, &version, &finished, &hash, &digest, &body, &input)
	if err == sql.ErrNoRows {
		return nil, time.Time{}, nil
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	// Metadata retention can remove the body after delivery. The finish
	// hash still binds the original input, even when Gateway redacted it.
	if !bytes.Equal(hash, verifiedFinishHash(version, input)) || body != nil && textSHA256(string(body)) != digest {
		return nil, time.Time{}, nil
	}
	expires := finished.UTC().Add(childReceiptTTL)
	return crObject{"taskId": taskID, "nodeId": node, "attemptId": attempt, "leaseVersion": version, "resultDigest": digest,
		"issuedAt": finished.UTC().Format(time.RFC3339Nano), "expiresAt": expires.Format(time.RFC3339Nano)}, expires, nil
}

// Authenticate all seven fields as associated data with a fresh nonce per
// issuance. Re-reading the task never extends the completion-based deadline.
func childReceiptData(fields crObject) []byte {
	return append([]byte("corgi/child-execution-receipt/v1\x00"), jsonHash(fields)...)
}

func (op *operation) childReceipt(taskID string) (crObject, error) {
	fields, expires, err := op.childCompletion(taskID)
	if err != nil || fields == nil || !op.now.Before(expires) {
		return nil, err
	}
	return op.gateway.issueChildReceipt(fields), nil
}

func (g *Gateway) issueChildReceipt(fields crObject) crObject {
	nonce := make([]byte, g.cipher.NonceSize())
	rand.Read(nonce)
	id := g.cipher.Seal(nonce, nonce, nil, childReceiptData(fields))
	fields["receiptId"] = base64.RawURLEncoding.EncodeToString(id)
	return fields
}

func (op *operation) verifyChildReceipt(taskID string) (crObject, error) {
	got, err := subprojectBody(op.request, 8)
	if err != nil {
		return nil, errChildReceiptInvalid
	}
	fields, expires, err := op.childCompletion(taskID)
	if err != nil {
		return nil, err
	}
	return op.checkChildReceipt(got, fields, expires)
}

func (op *operation) checkChildReceipt(got, fields crObject, expires time.Time) (crObject, error) {
	id, _ := got["receiptId"].(string)
	delete(got, "receiptId")
	aead := op.gateway.cipher
	n := aead.NonceSize()
	raw, err := base64.RawURLEncoding.DecodeString(id)
	if fields == nil || err != nil || len(raw) != n+aead.Overhead() || base64.RawURLEncoding.EncodeToString(raw) != id ||
		!bytes.Equal(jsonHash(got), jsonHash(fields)) {
		return nil, errChildReceiptInvalid
	}
	if _, err = aead.Open(nil, raw[:n], raw[n:], childReceiptData(fields)); err != nil {
		return nil, errChildReceiptInvalid
	}
	if !op.now.Before(expires) {
		return nil, errChildReceiptExpired
	}
	return crObject{"valid": true}, nil
}
