package gateway

import (
	"errors"
	"strings"
)

// The browser sends identifiers only. All facts sent to a model come from the Gateway.
type rudyChatContext struct {
	Page string `json:"page,omitempty"`
	ProviderModelRef
	TaskID             string `json:"task_id,omitempty"`
	AttemptID          string `json:"attempt_id,omitempty"`
	VerificationWorkID string `json:"verification_work_id,omitempty"`
	SandboxRunID       string `json:"sandbox_run_id,omitempty"`
}

func (c rudyChatContext) validate() error {
	switch c.Page {
	case "", "overview", "providers", "rudy", "access", "projects", "company-agents", "agent-resources",
		"release-inbox", "nodes", "tasks", "workflows", "audit", "costs", "workbench", "scope":
	default:
		return invalid("Use a workbench page identifier")
	}
	if (c.ModelID != "" && !c.valid()) || (c.ProviderID != "" && !validID(c.ProviderID)) ||
		(c.AttemptID != "" && (c.TaskID == "" || !validID(c.AttemptID))) {
		return invalid("Provide valid model or attempt identifiers")
	}
	count := 0
	for _, id := range []string{c.ProviderID, c.TaskID, c.VerificationWorkID, c.SandboxRunID} {
		if id != "" {
			if !validID(id) {
				return invalid("Provide a valid reference identifier")
			}
			count++
		}
	}
	if count > 1 {
		return invalid("Provide one page resource or work reference")
	}
	return nil
}

type rudyChatReferences struct {
	Page              string                    `json:"page,omitempty"`
	HasEligibleModels *bool                     `json:"has_eligible_models,omitempty"`
	Diagnosis         *rudyModelDiagnosis       `json:"diagnosis,omitempty"`
	Provider          *rudyChatProviderEvidence `json:"provider,omitempty"`
	Target            *rudyChatTargetEvidence   `json:"target,omitempty"`
}

type rudyChatProviderEvidence struct {
	ProviderID           string `json:"provider_id"`
	ModelID              string `json:"model_id,omitempty"`
	Version              int64  `json:"provider_version"`
	Enabled              bool   `json:"provider_enabled"`
	Available            bool   `json:"provider_available"`
	CredentialConfigured bool   `json:"credential_configured"`
	SyncStatus           string `json:"sync_status"`
	ModelEnabled         *bool  `json:"model_enabled,omitempty"`
	ModelPresent         *bool  `json:"model_present,omitempty"`
}

type rudyChatTargetEvidence struct {
	Kind              string `json:"kind"`
	WorkID            string `json:"work_id"`
	Status            string `json:"status"`
	ReasonCode        string `json:"reason_code,omitempty"`
	ProviderID        string `json:"provider_id,omitempty"`
	ModelID           string `json:"model_id,omitempty"`
	WorkerID          string `json:"worker_id,omitempty"`
	ActualWorkerID    string `json:"actual_worker_id,omitempty"`
	ResourceID        string `json:"resource_id,omitempty"`
	Evidence          string `json:"evidence,omitempty"`
	DraftVersion      int64  `json:"draft_version,omitempty"`
	ConnectionVersion int64  `json:"connection_version,omitempty"`
	ProviderVersion   int64  `json:"provider_version,omitempty"`
}

func (op *operation) rudyChatReferences(scope workbenchScope, source rudyChatContext) (rudyChatReferences, error) {
	refs := rudyChatReferences{Page: source.Page}
	switch {
	case source.VerificationWorkID != "":
		target, err := op.rudyChatVerificationEvidence(scope, source.VerificationWorkID)
		refs.Target = target
		return refs, err
	case source.SandboxRunID != "":
		target, err := op.rudyChatSandboxEvidence(scope, source.SandboxRunID)
		refs.Target = target
		return refs, err
	case source.TaskID != "" || source.ModelID != "" && scope.WorkspaceID != "":
		if scope.WorkspaceID == "" {
			return refs, errNotFound
		}
		result, err := op.readRudyModelDiagnosis(scope, source.ProviderModelRef, source.TaskID, source.AttemptID)
		if errors.Is(err, errNotFound) && result.Task != nil {
			// The historical task is still authoritative when the current catalog lacks the model.
			result.Status, result.Blockers, err = "unverified", []string{"model_not_in_catalog"}, nil
		}
		if err != nil {
			return refs, err
		}
		if result.Task != nil {
			result.Task.ReasonCode = rudyChatReasonCode(result.Task.ReasonCode)
		}
		if result.Model != nil {
			result.Model.SyncErrorCode = rudyChatReasonCode(result.Model.SyncErrorCode)
		}
		refs.Diagnosis = &result
	case source.ProviderID != "":
		provider, err := op.rudyChatProviderEvidence(source.ProviderModelRef)
		refs.Provider = provider
		return refs, err
	case scope.WorkspaceID != "" && source.Page == "workbench":
		var eligible bool
		err := op.row(`SELECT EXISTS (SELECT 1 FROM gateway_workbench_eligible_models WHERE workspace_id=$1
			AND (available_until IS NULL OR available_until>$2))`, scope.WorkspaceID, op.now).Scan(&eligible)
		refs.HasEligibleModels = &eligible
		return refs, err
	}
	return refs, nil
}

func (op *operation) rudyChatProviderEvidence(ref ProviderModelRef) (*rudyChatProviderEvidence, error) {
	p := rudyChatProviderEvidence{ProviderID: ref.ProviderID, ModelID: ref.ModelID}
	err := op.row(`SELECT p.version,p.enabled,p.credential IS NOT NULL OR EXISTS (SELECT 1 FROM gateway_provider_credentials c
		  WHERE c.provider_id=p.id AND c.revoked_at IS NULL AND (c.expires_at IS NULL OR c.expires_at>$3)),p.sync_status,
		EXISTS (SELECT 1 FROM gateway_workbench_provider_availability a WHERE a.provider_id=p.id
		  AND (a.available_until IS NULL OR a.available_until>$3)),m.enabled,m.present
		FROM gateway_workbench_providers p LEFT JOIN gateway_workbench_provider_models m ON p.id=m.provider_id AND m.model_id=$2
		WHERE p.id=$1 AND ($2='' OR m.model_id IS NOT NULL)`, ref.ProviderID, ref.ModelID, op.now).
		Scan(&p.Version, &p.Enabled, &p.CredentialConfigured, &p.SyncStatus, &p.Available, &p.ModelEnabled, &p.ModelPresent)
	return &p, missing(err)
}

func (op *operation) rudyChatVerificationEvidence(scope workbenchScope, id string) (*rudyChatTargetEvidence, error) {
	if scope != (workbenchScope{}) {
		return nil, errNotFound
	}
	if err := op.authorizeRudyGateway(); err != nil {
		return nil, err
	}
	if err := op.expireRudyVerifications(); err != nil {
		return nil, err
	}
	work, err := op.rudyVerification(id)
	if err == nil {
		return &rudyChatTargetEvidence{Kind: "gateway_verification", WorkID: id, Status: work.Status, ReasonCode: work.ErrorCode,
			ProviderID: work.ProviderID, ModelID: work.ModelID, DraftVersion: work.DraftVersion, ConnectionVersion: work.ConnectionVersion}, nil
	}
	if !errors.Is(err, errNotFound) {
		return nil, err
	}
	if err := op.expireRudyChatChecks(); err != nil {
		return nil, err
	}
	check, err := scanRudyChatCheck(op.row(`SELECT `+rudyChatCheckFields+` FROM gateway_rudy_chat_model_checks WHERE id=$1`, id))
	return &rudyChatTargetEvidence{Kind: "model_verification", WorkID: id, Status: check.Status, ReasonCode: check.ReasonCode,
		ProviderID: check.ProviderID, ModelID: check.ModelID, ProviderVersion: check.ProviderVersion}, err
}

func (op *operation) rudyChatSandboxEvidence(scope workbenchScope, id string) (*rudyChatTargetEvidence, error) {
	if scope.WorkspaceID == "" {
		return nil, errNotFound
	}
	var legacy Scope
	err := op.row(`SELECT s.project_id,s.workspace_id FROM gateway_rudy_sandbox_runs s WHERE s.id=$1
		AND EXISTS (SELECT 1 FROM gateway_workbench_scope_mappings m WHERE m.legacy_project_id=s.project_id
		  AND m.legacy_workspace_id=s.workspace_id AND m.workspace_id=$2 AND ($3='' OR m.project_id=$3))`,
		id, scope.WorkspaceID, scope.ProjectID).Scan(&legacy.ProjectID, &legacy.WorkspaceID)
	if err != nil {
		return nil, missing(err)
	}
	// Apply the same whole-library and exact run grants as the Sandbox read route.
	reader := *op
	reader.gate, reader.workbenchAccess = adminScopeRead, workbenchProjectRoute(workbenchHarnessWrite, RoleProjectAdmin)
	reader.workbenchGrants, err = reader.workbenchLegacyGrants(reader.workbenchAccess, legacy.ProjectID)
	if err != nil {
		return nil, err
	}
	if _, err := reader.agentResourceGrant(legacy.ProjectID); err != nil {
		return nil, err
	}
	if err := reader.authorize(legacy); err != nil {
		return nil, err
	}
	run, err := scanRudySandboxRun(op.row(`SELECT `+rudySandboxRunFields+` FROM gateway_rudy_sandbox_runs WHERE id=$1`, id), false)
	if err != nil {
		return nil, err
	}
	target := rudyChatTargetEvidence{Kind: "sandbox", WorkID: id, Status: run.Status, ReasonCode: rudyChatReasonCode(run.Reason),
		WorkerID: run.WorkerID, ActualWorkerID: run.ActualWorkerID, ModelID: run.ModelID,
		ResourceID: run.Draft.ID, DraftVersion: run.Draft.Version, Evidence: run.Evidence}
	return &target, nil
}

// Only structured codes belong in the model prompt. Raw errors can hold private data.
func rudyChatReasonCode(code string) string {
	if validID(code) && strings.Contains(code, "_") {
		return code
	}
	return ""
}
