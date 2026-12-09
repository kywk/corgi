package gateway

import (
	"encoding/json"
	"net/http"
	"slices"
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
	access := workbenchWorkspaceRoute(workbenchKeySuspend, RoleProjectAdmin)
	// The action is authorized against the stored Key scope in the handler.
	g.route("POST /v1/admin/projects/{project_id}/keys/{key_id}/suspend", adminSession, workbenchKeySuspend, suspendKey, access)
	g.route("POST /v1/admin/projects/{project_id}/keys/{key_id}/resume", adminSession, "key.resume", resumeKey, access)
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
	grants := append(op.adminGrants("", RolePlatformAdmin), op.workbenchGrants...)
	if len(grants) == 0 && !op.hasWorkbenchAction(workbenchKeySuspend) {
		return ProjectKey{}, errForbidden
	}
	p, err := op.managedProject()
	if err != nil {
		return ProjectKey{}, err
	}
	key, err := op.scanKey(op.row("SELECT "+keyFields+" FROM gateway_keys WHERE project_id=$1 AND id=$2",
		p.ID, op.request.PathValue("key_id")))
	if err != nil {
		return ProjectKey{}, err
	}
	covers := func(scope Scope) bool {
		return slices.ContainsFunc(grants, func(grant Grant) bool { return grant.Scope.covers(scope) })
	}
	if !covers(Scope{ProjectID: p.ID}) {
		if key.Role != RoleProject || len(key.WorkspaceIDs) == 0 {
			return ProjectKey{}, errNotFound
		}
		for _, id := range key.WorkspaceIDs {
			if !covers(Scope{ProjectID: p.ID, WorkspaceID: id}) {
				return ProjectKey{}, errNotFound
			}
		}
	}
	op.event.CredentialID = key.ID
	if len(key.WorkspaceIDs) == 1 {
		op.event.WorkspaceID = key.WorkspaceIDs[0]
	}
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
func (op *operation) suspendProjectKey(projectID, keyID, reasonCode, reason string) (ProjectKey, bool, error) {
	if reason == "" {
		reason = reasonCode
	}
	key, err := op.scanKey(op.row(`UPDATE gateway_keys
		SET suspended_at=$3,suspended_reason_code=$4,suspended_reason=$5
		WHERE project_id=$1 AND id=$2 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>$3)
		AND suspended_at IS NULL RETURNING `+keyFields, projectID, keyID, op.now, reasonCode, reason))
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
	key, changed, err := op.suspendProjectKey(key.ProjectID, key.ID, keyOperatorSuspended, reason)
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
	// The handover claim flow will release this guard when the new owner takes over.
	key, err = op.scanKey(op.row(`UPDATE gateway_keys
		SET suspended_at=NULL,suspended_reason_code=NULL,suspended_reason=NULL
		WHERE project_id=$1 AND id=$2 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>$3)
		AND suspended_at IS NOT NULL AND suspended_reason_code IS DISTINCT FROM $4 RETURNING `+keyFields,
		key.ProjectID, key.ID, op.now, keyHandoverOverdue))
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
