package billing

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"math/big"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/platform/database"
)

var (
	ErrBudget      = errors.New("billing: budget exceeded")
	ErrNoPolicy    = errors.New("billing: no applicable budget or invalid task scope")
	ErrReservation = errors.New("billing: unknown or closed reservation")
	decimal        = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)
)

type BudgetPolicy struct {
	WorkspaceID, PolicyID, ProjectID, ClientID, KeyID string
	Amount, Currency                                  string
	PeriodStart, PeriodEnd                            time.Time
}

// AddPolicy uses empty scope fields for SQL NULL. A project policy also
// covers its children. A key policy must identify its owning client.
func (s *Store) AddPolicy(ctx context.Context, p BudgetPolicy) error {
	if !decimal.MatchString(p.Amount) || p.Currency == "" || p.PolicyID == "" {
		return ErrInvalid
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO billing_budget_policies
 (workspace_id,policy_id,project_id,client_id,key_id,amount,currency,period_start,period_end)
 VALUES ($1,$2,nullif($3,''),nullif($4,''),nullif($5,''),$6::text::numeric,$7,$8,$9)`,
		p.WorkspaceID, p.PolicyID, p.ProjectID, p.ClientID, p.KeyID, p.Amount, p.Currency, p.PeriodStart, p.PeriodEnd)
	return err
}

type Task struct{ WorkspaceID, ProjectID, TaskID string }
type Reservation struct {
	Task
	ID string
}
type ModelUsageReceipt struct {
	ReceiptID, RouteID        string
	InputTokens, OutputTokens int64
}
type CostLedger struct {
	EntryID, Amount, Currency string
}

func newID() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

type balance struct{ Limit, Settled, Held, Replaced string }

// Usage includes other live holds and actual settlements, never both for
// the same reservation. Decimal strings preserve PostgreSQL numeric precision.
func checkBudget(balances []balance, amount string) error {
	if len(balances) == 0 {
		return ErrNoPolicy
	}
	if !decimal.MatchString(amount) {
		return ErrInvalid
	}
	charge, _ := new(big.Rat).SetString(amount)
	for _, b := range balances {
		limit, ok := new(big.Rat).SetString(b.Limit)
		used, valid := new(big.Rat).SetString(b.Settled)
		held, validHeld := new(big.Rat).SetString(b.Held)
		replaced, validReplaced := new(big.Rat).SetString(b.Replaced)
		if !ok || !valid || !validHeld || !validReplaced || held.Cmp(replaced) < 0 {
			return ErrInvalid
		}
		used.Add(used, held.Sub(held, replaced))
		if used.Add(used, charge).Cmp(limit) > 0 {
			return ErrBudget
		}
	}
	return nil
}

// Lock policy rows in the same order for both paths. The subsequent statement
// gets a fresh READ COMMITTED snapshot after any concurrent holder commits.
const reserveLocks = `SELECT p.policy_id FROM billing_budget_policies p
 JOIN catalog_projects c ON c.workspace_id=p.workspace_id AND c.project_id=$2
 JOIN scheduler_tasks t ON t.workspace_id=c.workspace_id AND t.project_id=c.project_id AND t.task_id=$3
 WHERE p.workspace_id=$1 AND p.period_start<=now() AND now()<p.period_end
 AND (p.project_id IS NULL OR p.project_id IN (c.project_id,c.parent_project_id))
 AND (p.client_id IS NULL OR p.client_id=t.client_id)
 AND (p.key_id IS NULL OR p.key_id=nullif($4,''))
 AND ($4='' OR EXISTS (SELECT FROM identity_api_keys k WHERE k.workspace_id=t.workspace_id
 AND k.client_id=t.client_id AND k.key_id=$4))
 ORDER BY p.policy_id FOR UPDATE OF p`

const settleLocks = `SELECT p.policy_id FROM billing_budget_policies p
 JOIN billing_budget_reservations r USING(workspace_id,policy_id)
 WHERE r.workspace_id=$1 AND r.project_id=$2 AND r.task_id=$3 AND r.reservation_id=$4
 ORDER BY p.policy_id FOR UPDATE OF p`

func lockPolicies(ctx context.Context, tx pgx.Tx, query string, t Task, id string) ([]string, error) {
	rows, err := tx.Query(ctx, query, t.WorkspaceID, t.ProjectID, t.TaskID, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func checkCharge(ctx context.Context, tx pgx.Tx, r Reservation, ids []string, amount, currency string) error {
	rows, err := tx.Query(ctx, `SELECT p.amount::text,
 coalesce(sum(s.amount),0)::text,
 coalesce(sum(r.amount) FILTER (WHERE r.settled_at IS NULL AND r.expires_at>statement_timestamp()),0)::text,
 coalesce(sum(r.amount) FILTER (WHERE r.settled_at IS NULL AND r.expires_at>statement_timestamp() AND r.reservation_id=$3),0)::text
 FROM billing_budget_policies p
 LEFT JOIN billing_budget_reservations r ON r.workspace_id=p.workspace_id AND r.policy_id=p.policy_id
 LEFT JOIN billing_budget_settlements s ON s.workspace_id=r.workspace_id AND s.policy_id=r.policy_id AND s.reservation_id=r.reservation_id
 WHERE p.workspace_id=$1 AND p.policy_id=ANY($2::text[]) AND p.currency=$4
 GROUP BY p.workspace_id,p.policy_id,p.amount`, r.WorkspaceID, ids, r.ID, currency)
	if err != nil {
		return err
	}
	balances, err := pgx.CollectRows(rows, pgx.RowToStructByPos[balance])
	if err != nil {
		return err
	}
	if len(balances) != len(ids) {
		return ErrInvalid
	}
	return checkBudget(balances, amount)
}

// Reserve requires the authenticated key ID (empty only for keyless callers).
// Fail closed if no policy applies or the currencies differ.
func (s *Store) Reserve(ctx context.Context, t Task, keyID, amount, currency string, expires time.Time) (Reservation, error) {
	r := Reservation{t, newID()}
	err := database.WithTx(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		ids, err := lockPolicies(ctx, tx, reserveLocks, t, keyID)
		if err != nil {
			return err
		}
		if err = checkCharge(ctx, tx, r, ids, amount, currency); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO billing_budget_reservations
 (workspace_id,policy_id,reservation_id,project_id,task_id,amount,expires_at)
 SELECT $1,policy_id,$3,$4,$5,$6::text::numeric,$7 FROM unnest($2::text[]) AS policies(policy_id)
 WHERE $7::timestamptz>statement_timestamp()`, t.WorkspaceID, ids, r.ID, t.ProjectID, t.TaskID, amount, expires)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != int64(len(ids)) {
			return ErrInvalid
		}
		return nil
	})
	if err != nil {
		return Reservation{}, err
	}
	return r, nil
}

func (s *Store) Release(ctx context.Context, r Reservation) error {
	return s.finish(ctx, r, nil, CostLedger{})
}

// Reconcile replaces the estimate with the caller's actual charge on every
// original policy, recording one receipt and ledger entry across all layers.
// Late receipts must fit alongside holds issued since expiration.
func (s *Store) Reconcile(ctx context.Context, r Reservation, u ModelUsageReceipt, c CostLedger) error {
	if c.EntryID == "" || u.ReceiptID == "" || u.RouteID == "" || u.InputTokens < 0 || u.OutputTokens < 0 {
		return ErrInvalid
	}
	return s.finish(ctx, r, &u, c)
}

func (s *Store) finish(ctx context.Context, r Reservation, u *ModelUsageReceipt, c CostLedger) error {
	return database.WithTx(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		ids, err := lockPolicies(ctx, tx, settleLocks, r.Task, r.ID)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return ErrReservation
		}
		if u != nil {
			if err = checkCharge(ctx, tx, r, ids, c.Amount, c.Currency); err != nil {
				return err
			}
		}
		tag, err := tx.Exec(ctx, `UPDATE billing_budget_reservations SET settled_at=statement_timestamp()
 WHERE workspace_id=$1 AND project_id=$2 AND task_id=$3 AND reservation_id=$4 AND settled_at IS NULL`,
			r.WorkspaceID, r.ProjectID, r.TaskID, r.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != int64(len(ids)) {
			return ErrReservation
		}
		if u == nil {
			return nil
		}
		_, err = tx.Exec(ctx, `INSERT INTO billing_budget_settlements(workspace_id,policy_id,reservation_id,amount)
 SELECT $1,policy_id,$3,$4::text::numeric FROM unnest($2::text[]) AS policies(policy_id)`, r.WorkspaceID, ids, r.ID, c.Amount)
		if err != nil {
			return err
		}
		tag, err = tx.Exec(ctx, `INSERT INTO billing_model_usage_receipts
 (workspace_id,project_id,receipt_id,task_id,route_id,input_tokens,output_tokens)
 SELECT $1,$2,$3,$4,$5,$6,$7 FROM billing_model_routes r JOIN billing_provider_models m USING(workspace_id,provider_id,model_id)
 WHERE r.workspace_id=$1 AND r.project_id=$2 AND r.route_id=$5 AND m.currency=$8`,
			r.WorkspaceID, r.ProjectID, u.ReceiptID, r.TaskID, u.RouteID, u.InputTokens, u.OutputTokens, c.Currency)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrInvalid
		}
		_, err = tx.Exec(ctx, `INSERT INTO billing_cost_ledger(entry_id,workspace_id,project_id,task_id,receipt_id,amount,currency)
 VALUES ($1,$2,$3,$4,$5,$6::text::numeric,$7)`, c.EntryID, r.WorkspaceID, r.ProjectID, r.TaskID, u.ReceiptID, c.Amount, c.Currency)
		return err
	})
}
