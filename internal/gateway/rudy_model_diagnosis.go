package gateway

import (
	"database/sql"
	"errors"
	"net/http"
	"time"
)

const rudyDiagnoseModel = "rudy.model.diagnose"

func (g *Gateway) rudyRoutes() {
	g.route("GET /v1/admin/workbench/workspaces/{workspace_id}/rudy/model-diagnosis", adminSession, "", getRudyModelDiagnosis)
}

type rudyModelDiagnosis struct {
	Scope     workbenchScope       `json:"scope"`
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
	PolicyVersion    int64  `json:"policy_version,omitempty"`
	WorkspaceEnabled bool   `json:"workspace_enabled"`
	WorkspaceAllowed bool   `json:"workspace_allowed"`
	ModelAlias       string `json:"model_alias,omitempty"`
	AliasVersion     int64  `json:"alias_version,omitempty"`
	AliasEnabled     bool   `json:"alias_enabled"`
	AliasAllowed     bool   `json:"alias_allowed"`
}

type rudyTaskEvidence struct {
	ID                  string    `json:"task_id"`
	AttemptID           string    `json:"attempt_id,omitempty"`
	Status              string    `json:"status"`
	ReasonCode          string    `json:"reason_code,omitempty"`
	UpdatedAt           time.Time `json:"updated_at"`
	PublicationRevision int64     `json:"publication_revision,omitempty"`
	PolicyVersion       int64     `json:"policy_version"`
	ModelAlias          string    `json:"model_alias,omitempty"`
	ModelVersion        int64     `json:"model_version,omitempty"`
}

func getRudyModelDiagnosis(op *operation) (reply, error) {
	q, err := eventQueryValues(op.request.URL.RawQuery, "project_id", "provider_id", "model_id", "task_id", "attempt_id")
	if err != nil {
		return reply{}, err
	}
	scope := workbenchScope{WorkspaceID: op.request.PathValue("workspace_id"), ProjectID: q.Get("project_id")}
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

func (op *operation) readRudyModelDiagnosis(scope workbenchScope, ref ProviderModelRef, taskID, attemptID string) (rudyModelDiagnosis, error) {
	if _, err := op.authorizeWorkbench(rudyDiagnoseModel, scope); err != nil {
		return rudyModelDiagnosis{}, err
	}
	result := rudyModelDiagnosis{Scope: scope, CheckedAt: op.now.UTC(), Status: "eligible", Blockers: []string{}, Actions: []string{}}
	var alias string
	var err error
	if taskID != "" {
		if _, err := op.authorizeWorkbench(workbenchSettingsRead, scope); err != nil {
			return result, err
		}
		result.Task, ref, err = op.rudyTaskDiagnosis(&result.Scope, taskID, attemptID)
		if err != nil {
			result.Task = nil
			return result, err
		}
		if !ref.valid() {
			result.Status = "unverified"
			return result, nil
		}
		alias = result.Task.ModelAlias
	}
	result.Model, result.Blockers, err = op.rudyModelEvidence(scope.WorkspaceID, ref)
	if err != nil {
		return result, err
	}
	if result.Scope.ProjectID != "" {
		var blockers []string
		result.Project, blockers, err = op.rudyProjectEvidence(result.Scope, ref, alias)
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
		EXISTS (SELECT 1 FROM gateway_workbench_provider_availability a WHERE a.provider_id=p.id
			AND (a.available_until IS NULL OR a.available_until>$4)),
		EXISTS (SELECT 1 FROM gateway_workbench_eligible_models e WHERE e.workspace_id=$1 AND e.provider_id=$2 AND e.model_id=$3
			AND (e.available_until IS NULL OR e.available_until>$4))
		FROM gateway_workbench_providers p JOIN gateway_workbench_provider_models m ON m.provider_id=p.id
		LEFT JOIN gateway_workbench_provider_grants g ON g.provider_id=p.id AND g.workspace_id=$1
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

func (op *operation) rudyProjectEvidence(scope workbenchScope, ref ProviderModelRef, alias string) (*rudyProjectEvidence, []string, error) {
	p := &rudyProjectEvidence{}
	err := op.row(`SELECT p.policy_version,w.enabled,COALESCE(p.policy->'workspace_ids' ? w.id,false),
		COALESCE(a.id,''),COALESCE(a.version,0),COALESCE(a.enabled,false),COALESCE(a.allowed,false)
		FROM gateway_workbench_scope_mappings s JOIN gateway_projects p ON p.id=s.legacy_project_id
		JOIN gateway_workspaces w ON w.project_id=p.id AND w.id=s.legacy_workspace_id
		LEFT JOIN LATERAL (
			SELECT m.id,m.version,m.enabled,COALESCE(p.policy->'model_ids' ? m.id,false) AS allowed
			FROM gateway_models m WHERE m.project_id=p.id AND m.provider_id=$3 AND m.provider_model_id=$4 AND ($5='' OR m.id=$5)
			ORDER BY (m.enabled AND COALESCE(p.policy->'model_ids' ? m.id,false)) DESC,m.enabled DESC,m.id LIMIT 1
		) a ON true WHERE s.workspace_id=$1 AND s.project_id=$2`,
		scope.WorkspaceID, scope.ProjectID, ref.ProviderID, ref.ModelID, alias).
		Scan(&p.PolicyVersion, &p.WorkspaceEnabled, &p.WorkspaceAllowed, &p.ModelAlias, &p.AliasVersion, &p.AliasEnabled, &p.AliasAllowed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, []string{"project_mapping_missing"}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var blockers []string
	if !p.WorkspaceEnabled || !p.WorkspaceAllowed {
		blockers = append(blockers, "project_workspace_disabled")
	}
	if p.ModelAlias == "" {
		blockers = append(blockers, "project_model_alias_missing")
	} else {
		if !p.AliasEnabled {
			blockers = append(blockers, "project_model_alias_disabled")
		}
		if !p.AliasAllowed {
			blockers = append(blockers, "project_model_policy_denied")
		}
	}
	return p, blockers, nil
}

// Read only metadata from the exact mapped task. A named attempt must belong to
// that task and use its own snapshot, even when the task has since switched models.
func (op *operation) rudyTaskDiagnosis(scope *workbenchScope, taskID, attemptID string) (*rudyTaskEvidence, ProviderModelRef, error) {
	t := &rudyTaskEvidence{ID: taskID, AttemptID: attemptID}
	var ref ProviderModelRef
	err := op.row(`SELECT s.project_id,COALESCE(a.outcome,t.status),COALESCE(a.reason_code,t.reason_code),t.updated_at,
		COALESCE(d.publication_revision,0),COALESCE((a.agent_snapshot->>'policy_version')::bigint,t.policy_version),
		COALESCE(a.agent_snapshot->>'model_id',t.model_id),COALESCE(a.model_version,d.model_version,0),
		COALESCE(a.provider_id,d.provider_id,''),COALESCE(a.provider_model_id,d.provider_model_id,'')
		FROM gateway_tasks t JOIN gateway_workbench_scope_mappings s
			ON s.legacy_project_id=t.project_id AND s.legacy_workspace_id=t.workspace_id
		LEFT JOIN gateway_workbench_dispatches d ON d.task_id=t.id AND d.workspace_id=s.workspace_id AND d.project_id=s.project_id
		LEFT JOIN gateway_workbench_dispatch_attempts a ON a.task_id=d.task_id AND a.attempt_id=$4
		WHERE t.id=$1 AND s.workspace_id=$2 AND ($3='' OR s.project_id=$3) AND ($4='' OR a.attempt_id IS NOT NULL)`,
		taskID, scope.WorkspaceID, scope.ProjectID, attemptID).
		Scan(&scope.ProjectID, &t.Status, &t.ReasonCode, &t.UpdatedAt, &t.PublicationRevision, &t.PolicyVersion,
			&t.ModelAlias, &t.ModelVersion, &ref.ProviderID, &ref.ModelID)
	t.UpdatedAt = t.UpdatedAt.UTC()
	return t, ref, missing(err)
}
