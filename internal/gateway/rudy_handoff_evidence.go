package gateway

import (
	"net/http"
	"strconv"
)

// A reference identifies one work record or a model diagnosis. It never
// contains transcript text, resource content, or a grant from the sender.
type rudyEvidenceRef struct {
	Kind       string `json:"kind"`
	ProjectID  string `json:"project_id,omitempty"`
	WorkID     string `json:"work_id,omitempty"`
	AttemptID  string `json:"attempt_id,omitempty"`
	ProviderID string `json:"provider_id,omitempty"`
	ModelID    string `json:"model_id,omitempty"`
}

func (ref rudyEvidenceRef) model() ProviderModelRef {
	return ProviderModelRef{ProviderID: ref.ProviderID, ModelID: ref.ModelID}
}

func (ref rudyEvidenceRef) valid() bool {
	if ref.ProjectID != "" && !validID(ref.ProjectID) {
		return false
	}
	if ref.Kind == "model" {
		return ref.model().valid() && ref.WorkID == "" && ref.AttemptID == ""
	}
	if ref.model() != (ProviderModelRef{}) || !validID(ref.WorkID) {
		return false
	}
	switch ref.Kind {
	case "task":
		return ref.AttemptID == "" || validID(ref.AttemptID)
	case "sandbox":
		return ref.AttemptID == ""
	case "gateway":
		return ref.ProjectID == "" && ref.AttemptID == ""
	}
	return false
}

type rudyEvidenceFact struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type rudySandboxSource struct {
	Scope
	ResourceID string `json:"resource_id"`
}

type rudyEvidenceSummary struct {
	Evidence      rudyEvidenceRef    `json:"evidence"`
	Checked       []rudyEvidenceFact `json:"checked"`
	Results       []rudyEvidenceFact `json:"results"`
	Pending       []string           `json:"pending"`
	SandboxSource *rudySandboxSource `json:"sandbox_source,omitempty"`
}

func getRudyConversationEvidence(op *operation) (reply, error) {
	scope, _, err := op.rudyHistoryScope()
	if err != nil {
		return reply{}, err
	}
	summary, err := op.rudyConversationSummary(scope, op.request.PathValue("conversation_id"))
	return respond(http.StatusOK, summary), err
}

func (op *operation) readRudyEvidence(scope Scope, ref rudyEvidenceRef) (rudyEvidenceSummary, error) {
	result := rudyEvidenceSummary{Evidence: ref, Checked: []rudyEvidenceFact{}, Results: []rudyEvidenceFact{}, Pending: []string{}}
	if ref.ProjectID != "" && ref.ProjectID != scope.ProjectID {
		return result, errNotFound
	}
	result.Evidence.ProjectID = scope.ProjectID
	switch ref.Kind {
	case "model":
		diagnosis, err := op.readRudyModelDiagnosis(scope, ref.model(), "", "")
		if err != nil {
			return result, err
		}
		model := diagnosis.Model
		result.Checked = append(result.Checked, rudyEvidenceFact{"provider_version", strconv.FormatInt(model.ProviderVersion, 10)},
			rudyEvidenceFact{"catalog_sync", model.SyncStatus}, rudyEvidenceFact{"workspace_grant", model.WorkspaceGrant})
		if project := diagnosis.Project; project != nil {
			result.Checked = append(result.Checked, rudyEvidenceFact{"policy_version", strconv.FormatInt(project.PolicyVersion, 10)})
		}
		result.Results = append(result.Results, rudyEvidenceFact{"status", diagnosis.Status})
		result.Pending = append(result.Pending, diagnosis.Blockers...)
	case "task":
		if scope.ProjectID == "" {
			return result, errNotFound
		}
		task, _, err := op.rudyTaskDiagnosis(&scope, ref.WorkID, ref.AttemptID)
		if err != nil {
			return result, err
		}
		result.Evidence.ProjectID = scope.ProjectID
		result.Checked = append(result.Checked, rudyEvidenceFact{"policy_version", strconv.FormatInt(task.PolicyVersion, 10)})
		if task.PublicationRevision > 0 {
			result.Checked = append(result.Checked, rudyEvidenceFact{"publication_revision", strconv.FormatInt(task.PublicationRevision, 10)})
		}
		if task.ModelVersion > 0 {
			result.Checked = append(result.Checked, rudyEvidenceFact{"model_version", strconv.FormatInt(task.ModelVersion, 10)})
		}
		result.addStatus(task.Status, task.ReasonCode)
		if task.ReasonCode != "" {
			result.Pending = append(result.Pending, "trace_task_reason")
		}
	case "sandbox":
		if scope.ProjectID == "" {
			return result, errNotFound
		}
		run, err := op.readRudySandboxEvidence(scope, ref.WorkID)
		if err != nil {
			return result, err
		}
		result.SandboxSource = &rudySandboxSource{Scope: run.Scope, ResourceID: run.Draft.ID}
		result.Checked = append(result.Checked, rudyEvidenceFact{"draft_version", strconv.FormatInt(run.Draft.Version, 10)},
			rudyEvidenceFact{"target_worker", run.WorkerID}, rudyEvidenceFact{"tool_mode", run.ToolMode})
		result.addStatus(run.Status, run.Reason)
		result.Results = append(result.Results, rudyEvidenceFact{"verdict", run.Evidence}, rudyEvidenceFact{"gateway_cleanup", run.Cleanup.Gateway},
			rudyEvidenceFact{"worker_cleanup", run.Cleanup.Worker}, rudyEvidenceFact{"external_cleanup", run.Cleanup.External})
		if run.Evidence != "passed" {
			result.Pending = append(result.Pending, "verify_sandbox_result")
		}
		if run.Cleanup.Worker == "unconfirmed" {
			result.Pending = append(result.Pending, "check_worker_cleanup")
		}
	case "gateway":
		if scope.ProjectID != "" {
			return result, errNotFound
		}
		if err := op.authorizeRudyGateway(); err != nil {
			return result, err
		}
		if err := op.expireRudyVerifications(); err != nil {
			return result, err
		}
		work, err := op.rudyVerification(ref.WorkID)
		if err != nil {
			return result, err
		}
		result.Checked = append(result.Checked, rudyEvidenceFact{"provider_id", work.ProviderID}, rudyEvidenceFact{"model_id", work.ModelID},
			rudyEvidenceFact{"draft_version", strconv.FormatInt(work.DraftVersion, 10)},
			rudyEvidenceFact{"connection_version", strconv.FormatInt(work.ConnectionVersion, 10)})
		result.addStatus(work.Status, work.ErrorCode)
		result.Results = append(result.Results, rudyEvidenceFact{"usage_status", work.UsageStatus})
		if work.Status != "succeeded" {
			result.Pending = append(result.Pending, "verify_gateway_result")
		}
	default:
		return result, invalid("Invalid Rudy evidence reference")
	}
	return result, nil
}

func (s *rudyEvidenceSummary) addStatus(status, reason string) {
	s.Results = append(s.Results, rudyEvidenceFact{"status", status})
	if reason != "" {
		s.Results = append(s.Results, rudyEvidenceFact{"reason_code", reason})
	}
}

func (op *operation) readRudySandboxEvidence(scope Scope, id string) (rudySandboxRun, error) {
	if scope.WorkspaceID == "" {
		return rudySandboxRun{}, errNotFound
	}
	var run Scope
	err := op.row(`SELECT s.workspace_id,s.project_id FROM gateway_rudy_sandbox_runs s WHERE s.id=$1
		AND s.workspace_id=$2 AND ($3='' OR s.project_id=$3)`,
		id, scope.WorkspaceID, scope.ProjectID).Scan(&run.WorkspaceID, &run.ProjectID)
	if err != nil {
		return rudySandboxRun{}, missing(err)
	}
	// The same whole-library action and exact run scope as the Sandbox read
	// route. Having access to Rudy in this Workspace alone grants neither.
	if err := op.authorize(agentResourceManagerGate, run); err != nil {
		return rudySandboxRun{}, err
	}
	return scanRudySandboxRun(op.row(`SELECT `+rudySandboxRunFields+` FROM gateway_rudy_sandbox_runs
		WHERE id=$1 AND project_id=$2 AND workspace_id=$3`, id, run.ProjectID, run.WorkspaceID), false)
}
