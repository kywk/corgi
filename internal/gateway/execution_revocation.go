package gateway

import "github.com/lib/pq"

// Called inside the decision transaction. A remote continuation can still
// own live upstream work even while its next message is queued.
func (q *reviewRequest) revokeExecution(tasks []string) error {
	if len(tasks) == 0 {
		return nil
	}
	var nodes []string
	err := q.row(`WITH stopped AS (
 UPDATE gateway_tasks t SET
 status=CASE WHEN t.status IN ('running','cancelling') OR
    (t.model_id IS NULL AND t.attempt_id IS NOT NULL) THEN 'cancelling' ELSE 'cancelled' END,
 reason_code=CASE WHEN t.reason_code='resource_policy_emergency_disabled' THEN t.reason_code ELSE 'binding_revoked' END,
 cancel_requested_at=coalesce(t.cancel_requested_at,$1),
 queue_observed_at=NULL,result_ref='',updated_at=$1
 WHERE t.id=ANY($2) AND t.workspace_id=$3 AND t.project_id=$4
 AND t.status IN ('queued','waiting_input','waiting_auth','running','cancelling')
 RETURNING t.id,t.attempt_id,t.status
 ), active AS (
 SELECT a.id,a.node_id FROM stopped s JOIN gateway_attempts a ON a.id=s.attempt_id
 WHERE s.status='cancelling' AND a.kind='managed' AND a.reclaimed_at IS NULL
 ), `+interruptModelLedger("SELECT id FROM active")+`
 SELECT coalesce(array_agg(DISTINCT node_id),'{}'),ARRAY(SELECT id FROM stopped) FROM active`, q.now, pq.Array(tasks), q.scope.WorkspaceID, q.scope.ProjectID).Scan(pq.Array(&nodes), pq.Array(&tasks))
	if err != nil {
		return err
	}
	// Read the event after the status trigger has run. Keep the initial lack
	// of acknowledgement visible even if the executor never contacts us again.
	_, err = q.exec(`INSERT INTO gateway_task_binding_revocations
 (workspace_id,project_id,access_client_id,binding_id,binding_revision,task_id,event_seq,actor_id,outcome,reason)
 SELECT p.workspace_id,p.project_id,p.access_client_id,p.binding_id,p.binding_revision,t.id,e.seq,$2,o.outcome,
 CASE o.outcome WHEN 'confirmed' THEN 'cancelled_without_active_attempt'
 WHEN 'requested' THEN 'binding_revoked' WHEN 'unconfirmed' THEN
 CASE WHEN t.model_id IS NULL THEN 'remote_ack_pending' ELSE 'node_ack_pending' END END
 FROM gateway_tasks t JOIN gateway_execution_binding_pins p ON p.task_id=t.id
 JOIN LATERAL (SELECT seq FROM gateway_task_events WHERE task_id=t.id ORDER BY seq DESC LIMIT 1) e ON true
 CROSS JOIN (VALUES ('requested'),('unconfirmed'),('confirmed')) o(outcome)
 WHERE t.id=ANY($1)
 AND (t.status='cancelled' AND o.outcome='confirmed' OR t.status='cancelling' AND o.outcome<>'confirmed')
 ON CONFLICT DO NOTHING`, pq.Array(tasks), q.actor.Actor.ID)
	if err != nil {
		return err
	}
	return q.notifyNodes(nodes, WakeLease)
}

// Preserve the original request and its actor. A terminal upstream result
// other than cancellation is evidence that the stop did not succeed.
func (op *operation) finishBindingRevocation(taskID, status string) error {
	_, err := op.exec(`INSERT INTO gateway_task_binding_revocations
 (workspace_id,project_id,access_client_id,binding_id,binding_revision,task_id,event_seq,actor_id,outcome,reason)
 SELECT workspace_id,project_id,access_client_id,binding_id,binding_revision,task_id,event_seq,actor_id,
 CASE WHEN $2='cancelled' THEN 'confirmed' ELSE 'failed' END,
 CASE WHEN $2='cancelled' THEN 'executor_cancelled' ELSE 'executor_finished_'||$2 END
 FROM gateway_task_binding_revocations WHERE task_id=$1 AND outcome='requested'
 ON CONFLICT DO NOTHING`, taskID, status)
	return err
}
