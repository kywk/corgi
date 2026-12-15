package gateway

import "encoding/json"

// taskTrace runs only for the single task authorized by readAdminTask. Project
// individual metadata fields, never messages, evidence, remote identifiers,
// artifact names, result references or complete snapshots.
func (op *operation) taskTrace(t adminTask) (json.RawMessage, error) {
	scope := Scope{WorkspaceID: t.WorkspaceID, ProjectID: t.ProjectID}
	var trace json.RawMessage
	err := op.row(`SELECT jsonb_build_object(
		'publication_id',t.publication_id,
		'cancel_requested_at',t.cancel_requested_at,
		'cancel_pending',(t.cancel_requested_at IS NOT NULL OR t.status='cancelling')
			AND t.status NOT IN ('succeeded','failed','cancelled','rejected'),
		'reconciliation_pending',t.reconciliation_pending,
		'payload_purged_at',t.payload_purged_at,
		'binding_revocations',ARRAY(
			SELECT jsonb_build_object('seq',r.event_seq,'binding_id',r.binding_id,'binding_revision',r.binding_revision,
				'outcome',r.outcome,'reason',r.reason,'at',r.created_at)
			FROM gateway_task_binding_revocations r WHERE r.task_id=t.id ORDER BY r.event_seq,r.created_at),
		'attempts',ARRAY(
			SELECT jsonb_build_object('attempt_id',a.id,'number',a.attempt_no,'kind',a.kind,
				'agent_id',COALESCE(r.agent_id,NULLIF(da.agent_snapshot->>'agent_id',''),NULLIF(t.agent_id,'')),
				'node_id',a.node_id,'outcome',da.outcome,'started_at',COALESCE(a.started_at,a.claimed_at),
				'ended_at',a.reclaimed_at,'remote_revision',r.remote_revision,
				'dispatch_id',r.dispatch_id,
				'usage_source',CASE WHEN r.usage_source IN ('manual','remote') THEN r.usage_source END,
				'delivery',r.delivery_state,'reconciliation',r.reconciliation_state,'usage_count',r.usage_count::text)
			FROM gateway_attempts a
			LEFT JOIN gateway_remote_attempts r ON r.attempt_id=a.id
			LEFT JOIN gateway_dispatch_attempts da ON da.task_id=t.id AND da.attempt_id=a.id
			WHERE a.task_id=t.id ORDER BY a.attempt_no),
		'remote_fees',CASE WHEN $4 THEN ARRAY(
			SELECT jsonb_build_object('agent_id',c.agent_id,'attempt_id',c.attempt_id,
				'state',c.state,'amount_minor',c.amount_minor::text,'currency',c.currency,'reserved_at',c.reserved_at)
			FROM gateway_remote_costs c WHERE c.task_id=t.id ORDER BY c.reserved_at,c.agent_id) END,
		'artifacts',ARRAY(
			SELECT jsonb_build_object('retention',f.retention,'expires_at',f.expires_at,'purged_at',f.purged_at,
				'state',CASE WHEN f.purged_at IS NOT NULL THEN 'purged'
					WHEN f.expires_at<=$5 THEN 'expired' ELSE 'retained' END)
			FROM gateway_artifacts f WHERE f.task_id=t.id ORDER BY f.validated_at,f.artifact_id),
		'events',ARRAY(
			SELECT jsonb_build_object('seq',e.seq,'kind',e.kind,'status',e.status,'at',e.created_at)
			FROM gateway_task_events e WHERE e.task_id=t.id ORDER BY e.seq DESC LIMIT 100),
		'continuations',ARRAY(
			SELECT jsonb_build_object('seq',m.seq,'action',m.action,'at',m.created_at)
			FROM gateway_messages m WHERE m.task_id=t.id AND m.seq>1 ORDER BY m.seq DESC LIMIT 100)
	) FROM gateway_tasks t WHERE t.id=$1 AND t.workspace_id=$2 AND t.project_id=$3`,
		t.ID, t.WorkspaceID, t.ProjectID, op.can(workbenchCostRead, scope), op.now).Scan(&trace)
	return trace, missing(err)
}
