package gateway

type taskEventDetails struct {
	policyDecision string
	reason         string
	durationMS     *int64
}

func (op *operation) checkAttemptPolicy(a attemptState, t taskState) error {
	err := op.runningAttempt(a, t)
	if err == nil && !t.workbench && t.ModelID != "" {
		scope := Scope{WorkspaceID: t.WorkspaceID, ProjectID: t.ProjectID}
		model, modelErr := op.taskSchedulingModel(scope, ProviderModelRef{ProviderID: t.providerID, ModelID: t.ModelID}, false)
		err = modelErr
		if err == nil && (!model.readyOn(a.ModelRoute) || model.version != a.ModelVersion) {
			err = errPolicy
		}
	}
	if err == nil {
		err = op.checkWorkbenchLease(t, a.ModelVersion)
	}
	if err == nil {
		err = op.checkTaskResourcePolicy(t)
	}
	if err == nil {
		err = op.requireTaskResourcePolicyLoaded(a, t)
	}
	switch err {
	case nil:
		op.taskEvent.policyDecision = "policy_allowed"
	case errPolicy:
		op.recordTaskPolicyRevocation()
	case errResourcePolicyEmergencyDisabled, errResourceRevoked, errResourcePolicyLoadRequired:
		op.taskEvent.reason = err.Error()
	}
	return err
}

func (op *operation) recordTaskPolicyRevocation() {
	op.taskEvent.policyDecision = "policy_revoked"
	op.taskEvent.reason = "policy_revoked"
}

func (op *operation) recordTaskEventDetails(id int64, e AuditEvent) error {
	if e.TaskID == "" {
		return nil
	}
	detail := op.taskEvent
	_, err := op.exec(`UPDATE gateway_audit e SET
		policy_version=COALESCE((wa.agent_snapshot->>'policy_version')::bigint,t.policy_version),
		agent_revision=COALESCE((COALESCE(wa.agent_snapshot,t.agent_snapshot)->>'agent_revision')::bigint,0),
		assignment_revision=COALESCE((COALESCE(wa.agent_snapshot,t.agent_snapshot)->>'assignment_revision')::bigint,0),
		model_id=COALESCE(wa.agent_snapshot->>'model_id',t.model_id),
		model_route=COALESCE(NULLIF(e.model_route,''),a.model_route,t.agent_snapshot->>'model_route',''),
		model_version=COALESCE(a.model_version,0),
		lease_version=COALESCE(a.lease_version,0),
		decision_policy_version=CASE WHEN $2<>'' THEN p.policy_version ELSE 0 END,
		reason_code=COALESCE(NULLIF($3,''),e.reason_code),
		duration_ms=$4
		FROM gateway_tasks t JOIN gateway_projects p ON p.workspace_id=t.workspace_id AND p.id=t.project_id
		LEFT JOIN gateway_attempts a ON a.task_id=t.id AND a.id=$5
		LEFT JOIN gateway_dispatch_attempts wa ON wa.attempt_id=a.id
		WHERE e.id=$1 AND t.id=e.task_id AND t.project_id=e.project_id AND t.workspace_id=e.workspace_id`,
		id, detail.policyDecision, detail.reason, detail.durationMS, e.AttemptID)
	if err != nil {
		return err
	}
	if detail.policyDecision != "" {
		if err := op.recordPolicyEvent(id, detail.policyDecision); err != nil {
			return err
		}
	}
	if e.Outcome == "ok" && (e.Action == "task.create" || e.Action == "task.resume") {
		return op.observeQueuedTask(e.TaskID)
	}
	return nil
}

func (op *operation) recordPolicyEvent(auditID int64, decision string) error {
	_, err := op.exec(`INSERT INTO gateway_audit
		(at,action,outcome,reason_code,project_id,workspace_id,user_id,task_id,attempt_id,node_id,tool_id,
		 policy_version,request_id,model_route,agent_id,actor_kind,actor_id,model_id,model_version,lease_version,
		 decision_policy_version,agent_revision,assignment_revision)
		SELECT at,'policy.evaluate',CASE WHEN $2='policy_allowed' THEN 'ok' ELSE 'policy_denied' END,$2,
		 project_id,workspace_id,user_id,task_id,attempt_id,node_id,tool_id,
		 policy_version,request_id,model_route,agent_id,'system','gateway',model_id,model_version,lease_version,
		 decision_policy_version,agent_revision,assignment_revision
		FROM gateway_audit WHERE id=$1 AND decision_policy_version>0`, auditID, decision)
	return err
}
