package gateway

import (
	"encoding/json"

	"github.com/lib/pq"
)

type workbenchDispatchState struct {
	Scope        Scope
	Target       WorkbenchTaskTarget
	Revision     int64
	CandidateIDs []string
	Index        int
	Model        workbenchDispatchModel
	Skipped      []workbenchSkippedAgent
}

func (op *operation) workbenchDispatchState(taskID string) (workbenchDispatchState, error) {
	var d workbenchDispatchState
	var skipped []byte
	err := op.row(`SELECT workspace_id,project_id,target_type,target_id,publication_revision,candidate_ids,candidate_index,
		provider_id,provider_model_id,model_version,skipped FROM gateway_dispatches WHERE task_id=$1`, taskID).
		Scan(&d.Scope.WorkspaceID, &d.Scope.ProjectID, &d.Target.Type, &d.Target.ID, &d.Revision, pq.Array(&d.CandidateIDs),
			&d.Index, &d.Model.ProviderID, &d.Model.ModelID, &d.Model.Version, &skipped)
	if err == nil {
		err = json.Unmarshal(skipped, &d.Skipped)
	}
	return d, err
}

func (op *operation) recordWorkbenchDispatch(taskID string, scope Scope, strategy string,
	candidates []string, candidate workbenchCandidate, skipped []workbenchSkippedAgent) error {
	if candidate.Target.Type == "agent" {
		strategy = "ordered"
	}
	snapshot, err := json.Marshal(struct {
		Snapshot CompanyAgentSnapshot   `json:"agent_snapshot"`
		Model    workbenchDispatchModel `json:"model"`
	}{candidate.Snapshot, candidate.Model})
	if err != nil {
		return err
	}
	skips, err := json.Marshal(skipped)
	if err != nil {
		return err
	}
	_, err = op.exec(`INSERT INTO gateway_dispatches
		(task_id,workspace_id,project_id,target_type,target_id,publication_revision,strategy,candidate_ids,candidate_index,
		provider_id,provider_model_id,model_version,initial_snapshot,skipped)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		taskID, scope.WorkspaceID, scope.ProjectID, candidate.Target.Type, candidate.Target.ID, candidate.PublicationRevision, strategy, pq.Array(candidates),
		candidate.index, candidate.Model.ProviderID, candidate.Model.ModelID, candidate.Model.Version, snapshot, skips)
	return err
}

func (op *operation) appendWorkbenchSkips(taskID string, skipped []workbenchSkippedAgent) error {
	if len(skipped) == 0 {
		return nil
	}
	skips, err := json.Marshal(skipped)
	if err != nil {
		return err
	}
	_, err = op.exec(`UPDATE gateway_dispatches SET skipped=skipped||$2::jsonb WHERE task_id=$1`, taskID, skips)
	return err
}

// The queue projects the next selected candidate onto the original task.
// The original admission and each issued lease keep their own snapshots.
func (op *operation) projectWorkbenchCandidate(taskID string, c workbenchCandidate, skipped []workbenchSkippedAgent) error {
	if err := op.pinWorkbenchAttemptResources(taskID, c.WorkbenchAttemptConfiguration); err != nil {
		return err
	}
	if err := op.appendWorkbenchSkips(taskID, skipped); err != nil {
		return err
	}
	if _, err := op.exec(`UPDATE gateway_dispatches SET candidate_index=$2,provider_id=$3,provider_model_id=$4,
		model_version=$5 WHERE task_id=$1`, taskID, c.index, c.Model.ProviderID, c.Model.ModelID, c.Model.Version); err != nil {
		return err
	}
	s := c.Snapshot
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	_, err = op.exec(`UPDATE gateway_tasks SET agent_id=$2,capability=$3,tools=$4,model_id=$5,model_requests=$6,
		policy_version=$7,agent_snapshot=$8,updated_at=$9,queue_observed_at=NULL,queue_observed_reason=NULL WHERE id=$1`,
		taskID, s.AgentID, s.Capability, pq.Array(s.Tools), s.managedModelID(), s.ModelRequests, s.PolicyVersion, raw, op.now)
	if err != nil {
		return err
	}
	if _, err = op.exec(`UPDATE gateway_task_model_bindings SET provider_id=$2,model_id=$3 WHERE task_id=$1`,
		taskID, s.ProviderID, s.ModelID); err != nil {
		return err
	}
	return op.notifyQueuedTask(c.scope.ProjectID, c.scope.WorkspaceID, s.Capability, s.ModelRoute)
}

func (op *operation) recordWorkbenchAttempt(t taskState, attemptID string, modelVersion int64) error {
	// Claim revalidates the route under the same lock. Pin the frozen
	// snapshot actually issued to the worker, including resumed attempts.
	if t.AgentSnapshot == nil {
		return errState
	}
	if err := op.pinWorkbenchAttemptResources(t.ID, WorkbenchAttemptConfiguration{
		Snapshot: *t.AgentSnapshot, scope: Scope{ProjectID: t.ProjectID, WorkspaceID: t.WorkspaceID},
	}); err != nil {
		return err
	}
	// Match the model version admitted for this candidate in the same
	// transaction as the node lease and reservation.
	result, err := op.exec(`INSERT INTO gateway_dispatch_attempts
		(attempt_id,task_id,candidate_index,provider_id,provider_model_id,model_version,agent_snapshot)
		SELECT $2,d.task_id,d.candidate_index,d.provider_id,d.provider_model_id,d.model_version,t.agent_snapshot
		FROM gateway_dispatches d JOIN gateway_tasks t ON t.id=d.task_id
		WHERE d.task_id=$1 AND d.model_version=$3 AND d.candidate_ids[d.candidate_index+1]=t.agent_id`,
		t.ID, attemptID, modelVersion)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count != 1 {
		return errPolicy
	}
	return err
}

// A completed or superseded lease is still addressable for replay and
// reconciliation. Its Agent, model and policy always come from its own row.
func (op *operation) loadWorkbenchAttemptSnapshot(a attemptState, t *taskState) error {
	var raw []byte
	if err := op.row(`SELECT agent_snapshot FROM gateway_dispatch_attempts WHERE attempt_id=$1 AND task_id=$2`,
		a.ID, t.ID).Scan(&raw); err != nil {
		return missing(err)
	}
	var s CompanyAgentSnapshot
	if err := json.Unmarshal(raw, &s); err != nil {
		return err
	}
	t.AgentID, t.Capability, t.ModelID, t.PolicyVersion = s.AgentID, s.Capability, s.managedModelID(), s.PolicyVersion
	t.Tools, t.ModelRequests, t.AttemptModelRoute = s.Tools, s.ModelRequests, a.ModelRoute
	t.attemptModelVersion = a.ModelVersion
	t.attemptResourceManifestSHA256 = a.resourceManifestSHA256
	t.setAgentSnapshot(&s)
	return nil
}
