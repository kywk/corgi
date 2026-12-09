package gateway

import "encoding/json"

const rotationCompleted = "rotation_completed"

func rotateKey(op *operation) (reply, error) {
	p, key, err := op.manageKey(workbenchKeyIssue)
	if err != nil {
		return reply{}, err
	}
	var body struct {
		credentialLifetime
		OverlapDays json.RawMessage `json:"overlap_days"`
	}
	if err := decode(op.request, &body, true); err != nil {
		return reply{}, err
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
		WHERE id=$1 AND workspace_id=$2 AND project_id=$3 AND revoked_at IS NULL AND revoke_after IS NULL
		AND NOT EXISTS (SELECT 1 FROM gateway_keys WHERE supersedes_key_id=$1)`,
		key.ID, key.WorkspaceID, key.ProjectID, until)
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
	return op.saveKey(p, key, body.ExpiresAt)
}

func (key ProjectKey) governanceEvent(eventType string, data map[string]string) governanceEvent {
	return governanceEvent{Type: eventType, Scope: Scope{WorkspaceID: key.WorkspaceID, ProjectID: key.ProjectID},
		Subject: eventSubject{Kind: "key", ID: key.ID, LineageID: key.LineageID}, Data: data}
}

// revokeProjectKey reports whether this transaction revoked the Key. Both kinds
// of revocation emit only on this transition and let expire stop the Key's work.
func (op *operation) revokeProjectKey(key ProjectKey, reason string) (bool, error) {
	result, err := op.exec(`UPDATE gateway_keys SET revoked_at=$4 WHERE workspace_id=$1 AND project_id=$2 AND id=$3 AND revoked_at IS NULL`,
		key.WorkspaceID, key.ProjectID, key.ID, op.now)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	if err != nil || changed == 0 {
		return false, err
	}
	return true, op.emit(key.governanceEvent("key.revoked", map[string]string{"reason_code": reason}))
}

type dueKeyRotation struct {
	key           ProjectKey
	successorID   string
	policyVersion int64
}

func (op *operation) expireWithKeyRotations() error {
	// This sweep holds the existing transaction lock across Gateway instances.
	rows, err := op.rows(`SELECT k.id,k.lineage_id,k.workspace_id,k.project_id,s.id,p.policy_version
		FROM gateway_keys k JOIN gateway_keys s ON s.supersedes_key_id=k.id
		JOIN gateway_projects p ON p.workspace_id=k.workspace_id AND p.id=k.project_id
		WHERE k.revoked_at IS NULL AND k.revoke_after<=$1 ORDER BY k.revoke_after,k.id`, op.now)
	if err != nil {
		return err
	}
	due, err := collect(rows, func(row scanner) (dueKeyRotation, error) {
		var rotation dueKeyRotation
		key := &rotation.key
		err := row.Scan(&key.ID, &key.LineageID, &key.WorkspaceID, &key.ProjectID, &rotation.successorID, &rotation.policyVersion)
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
	changed, err := op.revokeProjectKey(key, rotationCompleted)
	if err != nil || !changed {
		return err
	}
	if err := op.audit(AuditEvent{At: op.now, Action: "key.revoke", Outcome: "ok", ReasonCode: rotationCompleted,
		WorkspaceID: key.WorkspaceID, ProjectID: key.ProjectID, PolicyVersion: rotation.policyVersion, CredentialID: key.ID,
		Actor: &Actor{Kind: "system", ID: "gateway"}}); err != nil {
		return err
	}
	return op.emit(key.governanceEvent("key.rotation_completed", map[string]string{"successor_key_id": rotation.successorID}))
}
