package gateway

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentchat"
	"github.com/whippet/corgi/internal/agentresources"
)

var errEvaluationInterrupted = errors.New("evaluation can no longer dispatch")

func (g *Gateway) evaluationTx(ctx context.Context, action func(*operation) error) error {
	tx, now, err := g.transaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, gateway: g, now: now}
	if err := action(&op); err != nil {
		return err
	}
	return tx.Commit()
}

func (g *Gateway) runEvaluations(ctx context.Context) {
	defer g.background.Done()
	poll := time.Second
	if len(g.evaluationScopes) == 0 {
		poll = time.Minute
	}
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	var nextMaintenance time.Time
	for {
		if time.Now().After(nextMaintenance) {
			if err := g.maintainEvaluations(ctx); err != nil && ctx.Err() == nil {
				log.Printf("gateway: evaluation maintenance failed (%T)", err)
			}
			nextMaintenance = time.Now().Add(time.Minute)
		}
		if len(g.evaluationScopes) > 0 {
			run, err := g.claimEvaluation(ctx)
			if err == nil && run.ID != "" {
				err = g.executeEvaluation(ctx, run)
			}
			if err != nil && ctx.Err() == nil {
				log.Printf("gateway: evaluation execution failed (%T)", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type queuedEvaluation struct {
	evaluationRun
	Deadline   time.Time
	Ciphertext []byte
}

func (g *Gateway) claimEvaluation(ctx context.Context) (queuedEvaluation, error) {
	var work queuedEvaluation
	var projects, workspaces []string
	for _, scope := range g.evaluationScopes {
		projects, workspaces = append(projects, scope.ProjectID), append(workspaces, scope.WorkspaceID)
	}
	err := g.evaluationTx(ctx, func(op *operation) error {
		var raw []byte
		fields := append(work.scanFields(&raw), &work.Ciphertext)
		err := op.row(`SELECT `+evaluationRunFields+`,execution_ciphertext FROM gateway_evaluation_runs r
			WHERE status='queued' AND deadline>$1 AND EXISTS (
				SELECT 1 FROM unnest($2::text[],$3::text[]) AS s(project_id,workspace_id)
				WHERE s.project_id=r.project_id AND s.workspace_id=r.workspace_id)
			ORDER BY created_at,id LIMIT 1 FOR UPDATE SKIP LOCKED`, op.now, pq.Array(projects), pq.Array(workspaces)).Scan(fields...)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := work.decode(raw); err != nil {
			return err
		}
		var execution evaluationExecution
		if err := g.openEvaluation("run", work.ID, work.Ciphertext, &execution); err != nil {
			return err
		}
		if err := op.checkEvaluationFences(work.evaluationRun, &execution); err != nil {
			var fault *apiError
			if !errors.As(err, &fault) || fault.status >= 500 {
				return err
			}
			err := op.closeEvaluation(work.evaluationRun, "interrupted")
			work = queuedEvaluation{}
			return err
		}
		work.Deadline = op.now.Add(evaluationRunTTL)
		_, err = op.exec("UPDATE gateway_evaluation_runs SET status='running',deadline=$2 WHERE id=$1", work.ID, work.Deadline)
		return err
	})
	return work, err
}

func (g *Gateway) maintainEvaluations(ctx context.Context) error {
	return g.evaluationTx(ctx, func(op *operation) error {
		rows, err := op.rows("SELECT "+evaluationRunFields+` FROM gateway_evaluation_runs
			WHERE status IN ('queued','running') AND deadline<=$1
			ORDER BY deadline LIMIT 50 FOR UPDATE SKIP LOCKED`, op.now)
		if err != nil {
			return err
		}
		runs, err := collect(rows, scanEvaluationRun)
		if err != nil {
			return err
		}
		for _, run := range runs {
			if err := op.closeEvaluation(run, "interrupted"); err != nil {
				return err
			}
		}
		_, err = op.exec(`WITH expired AS (
			UPDATE gateway_evaluation_runs SET execution_ciphertext=NULL WHERE id IN (
				SELECT id FROM gateway_evaluation_runs WHERE expires_at<=$1 AND execution_ciphertext IS NOT NULL
				ORDER BY expires_at LIMIT 100 FOR UPDATE SKIP LOCKED) RETURNING id
		) UPDATE gateway_evaluation_results SET summary_ciphertext=NULL WHERE run_id IN (SELECT id FROM expired)`, op.now)
		if err != nil {
			return err
		}
		_, err = op.exec(`UPDATE gateway_evaluation_suites SET cases_ciphertext=NULL WHERE (suite_id,revision) IN (
			SELECT suite_id,revision FROM gateway_evaluation_suites WHERE expires_at<=$1 AND cases_ciphertext IS NOT NULL
			ORDER BY expires_at LIMIT 100 FOR UPDATE SKIP LOCKED)`, op.now)
		return err
	})
}

func (g *Gateway) executeEvaluation(ctx context.Context, work queuedEvaluation) error {
	calls, cancel := context.WithDeadline(ctx, work.Deadline)
	defer cancel()
	err := g.evaluateCases(calls, work)
	status := "completed"
	if err != nil {
		status = "interrupted"
	}
	finish, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer done()
	finishErr := g.evaluationTx(finish, func(op *operation) error {
		return op.closeEvaluation(work.evaluationRun, status)
	})
	return errors.Join(err, finishErr)
}

func (op *operation) closeEvaluation(run evaluationRun, status string) error {
	result, err := op.exec(`UPDATE gateway_evaluation_runs SET status=$2,finished_at=$3
		WHERE id=$1 AND status IN ('queued','running')`, run.ID, status, op.now)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil || count == 0 {
		return err
	}
	if status == "interrupted" {
		pending, err := op.exec(`UPDATE gateway_evaluation_model_calls SET status='unknown',reason_code='interrupted',settled_at=$2
			WHERE run_id=$1 AND status='started'`, run.ID, op.now)
		if err != nil {
			return err
		}
		if count, err := pending.RowsAffected(); err != nil {
			return err
		} else if count > 0 {
			event := evaluationEvent(run, op.now, "evaluation.cost.settle", "unknown")
			event.ReasonCode, event.ModelRoute = "interrupted", routeGateway
			if err := op.audit(event); err != nil {
				return err
			}
		}
		if _, err := op.exec(`UPDATE gateway_evaluation_results SET outcome='skipped',reason_code='interrupted'
			WHERE run_id=$1 AND outcome IS NULL`, run.ID); err != nil {
			return err
		}
	}
	return op.audit(evaluationEvent(run, op.now, "evaluation.run.finish", status))
}

func evaluationEvent(run evaluationRun, at time.Time, action, outcome string) AuditEvent {
	return AuditEvent{
		At: at, Action: action, Outcome: outcome, RequestID: run.ID, PolicyVersion: run.PolicyVersion,
		ProjectID: run.Target.ProjectID, WorkspaceID: run.Target.WorkspaceID, AgentID: run.Target.AgentID,
		Actor: &Actor{Kind: "system", ID: "evaluation_worker"}, TargetActorID: run.RequestedBy,
	}
}

type evaluationJob struct {
	run       evaluationRun
	caseID    string
	side      string
	binding   evaluationBinding
	provider  string
	price     modelPrice
	execution *evaluationExecution
}

func (g *Gateway) evaluateCases(ctx context.Context, work queuedEvaluation) error {
	var execution evaluationExecution
	if err := g.openEvaluation("run", work.ID, work.Ciphertext, &execution); err != nil {
		return err
	}
	manifests, err := execution.loadedResourcePolicies()
	if err != nil {
		return err
	}
	for _, test := range execution.Cases {
		for i, side := range []string{"baseline", "candidate"} {
			if err := ctx.Err(); err != nil {
				return err
			}
			binding := []evaluationBinding{work.Baseline, work.Candidate}[i]
			job := evaluationJob{run: work.evaluationRun, caseID: test.ID, side: side, binding: binding,
				provider: execution.Providers[i], price: execution.Prices[i], execution: &execution}
			domain := ""
			if execution.DomainInstructions != nil {
				domain = execution.DomainInstructions[i]
			}
			if err := g.evaluateCase(ctx, job, test, execution.Agents[i], execution.ResourceManifests[i], manifests[i], domain); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *Gateway) evaluateCase(ctx context.Context, job evaluationJob, test evaluationCase, agent CompanyAgent,
	manifest *agentresources.Manifest, policy *agentresources.PolicyManifest, domain string) error {
	request, tools, err := evaluationChat(test, agent, manifest, policy, domain)
	if err != nil {
		return err
	}
	reason := "expectation_matched"
	output, err := agentchat.Run(ctx, request, agent.ModelRequests, tools,
		func(ctx context.Context, round int64, request agentchat.Request, decode agentchat.Decode) (agentchat.Choice, error) {
			return g.evaluationCompletion(ctx, job, round, request, decode)
		})
	outcome := "passed"
	if err != nil {
		var code evaluationCaseError
		switch {
		case ctx.Err() != nil, errors.Is(err, errEvaluationInterrupted):
			return err
		case errors.As(err, &code):
			outcome, reason = "error", string(code)
		case errors.Is(err, agentchat.ErrAllowance):
			outcome, reason = "error", "request_allowance_exhausted"
		default:
			return err
		}
	} else if test.Match == "equals" && output != test.Expected || test.Match == "contains" && !strings.Contains(output, test.Expected) {
		outcome, reason = "failed", "expectation_mismatch"
	}
	var summary []byte
	if output != "" {
		runes := []rune(output)
		if len(runes) > 1200 {
			output = string(runes[:1200]) + "…"
		}
		summary, err = g.sealEvaluation("result", job.run.ID+"/"+job.caseID+"/"+job.side, output)
		if err != nil {
			return err
		}
	}
	return g.evaluationTx(ctx, func(op *operation) error {
		if err := op.lockEvaluation(job.run.ID); err != nil {
			return err
		}
		if err := op.checkEvaluationFences(job.run, job.execution); err != nil {
			return err
		}
		_, err := op.exec(`UPDATE gateway_evaluation_results SET outcome=$4,reason_code=$5,summary_ciphertext=$6
			WHERE run_id=$1 AND case_id=$2 AND side=$3`, job.run.ID, job.caseID, job.side, outcome, reason, summary)
		return err
	})
}

type evaluationCaseError string

func (e evaluationCaseError) Error() string { return string(e) }

func (op *operation) lockEvaluation(id string) error {
	var active bool
	if err := op.row(`SELECT status='running' AND deadline>$2 FROM gateway_evaluation_runs WHERE id=$1 FOR UPDATE`,
		id, op.now).Scan(&active); err != nil {
		return err
	}
	if !active {
		return errEvaluationInterrupted
	}
	return nil
}

func (g *Gateway) evaluationCompletion(ctx context.Context, job evaluationJob, round int64, request agentchat.Request,
	decode agentchat.Decode) (agentchat.Choice, error) {
	var dispatch modelDispatch
	err := g.evaluationTx(ctx, func(op *operation) error {
		if err := op.lockEvaluation(job.run.ID); err != nil {
			return err
		}
		if err := op.checkEvaluationFences(job.run, job.execution); err != nil {
			return err
		}
		var encrypted []byte
		t := job.run.Target
		err := op.row(`SELECT p.endpoint||'/chat/completions',p.credential
			FROM gateway_provider_eligible_models e
			JOIN gateway_providers p ON p.id=e.provider_id
			JOIN gateway_provider_models m ON m.provider_id=e.provider_id AND m.model_id=e.model_id
			JOIN gateway_projects pr ON pr.workspace_id=e.workspace_id
			JOIN gateway_workspaces w ON w.id=e.workspace_id
			WHERE e.workspace_id=$1 AND pr.id=$2 AND w.status='active' AND pr.policy_version=$3
				AND e.model_id=$4 AND m.version=$5 AND e.provider_id=$6 AND p.kind='openai_compatible'
				AND 'gateway'=ANY(m.routes) AND (e.available_until IS NULL OR e.available_until>$7)`,
			t.WorkspaceID, t.ProjectID, job.run.PolicyVersion, job.binding.ModelID, job.binding.ModelVersion, job.provider, op.now).
			Scan(&dispatch.endpoint, &encrypted)
		if errors.Is(err, sql.ErrNoRows) {
			return evaluationCaseError("model_or_policy_changed")
		}
		if err != nil {
			return err
		}
		credential, err := g.openCredential(providerCredentialScope, job.provider, encrypted)
		if err != nil {
			return err
		}
		wire, _, err := evaluationWire(request, job.binding.ModelID, job.price)
		if err == errEvaluationInput {
			return evaluationCaseError("input_limit")
		}
		if err != nil {
			return err
		}
		dispatch.credential, dispatch.body = credential, wire
		_, err = op.exec(`INSERT INTO gateway_evaluation_model_calls
			(run_id,case_id,side,round,currency,max_cost_micros,started_at,status,reason_code)
			VALUES ($1,$2,$3,$4,$5,$6,$7,'started','provider_in_flight')`,
			job.run.ID, job.caseID, job.side, round, job.price.Currency, job.price.cost(job.price.InputTokens, job.price.OutputTokens), op.now)
		return err
	})
	if err != nil {
		return agentchat.Choice{}, err
	}
	var response json.RawMessage
	observation := modelObservation{Status: modelNotSent}
	if ctx.Err() == nil {
		response, observation = g.invokeModel(ctx, &dispatch)
	}
	settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := g.settleEvaluationCall(settle, job, round, observation); err != nil {
		return agentchat.Choice{}, err
	}
	if observation.Status != modelSucceeded {
		return agentchat.Choice{}, evaluationCaseError("provider_" + observation.Status)
	}
	choice, err := decode(response)
	if err != nil {
		return agentchat.Choice{}, evaluationCaseError("invalid_completion")
	}
	if outsideLimits(observation.Usage, job.price.Limits) {
		return agentchat.Choice{}, evaluationCaseError("reported_token_limit_exceeded")
	}
	return choice, nil
}

func (g *Gateway) settleEvaluationCall(ctx context.Context, job evaluationJob, round int64, observation modelObservation) error {
	usage := observation.Usage
	status, reason := "unknown", "usage_unavailable"
	var cost *int64
	switch {
	case observation.Status == modelNotSent:
		status, reason = "not_sent", "provider_not_sent"
	case usage.Invalid, !usage.Valid():
		reason = "invalid_usage"
	case outsideLimits(usage, job.price.Limits):
		reason = "reported_token_limit_exceeded"
	case usage.Complete():
		value := job.price.cost(*usage.InputTokens, *usage.OutputTokens)
		cost, status, reason = &value, "estimated", "provider_usage"
	}
	return g.evaluationTx(ctx, func(op *operation) error {
		result, err := op.exec(`UPDATE gateway_evaluation_model_calls
			SET status=$5,reason_code=$6,settled_at=$7,input_tokens=$8,output_tokens=$9,cost_micros=$10
			WHERE run_id=$1 AND case_id=$2 AND side=$3 AND round=$4 AND status='started'`, job.run.ID, job.caseID,
			job.side, round, status, reason, op.now, usage.InputTokens, usage.OutputTokens, cost)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil || count == 0 {
			return err
		}
		event := evaluationEvent(job.run, op.now, "evaluation.cost.settle", status)
		event.ReasonCode, event.ModelRoute = reason, routeGateway
		return op.audit(event)
	})
}
