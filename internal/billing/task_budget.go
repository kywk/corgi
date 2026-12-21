package billing

import (
	"context"
	"errors"
	"math/big"
	"time"

	"github.com/jackc/pgx/v5"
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
	LimitMinor      string
	ExpectedVersion int64
	Reason          string
}

// TaskBudgetReport matches the TaskBudgetReport wire contract.
type TaskBudgetReport struct {
	Scope         string    `json:"scope"`
	SubjectID     string    `json:"subjectId"`
	Period        string    `json:"period"`
	Currency      string    `json:"currency"`
	Mode          string    `json:"mode"`
	LimitMinor    string    `json:"limitMinor"`
	Version       int64     `json:"version"`
	SettledMinor  string    `json:"settledMinor"`
	ReservedMinor string    `json:"reservedMinor"`
	State         string    `json:"state"`
	From          time.Time `json:"from"`
	Before        time.Time `json:"before"`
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
			Mode: "none", LimitMinor: "0", Version: 0,
			SettledMinor: "0", ReservedMinor: "0", State: "normal",
			From: from, Before: before,
		}, nil
	}
	if err != nil {
		return TaskBudgetReport{}, err
	}
	settledMinor, reservedMinor, err := taskBudgetUsage(ctx, s.pool, q.WorkspaceID, pid)
	if err != nil {
		return TaskBudgetReport{}, err
	}
	limitMinor := decimalToIntStr(p.Amount)
	return TaskBudgetReport{
		Scope: q.Scope, SubjectID: q.SubjectID, Period: q.Period, Currency: q.Currency,
		Mode: p.Mode, LimitMinor: limitMinor, Version: p.Version,
		SettledMinor: settledMinor, ReservedMinor: reservedMinor,
		State: budgetState(p.Mode, limitMinor, settledMinor, reservedMinor),
		From: p.PeriodStart.UTC(), Before: p.PeriodEnd.UTC(),
	}, nil
}

// PutTaskBudget creates or updates a task budget policy enforcing expectedVersion.
func (s *Store) PutTaskBudget(ctx context.Context, in TaskBudgetInput) (TaskBudgetReport, error) {
	if s == nil || s.pool == nil || in.WorkspaceID == "" || !validTaskScope(in.Scope) ||
		in.SubjectID == "" || !validPeriod(in.Period) || in.Currency == "" ||
		!validBudgetWriteMode(in.Mode) || !digitsOnly.MatchString(in.LimitMinor) || in.ExpectedVersion < 0 {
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
		Amount: in.LimitMinor, Currency: in.Currency, Mode: in.Mode, WarningAmount: "0",
		PeriodStart: from, PeriodEnd: before,
	}
	var report TaskBudgetReport
	err = database.WithTx(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		ver, err := putPolicyVersioned(ctx, tx, pol, in.ExpectedVersion)
		if err != nil {
			return err
		}
		settledMinor, reservedMinor, err := taskBudgetUsage(ctx, tx, in.WorkspaceID, pid)
		if err != nil {
			return err
		}
		report = TaskBudgetReport{
			Scope: in.Scope, SubjectID: in.SubjectID, Period: in.Period, Currency: in.Currency,
			Mode: in.Mode, LimitMinor: in.LimitMinor, Version: ver,
			SettledMinor: settledMinor, ReservedMinor: reservedMinor,
			State: budgetState(in.Mode, in.LimitMinor, settledMinor, reservedMinor),
			From: from, Before: before,
		}
		return nil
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
	from, before := periodWindow(in.Period, time.Now().UTC())
	pid := "cb:" + in.ProjectID + ":" + in.Period + ":" + in.Currency
	pol := BudgetPolicy{
		WorkspaceID: in.WorkspaceID, PolicyID: pid, ProjectID: in.ProjectID,
		Amount: microsToDecimal(in.LimitMicros), WarningAmount: microsToDecimal(in.WarningMicros),
		Currency: in.Currency, Mode: in.Mode, PeriodStart: from, PeriodEnd: before,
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
		return nil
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
 (workspace_id,policy_id,project_id,client_id,key_id,amount,currency,period_start,period_end,mode,warning_amount,version)
 VALUES ($1,$2,nullif($3,''),nullif($4,''),nullif($5,''),$6::text::numeric,$7,$8,$9,$10,$11::text::numeric,1)
 ON CONFLICT (workspace_id,policy_id) DO NOTHING
 RETURNING version`,
			p.WorkspaceID, p.PolicyID, p.ProjectID, p.ClientID, p.KeyID,
			p.Amount, p.Currency, p.PeriodStart, p.PeriodEnd, p.Mode, p.WarningAmount).Scan(&ver)
	} else {
		err = db.QueryRow(ctx, `UPDATE billing_budget_policies
 SET project_id=nullif($3,''),client_id=nullif($4,''),key_id=nullif($5,''),
 amount=$6::text::numeric,currency=$7,period_start=$8,period_end=$9,
 mode=$10,warning_amount=$11::text::numeric,version=version+1
 WHERE workspace_id=$1 AND policy_id=$2 AND version=$12
 RETURNING version`,
			p.WorkspaceID, p.PolicyID, p.ProjectID, p.ClientID, p.KeyID,
			p.Amount, p.Currency, p.PeriodStart, p.PeriodEnd, p.Mode, p.WarningAmount, expectedVersion).Scan(&ver)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrConflict
	}
	return ver, err
}

func taskBudgetUsage(ctx context.Context, db queryRower, workspaceID, policyID string) (string, string, error) {
	var settledStr, reservedStr string
	err := db.QueryRow(ctx, `SELECT
 coalesce((SELECT sum(amount) FROM billing_budget_settlements WHERE workspace_id=$1 AND policy_id=$2),0)::text,
 coalesce((SELECT sum(amount) FROM billing_budget_reservations WHERE workspace_id=$1 AND policy_id=$2 AND settled_at IS NULL),0)::text`,
		workspaceID, policyID).Scan(&settledStr, &reservedStr)
	if err != nil {
		return "", "", err
	}
	return decimalToIntStr(settledStr), decimalToIntStr(reservedStr), nil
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

func budgetState(mode, limitMinor, settledMinor, reservedMinor string) string {
	if mode == "none" {
		return "normal"
	}
	lim, okL := new(big.Int).SetString(limitMinor, 10)
	set, okS := new(big.Int).SetString(settledMinor, 10)
	res, okR := new(big.Int).SetString(reservedMinor, 10)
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
