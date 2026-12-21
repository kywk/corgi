package billing

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/whippet/corgi/internal/platform/database"
)

const UsageExtURI = "https://corgi.internal/ext/usage/v1"

// UsageReport carries optional upstream token and cost summaries from the usage/v1 extension.
type UsageReport struct {
	ModelProfile  string `json:"modelProfile,omitempty"`
	InputTokens   int64  `json:"inputTokens,omitempty"`
	OutputTokens  int64  `json:"outputTokens,omitempty"`
	EstimatedCost string `json:"estimatedCost"`
	Currency      string `json:"currency"`
}

// CostEntry represents one task-level cost ledger row without LLM proxy fields.
type CostEntry struct {
	EntryID      string
	WorkspaceID  string
	ProjectID    string
	TaskID       string
	AttemptID    string
	AgentID      string
	ModelProfile string
	InputTokens  int64
	OutputTokens int64
	Amount       string
	Currency     string
	Source       string
	CreatedAt    time.Time
}

// CostSummary aggregates ledger entries per currency for a workspace or project.
type CostSummary struct {
	Currency     string
	TotalAmount  string
	InputTokens  int64
	OutputTokens int64
	EntryCount   int64
}

// ParseUsageExtension extracts and validates the optional usage/v1 metadata object.
func ParseUsageExtension(metadata map[string]any) (*UsageReport, bool, error) {
	if len(metadata) == 0 {
		return nil, false, nil
	}
	raw, ok := metadata[UsageExtURI]
	if !ok || raw == nil {
		return nil, false, nil
	}
	var report UsageReport
	switch v := raw.(type) {
	case UsageReport:
		report = v
	case *UsageReport:
		if v == nil {
			return nil, false, nil
		}
		report = *v
	default:
		b, err := json.Marshal(raw)
		if err != nil {
			return nil, true, fmt.Errorf("%w: invalid usage extension", ErrInvalid)
		}
		if err := json.Unmarshal(b, &report); err != nil {
			return nil, true, fmt.Errorf("%w: invalid usage extension", ErrInvalid)
		}
	}
	if err := validateUsageReport(report); err != nil {
		return nil, true, err
	}
	return &report, true, nil
}

func validateUsageReport(r UsageReport) error {
	if r.InputTokens < 0 || r.OutputTokens < 0 {
		return fmt.Errorf("%w: negative token count", ErrInvalid)
	}
	if !decimal.MatchString(r.EstimatedCost) {
		return fmt.Errorf("%w: invalid estimatedCost", ErrInvalid)
	}
	if strings.TrimSpace(r.Currency) == "" {
		return fmt.Errorf("%w: missing currency", ErrInvalid)
	}
	return nil
}

// RecordUsageLedger idempotently records an upstream usage/v1 summary into billing_cost_ledger.
func (s *Store) RecordUsageLedger(ctx context.Context, t Task, agentID, attemptID string, report UsageReport) error {
	if s == nil || s.pool == nil || t.WorkspaceID == "" || t.ProjectID == "" || t.TaskID == "" {
		return ErrInvalid
	}
	if err := validateUsageReport(report); err != nil {
		return err
	}
	return insertUsageLedger(ctx, s.pool, t, agentID, attemptID, report)
}

// ReconcileUsage settles an open reservation (when present) and idempotently records usage/v1.
func (s *Store) ReconcileUsage(ctx context.Context, r Reservation, agentID, attemptID string, report UsageReport) error {
	if s == nil || s.pool == nil || r.WorkspaceID == "" || r.ProjectID == "" || r.TaskID == "" {
		return ErrInvalid
	}
	if err := validateUsageReport(report); err != nil {
		return err
	}
	return database.WithTx(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if r.ID != "" {
			if err := settleTx(ctx, tx, r, report.EstimatedCost); err != nil {
				return err
			}
		}
		return insertUsageLedger(ctx, tx, r.Task, agentID, attemptID, report)
	})
}

type execer interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func insertUsageLedger(ctx context.Context, db execer, t Task, agentID, attemptID string, r UsageReport) error {
	_, err := db.Exec(ctx, `INSERT INTO billing_cost_ledger
 (entry_id,workspace_id,project_id,task_id,attempt_id,agent_id,model_profile,input_tokens,output_tokens,amount,currency,source)
 VALUES ($1,$2,$3,$4,$5,nullif($6,''),nullif($7,''),$8,$9,$10::text::numeric,$11,'usage_ext')
 ON CONFLICT (workspace_id,project_id,task_id,attempt_id,source) DO NOTHING`,
		newID(), t.WorkspaceID, t.ProjectID, t.TaskID, attemptID, agentID, r.ModelProfile, r.InputTokens, r.OutputTokens, r.EstimatedCost, r.Currency)
	return err
}

// ListCostLedger returns paginated cost ledger entries for a workspace or project.
func (s *Store) ListCostLedger(ctx context.Context, workspaceID, projectID string, limit, offset int) ([]CostEntry, error) {
	if s == nil || s.pool == nil || workspaceID == "" || limit < 0 || offset < 0 {
		return nil, ErrInvalid
	}
	if limit == 0 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `SELECT entry_id,workspace_id,project_id,task_id,attempt_id,
 coalesce(agent_id,''),coalesce(model_profile,''),coalesce(input_tokens,0),coalesce(output_tokens,0),
 amount::text,currency,source,created_at
 FROM billing_cost_ledger
 WHERE workspace_id=$1 AND ($2='' OR project_id=$2)
 ORDER BY created_at DESC,entry_id DESC LIMIT $3 OFFSET $4`, workspaceID, projectID, limit, offset)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[CostEntry])
}

// GetCostSummary aggregates cost ledger totals per currency for a workspace or project.
func (s *Store) GetCostSummary(ctx context.Context, workspaceID, projectID string) ([]CostSummary, error) {
	if s == nil || s.pool == nil || workspaceID == "" {
		return nil, ErrInvalid
	}
	rows, err := s.pool.Query(ctx, `SELECT currency,sum(amount)::text,
 coalesce(sum(input_tokens),0)::bigint,coalesce(sum(output_tokens),0)::bigint,count(*)::bigint
 FROM billing_cost_ledger
 WHERE workspace_id=$1 AND ($2='' OR project_id=$2)
 GROUP BY currency ORDER BY currency`, workspaceID, projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[CostSummary])
}
