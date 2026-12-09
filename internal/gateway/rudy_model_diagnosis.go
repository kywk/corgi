package gateway

import (
	"errors"
	"net/http"
	"slices"
	"time"
)

const rudyDiagnoseModel = "rudy.model.diagnose"

func (g *Gateway) rudyRoutes() {
	g.route("GET /v1/admin/workspaces/{workspace_id}/rudy/model-diagnosis", gateSession, "", getRudyModelDiagnosis)
}

type rudyModelDiagnosis struct {
	Scope     Scope                `json:"scope"`
	CheckedAt time.Time            `json:"checked_at"`
	Status    string               `json:"status"`
	Blockers  []string             `json:"blockers"`
	Actions   []string             `json:"actions"`
	Model     *rudyModelEvidence   `json:"model,omitempty"`
	Project   *rudyProjectEvidence `json:"project,omitempty"`
	Task      *rudyTaskEvidence    `json:"task,omitempty"`
}

type rudyModelEvidence struct {
	ProviderModelRef
	ProviderVersion   int64      `json:"provider_version"`
	ProviderEnabled   bool       `json:"provider_enabled"`
	ProviderAvailable bool       `json:"provider_available"`
	SyncStatus        string     `json:"sync_status"`
	SyncErrorCode     string     `json:"sync_error_code,omitempty"`
	LastSyncSuccessAt *time.Time `json:"last_sync_success_at,omitempty"`
	ManagerRevision   *int64     `json:"manager_revision,omitempty"`
	ModelEnabled      bool       `json:"model_enabled"`
	ModelPresent      bool       `json:"model_present"`
	WorkspaceGrant    string     `json:"workspace_grant"`
}

type rudyProjectEvidence struct {
	PolicyVersion    int64  `json:"policy_version"`
	Status           string `json:"status"`
	WorkspaceEnabled bool   `json:"workspace_enabled"`
	ModelAllowed     bool   `json:"model_allowed"`
}

type rudyTaskEvidence struct {
	ID                  string    `json:"task_id"`
	AttemptID           string    `json:"attempt_id,omitempty"`
	Status              string    `json:"status"`
	ReasonCode          string    `json:"reason_code,omitempty"`
	UpdatedAt           time.Time `json:"updated_at"`
	PublicationRevision int64     `json:"publication_revision,omitempty"`
	PolicyVersion       int64     `json:"policy_version"`
	ModelVersion        int64     `json:"model_version,omitempty"`
}

func getRudyModelDiagnosis(op *operation) (reply, error) {
	q, err := eventQueryValues(op.request.URL.RawQuery, "project_id", "provider_id", "model_id", "task_id", "attempt_id")
	if err != nil {
		return reply{}, err
	}
	scope := Scope{WorkspaceID: op.request.PathValue("workspace_id"), ProjectID: q.Get("project_id")}
	ref := ProviderModelRef{ProviderID: q.Get("provider_id"), ModelID: q.Get("model_id")}
	taskID, attemptID := q.Get("task_id"), q.Get("attempt_id")
	if !validID(scope.WorkspaceID) || q.Has("project_id") && !validID(scope.ProjectID) {
		return reply{}, invalid("Provide a valid Workspace and optional Project")
	}
	if q.Has("task_id") {
		if !validID(taskID) || q.Has("attempt_id") && !validID(attemptID) || q.Has("provider_id") || q.Has("model_id") {
			return reply{}, invalid("Provide one task and optional attempt")
		}
	} else if q.Has("attempt_id") || !ref.valid() {
		return reply{}, invalid("Provide one Provider and model pair")
	}
	result, err := op.readRudyModelDiagnosis(scope, ref, taskID, attemptID)
	return respond(http.StatusOK, result), err
}

func (op *operation) readRudyModelDiagnosis(scope Scope, ref ProviderModelRef, taskID, attemptID string) (rudyModelDiagnosis, error) {
	if err := op.authorizeScope(rudyDiagnoseModel, scope.WorkspaceID, scope.ProjectID); err != nil {
		return rudyModelDiagnosis{}, err
	}
	result := rudyModelDiagnosis{Scope: scope, CheckedAt: op.now.UTC(), Status: "eligible", Blockers: []string{}, Actions: []string{}}
	var err error
	if taskID != "" {
		result.Task, ref, err = op.rudyTaskDiagnosis(&result.Scope, taskID, attemptID)
		if err != nil {
			return result, err
		}
		if result.Scope != scope {
			if err := op.authorizeScope(rudyDiagnoseModel, result.Scope.WorkspaceID, result.Scope.ProjectID); err != nil {
				return rudyModelDiagnosis{}, err
			}
		}
		if !ref.valid() {
			result.Status = "unverified"
			return result, nil
		}
	}
	result.Model, result.Blockers, err = op.rudyModelEvidence(scope.WorkspaceID, ref)
	if taskID != "" && errors.Is(err, errNotFound) {
		result.Status, result.Blockers = "unverified", []string{"model_not_in_catalog"}
		return result, nil
	}
	if err != nil {
		return result, err
	}
	if result.Scope.ProjectID != "" {
		var blockers []string
		result.Project, blockers, err = op.rudyProjectEvidence(result.Scope, ref)
		if err != nil {
			return result, err
		}
		result.Blockers = append(result.Blockers, blockers...)
	}
	if len(result.Blockers) != 0 {
		result.Status = "blocked"
	}
	if result.Model.WorkspaceGrant != "granted" {
		if err := op.authorizeProviderAction(providerGrantWrite, scope.WorkspaceID); err == nil {
			result.Actions = append(result.Actions, "workspace_provider_grants")
		} else if !errors.Is(err, errForbidden) && !errors.Is(err, errNotFound) {
			return result, err
		}
	}
	if !result.Model.ProviderAvailable || !result.Model.ModelEnabled || !result.Model.ModelPresent {
		if err := op.authorizeProviderAction(providerSettingsWrite, ""); err == nil {
			result.Actions = append(result.Actions, "provider_settings")
		} else if !errors.Is(err, errForbidden) && !errors.Is(err, errNotFound) {
			return result, err
		}
	}
	return result, nil
}

func (op *operation) rudyModelEvidence(workspace string, ref ProviderModelRef) (*rudyModelEvidence, []string, error) {
	m := &rudyModelEvidence{ProviderModelRef: ref}
	var eligible bool
	err := op.row(`SELECT p.version,p.enabled,p.sync_status,p.sync_error_code,p.last_sync_success_at,p.manager_revision,
		m.enabled,m.present,CASE WHEN g.enabled THEN 'granted' WHEN g.enabled=false THEN 'revoked' ELSE 'missing' END,
		EXISTS (SELECT 1 FROM gateway_provider_availability a WHERE a.provider_id=p.id
			AND (a.available_until IS NULL OR a.available_until>$4)),
		EXISTS (SELECT 1 FROM gateway_provider_eligible_models e WHERE e.workspace_id=$1 AND e.provider_id=$2 AND e.model_id=$3
			AND (e.available_until IS NULL OR e.available_until>$4))
		FROM gateway_providers p JOIN gateway_provider_models m ON m.provider_id=p.id
		LEFT JOIN gateway_provider_grants g ON g.provider_id=p.id AND g.workspace_id=$1
		WHERE p.id=$2 AND m.model_id=$3`, workspace, ref.ProviderID, ref.ModelID, op.now).
		Scan(&m.ProviderVersion, &m.ProviderEnabled, &m.SyncStatus, &m.SyncErrorCode, &m.LastSyncSuccessAt, &m.ManagerRevision,
			&m.ModelEnabled, &m.ModelPresent, &m.WorkspaceGrant, &m.ProviderAvailable, &eligible)
	if err != nil {
		return nil, nil, missing(err)
	}
	if m.LastSyncSuccessAt != nil {
		asUTC(m.LastSyncSuccessAt)
	}
	blockers := []string{}
	if eligible {
		return m, blockers, nil
	}
	if !m.ProviderEnabled {
		blockers = append(blockers, "provider_disabled")
	} else if !m.ProviderAvailable {
		blockers = append(blockers, "provider_unavailable")
	}
	if !m.ModelEnabled {
		blockers = append(blockers, "model_disabled")
	}
	if !m.ModelPresent {
		blockers = append(blockers, "model_not_in_catalog")
	}
	switch m.WorkspaceGrant {
	case "missing":
		blockers = append(blockers, "workspace_grant_missing")
	case "revoked":
		blockers = append(blockers, "workspace_grant_revoked")
	}
	if len(blockers) == 0 {
		blockers = append(blockers, "model_ineligible")
	}
	return m, blockers, nil
}

func (op *operation) rudyProjectEvidence(scope Scope, ref ProviderModelRef) (*rudyProjectEvidence, []string, error) {
	project, err := op.project(scope.WorkspaceID, scope.ProjectID)
	if err != nil {
		return nil, nil, err
	}
	workspace, err := op.workspaceRecord(scope.WorkspaceID)
	if err != nil {
		return nil, nil, err
	}
	p := &rudyProjectEvidence{PolicyVersion: project.PolicyVersion, Status: project.Status,
		WorkspaceEnabled: workspace.Status == workspaceActive, ModelAllowed: slices.Contains(project.Policy.ModelIDs, ref.ModelID)}
	var blockers []string
	if !p.WorkspaceEnabled {
		blockers = append(blockers, "workspace_unavailable")
	}
	if project.Status != projectActive {
		blockers = append(blockers, "project_unavailable")
	}
	if !p.ModelAllowed {
		blockers = append(blockers, "project_model_policy_denied")
	}
	return p, blockers, nil
}

// Read only metadata from the authorized task. A named attempt must belong to
// that task and use its own snapshot, even when the task has since switched models.
func (op *operation) rudyTaskDiagnosis(scope *Scope, taskID, attemptID string) (*rudyTaskEvidence, ProviderModelRef, error) {
	if err := op.authorizeScope(workbenchSettingsRead, scope.WorkspaceID, scope.ProjectID); err != nil {
		return nil, ProviderModelRef{}, err
	}
	requestedProject := scope.ProjectID
	t := &rudyTaskEvidence{ID: taskID, AttemptID: attemptID}
	var ref ProviderModelRef
	err := op.row(`SELECT t.project_id,COALESCE(a.outcome,t.status),COALESCE(a.reason_code,t.reason_code),t.updated_at,
		COALESCE(d.publication_revision,0),COALESCE((a.agent_snapshot->>'policy_version')::bigint,t.policy_version),
		COALESCE(a.model_version,d.model_version,0),
		COALESCE((CASE WHEN $4='' THEN t.agent_snapshot ELSE a.agent_snapshot END)->>'provider_id',''),
		COALESCE((CASE WHEN $4='' THEN t.agent_snapshot ELSE a.agent_snapshot END)->>'model_id','')
		FROM gateway_tasks t
		LEFT JOIN gateway_dispatches d ON d.task_id=t.id AND d.workspace_id=t.workspace_id AND d.project_id=t.project_id
		LEFT JOIN gateway_dispatch_attempts a ON a.task_id=d.task_id AND a.attempt_id=$4
		WHERE t.id=$1 AND t.workspace_id=$2 AND ($3='' OR t.project_id=$3) AND ($4='' OR a.attempt_id IS NOT NULL)`,
		taskID, scope.WorkspaceID, scope.ProjectID, attemptID).
		Scan(&scope.ProjectID, &t.Status, &t.ReasonCode, &t.UpdatedAt, &t.PublicationRevision, &t.PolicyVersion,
			&t.ModelVersion, &ref.ProviderID, &ref.ModelID)
	if err != nil {
		return nil, ref, missing(err)
	}
	if requestedProject == "" {
		if err := op.authorizeScope(workbenchSettingsRead, scope.WorkspaceID, scope.ProjectID); err != nil {
			return nil, ref, err
		}
	}
	t.UpdatedAt = t.UpdatedAt.UTC()
	return t, ref, nil
}
