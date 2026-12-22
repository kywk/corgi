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
	Source       string
	From         time.Time
	Before       time.Time
	Limit        int
	Offset       int
}

// CostPage matches the AdminCostPage wire contract.
type CostPage struct {
	Entries        []CostPageEntry   `json:"entries"`
	Totals         []CostPageTotal   `json:"totals"`
	Budgets        []CostBudgetAlert `json:"budgets"`
	ByPriceVersion []any             `json:"byPriceVersion"`
	From           time.Time         `json:"from"`
	Before         time.Time         `json:"before"`
	NextOffset     *int              `json:"nextOffset,omitempty"`
}

// CostPageEntry matches the AdminCostEntry wire contract.
type CostPageEntry struct {
	Source              string    `json:"source"`
	At                  time.Time `json:"at"`
	AtBasis             string    `json:"atBasis"`
	ProjectID           string    `json:"projectId"`
	WorkspaceID         string    `json:"workspaceId"`
	TaskID              string    `json:"taskId"`
	AttemptID           string    `json:"attemptId,omitempty"`
	AgentID             string    `json:"agentId,omitempty"`
	State               string    `json:"state"`
	ReasonCode          string    `json:"reasonCode"`
	Currency            string    `json:"currency"`
	TaskFeeMinor        string    `json:"taskFeeMinor"`
	InputTokens         string    `json:"inputTokens"`
	OutputTokens        string    `json:"outputTokens"`
	EstimatedCostMicros string    `json:"estimatedCostMicros"`
	HeldMicros          string    `json:"heldMicros"`
	KeyID               *string   `json:"keyId"`
	KeyLineageID        *string   `json:"keyLineageId"`
}

// CostPageTotal matches the AdminCostTotal wire contract.
type CostPageTotal struct {
	Currency                string `json:"currency"`
	SuccessfulTaskFeesMinor string `json:"successfulTaskFeesMinor"`
	InputTokens             string `json:"inputTokens"`
	OutputTokens            string `json:"outputTokens"`
	EstimatedCostMicros     string `json:"estimatedCostMicros"`
	HeldMicros              string `json:"heldMicros"`
	IncompleteUsageAttempts int64  `json:"incompleteUsageAttempts"`
	ExternalAttempts        int64  `json:"externalAttempts"`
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
		Budgets: []CostBudgetAlert{}, ByPriceVersion: []any{},
		From: from, Before: before,
	}
	if len(f.WorkspaceIDs) == 0 {
		return page, nil
	}
	dbSource := mapWireSource(f.Source)
	err := database.WithTx(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		entries, nextOffset, err := queryCostEntries(ctx, tx, f, dbSource, from, before, limit)
		if err != nil {
			return err
		}
		totals, err := queryCostTotals(ctx, tx, f, dbSource, from, before)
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

func queryCostEntries(ctx context.Context, tx pgx.Tx, f CostFilter, dbSource string, from, before time.Time, limit int) ([]CostPageEntry, *int, error) {
	rows, err := tx.Query(ctx, `SELECT workspace_id,project_id,task_id,attempt_id,coalesce(agent_id,''),
 coalesce(input_tokens,0),coalesce(output_tokens,0),amount::text,currency,source,created_at
 FROM billing_cost_ledger
 WHERE workspace_id=ANY($1::text[]) AND ($2='' OR project_id=$2) AND ($3='' OR task_id=$3)
 AND ($4='' OR currency=$4) AND ($5='' OR agent_id=$5) AND ($6='' OR source=$6)
 AND created_at>=$7 AND created_at<$8
 ORDER BY created_at DESC,entry_id DESC LIMIT $9 OFFSET $10`,
		f.WorkspaceIDs, f.ProjectID, f.TaskID, f.Currency, f.AgentID, dbSource, from, before, limit+1, f.Offset)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	entries := []CostPageEntry{}
	for rows.Next() {
		var ws, proj, tid, att, ag, amt, cur, src string
		var inTok, outTok int64
		var at time.Time
		if err := rows.Scan(&ws, &proj, &tid, &att, &ag, &inTok, &outTok, &amt, &cur, &src, &at); err != nil {
			return nil, nil, err
		}
		wireSrc := "external"
		if src == "manual" {
			wireSrc = "remote"
		}
		entries = append(entries, CostPageEntry{
			Source: wireSrc, At: at.UTC(), AtBasis: "charged", ProjectID: proj, WorkspaceID: ws,
			TaskID: tid, AttemptID: att, AgentID: ag, State: "settled", ReasonCode: src,
			Currency: cur, TaskFeeMinor: "0",
			InputTokens: strconv.FormatInt(inTok, 10), OutputTokens: strconv.FormatInt(outTok, 10),
			EstimatedCostMicros: decimalToMicros(amt).String(), HeldMicros: "0",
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

func queryCostTotals(ctx context.Context, tx pgx.Tx, f CostFilter, dbSource string, from, before time.Time) ([]CostPageTotal, error) {
	rows, err := tx.Query(ctx, `SELECT currency,coalesce(sum(input_tokens),0)::bigint,
 coalesce(sum(output_tokens),0)::bigint,coalesce(sum(amount),0)::text,count(*)::bigint
 FROM billing_cost_ledger
 WHERE workspace_id=ANY($1::text[]) AND ($2='' OR project_id=$2) AND ($3='' OR task_id=$3)
 AND ($4='' OR currency=$4) AND ($5='' OR agent_id=$5) AND ($6='' OR source=$6)
 AND created_at>=$7 AND created_at<$8
 GROUP BY currency ORDER BY currency`,
		f.WorkspaceIDs, f.ProjectID, f.TaskID, f.Currency, f.AgentID, dbSource, from, before)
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
			Currency: cur, SuccessfulTaskFeesMinor: "0",
			InputTokens: strconv.FormatInt(inTok, 10), OutputTokens: strconv.FormatInt(outTok, 10),
			EstimatedCostMicros: decimalToMicros(amtSum).String(), HeldMicros: "0",
			IncompleteUsageAttempts: 0, ExternalAttempts: cnt,
		})
	}
	return totals, rows.Err()
}

func mapWireSource(s string) string {
	switch s {
	case "external":
		return "usage_ext"
	case "remote":
		return "manual"
	default:
		return s
	}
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

func decimalToMicros(s string) *big.Int {
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return big.NewInt(0)
	}
	r.Mul(r, big.NewRat(1_000_000, 1))
	return new(big.Int).Div(r.Num(), r.Denom())
}

func decimalToIntStr(s string) string {
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return "0"
	}
	return new(big.Int).Div(r.Num(), r.Denom()).String()
}

func microsToDecimal(s string) string {
	n, ok := new(big.Int).SetString(s, 10)
	if !ok {
		return "0"
	}
	return new(big.Rat).SetFrac(n, big.NewInt(1_000_000)).FloatString(6)
}
