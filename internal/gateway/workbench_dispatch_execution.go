package gateway

import (
	"database/sql"

	"github.com/whippet/corgi/internal/modelmeter"
)

var errWorkbenchModelNotSent = &apiError{502, "workbench_model_not_sent", "Gateway confirmed the model request was not sent"}

// Internal runs have no publication. Published tasks retain the consumer
// and principal binding. A Key grant authorizes admission, not the lifetime
// of an accepted task. OAuth clients keep their separate execution policy.
func (op *operation) checkWorkbenchConsumer(t taskState, d workbenchDispatchState) error {
	_, err := op.workbenchConsumerEpoch(t, d)
	return err
}

func (op *operation) workbenchConsumerEpoch(t taskState, d workbenchDispatchState) (bool, error) {
	if d.Scope != (Scope{WorkspaceID: t.WorkspaceID, ProjectID: t.ProjectID}) || !validID(t.UserID) {
		return false, errPolicy
	}
	var closed bool
	err := op.row(`SELECT closed.epoch IS NOT NULL FROM gateway_tasks t `+closedTaskEpochJoin+`
 JOIN gateway_projects p ON (p.workspace_id,p.id)=(t.workspace_id,t.project_id)
 JOIN gateway_workspaces w ON w.id=p.workspace_id AND w.status='active'
 LEFT JOIN gateway_keys k ON (k.workspace_id,k.id,k.lineage_id)=(w.id,t.key_id,t.key_lineage_id)
 LEFT JOIN gateway_consumers c ON (c.workspace_id,c.project_id,c.id)=(w.id,p.id,t.consumer_id)
 LEFT JOIN gateway_publications b ON (b.workspace_id,b.project_id,b.id)=(w.id,p.id,t.publication_id)
 WHERE t.id=$1 AND w.id=$2 AND p.id=$3
 AND ((t.subproject_execution AND c.enabled) OR (k.id IS NOT NULL AND (t.consumer_id IS NULL OR c.lineage_id=k.lineage_id))
 OR (t.key_id IS NULL AND c.lineage_id IS NULL AND c.enabled AND EXISTS (SELECT FROM gateway_oauth_clients o
 WHERE (o.workspace_id,o.project_id,o.consumer_id)=(w.id,p.id,c.id) AND o.enabled)
 AND (CASE WHEN t.resume_input IS NULL THEN 'invoke' ELSE 'resume' END)=ANY(c.actions)
 AND ('*'=ANY(c.targets) OR b.alias=ANY(c.targets))))
 AND (t.consumer_id IS NULL OR ((closed.epoch IS NOT NULL OR (b.enabled AND EXISTS (
 SELECT FROM gateway_access_client_projects cp JOIN gateway_access_clients ac
 ON (ac.workspace_id,ac.id)=(cp.workspace_id,cp.access_client_id)
 WHERE (cp.workspace_id,cp.access_client_id,cp.project_id)=(c.workspace_id,c.access_client_id,c.project_id)
 AND ac.enabled AND cp.enabled
 AND (CASE WHEN t.resume_input IS NULL THEN 'invoke' ELSE 'resume' END)=ANY(cp.actions)
 AND ('*'=ANY(cp.targets) OR b.alias=ANY(cp.targets)))))
 AND t.cancel_requested_at IS NULL AND NOT t.reconciliation_pending
 AND t.principal_id=t.user_id AND t.publication_revision=$4 AND b.id=$5 AND (closed.epoch IS NOT NULL OR p.policy->'capabilities' ? t.capability)))
 FOR SHARE OF p`, t.ID, t.WorkspaceID, t.ProjectID, d.Revision, publicationBinding{Target: d.Target}.id()).Scan(&closed)
	if err == sql.ErrNoRows {
		return false, errPolicy
	}
	if err != nil {
		return false, err
	}
	return closed, op.checkTaskResourcePolicy(t)
}

func (op *operation) checkWorkbenchLease(t taskState, modelVersion int64) error {
	if err := op.checkExecutionBinding(t.ID, t.AgentID, true); err != nil {
		return err
	}
	if !t.workbench {
		return nil
	}
	d, err := op.workbenchDispatchState(t.ID)
	if err != nil {
		return err
	}
	closed, err := op.workbenchConsumerEpoch(t, d)
	if err != nil {
		return err
	}
	active, err := op.acceptedCandidate(t, d, closed)
	if err == nil {
		// Candidate resolution already checks live policy. Compare its contents
		// against the version pinned at admission, including the tool ceiling.
		active.Snapshot.PolicyVersion = t.PolicyVersion
		err = op.applyInvocationBinding(t.ID, &active.WorkbenchAttemptConfiguration)
	}
	if workbenchCandidateDenied(err) {
		return errPolicy
	}
	if err != nil {
		return err
	}
	if !matchesWorkbenchCandidate(t, d, active) || t.AgentSnapshot.ModelRoute != t.AttemptModelRoute || modelVersion != d.Model.Version {
		return errPolicy
	}
	return nil
}

func matchesWorkbenchCandidate(t taskState, d workbenchDispatchState, active workbenchCandidate) bool {
	s := t.AgentSnapshot
	if d.Index < 0 || d.Index >= len(d.CandidateIDs) || d.CandidateIDs[d.Index] != t.AgentID ||
		active.PublicationRevision != d.Revision || active.Target != d.Target || s == nil || active.Model != d.Model || s.ProviderID != d.Model.ProviderID || s.ModelID != d.Model.ModelID ||
		s.AgentID != active.Snapshot.AgentID || s.ModelRoute != active.Snapshot.ModelRoute ||
		s.AgentRevision != active.Snapshot.AgentRevision || s.AssignmentRevision != active.Snapshot.AssignmentRevision ||
		s.Capability != active.Snapshot.Capability || s.ModelRequests != active.Snapshot.ModelRequests ||
		!subset(s.Tools, active.Snapshot.Tools) {
		return false
	}
	policy := active.Snapshot.ResourcePolicy
	return policy == nil || !policy.RequiresV2() || (t.resourcePolicy != nil && t.resourcePolicy.PolicySnapshotDigest == policy.PolicySnapshotDigest)
}

// A waiting task may lose its first candidate before a lease exists. Advance
// under the scheduling lock, then use the regular node and quota checks.
func (op *operation) refreshWorkbenchCandidate(t taskState) (taskState, bool, error) {
	d, err := op.workbenchDispatchState(t.ID)
	if err != nil {
		return t, false, err
	}
	closed, err := op.workbenchConsumerEpoch(t, d)
	if err != nil {
		if !workbenchCandidateDenied(err) {
			return t, false, err
		}
		return t, false, op.stopQueuedWorkbenchTask(t.ID)
	}
	// A paused fallback retains the failed candidate until the publication
	// is enabled again. Never retry that member or advance twice.
	if t.Attempt != nil && d.Target.Type == "group" && t.ResumeInput == nil && t.PriorResultRef == "" {
		var pending bool
		if err := op.row(`SELECT EXISTS (SELECT FROM gateway_dispatch_attempts
			WHERE task_id=$1 AND attempt_id=$2 AND candidate_index=$3 AND outcome='not_sent')`,
			t.ID, t.Attempt.ID, d.Index).Scan(&pending); err != nil {
			return t, false, err
		}
		if pending {
			return op.advanceQueuedWorkbenchCandidate(t, d, nil)
		}
	}
	active, err := op.acceptedCandidate(t, d, closed)
	if err == nil {
		err = op.applyInvocationBinding(t.ID, &active.WorkbenchAttemptConfiguration)
	}
	if err == nil && !matchesWorkbenchCandidate(t, d, active) {
		err = errPolicy
	}
	if err == nil {
		return t, true, nil
	}
	if !workbenchCandidateDenied(err) {
		return t, false, err
	}
	if t.ResumeInput != nil || t.PriorResultRef != "" {
		return t, false, op.stopQueuedWorkbenchTask(t.ID)
	}
	return op.advanceQueuedWorkbenchCandidate(t, d, []workbenchSkippedAgent{{t.AgentID, err.Error()}})
}

func (op *operation) advanceQueuedWorkbenchCandidate(t taskState, d workbenchDispatchState, skipped []workbenchSkippedAgent) (taskState, bool, error) {
	next, err := op.advanceWorkbenchCandidate(t, d, 0, skipped)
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

func (op *operation) advanceWorkbenchCandidate(t taskState, d workbenchDispatchState, released int64, skipped []workbenchSkippedAgent) (bool, error) {
	p, err := op.project(t.WorkspaceID, t.ProjectID)
	if err != nil {
		return false, err
	}
	// Completion releases the confirmed unsent reservation later in this transaction.
	p.ModelRequestsReserved -= released
	for start := d.Index + 1; start < len(d.CandidateIDs); {
		candidate, further, err := op.selectWorkbenchCandidate(d.Scope, d.Target, d.Revision, t.CreatedAt, d.CandidateIDs, start)
		skipped = append(skipped, further...)
		if workbenchCandidateDenied(err) {
			break
		}
		if err != nil {
			return false, err
		}
		if err := op.applyInvocationBinding(t.ID, &candidate.WorkbenchAttemptConfiguration); err != nil {
			if !workbenchCandidateDenied(err) {
				return false, err
			}
			skipped = append(skipped, workbenchSkippedAgent{candidate.Snapshot.AgentID, "policy_denied"})
			start = candidate.index + 1
			continue
		}
		enabled, err := op.dispatchTargetEnabled(d.Scope, WorkbenchTarget{"agent", candidate.Snapshot.AgentID})
		if err != nil {
			return false, err
		}
		if !enabled {
			skipped = append(skipped, workbenchSkippedAgent{candidate.Snapshot.AgentID, "target_disabled"})
			start = candidate.index + 1
			continue
		}
		if budgetFits(p, candidate.Snapshot.ModelRequests) {
			if err := op.checkTaskFee(t.ID, candidate.Snapshot.Pricing); err != nil {
				if err != errTaskPriceUnavailable && err != errTaskBudgetExhausted {
					return false, err
				}
				skipped = append(skipped, workbenchSkippedAgent{candidate.Snapshot.AgentID, err.Error()})
				start = candidate.index + 1
				continue
			}
			return true, op.projectWorkbenchCandidate(t.ID, candidate, skipped)
		}
		skipped = append(skipped, workbenchSkippedAgent{candidate.Snapshot.AgentID, errBudget.Error()})
		start = candidate.index + 1
	}
	return false, op.appendWorkbenchSkips(t.ID, skipped)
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
	unresolvedModel   bool
	providerNotSent   bool
	possiblySent      bool
	toolUsed          bool
	executionEvidence bool
}

func (e workbenchDeliveryEvidence) completion(status string, workerNotSent bool) workbenchCompletion {
	switch {
	case e.unresolvedModel || workerNotSent && (e.toolUsed || e.executionEvidence):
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
		EXISTS (SELECT 1 FROM gateway_tool_grants WHERE attempt_id=$1 AND used_at IS NOT NULL),
 EXISTS (SELECT FROM gateway_attempts WHERE id=$1 AND (started_at IS NOT NULL OR side_effect_at IS NOT NULL
 OR continuation_at IS NOT NULL OR partial_delivery_at IS NOT NULL))`,
		a.ID).Scan(&e.unresolvedModel, &e.providerNotSent, &e.possiblySent, &e.toolUsed, &e.executionEvidence)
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
	if t.Status != "failed" || t.ResumeInput != nil || t.PriorResultRef != "" {
		return nil
	}
	d, err := op.workbenchDispatchState(t.ID)
	if err != nil || !c.canAdvance(d.Target) {
		return err
	}
	if err := op.checkWorkbenchConsumer(*t, d); err != nil {
		if workbenchCandidateDenied(err) {
			return nil
		}
		return err
	}
	// Disabled Groups have no execution binding rows. Defer selection until
	// the queue gate reopens so a pause cannot consume the remaining members.
	if d.Index+1 < len(d.CandidateIDs) {
		_, settings, err := op.workbenchPublishedSettings(d.Scope, 0)
		if err != nil && err != errNotFound {
			return err
		}
		if err == nil && settings.Groups[d.Target.ID].Disabled {
			t.Status, t.ReasonCode = "queued", ""
			return nil
		}
	}
	advanced, err := op.advanceWorkbenchCandidate(*t, d, a.Reserved, nil)
	if err == nil && advanced {
		t.Status, t.ReasonCode = "queued", ""
	}
	return err
}
