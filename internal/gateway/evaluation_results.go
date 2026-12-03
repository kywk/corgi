package gateway

import (
	"encoding/json"
	"math/big"
	"net/http"
	"time"
)

type evaluationRun struct {
	evaluationDefinition
	ID          string     `json:"run_id"`
	Kind        string     `json:"execution_kind"`
	RequestedBy string     `json:"requested_by"`
	Status      string     `json:"status"`
	CreatedAt   time.Time  `json:"created_at"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
	ExpiresAt   time.Time  `json:"expires_at"`
}

const evaluationRunFields = "id,execution_kind,definition,requested_by,status,created_at,finished_at,expires_at"

func (r *evaluationRun) scanFields(raw *[]byte) []any {
	return []any{&r.ID, &r.Kind, raw, &r.RequestedBy, &r.Status, &r.CreatedAt, &r.FinishedAt, &r.ExpiresAt}
}

func (r *evaluationRun) decode(raw []byte) error {
	asUTC(&r.CreatedAt)
	asUTC(r.FinishedAt)
	asUTC(&r.ExpiresAt)
	return json.Unmarshal(raw, &r.evaluationDefinition)
}

func scanEvaluationRun(row scanner) (evaluationRun, error) {
	var r evaluationRun
	var raw []byte
	if err := row.Scan(r.scanFields(&raw)...); err != nil {
		return r, missing(err)
	}
	return r, r.decode(raw)
}

func listEvaluations(op *operation) (reply, error) {
	target, err := op.evaluationTarget(false)
	if err != nil {
		return reply{}, err
	}
	limit, err := releasePageLimit(op)
	if err != nil {
		return reply{}, err
	}
	cursor := op.request.URL.Query().Get("before_run_id")
	if cursor != "" && !validID(cursor) {
		return reply{}, invalid("Invalid evaluation run cursor")
	}
	rows, err := op.rows(`SELECT `+evaluationRunFields+` FROM gateway_evaluation_runs
		WHERE project_id=$1 AND workspace_id=$2 AND agent_id=$3 AND (definition ? 'workbench_target')=$6 AND
		($4='' OR (created_at,id)<(SELECT created_at,id FROM gateway_evaluation_runs
			 WHERE project_id=$1 AND workspace_id=$2 AND agent_id=$3 AND id=$4 AND (definition ? 'workbench_target')=$6))
		ORDER BY created_at DESC,id DESC LIMIT $5`, target.ProjectID, target.WorkspaceID, target.AgentID, cursor, limit+1, op.workbenchPathScope().ProjectID != "")
	if err != nil {
		return reply{}, err
	}
	runs, err := collect(rows, scanEvaluationRun)
	if err != nil {
		return reply{}, err
	}
	out := struct {
		Runs   []evaluationRun `json:"runs"`
		Before string          `json:"next_before_run_id,omitempty"`
	}{Runs: runs}
	if len(runs) > limit {
		out.Runs, out.Before = runs[:limit], runs[limit-1].ID
	}
	return respond(http.StatusOK, out), nil
}

type evaluationAccounting struct {
	Calls          int              `json:"calls"`
	UnknownCalls   int              `json:"unknown_calls"`
	InputTokens    *string          `json:"input_tokens"`
	OutputTokens   *string          `json:"output_tokens"`
	EstimatedCost  *evaluationMoney `json:"estimated_cost"`
	KnownCost      *evaluationMoney `json:"known_cost,omitempty"`
	PendingCeiling *evaluationMoney `json:"pending_cost_ceiling,omitempty"`
}

type evaluationCharge struct {
	Currency string `json:"currency"`
	evaluationAccounting
}

type evaluationSideResult struct {
	Outcome    string               `json:"outcome"`
	Reason     string               `json:"reason_code"`
	Summary    string               `json:"summary,omitempty"`
	Accounting evaluationAccounting `json:"accounting"`
}

type evaluationComparison struct {
	CaseID    string               `json:"case_id"`
	Title     string               `json:"title,omitempty"`
	Match     string               `json:"match,omitempty"`
	Expected  string               `json:"expected,omitempty"`
	Baseline  evaluationSideResult `json:"baseline"`
	Candidate evaluationSideResult `json:"candidate"`
}

type evaluationImpact struct {
	Comparable int       `json:"comparable_cases"`
	Missing    int       `json:"missing_cases"`
	Improved   int       `json:"improved_cases"`
	Regressed  int       `json:"regressed_cases"`
	Unchanged  int       `json:"unchanged_cases"`
	ComputedAt time.Time `json:"computed_at"`
}

type evaluationDetail struct {
	evaluationRun
	ContentExpired bool                   `json:"content_expired"`
	Cases          []evaluationComparison `json:"cases,omitempty"`
	Costs          []evaluationCharge     `json:"costs,omitempty"`
	Impact         *evaluationImpact      `json:"estimated_impact,omitempty"`
}

func getEvaluation(op *operation) (reply, error) {
	target, err := op.evaluationTarget(false)
	if err != nil {
		return reply{}, err
	}
	id := op.request.PathValue("run_id")
	if !validID(id) {
		return reply{}, invalid("Invalid evaluation run ID")
	}
	var detail evaluationDetail
	var raw, encrypted []byte
	fields := append(detail.scanFields(&raw), &encrypted)
	err = op.row("SELECT "+evaluationRunFields+`,CASE WHEN expires_at>$5 THEN execution_ciphertext END
		FROM gateway_evaluation_runs WHERE project_id=$1 AND workspace_id=$2 AND agent_id=$3 AND id=$4 AND (definition ? 'workbench_target')=$6`,
		target.ProjectID, target.WorkspaceID, target.AgentID, id, op.now, op.workbenchPathScope().ProjectID != "").Scan(fields...)
	if err != nil {
		return reply{}, missing(err)
	}
	if err := detail.decode(raw); err != nil {
		return reply{}, err
	}
	if detail.FinishedAt == nil {
		op.event.Action = ""
		return respond(http.StatusOK, detail), nil
	}
	detail.ContentExpired = !detail.ExpiresAt.After(op.now) || len(encrypted) == 0
	op.event.RequestID, op.event.PolicyVersion = id, detail.PolicyVersion
	if err := op.readEvaluationResults(&detail, encrypted); err != nil {
		return reply{}, err
	}
	return respond(http.StatusOK, detail), nil
}

const evaluationAccountingFields = `count(*),count(*) FILTER (WHERE status IN ('unknown','started')),
	CASE WHEN count(*) FILTER (WHERE status<>'not_sent' AND input_tokens IS NULL)=0 THEN COALESCE(sum(input_tokens),0)::text END,
	CASE WHEN count(*) FILTER (WHERE status<>'not_sent' AND output_tokens IS NULL)=0 THEN COALESCE(sum(output_tokens),0)::text END,
	COALESCE(sum(cost_micros),0)::text,
	sum(max_cost_micros) FILTER (WHERE status IN ('unknown','started'))::text`

func (a *evaluationAccounting) fields(cost *string, pending **string) []any {
	return []any{&a.Calls, &a.UnknownCalls, &a.InputTokens, &a.OutputTokens, cost, pending}
}

func (a *evaluationAccounting) setCost(currency, known string, pending *string) {
	micros, _ := new(big.Int).SetString(known, 10)
	cost := evaluationCost(currency, micros)
	if pending == nil {
		a.EstimatedCost = &cost
	} else {
		micros, _ = new(big.Int).SetString(*pending, 10)
		ceiling := evaluationCost(currency, micros)
		a.KnownCost, a.PendingCeiling = &cost, &ceiling
	}
}

func (op *operation) readEvaluationResults(out *evaluationDetail, encrypted []byte) error {
	cases := map[string]evaluationCase{}
	if !out.ContentExpired {
		var execution evaluationExecution
		if err := op.gateway.openEvaluation("run", out.ID, encrypted, &execution); err != nil {
			return err
		}
		if err := op.checkEvaluationFences(out.evaluationRun, &execution); err != nil {
			return err
		}
		for _, test := range execution.Cases {
			cases[test.ID] = test
		}
	}
	rows, err := op.rows(`SELECT r.case_id,r.side,r.outcome,r.reason_code,
		CASE WHEN $2 THEN NULL ELSE r.summary_ciphertext END, a.*
		FROM gateway_evaluation_results r CROSS JOIN LATERAL (
			SELECT `+evaluationAccountingFields+` FROM gateway_evaluation_model_calls l
			WHERE l.run_id=r.run_id AND l.case_id=r.case_id AND l.side=r.side
		) a WHERE r.run_id=$1 ORDER BY r.case_order,r.side`, out.ID, out.ContentExpired)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, side string
		var summary []byte
		var cost string
		var pending *string
		var result evaluationSideResult
		fields := append([]any{&id, &side, &result.Outcome, &result.Reason, &summary}, result.Accounting.fields(&cost, &pending)...)
		if err := rows.Scan(fields...); err != nil {
			return err
		}
		if summary != nil {
			if err := op.gateway.openEvaluation("result", out.ID+"/"+id+"/"+side, summary, &result.Summary); err != nil {
				return err
			}
		}
		if len(out.Cases) == 0 || out.Cases[len(out.Cases)-1].CaseID != id {
			test := cases[id]
			out.Cases = append(out.Cases, evaluationComparison{CaseID: id, Title: test.Title, Match: test.Match, Expected: test.Expected})
		}
		current := &out.Cases[len(out.Cases)-1]
		if side == "baseline" {
			result.Accounting.setCost(out.Baseline.Currency, cost, pending)
			current.Baseline = result
		} else {
			result.Accounting.setCost(out.Candidate.Currency, cost, pending)
			current.Candidate = result
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	out.Impact = compareEvaluations(out.Cases, *out.FinishedAt)
	rows, err = op.rows(`SELECT c.currency, a.* FROM (SELECT DISTINCT unnest(ARRAY[$2::text,$3::text]) AS currency) c
		CROSS JOIN LATERAL (SELECT `+evaluationAccountingFields+` FROM gateway_evaluation_model_calls l
			WHERE l.run_id=$1 AND l.currency=c.currency) a ORDER BY c.currency`, out.ID, out.Baseline.Currency, out.Candidate.Currency)
	if err != nil {
		return err
	}
	out.Costs, err = collect(rows, func(row scanner) (evaluationCharge, error) {
		var charge evaluationCharge
		var cost string
		var pending *string
		if err := row.Scan(append([]any{&charge.Currency}, charge.fields(&cost, &pending)...)...); err != nil {
			return charge, err
		}
		charge.setCost(charge.Currency, cost, pending)
		return charge, nil
	})
	return err
}

func compareEvaluations(cases []evaluationComparison, at time.Time) *evaluationImpact {
	out := &evaluationImpact{ComputedAt: at}
	for _, test := range cases {
		before, after := test.Baseline.Outcome, test.Candidate.Outcome
		if (before != "passed" && before != "failed") || (after != "passed" && after != "failed") {
			out.Missing++
			continue
		}
		out.Comparable++
		switch {
		case before == after:
			out.Unchanged++
		case after == "passed":
			out.Improved++
		default:
			out.Regressed++
		}
	}
	return out
}
