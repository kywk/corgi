package billing

import (
	"context"
	"math/big"
	"time"

	"github.com/jackc/pgx/v5"
)

// CostBudgetAlert matches the AdminCostBudgetAlert wire contract.
type CostBudgetAlert struct {
	WorkspaceID         string    `json:"workspaceId"`
	ProjectID           string    `json:"projectId"`
	Period              string    `json:"period"`
	Mode                string    `json:"mode"`
	Currency            string    `json:"currency"`
	WarningMicros       string    `json:"warningMicros"`
	LimitMicros         string    `json:"limitMicros"`
	PeriodStart         time.Time `json:"periodStart"`
	PeriodEnd           time.Time `json:"periodEnd"`
	EstimatedCostMicros string    `json:"estimatedCostMicros"`
	HeldMicros          string    `json:"heldMicros"`
	Status              string    `json:"status"`
	Version             int64     `json:"version"`
}

// queryCostBudgets counts usage the way checkCharge does: settlements plus
// live holds. Windows that already ended stay listed because callers need the
// version to renew them.
func queryCostBudgets(ctx context.Context, tx pgx.Tx, f CostFilter) ([]CostBudgetAlert, error) {
	rows, err := tx.Query(ctx, `SELECT p.workspace_id,p.project_id,split_part(right(p.policy_id,-length('cb:'||p.project_id||':')),':',1),
 p.mode,p.currency,p.warning_amount::text,p.amount::text,p.period_start,p.period_end,p.version,
 coalesce(sum(s.amount),0)::text,
 coalesce(sum(r.amount) FILTER (WHERE r.settled_at IS NULL AND r.expires_at>statement_timestamp()),0)::text
 FROM billing_budget_policies p
 LEFT JOIN billing_budget_reservations r ON r.workspace_id=p.workspace_id AND r.policy_id=p.policy_id
 LEFT JOIN billing_budget_settlements s ON s.workspace_id=r.workspace_id AND s.policy_id=r.policy_id AND s.reservation_id=r.reservation_id
 WHERE p.workspace_id=ANY($1::text[]) AND ($2='' OR p.project_id=$2) AND ($3='' OR p.currency=$3)
 AND p.mode IN ('hard','shadow') AND starts_with(p.policy_id,'cb:'||p.project_id||':')
 GROUP BY p.workspace_id,p.policy_id
 ORDER BY p.workspace_id,p.policy_id`, f.WorkspaceIDs, f.ProjectID, f.Currency)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	alerts := []CostBudgetAlert{}
	for rows.Next() {
		var a CostBudgetAlert
		var warning, limit, settled, held string
		if err := rows.Scan(&a.WorkspaceID, &a.ProjectID, &a.Period, &a.Mode, &a.Currency, &warning, &limit,
			&a.PeriodStart, &a.PeriodEnd, &a.Version, &settled, &held); err != nil {
			return nil, err
		}
		a.PeriodStart, a.PeriodEnd = a.PeriodStart.UTC(), a.PeriodEnd.UTC()
		a.WarningMicros, a.LimitMicros = decimalToMicros(warning).String(), decimalToMicros(limit).String()
		a.EstimatedCostMicros, a.HeldMicros = decimalToMicros(settled).String(), decimalToMicros(held).String()
		a.Status = costBudgetStatus(a)
		alerts = append(alerts, a)
	}
	return alerts, rows.Err()
}

func costBudgetStatus(a CostBudgetAlert) string {
	if state := budgetState(a.Mode, a.LimitMicros, a.EstimatedCostMicros, a.HeldMicros); state != "normal" {
		return state
	}
	warning, _ := new(big.Int).SetString(a.WarningMicros, 10)
	settled, _ := new(big.Int).SetString(a.EstimatedCostMicros, 10)
	held, _ := new(big.Int).SetString(a.HeldMicros, 10)
	if warning.Sign() > 0 && settled.Add(settled, held).Cmp(warning) >= 0 {
		return "warning"
	}
	return "normal"
}
