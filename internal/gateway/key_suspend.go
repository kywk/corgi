package gateway

import (
	"encoding/json"
	"net/http"
	"strings"
)

const (
	keyOperatorSuspended = "operator_suspended"
	keyOperatorResumed   = "operator_resumed"
	keyHandoverOverdue   = "handover_overdue"
)

var (
	errCredentialSuspended = &apiError{http.StatusUnauthorized, "credential_suspended", "Credential is suspended"}
	errKeySuspensionState  = &apiError{http.StatusConflict, "invalid_state", "Operation is invalid in the current state"}
)

func (g *Gateway) keySuspensionRoutes() {
	const key = "/v1/admin/workspaces/{workspace_id}/projects/{project_id}/keys/{key_id}"
	g.route("POST "+key+"/suspend", workbenchKeySuspend, workbenchKeySuspend, suspendKey)
	g.route("POST "+key+"/resume", workbenchKeySuspend, "key.resume", resumeKey)
}

func (key ProjectKey) MarshalJSON() ([]byte, error) {
	// The shared governance projection has already resolved revocation and expiry.
	if key.Status == "active" && key.suspendedAt != nil {
		key.Status = "suspended"
	}
	type projectKeyWire ProjectKey
	return json.Marshal(projectKeyWire(key))
}

func (op *operation) authorizedKeyForSuspension() (ProjectKey, error) {
	p, err := op.pathProject(workbenchKeySuspend)
	if err != nil {
		return ProjectKey{}, err
	}
	key, err := op.scanKey(op.row("SELECT "+keyFields+" FROM gateway_keys WHERE workspace_id=$1 AND project_id=$2 AND id=$3",
		p.WorkspaceID, p.ID, op.request.PathValue("key_id")))
	if err != nil {
		return ProjectKey{}, err
	}
	if err := p.checkWritable(); err != nil {
		return ProjectKey{}, err
	}
	op.event.CredentialID = key.ID
	return key, nil
}

func keySuspensionReason(r *http.Request) (string, error) {
	var body struct {
		Reason string `json:"reason"`
	}
	if err := decode(r, &body, false); err != nil {
		return "", err
	}
	reason := strings.TrimSpace(body.Reason)
	if !validLabel(reason, requestLimit) {
		return "", invalid("A reason is required")
	}
	return reason, nil
}

// suspendProjectKey changes one active Key and emits its event in this transaction.
// Automation can leave reason empty to display the reason code. A repeated
// suspension returns changed=false so scheduled callers can retry safely.
// Callers record the audit entry in the same transaction.
func (op *operation) suspendProjectKey(workspaceID, projectID, keyID, reasonCode, reason string) (ProjectKey, bool, error) {
	if reason == "" {
		reason = reasonCode
	}
	key, err := op.scanKey(op.row(`UPDATE gateway_keys
		SET suspended_at=$4,suspended_reason_code=$5,suspended_reason=$6
		WHERE workspace_id=$1 AND project_id=$2 AND id=$3 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>$4)
		AND suspended_at IS NULL RETURNING `+keyFields, workspaceID, projectID, keyID, op.now, reasonCode, reason))
	if err == errNotFound {
		return ProjectKey{}, false, nil
	}
	if err != nil {
		return ProjectKey{}, false, err
	}
	if err := op.emit(key.governanceEvent("key.suspended", map[string]string{"reason_code": reasonCode})); err != nil {
		return ProjectKey{}, false, err
	}
	return key, true, nil
}

func suspendKey(op *operation) (reply, error) {
	key, err := op.authorizedKeyForSuspension()
	if err != nil {
		return reply{}, err
	}
	reason, err := keySuspensionReason(op.request)
	if err != nil {
		return reply{}, err
	}
	key, changed, err := op.suspendProjectKey(key.WorkspaceID, key.ProjectID, key.ID, keyOperatorSuspended, reason)
	if err != nil {
		return reply{}, err
	}
	if !changed {
		return reply{}, errKeySuspensionState
	}
	op.event.ReasonCode, op.event.Reason = keyOperatorSuspended, reason
	return respond(http.StatusOK, key), nil
}

func resumeKey(op *operation) (reply, error) {
	key, err := op.authorizedKeyForSuspension()
	if err != nil {
		return reply{}, err
	}
	reason, err := keySuspensionReason(op.request)
	if err != nil {
		return reply{}, err
	}
	key, err = op.scanKey(op.row(`UPDATE gateway_keys
		SET suspended_at=NULL,suspended_reason_code=NULL,suspended_reason=NULL
		WHERE workspace_id=$1 AND project_id=$2 AND id=$3 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>$4)
		AND suspended_at IS NOT NULL AND handover_state<>'suspended_pending' RETURNING `+keyFields,
		key.WorkspaceID, key.ProjectID, key.ID, op.now))
	if err == errNotFound {
		return reply{}, errKeySuspensionState
	}
	if err != nil {
		return reply{}, err
	}
	if err := op.emit(key.governanceEvent("key.resumed", map[string]string{"reason_code": keyOperatorResumed})); err != nil {
		return reply{}, err
	}
	op.event.ReasonCode, op.event.Reason = keyOperatorResumed, reason
	return respond(http.StatusOK, key), nil
}
