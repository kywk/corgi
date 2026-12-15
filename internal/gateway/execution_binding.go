package gateway

import "database/sql"

// Only already issued work can continue while disabled. A replacement
// candidate can be prepared, but has to pass the queue gate again.
const dispatchableBinding = `EXISTS (SELECT FROM gateway_execution_bindings eb
 WHERE eb.task_id=t.id AND eb.agent_id=t.agent_id AND eb.dispatchable)`

// A group can advance to another approved member if its original grant was withdrawn.
const managedDispatchableBinding = `EXISTS (SELECT FROM gateway_execution_bindings eb
 WHERE eb.task_id=t.id AND (eb.agent_id=t.agent_id OR d.target_type='group') AND eb.dispatchable)`

func (op *operation) checkExecutionBinding(taskID, agentID string, running bool) error {
	var allowed bool
	err := op.row(`SELECT EXISTS (SELECT FROM gateway_execution_bindings eb
 JOIN gateway_tasks t ON (t.workspace_id,t.project_id,t.id)=(eb.workspace_id,eb.project_id,eb.task_id)
 WHERE t.id=$1 AND eb.agent_id=$2 AND (eb.dispatchable OR $3)
 AND t.cancel_requested_at IS NULL AND t.status NOT IN ('cancelling','cancelled')
 AND eb.permission_ceiling->'tools' ?& t.tools
 AND (t.consumer_id IS NULL OR t.attempt_id IS NULL OR t.agent_id<>$2
 OR (t.status='queued' AND t.model_id IS NOT NULL) OR EXISTS (
 SELECT FROM gateway_task_binding_members am WHERE am.task_id=t.id AND am.attempt_id=t.attempt_id
 AND am.agent_id=$2 AND am.binding_id=eb.binding_id AND am.binding_revision=eb.binding_revision)))`, taskID, agentID, running).Scan(&allowed)
	if err == nil && !allowed {
		return errPolicy
	}
	return err
}

func (op *operation) applyInvocationBinding(taskID string, c *WorkbenchAttemptConfiguration) error {
	var scope Scope
	var client string
	var pin reviewPin
	err := op.row(`SELECT workspace_id,project_id,access_client_id,binding_id,binding_revision
 FROM gateway_execution_bindings WHERE task_id=$1 AND agent_id=$2`, taskID, c.Snapshot.AgentID).
		Scan(&scope.WorkspaceID, &scope.ProjectID, &client, &pin.ID, &pin.Revision)
	if err == sql.ErrNoRows {
		return errPolicy
	}
	if err != nil {
		return err
	}
	return op.applyBindingSnapshot(scope, client, pin, &c.Snapshot)
}

// Workflow members are bound by their run pins. Published tasks additionally
// keep an immutable record of the selected member for every attempt.
func (op *operation) recordExecutionMember(taskID, attemptID string) error {
	_, err := op.exec(`INSERT INTO gateway_task_binding_members
 (workspace_id,project_id,access_client_id,binding_id,binding_revision,task_id,attempt_id,agent_id,authorization_snapshot)
 SELECT p.workspace_id,p.project_id,p.access_client_id,p.binding_id,p.binding_revision,p.task_id,$2,t.agent_id,m.permission_ceiling
 FROM gateway_task_binding_pins p
 JOIN gateway_binding_members m USING (workspace_id,project_id,access_client_id,binding_id,binding_revision)
 JOIN gateway_tasks t ON t.id=p.task_id
 WHERE p.task_id=$1 AND m.agent_id=t.agent_id`, taskID, attemptID)
	return err
}
