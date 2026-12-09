package gateway

import (
	"errors"
	"slices"

	"github.com/whippet/corgi/internal/modelmeter"
)

var errWorkbenchModelNotSent = &apiError{502, "workbench_model_not_sent", "Gateway confirmed the model request was not sent"}

func (op *operation) checkWorkbenchConsumer(t taskState, d workbenchDispatchState) error {
	if d.Scope != (Scope{WorkspaceID: t.WorkspaceID, ProjectID: t.ProjectID}) || !validID(t.UserID) {
		return errPolicy
	}
	var active bool
	err := op.row(`SELECT EXISTS (
		SELECT 1 FROM gateway_projects p JOIN gateway_workspaces w ON w.id=p.workspace_id
		WHERE p.workspace_id=$1 AND p.id=$2 AND p.status<>'archived' AND w.status='active'
	) AND EXISTS (
		SELECT 1 FROM gateway_keys k
		WHERE k.id=$3 AND k.workspace_id=$1 AND k.project_id=$2
			AND k.lineage_id=$4 AND k.revoked_at IS NULL
	)`, t.WorkspaceID, t.ProjectID, t.keyID, t.keyLineageID).Scan(&active)
	if err != nil {
		return err
	}
	if !active {
		return errPolicy
	}
	return nil
}

func (op *operation) checkWorkbenchLease(t taskState, modelVersion int64) error {
	if !t.workbench {
		return nil
	}
	d, err := op.workbenchDispatchState(t.ID)
	if err != nil {
		return err
	}
	if err := op.checkWorkbenchConsumer(t, d); err != nil {
		return err
	}
	_, route, err := op.currentWorkbenchRoute(d.Scope, d.Target)
	if workbenchCandidateDenied(err) {
		return errPolicy
	}
	if err != nil {
		return err
	}
	if !slices.Contains(route.Agents, t.AgentID) {
		return errPolicy
	}
	if t.AgentSnapshot == nil || t.AgentSnapshot.ProviderID != d.Model.ProviderID ||
		t.AgentSnapshot.ModelID != d.Model.ModelID || t.AgentSnapshot.ModelRoute != t.AttemptModelRoute {
		return errPolicy
	}
	model, err := op.gateway.workbenchDispatch.binding(op, d.Scope, *t.AgentSnapshot)
	if workbenchCandidateDenied(err) || err == nil && (model != d.Model || modelVersion != d.Model.Version) {
		return errPolicy
	}
	return err
}

// A waiting task may lose its first candidate before a lease exists. Advance
// under the scheduling lock, then use the regular node and quota checks.
func (op *operation) refreshWorkbenchCandidate(t taskState) (taskState, bool, error) {
	d, err := op.workbenchDispatchState(t.ID)
	if err != nil {
		return t, false, err
	}
	if err := op.checkWorkbenchConsumer(t, d); err != nil {
		if !errors.Is(err, errPolicy) {
			return t, false, err
		}
		return t, false, op.stopQueuedWorkbenchTask(t.ID)
	}
	active, err := op.resolveWorkbenchCandidate(d.Scope, d.Target, t.AgentID, d.Revision, t.CreatedAt)
	if err == nil && (active.Model != d.Model || !subset(t.Tools, active.Snapshot.Tools)) {
		err = errPolicy
	}
	if policy := active.Snapshot.ResourcePolicy; err == nil && policy != nil && policy.RequiresV2() &&
		(t.resourcePolicy == nil || t.resourcePolicy.PolicySnapshotDigest != policy.PolicySnapshotDigest) {
		err = errPolicy
	}
	if err == nil {
		return t, true, nil
	}
	if !workbenchCandidateDenied(err) {
		return t, false, err
	}
	if t.ResumeInput != nil {
		return t, false, op.stopQueuedWorkbenchTask(t.ID)
	}
	next, err := op.advanceWorkbenchCandidate(t, d, []workbenchSkippedAgent{{t.AgentID, err.Error()}})
	if err != nil {
		return t, false, err
	}
	if !next {
		return t, false, op.stopQueuedWorkbenchTask(t.ID)
	}
	t, err = op.task(t.ID)
	return t, err == nil, err
}

func (op *operation) stopQueuedWorkbenchTask(taskID string) error {
	_, err := op.exec(`UPDATE gateway_tasks SET status='cancelled',reason_code='policy_revoked',updated_at=$2
		WHERE id=$1 AND status='queued'`, taskID, op.now)
	return err
}

func (op *operation) stopWorkbenchLease(t taskState) error {
	if _, err := op.exec(`UPDATE gateway_tasks SET status='cancelling',reason_code='policy_revoked',result_ref='',updated_at=$2
		WHERE id=$1 AND status='running'`, t.ID, op.now); err != nil {
		return err
	}
	if err := op.notifyNode(t.Attempt.NodeID, WakeLease); err != nil {
		return err
	}
	return op.interruptManagedModels(t.Attempt.ID)
}

func (op *operation) advanceWorkbenchCandidate(t taskState, d workbenchDispatchState, skipped []workbenchSkippedAgent) (bool, error) {
	candidate, further, err := op.selectWorkbenchCandidate(d.Scope, d.Target,
		d.Revision, t.CreatedAt, d.CandidateIDs, d.Index+1)
	skipped = append(skipped, further...)
	if workbenchCandidateDenied(err) {
		return false, op.appendWorkbenchSkips(t.ID, skipped)
	}
	if err != nil {
		return false, err
	}
	return true, op.projectWorkbenchCandidate(t.ID, candidate, skipped)
}

func confirmedWorkbenchModelNotSent(entry modelLedgerEntry) bool {
	return entry.State == ledgerReleased && entry.Outcome == modelNotSent && entry.Reason == modelmeter.ProviderConnectFailed
}

func (op *operation) workbenchModelRequestNotSent(attemptID, requestID string) (bool, error) {
	var confirmed bool
	err := op.row(`SELECT COALESCE(bool_and(state='released' AND outcome IS NOT DISTINCT FROM 'not_sent')
		AND bool_or(reason_code='provider_connect_failed'),false)
		FROM gateway_model_ledger WHERE attempt_id=$1 AND request_id=$2`, attemptID, requestID).Scan(&confirmed)
	return confirmed, err
}

type workbenchCompletion struct {
	outcome string
	reason  string
}

func (c workbenchCompletion) canAdvance(target WorkbenchTarget) bool {
	return c.outcome == modelNotSent && target.Type == "group"
}

type workbenchDeliveryEvidence struct {
	unresolvedModel bool
	providerNotSent bool
	possiblySent    bool
	toolUsed        bool
}

func (e workbenchDeliveryEvidence) completion(status string, workerNotSent bool) workbenchCompletion {
	switch {
	case e.unresolvedModel || workerNotSent && e.toolUsed:
		return workbenchCompletion{modelUnknown, "outcome_unknown"}
	case workerNotSent && e.providerNotSent && !e.possiblySent:
		return workbenchCompletion{modelNotSent, modelmeter.ProviderConnectFailed}
	default:
		return workbenchCompletion{outcome: status}
	}
}

func (op *operation) workbenchCompletion(a attemptState, body finishAttemptRequest) (workbenchCompletion, error) {
	if body.Status != "failed" && body.Status != "cancelled" {
		return workbenchCompletion{outcome: body.Status}, nil
	}
	var e workbenchDeliveryEvidence
	err := op.row(`SELECT
		EXISTS (SELECT 1 FROM gateway_model_ledger WHERE attempt_id=$1 AND (state='started' OR outcome='unknown')),
		EXISTS (SELECT 1 FROM gateway_model_ledger WHERE attempt_id=$1 AND state='released' AND outcome='not_sent'
			AND reason_code='provider_connect_failed'),
		EXISTS (SELECT 1 FROM gateway_model_ledger WHERE attempt_id=$1 AND
			NOT (state='released' AND outcome IS NOT DISTINCT FROM 'not_sent')),
		EXISTS (SELECT 1 FROM gateway_tool_grants WHERE attempt_id=$1 AND used_at IS NOT NULL)`,
		a.ID).Scan(&e.unresolvedModel, &e.providerNotSent, &e.possiblySent, &e.toolUsed)
	if err != nil {
		return workbenchCompletion{}, err
	}
	return e.completion(body.Status, body.DispatchOutcome != nil), nil
}

// Count a logical model request if any of its physical routes may have sent.
// The existing model ledger handles cost release and unknown reservations.
func (op *operation) workbenchChargedModelRequests(a attemptState) (int64, error) {
	var released int64
	err := op.row(`SELECT count(*) FROM gateway_model_calls c WHERE c.attempt_id=$1
		AND EXISTS (SELECT 1 FROM gateway_model_ledger l WHERE l.attempt_id=c.attempt_id AND l.request_id=c.request_id)
		AND NOT EXISTS (SELECT 1 FROM gateway_model_ledger l WHERE l.attempt_id=c.attempt_id AND l.request_id=c.request_id
			AND NOT (l.state='released' AND l.outcome IS NOT DISTINCT FROM 'not_sent'))`, a.ID).Scan(&released)
	return a.Used - released, err
}

func (op *operation) finishWorkbenchDispatch(a attemptState, t *taskState, c workbenchCompletion) error {
	if _, err := op.exec(`UPDATE gateway_dispatch_attempts SET outcome=$2,reason_code=$3 WHERE attempt_id=$1`,
		a.ID, c.outcome, c.reason); err != nil {
		return err
	}
	if c.outcome == modelUnknown && t.Status == "failed" {
		t.ReasonCode = c.reason
	}
	op.taskEvent.reason = c.reason
	if c.outcome != modelNotSent {
		return nil
	}
	t.ReasonCode = c.reason
	if t.ResumeInput != nil {
		return nil
	}
	d, err := op.workbenchDispatchState(t.ID)
	if err != nil || !c.canAdvance(d.Target) {
		return err
	}
	if err := op.checkWorkbenchConsumer(*t, d); err != nil {
		if errors.Is(err, errPolicy) {
			return nil
		}
		return err
	}
	advanced, err := op.advanceWorkbenchCandidate(*t, d, nil)
	if err == nil && advanced {
		t.Status, t.ReasonCode = "queued", ""
	}
	return err
}
