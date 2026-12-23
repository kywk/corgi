package billing

import (
	"context"
	"math/big"
	"regexp"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/platform/database"
)

var digitsOnly = regexp.MustCompile(`^[0-9]+$`)

// CostFilter specifies query filters and pagination for ListCosts.
type CostFilter struct {
	WorkspaceIDs []string
	ProjectID    string
	TaskID       string
	AgentID      string
	Currency     string
	From         time.Time
	Before       time.Time
	Limit        int
	Offset       int
}

// CostPage matches the AdminCostPage wire contract.
type CostPage struct {
	Entries    []CostPageEntry   `json:"entries"`
	Totals     []CostPageTotal   `json:"totals"`
	Budgets    []CostBudgetAlert `json:"budgets"`
	From       time.Time         `json:"from"`
	Before     time.Time         `json:"before"`
	NextOffset *int              `json:"nextOffset,omitempty"`
}

// CostPageEntry matches the AdminCostEntry wire contract.
type CostPageEntry struct {
	At                  time.Time `json:"at"`
	WorkspaceID         string    `json:"workspaceId"`
	ProjectID           string    `json:"projectId"`
	TaskID              string    `json:"taskId"`
	AttemptID           string    `json:"attemptId,omitempty"`
	AgentID             string    `json:"agentId,omitempty"`
	Currency            string    `json:"currency"`
	InputTokens         string    `json:"inputTokens"`
	OutputTokens        string    `json:"outputTokens"`
	EstimatedCostMicros string    `json:"estimatedCostMicros"`
}

// CostPageTotal matches the AdminCostTotal wire contract.
type CostPageTotal struct {
	Currency            string `json:"currency"`
	EntryCount          int64  `json:"entryCount"`
	InputTokens         string `json:"inputTokens"`
	OutputTokens        string `json:"outputTokens"`
	EstimatedCostMicros string `json:"estimatedCostMicros"`
}

// ListCosts returns paginated cost ledger entries and full-period totals across filtered workspaces.
func (s *Store) ListCosts(ctx context.Context, f CostFilter) (CostPage, error) {
	if s == nil || s.pool == nil || f.Limit < 0 || f.Offset < 0 {
		return CostPage{}, ErrInvalid
	}
	from, before := normalizeCostWindow(f.From, f.Before)
	if !from.Before(before) {
		return CostPage{}, ErrInvalid
	}
	limit := f.Limit
	if limit == 0 {
		limit = 50
	} else if limit > 200 {
		limit = 200
	}
	page := CostPage{
		Entries: []CostPageEntry{}, Totals: []CostPageTotal{},
		Budgets: []CostBudgetAlert{},
		From:    from, Before: before,
	}
	if len(f.WorkspaceIDs) == 0 {
		return page, nil
	}
	err := database.WithTx(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		entries, nextOffset, err := queryCostEntries(ctx, tx, f, from, before, limit)
		if err != nil {
			return err
		}
		totals, err := queryCostTotals(ctx, tx, f, from, before)
		if err != nil {
			return err
		}
		budgets, err := queryCostBudgets(ctx, tx, f)
		if err != nil {
			return err
		}
		page.Entries, page.Totals, page.Budgets, page.NextOffset = entries, totals, budgets, nextOffset
		return nil
	})
	return page, err
}

func queryCostEntries(ctx context.Context, tx pgx.Tx, f CostFilter, from, before time.Time, limit int) ([]CostPageEntry, *int, error) {
	rows, err := tx.Query(ctx, `SELECT workspace_id,project_id,task_id,attempt_id,coalesce(agent_id,''),
 coalesce(input_tokens,0),coalesce(output_tokens,0),amount::text,currency,created_at
 FROM billing_cost_ledger
 WHERE workspace_id=ANY($1::text[]) AND ($2='' OR project_id=$2) AND ($3='' OR task_id=$3)
 AND ($4='' OR currency=$4) AND ($5='' OR agent_id=$5)
 AND created_at>=$6 AND created_at<$7
 ORDER BY created_at DESC,entry_id DESC LIMIT $8 OFFSET $9`,
		f.WorkspaceIDs, f.ProjectID, f.TaskID, f.Currency, f.AgentID, from, before, limit+1, f.Offset)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	entries := []CostPageEntry{}
	for rows.Next() {
		var ws, proj, tid, att, ag, amt, cur string
		var inTok, outTok int64
		var at time.Time
		if err := rows.Scan(&ws, &proj, &tid, &att, &ag, &inTok, &outTok, &amt, &cur, &at); err != nil {
			return nil, nil, err
		}
		entries = append(entries, CostPageEntry{
			At: at.UTC(), WorkspaceID: ws, ProjectID: proj, TaskID: tid, AttemptID: att, AgentID: ag, Currency: cur,
			InputTokens: strconv.FormatInt(inTok, 10), OutputTokens: strconv.FormatInt(outTok, 10),
			EstimatedCostMicros: decimalToMicros(amt).String(),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	var nextOffset *int
	if len(entries) > limit {
		entries = entries[:limit]
		n := f.Offset + limit
		nextOffset = &n
	}
	return entries, nextOffset, nil
}

func queryCostTotals(ctx context.Context, tx pgx.Tx, f CostFilter, from, before time.Time) ([]CostPageTotal, error) {
	rows, err := tx.Query(ctx, `SELECT currency,coalesce(sum(input_tokens),0)::bigint,
 coalesce(sum(output_tokens),0)::bigint,coalesce(sum(amount),0)::text,count(*)::bigint
 FROM billing_cost_ledger
 WHERE workspace_id=ANY($1::text[]) AND ($2='' OR project_id=$2) AND ($3='' OR task_id=$3)
 AND ($4='' OR currency=$4) AND ($5='' OR agent_id=$5)
 AND created_at>=$6 AND created_at<$7
 GROUP BY currency ORDER BY currency`,
		f.WorkspaceIDs, f.ProjectID, f.TaskID, f.Currency, f.AgentID, from, before)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	totals := []CostPageTotal{}
	for rows.Next() {
		var cur, amtSum string
		var inTok, outTok, cnt int64
		if err := rows.Scan(&cur, &inTok, &outTok, &amtSum, &cnt); err != nil {
			return nil, err
		}
		totals = append(totals, CostPageTotal{
			Currency: cur, EntryCount: cnt,
			InputTokens: strconv.FormatInt(inTok, 10), OutputTokens: strconv.FormatInt(outTok, 10),
			EstimatedCostMicros: decimalToMicros(amtSum).String(),
		})
	}
	return totals, rows.Err()
}

func normalizeCostWindow(from, before time.Time) (time.Time, time.Time) {
	if from.IsZero() && before.IsZero() {
		return periodWindow("month", time.Now().UTC())
	}
	if from.IsZero() {
		b := before.UTC()
		return b.AddDate(0, -1, 0), b
	}
	f := from.UTC()
	if before.IsZero() {
		return f, f.AddDate(0, 1, 0)
	}
	return f, before.UTC()
}

func periodWindow(period string, now time.Time) (time.Time, time.Time) {
	now = now.UTC()
	if period == "day" {
		s := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		return s, s.AddDate(0, 0, 1)
	}
	s := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	return s, s.AddDate(0, 1, 0)
}

// Micros are millionths of one currency unit, never of a minor unit.
func decimalToMicros(s string) *big.Int {
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return big.NewInt(0)
	}
	r.Mul(r, big.NewRat(1_000_000, 1))
	return new(big.Int).Div(r.Num(), r.Denom())
}

func microsToDecimal(s string) string {
	n, ok := new(big.Int).SetString(s, 10)
	if !ok {
		return "0"
	}
	return new(big.Rat).SetFrac(n, big.NewInt(1_000_000)).FloatString(6)
}
