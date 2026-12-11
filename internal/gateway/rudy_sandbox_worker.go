package gateway

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/whippet/corgi/internal/agentchat"
	"github.com/whippet/corgi/internal/rudysandbox"
)

const sandboxModelTimeout = 20 * time.Second

var (
	errSandboxRound = &apiError{409, "sandbox_model_round_invalid", "The model round does not match the verified fixture transcript"}
	errSandboxFence = &apiError{409, "sandbox_policy_changed", "The sandbox prerequisites changed after preflight"}
	errSandboxNext  = errors.New("next sandbox model round is prepared")
	errSandboxPrior = errors.New("sandbox model round has no verified answer")
)

func claimRudySandbox(op *operation) (reply, error) {
	var body rudysandbox.Claim
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if !validID(body.ClaimID) {
		return reply{}, invalid("Invalid claim_id")
	}
	var id string
	err := op.row(`SELECT id FROM gateway_rudy_sandbox_runs WHERE worker_id=$1 AND (claim_id=$2 OR status='queued')
		ORDER BY (claim_id=$2) DESC NULLS LAST,created_at,id LIMIT 1`, op.actor.nodeID, body.ClaimID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		op.event.Action = ""
		return respond(http.StatusNoContent, nil), nil
	}
	if err != nil {
		return reply{}, err
	}
	run, err := op.rudySandboxByID(id)
	if err != nil {
		return reply{}, err
	}
	if run.Status != "queued" && run.Status != "running" || !run.Deadline.After(op.now) {
		op.event.Action = ""
		return respond(http.StatusNoContent, nil), nil
	}
	if run.claimID != "" && (run.claimID != body.ClaimID || run.credentialID != op.actor.credentialID) {
		return reply{}, errNotFound
	}
	op.rudySandboxAudit(run)
	_, reason, err := op.checkRudySandboxDispatch(run)
	if err != nil {
		return reply{}, err
	}
	if reason != "" {
		op.event.Outcome, op.event.ReasonCode = "not_verified", reason
		return respond(http.StatusNoContent, nil), op.closeRudySandbox(run, "not_verified", reason, false)
	}
	if run.Status == "queued" {
		if _, err := op.exec(`UPDATE gateway_rudy_sandbox_runs SET status='running',claimed_at=$2,claim_id=$3,claim_credential_id=$4
			WHERE id=$1`, run.ID, op.now, body.ClaimID, op.actor.credentialID); err != nil {
			return reply{}, err
		}
	} else {
		op.event.Action = ""
	}
	a, err := op.rudySandboxAssignment(run)
	return respond(http.StatusOK, a), err
}

func (op *operation) rudySandboxAssignment(run rudySandboxRun) (rudysandbox.Assignment, error) {
	var a rudysandbox.Assignment
	err := op.gateway.openEvaluation("sandbox-assignment", run.ID, run.packed, &a)
	a.Deadline = run.Deadline
	return a, err
}

func (op *operation) rudySandboxNodeRun(claimID string) (rudySandboxRun, error) {
	id := op.request.PathValue("run_id")
	if !validID(id) || !validID(claimID) {
		return rudySandboxRun{}, invalid("Invalid sandbox run or claim ID")
	}
	run, err := op.rudySandboxByID(id)
	if err != nil {
		return run, err
	}
	if run.WorkerID != op.actor.nodeID || run.claimID != claimID || run.credentialID != op.actor.credentialID {
		return run, errNotFound
	}
	op.rudySandboxAudit(run)
	return run, nil
}

func (op *operation) checkRudySandboxDispatch(run rudySandboxRun) (rudySandboxBinding, string, error) {
	if run.PlatformPolicy != nil {
		policy, err := op.rudySandboxPlatformPolicy(run)
		if err != nil || policy == nil {
			return rudySandboxBinding{}, "platform_policy_changed", err
		}
	}
	b, reason, err := op.rudySandboxBinding(run.Scope, run.targetModel())
	if err != nil || reason != "" {
		return b, reason, err
	}
	if reason := rudySandboxBindingChange(run, b, op.now); reason != "" {
		return b, reason, nil
	}
	_, p, reason, err := op.rudySandboxEnvironment(run)
	if err != nil || reason != "" {
		return b, reason, err
	}
	var active bool
	if err := op.row(`SELECT EXISTS (SELECT 1 FROM gateway_agent_resources WHERE id=$1 AND workspace_id=$2 AND project_id=$3 AND archive IS NULL)`,
		run.Draft.ID, run.WorkspaceID, run.ProjectID).Scan(&active); err != nil || !active {
		return b, "draft_unavailable", err
	}
	if p.Policy.ModelRequestBudget-p.ModelRequestsUsed < p.ModelRequestsReserved {
		return b, reasonModelBudget, nil
	}
	err = op.checkCostCapacity(run.WorkspaceID, run.ProjectID, run.Budget.Currency, b.budget, op.now, 0)
	if err == errCostBudget {
		return b, errCostBudget.Code, nil
	}
	return b, "", err
}

type rudySandboxRound struct {
	Index          int64
	Status, Digest string
	Encrypted      []byte
}

func (op *operation) rudySandboxRounds(runID, caseID string) ([]rudySandboxRound, error) {
	rows, err := op.rows(`SELECT round,status,request_sha256,response_ciphertext FROM gateway_rudy_sandbox_calls
		WHERE run_id=$1 AND case_id=$2 ORDER BY round`, runID, caseID)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(row scanner) (rudySandboxRound, error) {
		var round rudySandboxRound
		err := row.Scan(&round.Index, &round.Status, &round.Digest, &round.Encrypted)
		return round, err
	})
}

func sandboxRoundKey(runID, caseID string, round int64) string {
	return runID + "/" + caseID + "/" + strconv.FormatInt(round, 10)
}

func (g *Gateway) sandboxRoundAnswer(runID, caseID string, round rudySandboxRound) (json.RawMessage, error) {
	if round.Status == "started" {
		return nil, errModelPending
	}
	if round.Status != modelSucceeded {
		return nil, errModelProvider
	}
	var answer json.RawMessage
	err := g.openEvaluation("sandbox-round", sandboxRoundKey(runID, caseID, round.Index), round.Encrypted, &answer)
	return answer, err
}

type rudySandboxDispatch struct {
	run rudySandboxRun
	modelDispatch
	call  rudysandbox.ModelCall
	price modelPrice
}

func (g *Gateway) handleRudySandboxModel(r *http.Request) (reply, error) {
	var work *rudySandboxDispatch
	out, err := g.execute(r, gateNode, "sandbox.model.request", func(op *operation) (reply, error) {
		out, dispatch, err := op.prepareRudySandboxRound()
		work = dispatch
		return out, err
	})
	if err == nil && work != nil {
		return g.dispatchRudySandboxRound(r.Context(), *work)
	}
	return out, err
}

func (op *operation) prepareRudySandboxRound() (reply, *rudySandboxDispatch, error) {
	var call rudysandbox.ModelCall
	if err := decode(op.request, &call, false); err != nil {
		return reply{}, nil, err
	}
	if call.Round < 0 || call.Round >= rudysandbox.MaxRounds || !validID(call.CaseID) || !agentResourcePackageDigest.MatchString(call.SHA256) {
		return reply{}, nil, invalid("Invalid sandbox model round")
	}
	run, err := op.rudySandboxNodeRun(call.ClaimID)
	if err != nil {
		return reply{}, nil, err
	}
	if run.Status != "running" || !run.Deadline.After(op.now) {
		return reply{}, nil, errStale
	}
	binding, reason, err := op.checkRudySandboxDispatch(run)
	if err != nil {
		return reply{}, nil, err
	}
	if reason != "" {
		op.event.ReasonCode = reason
		return reply{}, nil, errSandboxFence
	}
	a, err := op.rudySandboxAssignment(run)
	if err != nil {
		return reply{}, nil, err
	}
	i := slices.IndexFunc(a.Cases, func(c rudysandbox.Case) bool { return c.ID == call.CaseID })
	if i < 0 || call.Round >= a.Rounds {
		return reply{}, nil, errSandboxRound
	}
	c := a.Cases[i]
	history, err := op.rudySandboxRounds(run.ID, c.ID)
	if err != nil {
		return reply{}, nil, err
	}
	if call.Round < int64(len(history)) {
		prior := history[call.Round]
		if prior.Digest != call.SHA256 {
			return reply{}, nil, errConflict
		}
		op.event.Action = ""
		answer, err := op.gateway.sandboxRoundAnswer(run.ID, c.ID, prior)
		return respond(http.StatusOK, answer), nil, err
	}
	if call.Round != int64(len(history)) {
		return reply{}, nil, errSandboxRound
	}
	ticket, err := op.replaySandboxTicket(run.ID, c)
	if err != nil {
		return reply{}, nil, err
	}
	replay := op.gateway.replaySandboxModel(run.ID, c.ID, history)
	var wire []byte
	_, _, err = a.Run(op.ctx, c, ticket, func(ctx context.Context, index int64, request agentchat.Request, decode agentchat.Decode) (agentchat.Choice, error) {
		if index < call.Round {
			return replay(ctx, index, request, decode)
		}
		digest, err := rudysandbox.RequestDigest(request)
		if err != nil || digest != call.SHA256 {
			return agentchat.Choice{}, errSandboxRound
		}
		wire, _, err = evaluationWire(request, binding.ModelID, *binding.price)
		if err != nil {
			return agentchat.Choice{}, err
		}
		return agentchat.Choice{}, errSandboxNext
	})
	if err == errEvaluationInput {
		return reply{}, nil, err
	}
	if err != errSandboxNext {
		return reply{}, nil, errSandboxRound
	}
	dispatch := modelDispatch{
		endpoint: binding.endpoint, body: wire, providerID: binding.ProviderID, providerKind: binding.providerKind,
		providerOutbound: binding.providerOutbound, managerRevision: binding.managerRevision, attemptID: run.ID,
		key: modelRouteAttempt{RequestID: sandboxRoundKey(run.ID, c.ID, call.Round)},
	}
	if !binding.providerOutbound {
		dispatch.credential, err = op.gateway.openCredential(binding.credentialScope, binding.credentialID, binding.encrypted)
		if err != nil {
			return reply{}, nil, err
		}
	}
	if _, err := op.exec(`INSERT INTO gateway_rudy_sandbox_calls (run_id,case_id,round,status,request_sha256)
		VALUES ($1,$2,$3,'started',$4)`, run.ID, c.ID, call.Round, call.SHA256); err != nil {
		return reply{}, nil, err
	}
	if _, err := op.exec(`UPDATE gateway_rudy_sandbox_runs SET loaded=true WHERE id=$1 AND NOT loaded`, run.ID); err != nil {
		return reply{}, nil, err
	}
	return reply{}, &rudySandboxDispatch{run: run, modelDispatch: dispatch, call: call, price: *binding.price}, nil
}

func (g *Gateway) replaySandboxModel(runID, caseID string, history []rudySandboxRound) agentchat.Complete {
	return func(_ context.Context, round int64, _ agentchat.Request, decode agentchat.Decode) (agentchat.Choice, error) {
		if round >= int64(len(history)) || history[round].Status != modelSucceeded {
			return agentchat.Choice{}, errSandboxPrior
		}
		answer, err := g.sandboxRoundAnswer(runID, caseID, history[round])
		if err != nil {
			return agentchat.Choice{}, err
		}
		return decode(answer)
	}
}

func (g *Gateway) dispatchRudySandboxRound(ctx context.Context, work rudySandboxDispatch) (reply, error) {
	deadline := time.Now().Add(sandboxModelTimeout)
	if work.run.Deadline.Before(deadline) {
		deadline = work.run.Deadline
	}
	modelCtx, cancel := context.WithDeadline(ctx, deadline)
	answer, observation := g.invokeModel(modelCtx, &work.modelDispatch)
	cancel()
	// Allow the receipt to settle when a browser, proxy or Worker has disconnected.
	settleCtx, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer done()
	var packed []byte
	var err error
	if observation.Status == modelSucceeded {
		var normalized struct {
			Choices []agentchat.Choice `json:"choices"`
		}
		var wire struct {
			Model   string             `json:"model"`
			Choices []agentchat.Choice `json:"choices"`
		}
		if len(answer) > 32<<10 || json.Unmarshal(answer, &wire) != nil || len(wire.Choices) != 1 ||
			(work.run.EvidencePlanVersion != 0 || wire.Model != "") && wire.Model != work.run.Model.ModelID {
			observation.Status = modelFailed
		} else {
			normalized.Choices = wire.Choices
			answer, err = json.Marshal(normalized)
			if err != nil {
				return reply{}, err
			}
			packed, err = g.sealEvaluation("sandbox-round", sandboxRoundKey(work.run.ID, work.call.CaseID, work.call.Round), answer)
			if err != nil {
				return reply{}, err
			}
		}
	}
	var settled bool
	err = g.evaluationTx(settleCtx, func(op *operation) error {
		var cost *int64
		reason := "usage_unreported"
		switch {
		case observation.Status == modelNotSent:
			zero := int64(0)
			cost, reason = &zero, modelNotSent
		case observation.Usage.Invalid:
			observation.Status, reason = modelFailed, "usage_invalid"
			observation.Usage.InputTokens, observation.Usage.OutputTokens = nil, nil
		case outsideLimits(observation.Usage, work.price.Limits):
			observation.Status, reason = modelFailed, "usage_out_of_bounds"
			observation.Usage.InputTokens, observation.Usage.OutputTokens = nil, nil
		case observation.Status == modelUnknown:
			reason = "outcome_unknown"
		case observation.Usage.Complete():
			estimated := work.price.cost(*observation.Usage.InputTokens, *observation.Usage.OutputTokens)
			cost, reason = &estimated, "estimated"
		}
		if observation.Status != modelSucceeded {
			packed = nil
		}
		result, err := op.exec(`UPDATE gateway_rudy_sandbox_calls c SET status=$4,reason_code=$5,response_ciphertext=$6,
			input_tokens=$7,output_tokens=$8,cost_micros=$9 FROM gateway_rudy_sandbox_runs r
			WHERE c.run_id=$1 AND c.case_id=$2 AND c.round=$3 AND c.status='started' AND r.id=c.run_id AND r.status='running'`,
			work.run.ID, work.call.CaseID, work.call.Round, observation.Status, reason, packed,
			observation.Usage.InputTokens, observation.Usage.OutputTokens, cost)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil || count == 0 {
			return err
		}
		settled = true
		_, err = op.exec(`UPDATE gateway_rudy_sandbox_runs SET known_micros=known_micros+COALESCE($2::bigint,0) WHERE id=$1`, work.run.ID, cost)
		return err
	})
	if err != nil {
		return reply{}, err
	}
	if !settled {
		return reply{}, errStale
	}
	if observation.Status != modelSucceeded {
		return reply{}, errModelProvider
	}
	return respond(http.StatusOK, answer), nil
}

func finishRudySandbox(op *operation) (reply, error) {
	var body rudysandbox.Finish
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	run, err := op.rudySandboxNodeRun(body.ClaimID)
	if err != nil {
		return reply{}, err
	}
	if body.DraftSHA256 != "" && body.DraftSHA256 != run.Draft.SHA256 {
		return reply{}, errSandboxRound
	}
	ack := respond(http.StatusOK, map[string]string{"run_id": run.ID})
	if run.Status != "running" {
		if run.Cleanup.Worker == "released" {
			op.event.Action = ""
			return ack, nil
		}
		if run.FinishedAt == nil {
			return reply{}, errStale
		}
		op.event.Outcome = "worker_released"
		_, err := op.exec(`UPDATE gateway_rudy_sandbox_runs SET worker_released_at=$2 WHERE id=$1`, run.ID, op.now)
		return ack, err
	}
	if !run.Deadline.After(op.now) {
		op.event.Outcome, op.event.ReasonCode = "expired", "worker_deadline"
		return ack, op.closeRudySandbox(run, "expired", "worker_deadline", true)
	}
	if run.MountedDraft == nil || body.DraftSHA256 == "" {
		op.event.Outcome, op.event.ReasonCode = "not_verified", "draft_load_unverified"
		return ack, op.closeRudySandbox(run, "not_verified", "draft_load_unverified", true)
	}
	a, err := op.rudySandboxAssignment(run)
	if err != nil {
		return reply{}, err
	}
	for i, c := range a.Cases {
		history, err := op.rudySandboxRounds(run.ID, c.ID)
		if err != nil {
			return reply{}, err
		}
		ticket, err := op.replaySandboxTicket(run.ID, c)
		if err != nil {
			return reply{}, err
		}
		output, used, check := a.Run(op.ctx, c, ticket, op.gateway.replaySandboxModel(run.ID, c.ID, history))
		run.Cases[i] = c.Check(output, used, check)
	}
	op.event.Outcome = "completed"
	return ack, op.closeRudySandbox(run, "completed", "", true)
}

func (op *operation) readRudySandboxUsage(run *rudySandboxRun) error {
	return op.row(`SELECT count(*),count(*) FILTER (WHERE cost_micros IS NULL),
		CASE WHEN count(*) FILTER (WHERE status<>'not_sent' AND input_tokens IS NULL)=0 THEN COALESCE(sum(input_tokens),0) END,
		CASE WHEN count(*) FILTER (WHERE status<>'not_sent' AND output_tokens IS NULL)=0 THEN COALESCE(sum(output_tokens),0) END
		FROM gateway_rudy_sandbox_calls WHERE run_id=$1`, run.ID).
		Scan(&run.Usage.Requests, &run.Usage.UnknownCalls, &run.Usage.InputTokens, &run.Usage.OutputTokens)
}
