package billing

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/whippet/corgi/internal/platform/database"
)

type Store struct {
	pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool, key []byte) (*Store, error) {
	if pool == nil || len(key) != 32 {
		return nil, ErrInvalid
	}
	return &Store{pool: pool}, nil
}

var (
	ErrInvalid     = errors.New("billing: invalid parameters")
	ErrBudget      = errors.New("billing: budget exceeded")
	ErrNoPolicy    = errors.New("billing: no applicable budget or invalid task scope")
	ErrReservation = errors.New("billing: unknown or closed reservation")
	ErrConflict    = fmt.Errorf("billing: budget policy version conflict (%w)", ErrReservation)
	decimal        = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)
)

type BudgetPolicy struct {
	WorkspaceID, PolicyID, ProjectID, ClientID, KeyID string
	Amount, Currency                                  string
	PeriodStart, PeriodEnd                            time.Time
	Mode, WarningAmount                               string
	Version                                           int64
}

func normalizePolicy(p *BudgetPolicy) {
	if p.Mode == "" {
		p.Mode = "hard"
	}
	if p.WarningAmount == "" {
		p.WarningAmount = "0"
	}
}

func validMode(mode string) bool {
	switch mode {
	case "none", "hard", "soft", "shadow":
		return true
	default:
		return false
	}
}

// AddPolicy uses empty scope fields for SQL NULL. A project policy also
// covers its children. A key policy must identify its owning client.
func (s *Store) AddPolicy(ctx context.Context, p BudgetPolicy) error {
	normalizePolicy(&p)
	if s == nil || s.pool == nil || !validPolicy(p) {
		return ErrInvalid
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO billing_budget_policies
 (workspace_id,policy_id,project_id,client_id,key_id,amount,currency,period_start,period_end,mode,warning_amount,version)
 VALUES ($1,$2,nullif($3,''),nullif($4,''),nullif($5,''),$6::text::numeric,$7,$8,$9,$10,$11::text::numeric,1)`,
		p.WorkspaceID, p.PolicyID, p.ProjectID, p.ClientID, p.KeyID, p.Amount, p.Currency, p.PeriodStart, p.PeriodEnd, p.Mode, p.WarningAmount)
	return err
}

// PutBudgetPolicy upserts a 4-layer task-level budget policy.
func (s *Store) PutBudgetPolicy(ctx context.Context, p BudgetPolicy) error {
	normalizePolicy(&p)
	if s == nil || s.pool == nil || p.WorkspaceID == "" || !validPolicy(p) || !p.PeriodStart.Before(p.PeriodEnd) {
		return ErrInvalid
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO billing_budget_policies
 (workspace_id,policy_id,project_id,client_id,key_id,amount,currency,period_start,period_end,mode,warning_amount,version)
 VALUES ($1,$2,nullif($3,''),nullif($4,''),nullif($5,''),$6::text::numeric,$7,$8,$9,$10,$11::text::numeric,1)
 ON CONFLICT (workspace_id,policy_id) DO UPDATE SET
 project_id=EXCLUDED.project_id,client_id=EXCLUDED.client_id,key_id=EXCLUDED.key_id,
 amount=EXCLUDED.amount,currency=EXCLUDED.currency,period_start=EXCLUDED.period_start,period_end=EXCLUDED.period_end,
 mode=EXCLUDED.mode,warning_amount=EXCLUDED.warning_amount,version=billing_budget_policies.version+1`,
		p.WorkspaceID, p.PolicyID, p.ProjectID, p.ClientID, p.KeyID, p.Amount, p.Currency, p.PeriodStart, p.PeriodEnd, p.Mode, p.WarningAmount)
	return err
}

// GetBudgetPolicy loads one budget policy within a workspace.
func (s *Store) GetBudgetPolicy(ctx context.Context, workspaceID, policyID string) (BudgetPolicy, error) {
	if s == nil || s.pool == nil || workspaceID == "" || policyID == "" {
		return BudgetPolicy{}, ErrInvalid
	}
	var p BudgetPolicy
	err := s.pool.QueryRow(ctx, `SELECT workspace_id,policy_id,coalesce(project_id,''),coalesce(client_id,''),coalesce(key_id,''),
 amount::text,currency,period_start,period_end,mode,warning_amount::text,version
 FROM billing_budget_policies WHERE workspace_id=$1 AND policy_id=$2`, workspaceID, policyID).
		Scan(&p.WorkspaceID, &p.PolicyID, &p.ProjectID, &p.ClientID, &p.KeyID, &p.Amount, &p.Currency, &p.PeriodStart, &p.PeriodEnd, &p.Mode, &p.WarningAmount, &p.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return BudgetPolicy{}, ErrNoPolicy
	}
	return p, err
}

// ListBudgetPolicies lists policies for a workspace, optionally filtered by project.
func (s *Store) ListBudgetPolicies(ctx context.Context, workspaceID, projectID string) ([]BudgetPolicy, error) {
	if s == nil || s.pool == nil || workspaceID == "" {
		return nil, ErrInvalid
	}
	rows, err := s.pool.Query(ctx, `SELECT workspace_id,policy_id,coalesce(project_id,''),coalesce(client_id,''),coalesce(key_id,''),
 amount::text,currency,period_start,period_end,mode,warning_amount::text,version
 FROM billing_budget_policies WHERE workspace_id=$1 AND ($2='' OR project_id=$2)
 ORDER BY policy_id`, workspaceID, projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[BudgetPolicy])
}

func validPolicy(p BudgetPolicy) bool {
	return decimal.MatchString(p.Amount) && decimal.MatchString(p.WarningAmount) && validMode(p.Mode) &&
		p.Currency != "" && p.PolicyID != "" && (p.KeyID == "" || p.ClientID != "")
}

type Task struct{ WorkspaceID, ProjectID, TaskID string }
type Reservation struct {
	Task
	ID string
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
	if s == nil || s.pool == nil || t.WorkspaceID == "" || t.ProjectID == "" || t.TaskID == "" {
		return Reservation{}, ErrInvalid
	}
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
	return s.finish(ctx, r)
}

// Settle marks an open reservation as settled and records its final amount.
func (s *Store) Settle(ctx context.Context, r Reservation, amount string) error {
	if s == nil || s.pool == nil || !decimal.MatchString(amount) || r.WorkspaceID == "" || r.ProjectID == "" || r.TaskID == "" || r.ID == "" {
		return ErrInvalid
	}
	return database.WithTx(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		return settleTx(ctx, tx, r, amount)
	})
}

func settleTx(ctx context.Context, tx pgx.Tx, r Reservation, amount string) error {
	ids, err := lockPolicies(ctx, tx, settleLocks, r.Task, r.ID)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return ErrReservation
	}
	tag, err := tx.Exec(ctx, `UPDATE billing_budget_reservations SET settled_at=statement_timestamp()
 WHERE workspace_id=$1 AND project_id=$2 AND task_id=$3 AND reservation_id=$4 AND settled_at IS NULL`,
		r.WorkspaceID, r.ProjectID, r.TaskID, r.ID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		var settled int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM billing_budget_settlements
 WHERE workspace_id=$1 AND policy_id=ANY($2::text[]) AND reservation_id=$3`,
			r.WorkspaceID, ids, r.ID).Scan(&settled); err != nil {
			return err
		}
		if settled != len(ids) {
			return ErrReservation
		}
		return nil
	}
	if tag.RowsAffected() != int64(len(ids)) {
		return ErrReservation
	}
	_, err = tx.Exec(ctx, `INSERT INTO billing_budget_settlements (workspace_id,policy_id,reservation_id,amount)
 SELECT $1,policy_id,$3,$4::text::numeric FROM unnest($2::text[]) AS policies(policy_id)
 ON CONFLICT (workspace_id,policy_id,reservation_id) DO NOTHING`,
		r.WorkspaceID, ids, r.ID, amount)
	return err
}

func (s *Store) finish(ctx context.Context, r Reservation) error {
	if s == nil || s.pool == nil || r.WorkspaceID == "" || r.ProjectID == "" || r.TaskID == "" || r.ID == "" {
		return ErrInvalid
	}
	return database.WithTx(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		ids, err := lockPolicies(ctx, tx, settleLocks, r.Task, r.ID)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return ErrReservation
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
		return nil
	})
}
