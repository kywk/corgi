package billing

import (
	"context"
	"errors"
	"math/big"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/platform/audit"
	"github.com/whippet/corgi/internal/platform/database"
)

// TaskBudgetQuery identifies a 4-layer task budget policy and period window.
type TaskBudgetQuery struct {
	WorkspaceID string
	Scope       string
	SubjectID   string
	Period      string
	Currency    string
	At          time.Time
}

// TaskBudgetInput configures or updates a task budget policy with optimistic concurrency.
type TaskBudgetInput struct {
	WorkspaceID     string
	Scope           string
	SubjectID       string
	ClientID        string
	Period          string
	Currency        string
	Mode            string
	LimitMicros     string
	ExpectedVersion int64
	Reason          string
}

// TaskBudgetReport matches the TaskBudgetReport wire contract.
type TaskBudgetReport struct {
	Scope          string    `json:"scope"`
	SubjectID      string    `json:"subjectId"`
	Period         string    `json:"period"`
	Currency       string    `json:"currency"`
	Mode           string    `json:"mode"`
	LimitMicros    string    `json:"limitMicros"`
	Version        int64     `json:"version"`
	SettledMicros  string    `json:"settledMicros"`
	ReservedMicros string    `json:"reservedMicros"`
	State          string    `json:"state"`
	From           time.Time `json:"from"`
	Before         time.Time `json:"before"`
}

// CostBudgetInput configures or updates a project cost budget policy with optimistic concurrency.
type CostBudgetInput struct {
	WorkspaceID     string
	ProjectID       string
	Currency        string
	ExpectedVersion int64
	Period          string
	Mode            string
	WarningMicros   string
	LimitMicros     string
}

// CostBudget matches the ProjectCostBudget wire contract.
type CostBudget struct {
	Period        string `json:"period"`
	Mode          string `json:"mode"`
	WarningMicros string `json:"warningMicros"`
	LimitMicros   string `json:"limitMicros"`
	Version       int64  `json:"version"`
}

// GetTaskBudget loads a task budget policy along with real settled and unsettled reservation totals.
func (s *Store) GetTaskBudget(ctx context.Context, q TaskBudgetQuery) (TaskBudgetReport, error) {
	if s == nil || s.pool == nil || !validTaskScope(q.Scope) || q.WorkspaceID == "" || q.SubjectID == "" || !validPeriod(q.Period) || q.Currency == "" {
		return TaskBudgetReport{}, ErrInvalid
	}
	at := q.At
	if at.IsZero() {
		at = time.Now().UTC()
	}
	from, before := periodWindow(q.Period, at)
	pid := taskBudgetPolicyID(q.Scope, q.SubjectID, q.Period, q.Currency)
	p, err := s.GetBudgetPolicy(ctx, q.WorkspaceID, pid)
	if errors.Is(err, ErrNoPolicy) {
		return TaskBudgetReport{
			Scope: q.Scope, SubjectID: q.SubjectID, Period: q.Period, Currency: q.Currency,
			Mode: "none", LimitMicros: "0", Version: 0,
			SettledMicros: "0", ReservedMicros: "0", State: "normal",
			From: from, Before: before,
		}, nil
	}
	if err != nil {
		return TaskBudgetReport{}, err
	}
	settledMicros, reservedMicros, err := taskBudgetUsage(ctx, s.pool, q.WorkspaceID, pid, from, before)
	if err != nil {
		return TaskBudgetReport{}, err
	}
	limitMicros := decimalToMicros(p.Amount).String()
	return TaskBudgetReport{
		Scope: q.Scope, SubjectID: q.SubjectID, Period: q.Period, Currency: q.Currency,
		Mode: p.Mode, LimitMicros: limitMicros, Version: p.Version,
		SettledMicros: settledMicros, ReservedMicros: reservedMicros,
		State: budgetState(p.Mode, limitMicros, settledMicros, reservedMicros),
		From:  from, Before: before,
	}, nil
}

// PutTaskBudget creates or updates a task budget policy enforcing expectedVersion.
func (s *Store) PutTaskBudget(ctx context.Context, in TaskBudgetInput) (TaskBudgetReport, error) {
	if s == nil || s.pool == nil || in.WorkspaceID == "" || !validTaskScope(in.Scope) ||
		in.SubjectID == "" || !validPeriod(in.Period) || in.Currency == "" ||
		!validBudgetWriteMode(in.Mode) || !digitsOnly.MatchString(in.LimitMicros) || in.ExpectedVersion < 0 {
		return TaskBudgetReport{}, ErrInvalid
	}
	projID, clientID, keyID, err := resolveTaskBudgetTarget(in)
	if err != nil {
		return TaskBudgetReport{}, err
	}
	from, before := periodWindow(in.Period, time.Now().UTC())
	pid := taskBudgetPolicyID(in.Scope, in.SubjectID, in.Period, in.Currency)
	pol := BudgetPolicy{
		WorkspaceID: in.WorkspaceID, PolicyID: pid, ProjectID: projID, ClientID: clientID, KeyID: keyID,
		Amount: microsToDecimal(in.LimitMicros), Currency: in.Currency, Mode: in.Mode, WarningAmount: "0",
		Period: in.Period,
	}
	var report TaskBudgetReport
	err = database.WithTx(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		ver, err := putPolicyVersioned(ctx, tx, pol, in.ExpectedVersion)
		if err != nil {
			return err
		}
		settledMicros, reservedMicros, err := taskBudgetUsage(ctx, tx, in.WorkspaceID, pid, from, before)
		if err != nil {
			return err
		}
		report = TaskBudgetReport{
			Scope: in.Scope, SubjectID: in.SubjectID, Period: in.Period, Currency: in.Currency,
			Mode: in.Mode, LimitMicros: in.LimitMicros, Version: ver,
			SettledMicros: settledMicros, ReservedMicros: reservedMicros,
			State: budgetState(in.Mode, in.LimitMicros, settledMicros, reservedMicros),
			From:  from, Before: before,
		}
		return audit.Record(ctx, tx, audit.Change{WorkspaceID: in.WorkspaceID, ProjectID: projID, Subject: in.SubjectID,
			Details: map[string]any{"scope": in.Scope, "period": in.Period, "currency": in.Currency, "mode": in.Mode,
				"limitMicros": in.LimitMicros, "version": ver, "reason": in.Reason}})
	})
	return report, err
}

// PutCostBudget creates or updates a project cost budget policy enforcing expectedVersion.
func (s *Store) PutCostBudget(ctx context.Context, in CostBudgetInput) (CostBudget, error) {
	if s == nil || s.pool == nil || in.WorkspaceID == "" || in.ProjectID == "" || in.Currency == "" ||
		!validPeriod(in.Period) || !validBudgetWriteMode(in.Mode) ||
		!digitsOnly.MatchString(in.WarningMicros) || !digitsOnly.MatchString(in.LimitMicros) || in.ExpectedVersion < 0 {
		return CostBudget{}, ErrInvalid
	}
	pid := "cb:" + in.ProjectID + ":" + in.Period + ":" + in.Currency
	pol := BudgetPolicy{
		WorkspaceID: in.WorkspaceID, PolicyID: pid, ProjectID: in.ProjectID,
		Amount: microsToDecimal(in.LimitMicros), WarningAmount: microsToDecimal(in.WarningMicros),
		Currency: in.Currency, Mode: in.Mode, Period: in.Period,
	}
	var out CostBudget
	err := database.WithTx(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		ver, err := putPolicyVersioned(ctx, tx, pol, in.ExpectedVersion)
		if err != nil {
			return err
		}
		out = CostBudget{
			Period: in.Period, Mode: in.Mode,
			WarningMicros: in.WarningMicros, LimitMicros: in.LimitMicros, Version: ver,
		}
		return audit.Record(ctx, tx, audit.Change{WorkspaceID: in.WorkspaceID, ProjectID: in.ProjectID, Subject: in.ProjectID,
			Details: map[string]any{"period": in.Period, "currency": in.Currency, "mode": in.Mode,
				"warningMicros": in.WarningMicros, "limitMicros": in.LimitMicros, "version": ver}})
	})
	return out, err
}

type queryRower interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func putPolicyVersioned(ctx context.Context, db queryRower, p BudgetPolicy, expectedVersion int64) (int64, error) {
	var ver int64
	var err error
	if expectedVersion == 0 {
		err = db.QueryRow(ctx, `INSERT INTO billing_budget_policies
 (workspace_id,policy_id,project_id,client_id,key_id,amount,currency,period,mode,warning_amount,version)
 VALUES ($1,$2,nullif($3,''),nullif($4,''),nullif($5,''),$6::text::numeric,$7,$8,$9,$10::text::numeric,1)
 ON CONFLICT (workspace_id,policy_id) DO NOTHING
 RETURNING version`,
			p.WorkspaceID, p.PolicyID, p.ProjectID, p.ClientID, p.KeyID,
			p.Amount, p.Currency, p.Period, p.Mode, p.WarningAmount).Scan(&ver)
	} else {
		err = db.QueryRow(ctx, `UPDATE billing_budget_policies
 SET project_id=nullif($3,''),client_id=nullif($4,''),key_id=nullif($5,''),
 amount=$6::text::numeric,currency=$7,period=$8,
 mode=$9,warning_amount=$10::text::numeric,version=version+1
 WHERE workspace_id=$1 AND policy_id=$2 AND version=$11
 RETURNING version`,
			p.WorkspaceID, p.PolicyID, p.ProjectID, p.ClientID, p.KeyID,
			p.Amount, p.Currency, p.Period, p.Mode, p.WarningAmount, expectedVersion).Scan(&ver)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrConflict
	}
	return ver, err
}

// taskBudgetUsage totals one window by the time each reservation was accepted.
func taskBudgetUsage(ctx context.Context, db queryRower, workspaceID, policyID string, from, before time.Time) (settled, held string, err error) {
	err = db.QueryRow(ctx, `SELECT coalesce(sum(s.amount),0)::text,
 coalesce(sum(r.amount) FILTER (WHERE r.settled_at IS NULL AND r.expires_at>statement_timestamp()),0)::text
 FROM billing_budget_reservations r
 LEFT JOIN billing_budget_settlements s USING(workspace_id,policy_id,reservation_id)
 WHERE r.workspace_id=$1 AND r.policy_id=$2 AND r.created_at>=$3 AND r.created_at<$4`,
		workspaceID, policyID, from, before).Scan(&settled, &held)
	if err != nil {
		return "", "", err
	}
	return decimalToMicros(settled).String(), decimalToMicros(held).String(), nil
}

func resolveTaskBudgetTarget(in TaskBudgetInput) (projID, clientID, keyID string, err error) {
	switch in.Scope {
	case "workspace":
		return "", "", "", nil
	case "parent", "child":
		return in.SubjectID, "", "", nil
	case "key":
		if in.ClientID == "" {
			return "", "", "", ErrInvalid
		}
		return "", in.ClientID, in.SubjectID, nil
	default:
		return "", "", "", ErrInvalid
	}
}

func taskBudgetPolicyID(scope, subjectID, period, currency string) string {
	return "tb:" + scope + ":" + subjectID + ":" + period + ":" + currency
}

func validTaskScope(scope string) bool {
	return scope == "workspace" || scope == "key" || scope == "parent" || scope == "child"
}

func validPeriod(period string) bool {
	return period == "day" || period == "month"
}

func validBudgetWriteMode(mode string) bool {
	return mode == "hard" || mode == "shadow" || mode == "soft"
}

func budgetState(mode, limitMicros, settledMicros, reservedMicros string) string {
	if mode == "none" {
		return "normal"
	}
	lim, okL := new(big.Int).SetString(limitMicros, 10)
	set, okS := new(big.Int).SetString(settledMicros, 10)
	res, okR := new(big.Int).SetString(reservedMicros, 10)
	if !okL || !okS || !okR {
		return "normal"
	}
	used := new(big.Int).Add(set, res)
	if used.Sign() > 0 && used.Cmp(lim) >= 0 {
		if mode == "hard" {
			return "hard_limit_reached"
		}
		return "shadow_limit_reached"
	}
	return "normal"
}
