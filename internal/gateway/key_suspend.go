package gateway

import (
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

func keySuspensionReason(r *http.Request) (string, error) {
	var body struct {
		Reason string `json:"reason"`
	}
	if err := decode(r, &body, false); err != nil {
		return "", err
	}
	reason := strings.TrimSpace(body.Reason)
	if keyLeakSourceCredential.MatchString(reason) || !validLabel(reason, requestLimit) {
		return "", invalid("A reason is required")
	}
	return reason, nil
}

func (op *operation) suspendProjectKey(w, lineage, id, code, reason string) (ProjectKey, bool, error) {
	if reason == "" {
		reason = code
	}
	result, err := op.exec(`UPDATE gateway_key_lineages l SET suspended_at=$4,suspended_reason_code=$5,suspended_reason=$6
 WHERE workspace_id=$1 AND lineage_id=$2 AND revoked_at IS NULL AND suspended_at IS NULL
 AND EXISTS (SELECT FROM gateway_keys k WHERE k.workspace_id=$1 AND k.lineage_id=$2 AND k.id=$3 AND k.revoked_at IS NULL AND k.expires_at>$4)`, w, lineage, id, op.now, code, reason)
	if err != nil {
		return ProjectKey{}, false, err
	}
	n, err := result.RowsAffected()
	if n == 0 || err != nil {
		return ProjectKey{}, false, err
	}
	if err := op.bumpKeyRevision(w); err != nil {
		return ProjectKey{}, false, err
	}
	k, err := op.lineage(w, lineage)
	if err != nil {
		return k, false, err
	}
	return k, true, op.emit(k.governanceEvent("key.suspended", map[string]string{"reason_code": code}))
}

func suspendKey(op *operation) (reply, error) { return op.setKeySuspended(true) }

func resumeKey(op *operation) (reply, error) { return op.setKeySuspended(false) }

func (op *operation) setKeySuspended(suspend bool) (reply, error) {
	var b struct {
		Revision *int64 `json:"revision"`
		Reason   string `json:"reason"`
	}
	if err := decode(op.request, &b, false); err != nil {
		return reply{}, err
	}
	k, err := op.manageKey(workbenchKeySuspend, b.Revision)
	if err != nil {
		return reply{}, err
	}
	if !validLabel(b.Reason, requestLimit) || keyLeakSourceCredential.MatchString(b.Reason) {
		return reply{}, invalid("A reason is required")
	}
	if k.Status == "expired" || k.Status == "revoked" {
		return reply{}, errKeySuspensionState
	}
	if (k.suspendedAt != nil) == suspend {
		op.event.Action = ""
		return respond(200, k), nil
	}
	op.event.Reason = b.Reason
	if suspend {
		op.event.ReasonCode = keyOperatorSuspended
		updated, changed, err := op.suspendProjectKey(k.WorkspaceID, k.LineageID, k.ID, keyOperatorSuspended, b.Reason)
		if err == nil && !changed {
			return reply{}, errKeySuspensionState
		}
		return respond(200, updated), err
	}
	if k.HandoverState == keyHandoverSuspendedPending {
		return reply{}, errKeySuspensionState
	}
	_, err = op.exec(`UPDATE gateway_key_lineages SET suspended_at=NULL,suspended_reason=NULL,suspended_reason_code=NULL WHERE workspace_id=$1 AND lineage_id=$2`, k.WorkspaceID, k.LineageID)
	if err != nil {
		return reply{}, err
	}
	if err := op.emit(k.governanceEvent("key.resumed", map[string]string{"reason_code": keyOperatorResumed})); err != nil {
		return reply{}, err
	}
	op.event.ReasonCode = keyOperatorResumed
	return op.keyResult(k)
}
