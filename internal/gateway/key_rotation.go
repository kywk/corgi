package gateway

import (
	"encoding/json"
	"time"
)

const rotationCompleted = "rotation_completed"

func rotateKey(op *operation) (reply, error) {
	var body struct {
		Revision    *int64          `json:"revision"`
		ExpiresAt   *time.Time      `json:"expiresAt"`
		OverlapDays json.RawMessage `json:"overlapDays"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	key, err := op.manageKey(workbenchKeyIssue, body.Revision)
	if err != nil {
		return reply{}, err
	}
	if key.Status != "active" || key.HandoverState != "none" {
		return reply{}, errState
	}
	settings, err := op.loadGovernanceSettings()
	if err != nil {
		return reply{}, err
	}
	days := settings.RotationOverlapDefaultDays
	if body.OverlapDays != nil {
		// The field is optional, but an explicit value must be a positive integer.
		days = 0
		if err := json.Unmarshal(body.OverlapDays, &days); err != nil || days < 1 || days > settings.RotationOverlapMaxDays {
			return reply{}, invalid("Invalid request")
		}
	}
	until, err := governanceDeadline(op.now, days)
	if err != nil {
		return reply{}, err
	}
	// Updates and issuance share a transaction. A failed issue leaves the old Key unchanged.
	result, err := op.exec(`UPDATE gateway_keys SET revoke_after=$4
		WHERE id=$1 AND workspace_id=$2 AND lineage_id=$3 AND revoked_at IS NULL AND revoke_after IS NULL
		AND NOT EXISTS (SELECT 1 FROM gateway_keys WHERE supersedes_key_id=$1)`,
		key.ID, key.WorkspaceID, key.LineageID, until)
	if err != nil {
		return reply{}, err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return reply{}, err
	}
	if changed == 0 {
		return reply{}, &apiError{409, "invalid_state", "Operation is invalid in the current state"}
	}
	op.event.ReasonCode = "rotated"
	key.SupersedesKeyID = &key.ID
	return op.saveKey(key, body.ExpiresAt)
}

func (key ProjectKey) governanceEvent(eventType string, data map[string]string) governanceEvent {
	return governanceEvent{Type: eventType, Scope: Scope{WorkspaceID: key.WorkspaceID},
		Subject: eventSubject{Kind: "key", ID: key.ID, LineageID: key.LineageID}, Data: data}
}

func revokeKey(op *operation) (reply, error) {
	var body struct {
		Revision *int64 `json:"revision"`
		Reason   string `json:"reason"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	k, err := op.manageKey(workbenchKeyIssue, body.Revision)
	if err != nil {
		return reply{}, err
	}
	changed, err := op.revokeProjectKey(k, "revoked")
	if err != nil {
		return reply{}, err
	}
	if !changed {
		op.event.Action = ""
	}
	op.event.ReasonCode = "revoked"
	if validLabel(body.Reason, 1024) && !keyLeakSourceCredential.MatchString(body.Reason) {
		op.event.Reason = body.Reason
	}
	updated, err := op.lineage(k.WorkspaceID, k.LineageID)
	return respond(200, updated), err
}

// Explicit revocation closes the entire lineage, including overlap credentials.
func (op *operation) revokeProjectKey(key ProjectKey, reason string) (bool, error) {
	result, err := op.exec(`UPDATE gateway_key_lineages SET revoked_at=$3 WHERE workspace_id=$1 AND lineage_id=$2 AND revoked_at IS NULL`, key.WorkspaceID, key.LineageID, op.now)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	if count == 0 || err != nil {
		return false, err
	}
	if _, err = op.exec(`UPDATE gateway_keys SET revoked_at=$3 WHERE workspace_id=$1 AND lineage_id=$2 AND revoked_at IS NULL`, key.WorkspaceID, key.LineageID, op.now); err != nil {
		return false, err
	}
	if err := op.bumpKeyRevision(key.WorkspaceID); err != nil {
		return false, err
	}
	return true, op.emit(key.governanceEvent("key.revoked", map[string]string{"reason_code": reason}))
}

type dueKeyRotation struct {
	key         ProjectKey
	successorID string
}

func (op *operation) expireWithKeyRotations() error {
	// This sweep holds the existing transaction lock across Gateway instances.
	rows, err := op.rows(`SELECT k.id,k.lineage_id,k.workspace_id,s.id
		FROM gateway_keys k JOIN gateway_keys s ON s.supersedes_key_id=k.id
		WHERE k.revoked_at IS NULL AND k.revoke_after<=$1 ORDER BY k.revoke_after,k.id`, op.now)
	if err != nil {
		return err
	}
	due, err := collect(rows, func(row scanner) (dueKeyRotation, error) {
		var rotation dueKeyRotation
		key := &rotation.key
		err := row.Scan(&key.ID, &key.LineageID, &key.WorkspaceID, &rotation.successorID)
		return rotation, err
	})
	if err != nil {
		return err
	}
	for _, rotation := range due {
		if err := op.completeKeyRotation(rotation); err != nil {
			return err
		}
	}
	return op.expire()
}

func (op *operation) completeKeyRotation(rotation dueKeyRotation) error {
	key := rotation.key
	if _, err := op.exec("UPDATE gateway_keys SET revoked_at=$2 WHERE id=$1 AND revoked_at IS NULL", key.ID, op.now); err != nil {
		return err
	}
	if err := op.bumpKeyRevision(key.WorkspaceID); err != nil {
		return err
	}
	if err := op.emit(key.governanceEvent("key.revoked", map[string]string{"reason_code": rotationCompleted})); err != nil {
		return err
	}
	if err := op.audit(AuditEvent{At: op.now, Action: "key.revoke", Outcome: "ok", ReasonCode: rotationCompleted,
		WorkspaceID: key.WorkspaceID, CredentialID: key.ID,
		Actor: &Actor{Kind: "system", ID: "gateway"}}); err != nil {
		return err
	}
	return op.emit(key.governanceEvent("key.rotation_completed", map[string]string{"successor_key_id": rotation.successorID}))
}
