package gateway

import (
	"errors"
	"net/http"
	"strings"
)

var errRudyChatDraftChanged = &apiError{http.StatusConflict, "rudy_chat_draft_changed", "The referenced draft changed. Reload it before asking Rudy"}

// The browser sends identifiers only. All facts sent to a model come from the Gateway.
type rudyChatContext struct {
	Page string `json:"page,omitempty"`
	ProviderModelRef
	TaskID             string `json:"task_id,omitempty"`
	AttemptID          string `json:"attempt_id,omitempty"`
	VerificationWorkID string `json:"verification_work_id,omitempty"`
	SandboxRunID       string `json:"sandbox_run_id,omitempty"`
	GatewayDraftID     string `json:"gateway_draft_id,omitempty"`
	ResourceID         string `json:"resource_id,omitempty"`
	DraftVersion       int64  `json:"draft_version,omitempty"`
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
	draft := c.GatewayDraftID != "" || c.ResourceID != ""
	if draft && c.DraftVersion <= 0 || !draft && c.DraftVersion != 0 {
		return invalid("Provide a positive draft_version with a draft reference")
	}
	count := 0
	for _, id := range []string{c.ProviderID, c.TaskID, c.VerificationWorkID, c.SandboxRunID, c.GatewayDraftID, c.ResourceID} {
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
	Draft             *rudyChatDraftEvidence    `json:"draft,omitempty"`
}

type rudyChatDraftEvidence struct {
	Kind         string `json:"kind"`
	ResourceID   string `json:"resource_id"`
	DraftVersion int64  `json:"draft_version"`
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
	case source.GatewayDraftID != "" || source.ResourceID != "":
		draft, err := op.rudyChatDraftEvidence(scope, source)
		refs.Draft = draft
		return refs, err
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

func (op *operation) reauthorizeRudyChatReferences(scope workbenchScope, source rudyChatContext) error {
	// Recheck access to the resource while keeping the version recorded in the turn.
	source.DraftVersion = 0
	_, err := op.rudyChatReferences(scope, source)
	return err
}

func (op *operation) rudyChatDraftEvidence(scope workbenchScope, source rudyChatContext) (*rudyChatDraftEvidence, error) {
	var draft rudyChatDraftEvidence
	if source.GatewayDraftID != "" {
		if scope != (workbenchScope{}) || source.GatewayDraftID != rudyGatewayDraftID {
			return nil, errNotFound
		}
		if err := op.authorizeRudyGateway(); err != nil {
			return nil, err
		}
		draft.Kind, draft.ResourceID = "gateway", rudyGatewayDraftID
		if err := op.row(`SELECT CASE WHEN activation_work_id IS NULL THEN version ELSE 0 END
			FROM gateway_rudy_gateway_draft WHERE singleton`).Scan(&draft.DraftVersion); err != nil {
			return nil, missing(err)
		}
	} else {
		draft.ResourceID = source.ResourceID
		project, err := op.rudyChatResourceDraftProject(scope)
		if err != nil {
			return nil, err
		}
		if err := op.row(`SELECT r.kind,CASE WHEN r.archive IS NULL AND d.resource_id IS NOT NULL THEN r.draft_version ELSE 0 END
			FROM gateway_agent_resources r LEFT JOIN gateway_agent_resource_drafts d ON d.resource_id=r.id
			WHERE r.id=$1 AND COALESCE(r.project_id,'')=$2`, draft.ResourceID, project).
			Scan(&draft.Kind, &draft.DraftVersion); err != nil {
			return nil, missing(err)
		}
	}
	if source.DraftVersion > 0 && source.DraftVersion != draft.DraftVersion {
		return nil, errRudyChatDraftChanged
	}
	return &draft, nil
}

func (op *operation) rudyChatResourceDraftProject(scope workbenchScope) (string, error) {
	reader := *op
	reader.gate = adminScopeRead
	var project string
	if scope.WorkspaceID != "" {
		if scope.ProjectID == "" {
			return "", errNotFound
		}
		if err := op.row(`SELECT legacy_project_id FROM gateway_workbench_scope_mappings WHERE workspace_id=$1 AND project_id=$2`,
			scope.WorkspaceID, scope.ProjectID).Scan(&project); err != nil {
			return "", missing(err)
		}
		reader.workbenchAccess = workbenchProjectRoute(workbenchHarnessWrite, RoleProjectAdmin)
		var err error
		reader.workbenchGrants, err = reader.workbenchLegacyGrants(reader.workbenchAccess, project)
		if err != nil {
			return "", err
		}
	}
	_, err := reader.agentResourceGrant(project, agentResourceManagerRoles...)
	return project, err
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
	run, err := op.readRudySandboxEvidence(scope, id)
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
