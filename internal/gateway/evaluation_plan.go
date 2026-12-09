package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/whippet/corgi/internal/agentchat"
	"github.com/whippet/corgi/internal/agentresources"
)

var (
	errEvaluationRoute = &apiError{409, "evaluation_route_unavailable", "Both versions require an enabled Gateway model in this evaluation Workspace"}
	errEvaluationPrice = &apiError{409, "evaluation_price_unavailable", "Both versions require a current model price and token limits"}
	errEvaluationTools = &apiError{409, "evaluation_tool_fixture_missing", "Every case needs fixtures for all tools used by either version"}
	errEvaluationInput = &apiError{409, "evaluation_input_limit", "The request exceeds the approved evaluation model input limit"}
)

type evaluationVersion struct {
	Revision     int64  `json:"revision,omitempty"`
	DraftID      string `json:"draft_id,omitempty"`
	DraftVersion int64  `json:"draft_version,omitempty"`
}

func (v evaluationVersion) valid() bool {
	if v.DraftID == "" {
		return v.Revision > 0 && v.DraftVersion == 0
	}
	return v.Revision == 0 && validID(v.DraftID) && v.DraftVersion > 0
}

type evaluationRequest struct {
	SuiteRevision int64             `json:"suite_revision"`
	Baseline      evaluationVersion `json:"baseline"`
	Candidate     evaluationVersion `json:"candidate"`
}

type evaluationBinding struct {
	evaluationVersion
	ModelID      string   `json:"model_id"`
	ModelVersion int64    `json:"model_version"`
	PriceVersion int64    `json:"price_version"`
	Currency     string   `json:"currency"`
	MaxRequests  int64    `json:"max_requests"`
	Tools        []string `json:"tool_ids"`
}

type evaluationMoney struct {
	Currency     string `json:"currency"`
	AmountMinor  string `json:"amount_minor"`
	AmountMicros string `json:"amount_micros"`
}

type evaluationDefinition struct {
	Target          ReleaseTarget     `json:"target"`
	WorkbenchTarget *WorkbenchTarget  `json:"workbench_target,omitempty"`
	SuiteID         string            `json:"suite_id"`
	SuiteRevision   int64             `json:"suite_revision"`
	CaseCount       int               `json:"case_count"`
	PolicyVersion   int64             `json:"policy_version"`
	Baseline        evaluationBinding `json:"baseline"`
	Candidate       evaluationBinding `json:"candidate"`
	EstimatedCost   []evaluationMoney `json:"estimated_cost"`
	CostCeiling     []evaluationMoney `json:"cost_ceiling"`
}

type evaluationExecution struct {
	Cases              []evaluationCase
	Agents             [2]CompanyAgent
	Prices             [2]modelPrice
	ResourceManifests  [2]*agentresources.Manifest        `json:",omitempty"`
	ResourcePolicies   *[2]*agentresources.PolicySnapshot `json:",omitempty"`
	WorkbenchPins      []agentresources.Ref               `json:",omitempty"`
	DomainInstructions *[2]string                         `json:",omitempty"`
}

type evaluationPlan struct {
	Definition evaluationDefinition
	Execution  evaluationExecution
}

func (p evaluationPlan) fingerprint() []byte { return jsonHash(p) }

type evaluationTicket struct {
	Target          ReleaseTarget
	Actor           string
	ExpiresAt       time.Time
	Request         evaluationRequest
	Fingerprint     []byte
	WorkbenchTarget *WorkbenchTarget `json:",omitempty"`
}

func evaluationSuiteKey(id string, revision int64) string {
	return id + "/" + strconv.FormatInt(revision, 10)
}

func (op *operation) evaluationAgent(agentID string, v evaluationVersion) (*CompanyAgent, error) {
	target := ReleaseTarget{AgentID: agentID}
	var settings json.RawMessage
	if v.Revision > 0 {
		var raw []byte
		err := op.row(`SELECT settings FROM gateway_release_revisions WHERE project_id='' AND workspace_id=''
			AND agent_id=$1 AND revision=$2`, agentID, v.Revision).Scan(&raw)
		if err != nil {
			return nil, missing(err)
		}
		settings = raw
	} else {
		d, err := scanReleaseDraft(op.row("SELECT "+releaseDraftFields+releaseDraftData+" AND d.id=$4",
			"", "", agentID, v.DraftID))
		if err != nil {
			return nil, err
		}
		if d.DraftVersion != v.DraftVersion || d.PublishedRevision != 0 {
			return nil, errReleaseDraftVersion
		}
		settings = d.Settings
	}
	out, err := decodeReleaseSettings(target, settings)
	if err != nil {
		return nil, err
	}
	if out.agent == nil || !out.agent.Enabled || out.agent.ModelRoute != routeGateway ||
		out.agent.ModelRequests < 1 || out.agent.ModelRequests > evaluationMaxRounds {
		return nil, errEvaluationRoute
	}
	out.agent.Revision = v.Revision
	return out.agent, nil
}

func (op *operation) planEvaluation(target ReleaseTarget, request evaluationRequest, workbenchTarget *WorkbenchTarget) (evaluationPlan, error) {
	var plan evaluationPlan
	if request.SuiteRevision < 1 || !request.Baseline.valid() || !request.Candidate.valid() ||
		request.Baseline == request.Candidate {
		return plan, invalid("Select a saved suite and two distinct version references")
	}
	suite, err := op.currentEvaluationSuite(target)
	if err != nil {
		return plan, err
	}
	if suite.Revision != request.SuiteRevision {
		return plan, errVersion
	}
	if len(suite.Cases) == 0 {
		return plan, invalid("The evaluation suite has no cases")
	}
	project, err := op.project(target.WorkspaceID, target.ProjectID)
	if err != nil {
		return plan, err
	}
	var enabled bool
	if err := op.row(`SELECT enabled FROM gateway_workspaces WHERE project_id=$1 AND id=$2`,
		target.ProjectID, target.WorkspaceID).Scan(&enabled); err != nil {
		return plan, missing(err)
	}
	if !enabled || !slices.Contains(project.Policy.WorkspaceIDs, target.WorkspaceID) {
		return plan, errPolicy
	}
	def := &plan.Definition
	def.Target, def.SuiteID, def.SuiteRevision = target, suite.ID, suite.Revision
	def.WorkbenchTarget = workbenchTarget
	def.PolicyVersion, def.CaseCount = project.PolicyVersion, len(suite.Cases)
	plan.Execution.Cases = suite.Cases
	estimate, ceiling := map[string]*big.Int{}, map[string]*big.Int{}
	for side, ref := range []evaluationVersion{request.Baseline, request.Candidate} {
		agent, snapshot, err := op.evaluationSide(target, project, workbenchTarget, ref)
		if err != nil {
			return plan, err
		}
		plan.Execution.WorkbenchPins = append(plan.Execution.WorkbenchPins, snapshot.WorkbenchResourcePins...)
		if snapshot.DomainInstructions != "" {
			if plan.Execution.DomainInstructions == nil {
				plan.Execution.DomainInstructions = new([2]string)
			}
			plan.Execution.DomainInstructions[side] = snapshot.DomainInstructions
		}
		policyManifest, err := checkAgentResourcePolicyEvaluationRuntime(snapshot.ResourcePolicy, snapshot.Resources)
		if err != nil {
			return plan, err
		}
		if snapshot.ResourcePolicy != nil {
			if plan.Execution.ResourcePolicies == nil {
				plan.Execution.ResourcePolicies = new([2]*agentresources.PolicySnapshot)
			}
			plan.Execution.ResourcePolicies[side] = snapshot.ResourcePolicy
		}
		agent.Tools = snapshot.Tools
		manifest := snapshot.Resources
		if manifest != nil && len(resourceRequirements(manifest).Packages) != 0 {
			return plan, errEvaluationRoute
		}
		plan.Execution.ResourceManifests[side] = manifest
		var version int64
		var providerID, model string
		err = op.row(`SELECT m.version,m.model_id,p.id
			FROM gateway_workbench_provider_grants g
			JOIN gateway_workbench_providers p ON p.id=g.provider_id
			JOIN gateway_workbench_provider_models m ON m.provider_id=g.provider_id
			WHERE g.workspace_id=$1 AND m.model_id=$2 AND g.enabled AND p.enabled AND m.enabled AND m.present
				AND 'gateway'=ANY(m.routes) AND p.credential IS NOT NULL
			ORDER BY p.id LIMIT 1`, project.WorkspaceID, agent.ModelID).Scan(&version, &model, &providerID)
		if missing(err) == errNotFound {
			return plan, errEvaluationRoute
		}
		if err != nil {
			return plan, err
		}
		price, err := op.modelPrice(providerID, agent.ModelID, version, routeGateway, primaryModelRoute)
		if err != nil {
			return plan, err
		}
		if price == nil {
			return plan, errEvaluationPrice
		}
		perRequest := price.cost(price.InputTokens, price.OutputTokens)
		for _, test := range suite.Cases {
			initial, _, err := evaluationChat(test, *agent, manifest, policyManifest, snapshot.DomainInstructions)
			if err != nil {
				return plan, err
			}
			_, inputBound, err := evaluationWire(initial, model, *price)
			if err != nil {
				return plan, err
			}
			addEvaluationCost(estimate, price.Currency, price.cost(inputBound, price.OutputTokens), 1)
			addEvaluationCost(ceiling, price.Currency, perRequest, agent.ModelRequests)
		}
		binding := evaluationBinding{
			evaluationVersion: ref, ModelID: agent.ModelID, ModelVersion: version, PriceVersion: price.Version,
			Currency: price.Currency, MaxRequests: agent.ModelRequests, Tools: append([]string{}, agent.Tools...),
		}
		if side == 0 {
			def.Baseline = binding
		} else {
			def.Candidate = binding
		}
		plan.Execution.Agents[side], plan.Execution.Prices[side] = *agent, *price
	}
	def.EstimatedCost, def.CostCeiling = evaluationCosts(estimate), evaluationCosts(ceiling)
	return plan, nil
}

func (op *operation) evaluationSide(target ReleaseTarget, project Project, workbench *WorkbenchTarget,
	ref evaluationVersion) (*CompanyAgent, CompanyAgentSnapshot, error) {
	if workbench != nil {
		return op.workbenchEvaluationSide(target, project, *workbench, ref)
	}
	agent, err := op.evaluationAgent(target.AgentID, ref)
	if err != nil {
		return nil, CompanyAgentSnapshot{}, err
	}
	if !agent.allowedBy(project.Policy) {
		return nil, CompanyAgentSnapshot{}, errPolicy
	}
	snapshot, err := op.snapshotCompanyAgent(project, WorkspaceAgentAssignment{
		ProjectID: project.ID, WorkspaceID: target.WorkspaceID, AgentID: target.AgentID, Agent: *agent,
	})
	return agent, snapshot, err
}

func (op *operation) workbenchEvaluationSide(target ReleaseTarget, project Project, workbench WorkbenchTarget,
	ref evaluationVersion) (*CompanyAgent, CompanyAgentSnapshot, error) {
	empty := CompanyAgentSnapshot{}
	var raw []byte
	if ref.Revision > 0 {
		if err := op.row(`SELECT settings FROM gateway_release_revisions WHERE project_id=$1 AND workspace_id=$2 AND agent_id=$3 AND revision=$4`,
			target.ProjectID, target.WorkspaceID, workbenchPublicationSubject, ref.Revision).Scan(&raw); err != nil {
			return nil, empty, missing(err)
		}
	} else {
		d, err := scanReleaseDraft(op.row("SELECT "+releaseDraftFields+releaseDraftData+" AND d.id=$4",
			target.ProjectID, target.WorkspaceID, workbenchPublicationSubject, ref.DraftID))
		if err != nil {
			return nil, empty, err
		}
		if d.DraftVersion != ref.DraftVersion || d.PublishedRevision != 0 {
			return nil, empty, errReleaseDraftVersion
		}
		raw = d.Settings
	}
	settings, err := decodeWorkbenchPublication(raw)
	if err != nil {
		return nil, empty, err
	}
	config, err := op.workbenchConfiguration(project, target.Scope, settings, ref.Revision, workbench, target.AgentID, time.Time{})
	if err != nil {
		return nil, empty, err
	}
	s := config.Snapshot
	if s.ModelRoute != routeGateway || s.ModelRequests < 1 || s.ModelRequests > evaluationMaxRounds {
		return nil, empty, errEvaluationRoute
	}
	return &CompanyAgent{ID: s.AgentID, Revision: s.AgentRevision, companyAgentConfig: companyAgentConfig{
		Enabled: true, Capability: s.Capability, ModelID: s.ModelID, ModelRoute: s.ModelRoute,
		ModelRequests: s.ModelRequests, Tools: s.Tools, Harness: s.Harness, Skills: s.Skills, Pricing: s.Pricing,
	}}, s, nil
}

func evaluationChat(test evaluationCase, agent CompanyAgent, manifest *agentresources.Manifest,
	policy *agentresources.PolicyManifest, domainInstructions string) (agentchat.Request, map[string]agentchat.ToolHandler, error) {
	input := agentchat.Input{Input: test.Input, Skills: agent.Skills, DomainInstructions: domainInstructions}
	var request agentchat.Request
	var err error
	if policy == nil {
		request, err = agentchat.NewResourceRequest(agent.Harness, input, manifest)
	} else {
		request, err = agentchat.NewPolicyResourceRequest(input, policy)
	}
	if err != nil {
		return request, nil, err
	}
	tools := make(map[string]agentchat.ToolHandler, len(agent.Tools))
	for _, id := range agent.Tools {
		index := slices.IndexFunc(test.Tools, func(tool evaluationTool) bool { return tool.ID == id })
		if index < 0 {
			return request, nil, errEvaluationTools
		}
		fixture := test.Tools[index]
		request.AddTool(fixture.ToolDefinition)
		tools[fixture.Name] = func(ctx context.Context, _ int64, _ int, _ json.RawMessage) (string, error) {
			return string(fixture.Response), ctx.Err()
		}
	}
	return request, tools, nil
}

func evaluationWire(request agentchat.Request, model string, price modelPrice) ([]byte, int64, error) {
	// Encode only the built-in text Chat Completions request. No client URL,
	// provider tools, or provider-side storage is part of the wire protocol.
	wire := struct {
		agentchat.Request
		Model               string `json:"model"`
		MaxTokens           int64  `json:"max_tokens,omitempty"`
		MaxCompletionTokens int64  `json:"max_completion_tokens,omitempty"`
	}{Request: request, Model: model}
	if price.OutputField == "max_tokens" {
		wire.MaxTokens = price.OutputTokens
	} else {
		wire.MaxCompletionTokens = price.OutputTokens
	}
	body, err := json.Marshal(wire)
	// UTF-8 wire bytes plus per-message framing give a conservative estimate
	// for the approved text profile. Settlement checks the reported count.
	bound := int64(len(body)) + 32*int64(len(request.Messages))
	if err == nil && bound > price.InputTokens {
		err = errEvaluationInput
	}
	return body, bound, err
}

func addEvaluationCost(totals map[string]*big.Int, currency string, micros, count int64) {
	if totals[currency] == nil {
		totals[currency] = new(big.Int)
	}
	totals[currency].Add(totals[currency], new(big.Int).Mul(big.NewInt(micros), big.NewInt(count)))
}

func evaluationCosts(totals map[string]*big.Int) []evaluationMoney {
	out := make([]evaluationMoney, 0, len(totals))
	for currency, micros := range totals {
		out = append(out, evaluationCost(currency, micros))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Currency < out[j].Currency })
	return out
}

func evaluationCost(currency string, micros *big.Int) evaluationMoney {
	// ISO 4217 currencies with a numeric minor unit other than two digits.
	divisor := int64(10_000)
	switch currency {
	case "BIF", "CLP", "DJF", "GNF", "ISK", "JPY", "KMF", "KRW", "PYG",
		"RWF", "UGX", "UYI", "VND", "VUV", "XAF", "XOF", "XPF":
		divisor = 1_000_000
	case "BHD", "IQD", "JOD", "KWD", "LYD", "OMR", "TND":
		divisor = 1_000
	case "CLF", "UYW":
		divisor = 100
	}
	minor := new(big.Int).Add(micros, big.NewInt(divisor-1))
	minor.Quo(minor, big.NewInt(divisor))
	return evaluationMoney{currency, minor.String(), micros.String()}
}

func (op *operation) acceptEvaluation(ticket evaluationTicket, hash []byte) (reply, error) {
	run, err := scanEvaluationRun(op.row("SELECT "+evaluationRunFields+" FROM gateway_evaluation_runs WHERE quote_hash=$1", hash))
	if err == nil {
		op.event.Action = ""
		return respond(http.StatusAccepted, run), nil
	}
	if err != errNotFound {
		return reply{}, err
	}
	if !ticket.ExpiresAt.After(op.now) {
		return reply{}, errEvaluationQuote
	}
	plan, err := op.planEvaluation(ticket.Target, ticket.Request, ticket.WorkbenchTarget)
	if err != nil {
		var fault *apiError
		if errors.As(err, &fault) {
			if fault.Code == errResourcePolicyResolutionRuntime.Code || fault.Code == errResourcePolicyResolutionEmergency.Code {
				return reply{}, err
			}
			return reply{}, errEvaluationQuote
		}
		return reply{}, err
	}
	if !bytes.Equal(plan.fingerprint(), ticket.Fingerprint) {
		return reply{}, errEvaluationQuote
	}
	var active bool
	if err := op.row(`SELECT EXISTS (SELECT 1 FROM gateway_evaluation_runs WHERE project_id=$1 AND workspace_id=$2
		AND status IN ('queued','running'))`, ticket.Target.ProjectID, ticket.Target.WorkspaceID).Scan(&active); err != nil {
		return reply{}, err
	}
	if active {
		return reply{}, errEvaluationBusy
	}
	id, err := randomID("eval_")
	if err != nil {
		return reply{}, err
	}
	raw, err := json.Marshal(plan.Definition)
	if err != nil {
		return reply{}, err
	}
	execution, err := op.gateway.sealEvaluation("run", id, plan.Execution)
	if err != nil {
		return reply{}, err
	}
	expires := op.now.Add(evaluationRetention)
	_, err = op.exec(`INSERT INTO gateway_evaluation_runs
		(id,project_id,workspace_id,agent_id,suite_revision,requested_by,quote_hash,definition,execution_ciphertext,status,
		 created_at,deadline,expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'queued',$10,$11,$12)`, id, ticket.Target.ProjectID,
		ticket.Target.WorkspaceID, ticket.Target.AgentID, ticket.Request.SuiteRevision, ticket.Actor,
		hash, raw, execution, op.now, op.now.Add(evaluationQueueTTL), expires)
	if err != nil {
		return reply{}, err
	}
	for index, test := range plan.Execution.Cases {
		if _, err := op.exec(`INSERT INTO gateway_evaluation_results (run_id,case_id,case_order,side)
			VALUES ($1,$2,$3,'baseline'),($1,$2,$3,'candidate')`, id, test.ID, index); err != nil {
			return reply{}, err
		}
	}
	op.event.RequestID, op.event.PolicyVersion = id, plan.Definition.PolicyVersion
	run = evaluationRun{evaluationDefinition: plan.Definition, ID: id, Kind: "evaluation", RequestedBy: ticket.Actor,
		Status: "queued", CreatedAt: op.now, ExpiresAt: expires}
	return respond(http.StatusAccepted, run), nil
}
