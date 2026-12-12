package gateway

import "errors"

// These predicates use the frozen pins, including the pins retained after
// payload cleanup. Cleared operations keep their per-task fences.
const taskResourcePolicyEmergency = `(EXISTS (
	SELECT 1 FROM gateway_agent_resource_policy_emergency_targets target WHERE target.task_id=t.id
) OR EXISTS (
	SELECT 1 FROM gateway_task_agent_resource_pins pin
	JOIN gateway_agent_resource_policy_emergency_blocks b ON b.resource_id=pin.resource_id
	WHERE pin.task_id=t.id AND (b.workspace_id IS NULL OR (b.workspace_id=t.workspace_id AND b.project_id=t.project_id))
	AND b.restored_by_revision IS NULL
))`

const taskPinnedResourceRevoked = `EXISTS (
	SELECT 1 FROM gateway_task_agent_resource_pins pin
	JOIN gateway_agent_resource_revocations r ON r.resource_id=pin.resource_id AND r.revision=pin.revision
	WHERE pin.task_id=t.id
)`

// Call after authenticating the owning scope, with the Gateway transaction
// lock held. This also applies to cached receipts and previously delivered results.
func (op *operation) checkTaskResourcePolicy(t taskState) error {
	return op.checkTaskResourcePolicyByID(t.ID)
}

func (op *operation) checkTaskResourcePolicyByID(taskID string) error {
	var emergency, revoked bool
	err := op.row(`SELECT `+taskResourcePolicyEmergency+`,`+taskPinnedResourceRevoked+`
		FROM gateway_tasks t WHERE t.id=$1`, taskID).Scan(&emergency, &revoked)
	if err != nil {
		return missing(err)
	}
	if emergency {
		return errResourcePolicyEmergencyDisabled
	}
	if revoked {
		return errResourceRevoked
	}
	return nil
}

// Status projections still show the task when its payload cannot be released.
// The dedicated result endpoint uses the delivery check directly.
func (op *operation) taskResultReference(t taskState) (string, error) {
	if t.ResultRef == "" {
		return "", nil
	}
	if err := op.checkTaskResultReference(t); err != nil {
		var fault *apiError
		if errors.As(err, &fault) && fault.status < 500 {
			return "", nil
		}
		return "", err
	}
	return t.ResultRef, nil
}

// applyResourcePolicyEmergency runs in the transaction that created the
// operation and its scope rows. Expire uses the same stop and ledger logic as
// ordinary policy revocation, after writing the durable per-target fences.
func (op *operation) applyResourcePolicyEmergency(disableID string) error {
	_, err := op.exec(`WITH pinned_tasks AS MATERIALIZED (
		SELECT DISTINCT t.id
		FROM gateway_agent_resource_policy_emergency_blocks b
		JOIN gateway_task_agent_resource_pins pin ON pin.resource_id=b.resource_id
		JOIN gateway_tasks t ON t.id=pin.task_id AND (b.workspace_id IS NULL OR (b.workspace_id=t.workspace_id AND b.project_id=t.project_id))
		WHERE b.operation_id=$1 AND b.restored_by_revision IS NULL
	), affected_tasks AS (
		SELECT id FROM pinned_tasks
		UNION
		SELECT draft.task_id FROM pinned_tasks p
		JOIN gateway_workflow_steps summary ON summary.task_id=p.id AND summary.step=1
		JOIN gateway_workflow_steps draft ON draft.run_id=summary.run_id AND draft.step=2 AND draft.task_id IS NOT NULL
	), affected AS MATERIALIZED (
		SELECT t.id,t.workspace_id,t.project_id,t.status,t.attempt_id,t.result_ref,t.prior_result_ref
		FROM affected_tasks a JOIN gateway_tasks t ON t.id=a.id
	), attempt_targets AS (
		SELECT t.id AS task_id,t.workspace_id,t.project_id,a.id AS attempt_id,a.lease_version,
			CASE WHEN a.reclaimed_at IS NULL AND t.attempt_id=a.id AND t.status IN ('running','cancelling')
				THEN 'cancel_requested'
				ELSE 'result_revoked' END AS state
		FROM affected t JOIN gateway_attempts a ON a.task_id=t.id
		WHERE (a.reclaimed_at IS NULL AND t.attempt_id=a.id AND t.status IN ('running','cancelling'))
			OR COALESCE(a.finish_response->>'result_ref','')<>''
			OR (t.status='succeeded' AND t.attempt_id=a.id AND EXISTS (
				SELECT 1 FROM gateway_artifacts g WHERE g.task_id=t.id AND g.artifact_id='answer'))
	), task_targets AS (
		SELECT t.id AS task_id,t.workspace_id,t.project_id,'' AS attempt_id,NULL::bigint AS lease_version,
			CASE WHEN t.status IN ('queued','waiting_input') OR (t.result_ref='' AND t.prior_result_ref='')
				THEN 'claim_blocked' ELSE 'result_revoked' END AS state
		FROM affected t WHERE t.status IN ('queued','waiting_input')
			OR NOT EXISTS (SELECT 1 FROM attempt_targets a WHERE a.task_id=t.id)
	), targets AS (
		SELECT * FROM task_targets UNION ALL SELECT * FROM attempt_targets
	)
	INSERT INTO gateway_agent_resource_policy_emergency_targets
		(disable_id,workspace_id,project_id,task_id,attempt_id,lease_version,state,updated_at)
	SELECT $1,workspace_id,project_id,task_id,attempt_id,lease_version,state,$2 FROM targets
	ON CONFLICT DO NOTHING`, disableID, op.now)
	if err != nil {
		return err
	}
	return op.expire()
}

// Only a completed cancellation report for the original lease confirms
// reclamation. Clearing a disable or timing out never advances these rows.
func (op *operation) confirmResourcePolicyCancellation(a attemptState) error {
	_, err := op.exec(`UPDATE gateway_agent_resource_policy_emergency_targets
		SET state='cancel_confirmed',updated_at=$4
		WHERE task_id=$1 AND attempt_id=$2 AND lease_version=$3 AND state='cancel_requested'`,
		a.TaskID, a.ID, a.LeaseVersion, op.now)
	return err
}
