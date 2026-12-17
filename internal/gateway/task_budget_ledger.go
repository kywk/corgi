package gateway

import (
	"encoding/json"
	"time"
)

var (
	errTaskBudgetExhausted  = &apiError{409, "task_budget_exhausted", "Task budget exhausted"}
	errTaskPriceUnavailable = &apiError{403, "task_price_unavailable", "Task price unavailable"}
)

// Cover missing rows, including a concurrent first limit in another currency.
// Writers take this same prefix lock before reading the expected version.
func (op *operation) lockTaskBudget(workspace, scope, subject, _, _ string) error {
	key, err := json.Marshal([3]string{workspace, scope, subject})
	if err != nil {
		return err
	}
	_, err = op.exec("SELECT pg_advisory_xact_lock(hashtextextended($1, 61))", string(key))
	return err
}

// PostgreSQL sums bigint as numeric. Keep the admission comparison in numeric
// so even multiple previously unlimited fees cannot overflow a hard limit.
const taskFeeUsage = `WITH fees AS (
 SELECT settled,amount_minor, amount_minor=0 OR (amount_minor>0 AND currency=$4) AS priced
 FROM gateway_task_budget_subjects JOIN gateway_task_fee_exposure USING(task_id)
 WHERE workspace_id=$1 AND scope=$2 AND subject_id=$3 AND created_at >= $5 AND created_at < $6 AND task_id<>$7
), usage AS (
 SELECT coalesce(sum(amount_minor) FILTER (WHERE priced AND settled),0) AS settled,
 coalesce(sum(amount_minor) FILTER (WHERE priced AND NOT settled),0) AS reserved,
 coalesce(bool_or(priced IS NOT TRUE),false) AS unpriced FROM fees
) `

func (op *operation) taskBudgetUsage(workspace, scope, subject, currency string, from, before time.Time) (settled, reserved int64, unpriced bool, err error) {
	err = op.row(taskFeeUsage+"SELECT settled,reserved,unpriced FROM usage", workspace, scope, subject, currency, from, before, "").Scan(&settled, &reserved, &unpriced)
	return
}

type feeSubject struct{ workspace, scope, subject string }
type feeLimit struct {
	feeSubject
	period, currency, mode string
	limit                  int64
	admitted               time.Time
}

// The inserted task is the only reservation. Exclude it while testing its
// candidate price, both at ingress and before replacing a failed candidate.
func (op *operation) checkTaskFee(task string, price AgentPricing) error {
	rows, err := op.rows(`SELECT workspace_id,scope,subject_id FROM gateway_task_budget_subjects
 WHERE task_id=$1 ORDER BY 1,2,3`, task)
	if err != nil {
		return err
	}
	subjects, err := collect(rows, func(row scanner) (feeSubject, error) {
		var s feeSubject
		err := row.Scan(&s.workspace, &s.scope, &s.subject)
		return s, err
	})
	if err != nil {
		return err
	}
	if len(subjects) == 0 {
		return errState
	}
	for _, s := range subjects {
		if err := op.lockTaskBudget(s.workspace, s.scope, s.subject, "", ""); err != nil {
			return err
		}
	}
	// Read settings in a fresh READ COMMITTED statement after waiting for PUT.
	rows, err = op.rows(`SELECT workspace_id,scope,subject_id,period,currency,mode,limit_minor,created_at
 FROM gateway_task_budget_subjects JOIN gateway_task_budgets b USING(workspace_id,scope,subject_id)
 WHERE task_id=$1 ORDER BY 1,2,3,4,5 FOR UPDATE OF b`, task)
	if err != nil {
		return err
	}
	limits, err := collect(rows, func(row scanner) (feeLimit, error) {
		var b feeLimit
		err := row.Scan(&b.workspace, &b.scope, &b.subject, &b.period, &b.currency, &b.mode, &b.limit, &b.admitted)
		return b, err
	})
	if err != nil {
		return err
	}
	for _, b := range limits {
		// Shadow state is computed by the reporting endpoint from current exposure.
		if b.mode != "hard" {
			continue
		}
		if !price.valid() || price.Kind == "fixed" && price.Currency != b.currency {
			return errTaskPriceUnavailable
		}
		from, before := (costBudget{Period: b.period}).window(b.admitted)
		var unavailable, exceeded bool
		err = op.row(taskFeeUsage+"SELECT unpriced,settled+reserved+$8::numeric>$9::numeric FROM usage", b.workspace, b.scope, b.subject, b.currency, from, before, task, price.AmountMinor, b.limit).Scan(&unavailable, &exceeded)
		if err != nil {
			return err
		}
		if unavailable {
			return errTaskPriceUnavailable
		}
		if exceeded {
			return errTaskBudgetExhausted
		}
	}
	return nil
}
