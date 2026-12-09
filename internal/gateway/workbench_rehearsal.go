package gateway

import (
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
)

type workbenchRehearsalRequest struct {
	Target              WorkbenchTarget `json:"target"`
	PublicationRevision int64           `json:"publication_revision"`
	Fault               string          `json:"fault"`
	IdempotencyKey      string          `json:"idempotency_key"`
}

type workbenchRehearsalSummary struct {
	Scope
	ID                  string          `json:"run_id"`
	Kind                string          `json:"execution_kind"`
	Target              WorkbenchTarget `json:"target"`
	PublicationRevision int64           `json:"publication_revision"`
	Strategy            string          `json:"strategy"`
	Fault               string          `json:"fault"`
	Status              string          `json:"status"`
	ReasonCode          string          `json:"reason_code,omitempty"`
	RequestedBy         string          `json:"requested_by"`
	CreatedAt           time.Time       `json:"created_at"`
}

type workbenchRehearsalRun struct {
	workbenchRehearsalSummary
	Candidates []workbenchRehearsalCandidate `json:"candidates"`
}

type workbenchRehearsalCandidate struct {
	AgentID            string                      `json:"agent_id"`
	Outcome            string                      `json:"outcome"`
	ReasonCode         string                      `json:"reason_code,omitempty"`
	InjectedFault      string                      `json:"injected_fault,omitempty"`
	Snapshot           *workbenchRehearsalSnapshot `json:"snapshot,omitempty"`
	CostState          string                      `json:"cost_state"`
	PriceVersion       int64                       `json:"price_version,omitempty"`
	PendingCostCeiling *evaluationMoney            `json:"pending_cost_ceiling"`
}

type workbenchRehearsalSnapshot struct {
	workbenchDispatchModel
	ModelAlias           string                   `json:"model_alias"`
	CompanyRevision      int64                    `json:"company_revision"`
	AssignmentRevision   int64                    `json:"assignment_revision"`
	PolicyVersion        int64                    `json:"policy_version"`
	ResourcePolicyDigest string                   `json:"resource_policy_sha256,omitempty"`
	Resources            *agentresources.Manifest `json:"agent_resources,omitempty"`
}

func (g *Gateway) workbenchRehearsalRoutes() {
	g.mux.HandleFunc("GET /v1/admin/workbench/workspaces/{workbench_workspace_id}/projects/{workbench_project_id}/rehearsals/targets",
		g.workbenchRehearsalEndpoint("", listWorkbenchRehearsalTargets))
	g.mux.HandleFunc("GET /v1/admin/workbench/workspaces/{workbench_workspace_id}/projects/{workbench_project_id}/rehearsals/runs",
		g.workbenchRehearsalEndpoint("", listWorkbenchRehearsals))
	g.mux.HandleFunc("POST /v1/admin/workbench/workspaces/{workbench_workspace_id}/projects/{workbench_project_id}/rehearsals/runs",
		g.workbenchRehearsalEndpoint("evaluation.rehearsal.run", createWorkbenchRehearsal))
	g.mux.HandleFunc("GET /v1/admin/workbench/workspaces/{workbench_workspace_id}/projects/{workbench_project_id}/rehearsals/runs/{run_id}",
		g.workbenchRehearsalEndpoint("", getWorkbenchRehearsal))
}

func (g *Gateway) workbenchRehearsalEndpoint(action string, handle endpoint) http.HandlerFunc {
	return routeHandler(func(r *http.Request) (reply, error) {
		// Keep even opportunistic task/lease maintenance outside this transaction.
		return g.executeOperation(r, RoleProjectAdmin, action, handle, true, workbenchWorkspaceRoute(workbenchEvaluate, RoleProjectAdmin))
	})
}

func (op *operation) workbenchRehearsalScope(write bool) (Scope, Scope, error) {
	scope := op.workbenchPathScope()
	if !validWorkbenchScope(scope) {
		return scope, Scope{}, invalid("Invalid Workbench scope")
	}
	legacy, err := op.workbenchLegacyScope(scope)
	if err != nil {
		return scope, Scope{}, err
	}
	if err := op.authorizeEvaluationScope(legacy, write); err != nil {
		return scope, Scope{}, err
	}
	op.event.ProjectID, op.event.WorkspaceID = legacy.ProjectID, legacy.WorkspaceID
	return scope, legacy, nil
}

func listWorkbenchRehearsalTargets(op *operation) (reply, error) {
	scope, legacy, err := op.workbenchRehearsalScope(false)
	if err != nil {
		return reply{}, err
	}
	if _, err := eventQueryValues(op.request.URL.RawQuery); err != nil {
		return reply{}, err
	}
	revision, routes, err := op.workbenchCatalog(scope)
	if err != nil && !errors.Is(err, errNotFound) {
		return reply{}, err
	}
	type target struct {
		WorkbenchTarget
		Strategy string   `json:"strategy"`
		AgentIDs []string `json:"agent_ids"`
	}
	targets := make([]target, 0, len(routes))
	for _, route := range routes {
		targets = append(targets, target{route.WorkbenchTaskTarget, rehearsalStrategy(route), route.Agents})
	}
	canRun := op.authorizePermission(PermissionEvaluationRun, legacy) == nil
	if canRun {
		_, _, err := op.workbenchReleaseProject(legacy)
		if err != nil && !errors.Is(err, errPolicy) && !errors.Is(err, errNotFound) {
			return reply{}, err
		}
		canRun = err == nil
	}
	return respond(http.StatusOK, struct {
		PublicationRevision int64    `json:"publication_revision"`
		CanRun              bool     `json:"can_run"`
		Targets             []target `json:"targets"`
	}{revision, canRun, targets}), nil
}

func createWorkbenchRehearsal(op *operation) (reply, error) {
	scope, legacy, err := op.workbenchRehearsalScope(true)
	if err != nil {
		return reply{}, err
	}
	if _, err := eventQueryValues(op.request.URL.RawQuery); err != nil {
		return reply{}, err
	}
	var body workbenchRehearsalRequest
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if !body.Target.valid() || body.PublicationRevision < 1 || !validID(body.IdempotencyKey) {
		return reply{}, invalid("A published target, publication revision and idempotency key are required")
	}
	switch body.Fault {
	case "normal", "first_connect_timeout", "all_connect_timeout", "response_timeout":
	default:
		return reply{}, invalid("Invalid rehearsal fault")
	}
	op.event.ResourceID, op.event.Revision, op.event.ChangeReasonCode = body.Target.ID, body.PublicationRevision, body.Fault
	actor := op.actor.Actor.ID
	previous, err := scanWorkbenchRehearsal(op.row(`SELECT `+workbenchRehearsalFields+`,candidates
		FROM gateway_workbench_rehearsal_runs WHERE workspace_id=$1 AND project_id=$2 AND requested_by=$3 AND idempotency_key=$4`,
		scope.WorkspaceID, scope.ProjectID, actor, body.IdempotencyKey))
	if err == nil {
		if previous.Target != body.Target || previous.PublicationRevision != body.PublicationRevision || previous.Fault != body.Fault {
			return reply{}, errConflict
		}
		op.event.Action = ""
		return respond(http.StatusCreated, previous), nil
	}
	if !errors.Is(err, errNotFound) {
		return reply{}, err
	}
	revision, route, err := op.currentWorkbenchRoute(scope, body.Target)
	if err != nil {
		return reply{}, err
	}
	if revision != body.PublicationRevision {
		return reply{}, errVersion
	}
	project, _, err := op.workbenchReleaseProject(legacy)
	if err != nil {
		return reply{}, err
	}
	id, err := randomID("rehearsal-")
	if err != nil {
		return reply{}, err
	}
	run := workbenchRehearsalRun{workbenchRehearsalSummary: workbenchRehearsalSummary{
		Scope: scope, ID: id, Kind: "rehearsal", Target: body.Target, PublicationRevision: revision,
		Strategy: rehearsalStrategy(route), Fault: body.Fault, RequestedBy: actor, CreatedAt: op.now,
	}}
	order, err := op.workbenchRehearsalOrder(scope, revision, route)
	if err != nil {
		return reply{}, err
	}
	if err := op.traceWorkbenchRehearsal(&run, project, order); err != nil {
		return reply{}, err
	}
	candidates, err := json.Marshal(run.Candidates)
	if err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`INSERT INTO gateway_workbench_rehearsal_runs
		(id,workspace_id,project_id,target_type,target_id,publication_revision,strategy,fault,status,reason_code,requested_by,idempotency_key,created_at,candidates)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`, run.ID, scope.WorkspaceID, scope.ProjectID,
		run.Target.Type, run.Target.ID, revision, run.Strategy, run.Fault, run.Status, run.ReasonCode, actor, body.IdempotencyKey, run.CreatedAt, candidates); err != nil {
		return reply{}, err
	}
	op.event.RequestID, op.event.Outcome, op.event.ReasonCode = run.ID, run.Status, run.ReasonCode
	op.event.PolicyVersion = project.PolicyVersion
	return respond(http.StatusCreated, run), nil
}

func rehearsalStrategy(route workbenchTargetRoute) string {
	if route.Strategy == "round_robin" {
		return route.Strategy
	}
	return "ordered"
}

func (op *operation) workbenchRehearsalOrder(scope Scope, revision int64, route workbenchTargetRoute) ([]string, error) {
	if route.Strategy != "round_robin" || len(route.Agents) < 2 {
		return route.Agents, nil
	}
	var start int
	err := op.row(`INSERT INTO gateway_workbench_rehearsal_round_robin (workspace_id,project_id,group_id,publication_revision,next_index)
		VALUES ($1,$2,$3,$4,1) ON CONFLICT (workspace_id,project_id,group_id,publication_revision)
		DO UPDATE SET next_index=(gateway_workbench_rehearsal_round_robin.next_index+1)%$5
		RETURNING (next_index+$5-1)%$5`, scope.WorkspaceID, scope.ProjectID, route.ID, revision, len(route.Agents)).Scan(&start)
	if err != nil {
		return nil, err
	}
	return rotateWorkbenchCandidates(route.Agents, start), nil
}

// The transport boundary is represented by evidence. Nothing here submits a
// task, acquires a lease, builds a model request, or has access to a tool host.
func (op *operation) traceWorkbenchRehearsal(run *workbenchRehearsalRun, project Project, order []string) error {
	run.Candidates = make([]workbenchRehearsalCandidate, len(order))
	for i, id := range order {
		run.Candidates[i] = workbenchRehearsalCandidate{AgentID: id, Outcome: "not_reached", CostState: "not_incurred"}
	}
	hardCost, err := op.hasHardCostBudget(project.WorkspaceID, project.ID)
	if err != nil {
		return err
	}
	scheduling := schedulingProject{project: project}
	run.Status, run.ReasonCode = "failed", "no_eligible_candidate"
	first := true
	for start := 0; start < len(order); {
		candidate, skipped, err := op.selectWorkbenchCandidate(run.Scope, project.ID, run.Target,
			run.PublicationRevision, run.CreatedAt, order, start)
		for i, skip := range skipped {
			step := &run.Candidates[start+i]
			step.Outcome, step.ReasonCode = "skipped", skip.ReasonCode
		}
		if workbenchCandidateDenied(err) {
			break
		}
		if err != nil {
			return err
		}
		step := &run.Candidates[candidate.index]
		step.Snapshot = rehearsalSnapshot(candidate)
		blocker, err := scheduling.projectBlocker(op, candidate.Snapshot.ModelRequests)
		if err != nil {
			return err
		}
		var price *modelPrice
		if blocker == "" && (hardCost || run.Fault == "response_timeout") {
			price, err = op.workbenchRehearsalPrice(project.WorkspaceID, project.ID, step.Snapshot, hardCost)
			switch {
			case errors.Is(err, errCostRoute), errors.Is(err, errCostBudget):
				blocker = err.Error()
			case err != nil:
				return err
			}
		}
		if blocker != "" {
			step.Outcome, step.ReasonCode = "blocked", blocker
			run.Status, run.ReasonCode = step.Outcome, blocker
			break
		}
		completion, fault := simulateWorkbenchDelivery(run.Fault, first)
		first = false
		step.Outcome, step.ReasonCode, step.InjectedFault = completion.outcome, completion.reason, fault
		run.Status, run.ReasonCode = completion.outcome, completion.reason
		switch completion.outcome {
		case modelNotSent:
			step.CostState, run.Status = "released", "failed"
		case modelUnknown:
			step.CostState = "unknown"
			if price != nil {
				ceiling := evaluationCost(price.Currency, big.NewInt(price.cost(price.InputTokens, price.OutputTokens)))
				step.PriceVersion, step.PendingCostCeiling = price.Version, &ceiling
			}
		}
		if !completion.canAdvance(run.Target) {
			break
		}
		start = candidate.index + 1
	}
	return nil
}

func simulateWorkbenchDelivery(fault string, first bool) (workbenchCompletion, string) {
	switch {
	case fault == "all_connect_timeout" || fault == "first_connect_timeout" && first:
		evidence := workbenchDeliveryEvidence{providerNotSent: true}
		return evidence.completion("failed", true), "connect_timeout"
	case fault == "response_timeout":
		evidence := workbenchDeliveryEvidence{unresolvedModel: true, possiblySent: true}
		return evidence.completion("failed", false), "response_timeout"
	default:
		return workbenchCompletion{outcome: "succeeded"}, ""
	}
}

func rehearsalSnapshot(candidate workbenchCandidate) *workbenchRehearsalSnapshot {
	s := candidate.Snapshot
	view := &workbenchRehearsalSnapshot{workbenchDispatchModel: candidate.Model, ModelAlias: s.ModelID,
		CompanyRevision: s.AgentRevision, AssignmentRevision: s.AssignmentRevision, PolicyVersion: s.PolicyVersion}
	if s.Resources != nil {
		metadata := s.Resources.Metadata()
		view.Resources = &metadata
	}
	if s.ResourcePolicy != nil {
		view.ResourcePolicyDigest = s.ResourcePolicy.PolicySnapshotDigest
	}
	return view
}

func (op *operation) workbenchRehearsalPrice(workspaceID, projectID string, s *workbenchRehearsalSnapshot, hard bool) (*modelPrice, error) {
	price, err := op.modelPrice(s.ProviderID, s.ModelID, s.Version, routeGateway, primaryModelRoute)
	if err != nil || !hard {
		return price, err
	}
	budget, err := op.costPriceUsable(workspaceID, projectID, s.ProviderID, s.ModelID, s.Version, routeGateway, primaryModelRoute, price, hard)
	if err != nil {
		return nil, err
	}
	// A hard budget evaluates a single model reservation at its full ceiling.
	return price, op.checkCostCapacity(workspaceID, projectID, price.Currency, budget, op.now, price.cost(price.InputTokens, price.OutputTokens))
}
