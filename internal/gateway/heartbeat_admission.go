package gateway

var errRuntimeUnavailable = &apiError{409, "runtime_unavailable", "No available execution path or queue slot"}

// Idempotent replay returns before this gate. Lock per Project so distinct
// message IDs cannot both consume the last queue slot across Gateways.
func (op *operation) admitBinding(p Project, pub invocationPublication) error {
	if _, err := op.exec("SELECT pg_advisory_xact_lock(hashtextextended($1, 1))", p.WorkspaceID+"/"+p.ID); err != nil {
		return err
	}
	x := crObject{"enabled": true}
	if err := op.bindingRuntimeStatus(x, p, pub, pub.dispatchPolicy, "enabled"); err != nil {
		return err
	}
	if x["available"] != true {
		return errRuntimeUnavailable
	}
	return nil
}

// Each accepted message gets the timeout of its pinned contract. Polls,
// fallback and repeated delivery of the same ID cannot extend the deadline.
func (op *operation) expireBindingQueue() error {
	_, err := op.exec(`UPDATE gateway_tasks t SET status='failed',reason_code='queue_timeout',updated_at=$1
 FROM gateway_task_binding_pins b
 JOIN gateway_publication_revisions r ON (r.workspace_id,r.project_id,r.publication_id,r.revision)=
 (b.workspace_id,b.project_id,b.publication_id,b.publication_revision)
 JOIN gateway_contract_versions c ON (c.workspace_id,c.project_id,c.contract_id,c.version)=
 (r.workspace_id,r.project_id,r.contract_id,r.contract_version)
 WHERE t.id=b.task_id AND t.status='queued' AND t.cancel_requested_at IS NULL AND NOT t.reconciliation_pending
 AND NOT EXISTS (SELECT FROM gateway_attempts a WHERE a.id=t.attempt_id AND a.reclaimed_at IS NULL)
 AND (SELECT created_at FROM gateway_messages WHERE task_id=t.id ORDER BY seq DESC LIMIT 1)
 + c.timeout_seconds * interval '1 second' <= $1`, op.now)
	return err
}
