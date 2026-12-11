package gateway

import (
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"slices"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/internal/rudysandbox"
)

type rudySandboxModel struct {
	ProviderModelRef
	Version int64 `json:"version"`
}

type rudySandboxBinding struct {
	rudySandboxModel
	endpoint, credentialScope, credentialID string
	encrypted                               []byte
	providerKind                            string
	providerOutbound                        bool
	managerRevision                         int64
	price                                   *modelPrice
	budget                                  costBudget
}

func (b rudySandboxBinding) digest() string {
	return hex.EncodeToString(jsonHash(struct {
		Model               rudySandboxModel
		Endpoint            string
		EncryptedCredential []byte
		Outbound            bool  `json:",omitempty"`
		ManagerRevision     int64 `json:",omitempty"`
	}{b.rudySandboxModel, b.endpoint, b.encrypted, b.providerOutbound, b.managerRevision}))
}

type rudySandboxBudget struct {
	Currency        string     `json:"currency,omitempty"`
	ProjectCap      int64      `json:"project_limit_micros,string"`
	UserCap         int64      `json:"run_limit_micros,string"`
	Estimate        int64      `json:"estimate_micros,string"`
	Ceiling         int64      `json:"reservation_micros,string"`
	PerRequest      int64      `json:"per_request_micros,string"`
	MaxRequests     int64      `json:"max_model_requests"`
	InputEstimate   int64      `json:"input_token_estimate"`
	OutputLimit     int64      `json:"output_token_limit"`
	PriceVersion    int64      `json:"price_version,omitempty"`
	ProjectWindowTo *time.Time `json:"project_period_end,omitempty"`
}

func (op *operation) rudySandboxBinding(scope Scope, ref ProviderModelRef) (rudySandboxBinding, string, error) {
	var b rudySandboxBinding
	if err := op.requireProviderModel(scope, ref); err != nil {
		if errors.Is(err, errPolicy) {
			return b, "model_unavailable", nil
		}
		return b, "", err
	}
	m, err := op.schedulingProviderModel(scope.WorkspaceID, ref)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !m.readyOn(routeGateway) {
		return b, "model_unavailable", nil
	}
	if err != nil {
		return b, "", err
	}
	b.ProviderModelRef, b.Version = m.ref(), m.version
	var mode string
	err = op.row(`SELECT endpoint,credential,kind,connection_mode,COALESCE(manager_revision,0) FROM gateway_providers WHERE id=$1`,
		b.ProviderID).Scan(&b.endpoint, &b.encrypted, &b.providerKind, &mode, &b.managerRevision)
	if errors.Is(err, sql.ErrNoRows) {
		return b, "model_unavailable", nil
	}
	if err != nil {
		return b, "", err
	}
	b.credentialScope, b.credentialID = providerCredentialScope, b.ProviderID
	switch {
	case b.providerKind == providerOpenAI && mode == providerInbound:
		b.endpoint += "/chat/completions"
	case b.providerKind == providerManager && b.managerRevision > 0:
		b.providerOutbound = mode == providerOutbound
	default:
		return b, "sandbox_model_unsupported", nil
	}
	if !b.providerOutbound && (b.endpoint == "" || len(b.encrypted) == 0) {
		return b, "sandbox_model_unsupported", nil
	}
	b.price, err = op.modelPrice(b.ProviderID, b.ModelID, b.Version, routeGateway, primaryModelRoute)
	if err != nil {
		return b, "", err
	}
	if b.price == nil {
		return b, "priced_model_required", nil
	}
	b.budget, err = op.costPriceUsable(scope.WorkspaceID, scope.ProjectID, b.ProviderID, b.ModelID, b.Version, routeGateway, primaryModelRoute, b.price, true)
	if err == errCostRoute {
		return b, "priced_model_required", nil
	}
	if err != nil {
		return b, "", err
	}
	if b.budget.Mode != "hard" {
		return b, "project_hard_budget_required", nil
	}
	return b, "", nil
}

func rudySandboxIsolation(caps []string) bool {
	return slices.Contains(caps, agentresources.LayeredLoad) && slices.Contains(caps, agentresources.GatewayToolsOnly) &&
		slices.Contains(caps, "egress_isolation")
}

func dedicatedRudySandboxWorker(n Node) bool {
	return slices.Equal(n.Capabilities, []string{rudysandbox.Capability}) ||
		len(n.Capabilities) == 2 && slices.Contains(n.Capabilities, rudysandbox.Capability) && slices.Contains(n.Capabilities, rudysandbox.TicketCapability)
}

func (op *operation) rudySandboxWorker(n Node, scope Scope, currentID string) (string, error) {
	if n.Kind != "worker" || n.Mode != "managed" || n.ModelRoute != routeGateway || n.Capacity != 1 ||
		!slices.Equal(n.Projects, []NodeProject{{WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID}}) {
		return "worker_scope_unavailable", nil
	}
	if !rudySandboxIsolation(op.gateway.resourcePolicyHosts[resourcePolicyHostKey{n.ID, scope.ProjectID, scope.WorkspaceID, routeGateway}]) {
		return "worker_isolation_unapproved", nil
	}
	switch n.Status {
	case "offline":
		return "worker_offline", nil
	case "draining":
		return "worker_draining", nil
	case "busy":
		return "worker_busy", nil
	}
	if !dedicatedRudySandboxWorker(n) || n.AgentResourceCapabilities == nil ||
		!rudySandboxIsolation(n.AgentResourceCapabilities.RuntimeCapabilities) {
		return "worker_capability_missing", nil
	}
	var busy bool
	err := op.row(`SELECT EXISTS(SELECT 1 FROM gateway_rudy_sandbox_runs WHERE worker_id=$1 AND id<>$2
		AND status IN ('queued','running'))`, n.ID, currentID).Scan(&busy)
	if busy {
		return "worker_busy", err
	}
	return "", err
}

func (op *operation) rudySandboxProject(scope Scope) (Project, string, error) {
	p, err := op.project(scope.WorkspaceID, scope.ProjectID)
	if err != nil {
		return p, "", err
	}
	w, err := op.workspaceRecord(scope.WorkspaceID)
	if err != nil {
		return p, "", err
	}
	if w.Status != workspaceActive {
		return p, "workspace_unavailable", nil
	}
	if p.Status != projectActive {
		return p, "project_unavailable", nil
	}
	return p, "", nil
}

func (op *operation) rudySandboxEnvironment(run rudySandboxRun) (Node, Project, string, error) {
	p, reason, err := op.rudySandboxProject(run.Scope)
	if reason != "" || err != nil {
		return Node{}, p, reason, err
	}
	if !slices.Contains(p.Policy.ModelIDs, run.ModelID) {
		return Node{}, p, "model_unavailable", nil
	}
	n, reason, err := op.rudySandboxTargetWorker(run, p)
	return n, p, reason, err
}

func (op *operation) rudySandboxTargetWorker(run rudySandboxRun, p Project) (Node, string, error) {
	n, err := op.node(run.WorkerID)
	if err == errNotFound || err == nil && !slices.Contains(p.Policy.ResourcePools, n.PoolID) {
		return n, "worker_scope_unavailable", nil
	}
	if err != nil {
		return n, "", err
	}
	reason, err := op.rudySandboxRunWorkerBlocker(n, run)
	return n, reason, err
}

func (op *operation) rudySandboxRunWorkerBlocker(n Node, run rudySandboxRun) (string, error) {
	reason, err := op.rudySandboxWorker(n, run.Scope, run.ID)
	if err == nil && reason == "" && run.TestSite != nil {
		if !slices.Contains(n.Capabilities, rudysandbox.TicketCapability) {
			reason = "worker_test_site_unsupported"
		} else if _, err := op.gateway.sandboxRunTestSite(run); err != nil {
			reason = errSandboxTestSite.Code
		}
	}
	return reason, err
}

func (op *operation) routeRudySandbox(run *rudySandboxRun, a rudysandbox.Assignment) (string, error) {
	if run.AutoWorker {
		p, reason, err := op.rudySandboxProject(run.Scope)
		if reason != "" || err != nil {
			return reason, err
		}
		workers, err := op.rudySandboxWorkers(run.Scope, p.Policy.ResourcePools)
		if err != nil {
			return "", err
		}
		// Sandbox uses the Gateway for model calls, so compatible Workers can use any eligible Sandbox model.
		for _, n := range workers {
			reason, err := op.rudySandboxRunWorkerBlocker(n, *run)
			if err != nil {
				return "", err
			}
			if reason == "" {
				run.WorkerID = n.ID
				break
			}
		}
		if run.WorkerID == "" {
			return reasonNoNode, nil
		}
	}
	if run.AutoModel {
		return op.quoteAutomaticRudySandboxModel(run, a)
	}
	budget, reason, err := op.quoteRudySandboxModel(run, a)
	if reason != "" || err != nil {
		return reason, err
	}
	return op.checkRudySandboxAdmission(*run, budget)
}

func (op *operation) quoteAutomaticRudySandboxModel(run *rudySandboxRun, a rudysandbox.Assignment) (string, error) {
	p, reason, err := op.rudySandboxProject(run.Scope)
	if reason != "" || err != nil {
		return reason, err
	}
	if _, reason, err := op.rudySandboxTargetWorker(*run, p); reason != "" || err != nil {
		return reason, err
	}
	v := schedulingProject{project: p}
	const noModel = "no_eligible_model"
	blocker := noModel
	models, err := op.rudySandboxModels(p)
	if err != nil {
		return "", err
	}
	for _, model := range models {
		candidate := *run
		candidate.ProviderID, candidate.ModelID = model.providerID, model.modelID
		budget, reason, err := op.quoteRudySandboxModel(&candidate, a)
		if err != nil {
			return "", err
		}
		if reason == "" {
			reason, err = op.checkRudySandboxBudget(candidate, budget, &v)
			if err != nil {
				return "", err
			}
		}
		switch reason {
		case "":
			*run = candidate
			return "", nil
		case reasonProjectConcurrency, reasonModelBudget:
			return reason, nil
		case "model_input_limit", "cost_ceiling_overflow", "run_cost_cap_exceeded", errCostBudget.Code:
			if blocker == noModel {
				blocker = reason
			}
		}
	}
	return blocker, nil
}

func (op *operation) rudySandboxModels(project Project) ([]schedulingModel, error) {
	if len(project.Policy.ModelIDs) == 0 {
		return nil, nil
	}
	return op.selectableProviderModels(project.WorkspaceID, project.Policy.ModelIDs)
}

func (op *operation) quoteRudySandboxModel(run *rudySandboxRun, a rudysandbox.Assignment) (costBudget, string, error) {
	binding, reason, err := op.rudySandboxBinding(run.Scope, run.targetModel())
	if err != nil || reason != "" {
		return costBudget{}, reason, err
	}
	price := binding.price
	perRequest := price.cost(price.InputTokens, price.OutputTokens)
	maxRequests := a.Rounds * int64(len(a.Cases))
	if perRequest > math.MaxInt64/maxRequests {
		return costBudget{}, "cost_ceiling_overflow", nil
	}
	var firstInputs int64
	for _, c := range a.Cases {
		request, err := a.Chat(c)
		if err != nil {
			return costBudget{}, "", err
		}
		_, bound, err := evaluationWire(request, binding.ModelID, *price)
		if err == errEvaluationInput {
			return costBudget{}, "model_input_limit", nil
		}
		if err != nil {
			return costBudget{}, "", err
		}
		firstInputs += bound
	}
	inputEstimate := firstInputs + (maxRequests-int64(len(a.Cases)))*price.InputTokens
	_, end := binding.budget.window(op.now)
	run.Model, run.BindingDigest = binding.rudySandboxModel, binding.digest()
	run.Budget = rudySandboxBudget{Currency: price.Currency, ProjectCap: binding.budget.Limit, UserCap: run.Budget.UserCap,
		Estimate: price.cost(inputEstimate, maxRequests*price.OutputTokens), Ceiling: maxRequests * perRequest, PerRequest: perRequest,
		MaxRequests: maxRequests, InputEstimate: inputEstimate, OutputLimit: maxRequests * price.OutputTokens,
		PriceVersion: price.Version, ProjectWindowTo: &end}
	if run.Budget.Ceiling > run.Budget.UserCap {
		return costBudget{}, "run_cost_cap_exceeded", nil
	}
	return binding.budget, "", nil
}

func (op *operation) checkRudySandboxAdmission(run rudySandboxRun, budget costBudget) (string, error) {
	_, p, reason, err := op.rudySandboxEnvironment(run)
	if reason != "" || err != nil {
		return reason, err
	}
	return op.checkRudySandboxBudget(run, budget, &schedulingProject{project: p})
}

func (op *operation) checkRudySandboxBudget(run rudySandboxRun, budget costBudget, v *schedulingProject) (string, error) {
	if reason, err := v.projectBlocker(op, run.Budget.MaxRequests); reason != "" || err != nil {
		return reason, err
	}
	err := op.checkCostCapacity(run.WorkspaceID, run.ProjectID, run.Budget.Currency, budget, op.now, run.Budget.Ceiling)
	if err == errCostBudget {
		return errCostBudget.Code, nil
	}
	return "", err
}

func (op *operation) currentRudySandboxBinding(run rudySandboxRun) (bool, error) {
	b, reason, err := op.rudySandboxBinding(run.Scope, run.targetModel())
	return err == nil && reason == "" && b.digest() == run.BindingDigest && b.price.Version == run.Budget.PriceVersion, err
}

func startRudySandbox(op *operation, projectID string) (reply, error) {
	if !op.namedReleaseActor() {
		return reply{}, errForbidden
	}
	scope := Scope{WorkspaceID: op.request.PathValue("workspace_id"), ProjectID: projectID}
	resource, err := op.requestedRudyResource(scope, false)
	if err != nil {
		return reply{}, err
	}
	run, err := op.rudySandboxResourceRun(resource)
	if err != nil {
		return reply{}, err
	}
	if run.RequestedBy != op.actor.Actor.ID {
		return reply{}, errForbidden
	}
	if run.Status != "prepared" {
		op.event.Action = ""
		return op.rudySandboxReply(http.StatusAccepted, run.ID)
	}
	var confirmation struct {
		ConfirmExternalWrite bool `json:"confirm_external_write"`
	}
	if run.TestSite != nil {
		if err := decode(op.request, &confirmation, true); err != nil {
			return reply{}, err
		}
		if !confirmation.ConfirmExternalWrite {
			return reply{}, errSandboxWriteConfirmation
		}
	}
	op.rudySandboxAudit(run)
	op.event.Outcome = "queued"
	reason, err := op.recheckRudySandboxQuote(run, resource)
	if err != nil {
		return reply{}, err
	}
	if reason != "" {
		op.event.Outcome, op.event.ReasonCode = "not_verified", reason
		if err := op.closeRudySandbox(run, "not_verified", reason, false); err != nil {
			return reply{}, err
		}
		return op.rudySandboxReply(http.StatusAccepted, run.ID)
	}
	deadline := op.now.Add(rudySandboxRunTTL)
	if end := *run.Budget.ProjectWindowTo; end.Before(deadline) {
		deadline = end
	}
	if _, err := op.exec(`UPDATE gateway_projects SET model_reserved=model_reserved+$3 WHERE workspace_id=$1 AND id=$2`,
		run.WorkspaceID, run.ProjectID, run.Budget.MaxRequests); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_rudy_sandbox_runs SET status='queued',reserved_at=$2,deadline=$3,exposure_micros=$4
		WHERE id=$1`, run.ID, op.now, deadline, run.Budget.Ceiling); err != nil {
		return reply{}, err
	}
	return op.rudySandboxReply(http.StatusAccepted, run.ID)
}

func (op *operation) recheckRudySandboxQuote(run rudySandboxRun, resource storedAgentResource) (string, error) {
	if !run.Deadline.After(op.now) {
		return "preflight_expired", nil
	}
	draft, err := op.rudySandboxVersion(resource, run.BaselineRevision)
	if errors.Is(err, sql.ErrNoRows) || err == nil && (draft.DraftVersion != run.Draft.Version || resource.Archive != nil ||
		draft.State == "rejected" || rudySandboxDraftDigest(resource, draft) != run.DraftDigest) {
		return "draft_changed", nil
	}
	if err != nil {
		return "", err
	}
	if run.EvidencePlanVersion > 0 {
		var current int64
		if err := op.row(`SELECT version FROM gateway_rudy_resource_plans WHERE resource_id=$1`, resource.ResourceID).Scan(&current); err != nil {
			return "", err
		}
		if current != run.EvidencePlanVersion {
			return "evidence_plan_changed", nil
		}
	}
	if run.PlatformPolicy != nil {
		policy, err := op.rudySandboxPlatformPolicy(run)
		if err != nil || policy == nil {
			return "platform_policy_changed", err
		}
	}
	binding, reason, err := op.rudySandboxBinding(run.Scope, run.targetModel())
	if err != nil || reason != "" {
		return reason, err
	}
	if reason := rudySandboxBindingChange(run, binding, op.now); reason != "" {
		return reason, nil
	}
	if binding.budget.Limit != run.Budget.ProjectCap {
		return "project_budget_changed", nil
	}
	return op.checkRudySandboxAdmission(run, binding.budget)
}

func rudySandboxBindingChange(run rudySandboxRun, b rudySandboxBinding, now time.Time) string {
	if b.digest() != run.BindingDigest || b.price.Version != run.Budget.PriceVersion {
		return "model_binding_changed"
	}
	_, end := b.budget.window(now)
	if !run.Budget.ProjectWindowTo.Equal(end) {
		return "project_budget_changed"
	}
	return ""
}

func (op *operation) closeRudySandbox(run rudySandboxRun, status, reason string, released bool) error {
	if run.Status == "queued" || run.Status == "running" {
		var spent int64
		if err := op.row(`SELECT count(*) FROM gateway_rudy_sandbox_calls WHERE run_id=$1`, run.ID).Scan(&spent); err != nil {
			return err
		}
		if _, err := op.exec(`UPDATE gateway_projects SET model_reserved=model_reserved-$3,model_used=model_used+$4 WHERE workspace_id=$1 AND id=$2`,
			run.WorkspaceID, run.ProjectID, run.Budget.MaxRequests, spent); err != nil {
			return err
		}
		if _, err := op.exec(`UPDATE gateway_rudy_sandbox_calls SET response_ciphertext=NULL,
			status=CASE WHEN status='started' THEN 'unknown' ELSE status END,
			reason_code=CASE WHEN status='started' THEN 'outcome_unknown' ELSE reason_code END WHERE run_id=$1`, run.ID); err != nil {
			return err
		}
	}
	results, err := json.Marshal(run.Cases)
	if err != nil {
		return err
	}
	_, err = op.exec(`UPDATE gateway_rudy_sandbox_runs SET status=$2,reason_code=$3,finished_at=$4::timestamptz,
		execution_ciphertext=NULL,results=$5,loaded=$6,worker_released_at=CASE WHEN $7 THEN $4::timestamptz ELSE NULL END,
		exposure_micros=(SELECT COALESCE(sum(COALESCE(cost_micros,$8)),0) FROM gateway_rudy_sandbox_calls WHERE run_id=$1)
		WHERE id=$1`, run.ID, status, reason, op.now, results, run.MountedDraft != nil, released, run.Budget.PerRequest)
	return err
}

func (op *operation) expireRudySandbox() error {
	rows, err := op.rows(`SELECT `+rudySandboxRunFields+` FROM gateway_rudy_sandbox_runs WHERE deadline <= $1
		AND status IN ('prepared','queued','running') ORDER BY deadline LIMIT 50`, op.now)
	if err != nil {
		return err
	}
	runs, err := collect(rows, func(row scanner) (rudySandboxRun, error) { return scanRudySandboxRun(row, false) })
	if err != nil {
		return err
	}
	for _, run := range runs {
		status, reason := "expired", "worker_deadline"
		if run.Status == "prepared" {
			reason = "preflight_expired"
		} else if run.Status == "queued" {
			status, reason = "not_verified", "worker_did_not_claim"
		}
		if err := op.closeRudySandbox(run, status, reason, false); err != nil {
			return err
		}
		if err := op.audit(AuditEvent{At: op.now, Action: "sandbox.reclaim", Outcome: status, ReasonCode: reason,
			ProjectID: run.ProjectID, WorkspaceID: run.WorkspaceID, ResourceID: run.Draft.ID, DraftVersion: run.Draft.Version,
			RequestID: run.ID, NodeID: run.WorkerID, TargetActorID: run.RequestedBy, Actor: &Actor{Kind: "system", ID: "gateway"}}); err != nil {
			return err
		}
	}
	return nil
}
