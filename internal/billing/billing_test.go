package billing

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/testdb"
)

func TestFourLayerBudget(t *testing.T) {
	for i, level := range []string{"workspace", "parent", "subproject", "key"} {
		t.Run(level, func(t *testing.T) {
			balances := make([]balance, 4)
			for j := range balances {
				balances[j] = balance{"100", "0", "0", "0", true}
			}
			balances[i] = balance{"1", "0.6", "0.1", "0", true}
			if err := checkBudget(balances, "0.3"); err != nil {
				t.Fatal(err)
			}
			if err := checkBudget(balances, "0.30000000000000001"); err != ErrBudget {
				t.Fatalf("over limit: %v", err)
			}
			// Reconcile a 0.3 estimate at 0.2. Only other holds count toward usage.
			balances[i].Held, balances[i].Replaced = "0.4", "0.3"
			if err := checkBudget(balances, "0.31"); err != ErrBudget {
				t.Fatalf("over settlement: %v", err)
			}
			if err := checkBudget(balances, "0.2"); err != nil {
				t.Fatal(err)
			}
			balances[i] = balance{"1", "0.8", "0.1", "0", true}
			if err := checkBudget(balances, "0.1"); err != nil {
				t.Fatal(err)
			}
			if err := checkBudget(balances, "0.11"); err != ErrBudget {
				t.Fatalf("after settlement: %v", err)
			}
		})
	}
}

func TestParseUsageExtension(t *testing.T) {
	tests := []struct {
		name     string
		metadata map[string]any
		wantOK   bool
		wantErr  bool
		want     *UsageReport
	}{
		{name: "nil metadata", wantOK: false},
		{name: "missing key", metadata: map[string]any{"other": 123}, wantOK: false},
		{name: "nil value", metadata: map[string]any{UsageExtURI: nil}, wantOK: false},
		{
			name: "valid full",
			metadata: map[string]any{
				UsageExtURI: map[string]any{
					"modelProfile": "claude-sonnet-4", "inputTokens": 1200, "outputTokens": 450,
					"estimatedCost": "0.0125", "currency": "USD",
				},
			},
			wantOK: true,
			want:   &UsageReport{ModelProfile: "claude-sonnet-4", InputTokens: new(int64(1200)), OutputTokens: new(int64(450)), EstimatedCost: "0.0125", Currency: "USD"},
		},
		{
			name:     "valid minimal zero cost",
			metadata: map[string]any{UsageExtURI: map[string]any{"estimatedCost": "0", "currency": "USD"}},
			wantOK:   true,
			want:     &UsageReport{EstimatedCost: "0", Currency: "USD"},
		},
		{name: "negative input tokens", metadata: map[string]any{UsageExtURI: map[string]any{"inputTokens": -1, "estimatedCost": "0.1", "currency": "USD"}}, wantOK: true, wantErr: true},
		{name: "negative output tokens", metadata: map[string]any{UsageExtURI: map[string]any{"outputTokens": -5, "estimatedCost": "0.1", "currency": "USD"}}, wantOK: true, wantErr: true},
		{name: "invalid decimal negative", metadata: map[string]any{UsageExtURI: map[string]any{"estimatedCost": "-0.1", "currency": "USD"}}, wantOK: true, wantErr: true},
		{name: "invalid decimal alpha", metadata: map[string]any{UsageExtURI: map[string]any{"estimatedCost": "abc", "currency": "USD"}}, wantOK: true, wantErr: true},
		{name: "invalid decimal leading dot", metadata: map[string]any{UsageExtURI: map[string]any{"estimatedCost": ".5", "currency": "USD"}}, wantOK: true, wantErr: true},
		{name: "non-string estimatedCost", metadata: map[string]any{UsageExtURI: map[string]any{"estimatedCost": 0.5, "currency": "USD"}}, wantOK: true, wantErr: true},
		{name: "missing currency", metadata: map[string]any{UsageExtURI: map[string]any{"estimatedCost": "0.5", "currency": "  "}}, wantOK: true, wantErr: true},
		{name: "non-object extension", metadata: map[string]any{UsageExtURI: "invalid"}, wantOK: true, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok, err := ParseUsageExtension(tc.metadata)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v (err=%v)", ok, tc.wantOK, err)
			}
			if tc.wantErr {
				if !errors.Is(err, ErrInvalid) {
					t.Fatalf("err = %v, want ErrInvalid", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if tc.want == nil && got != nil {
				t.Fatalf("got = %+v, want nil", got)
			}
			if tc.want != nil && !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func seedBillingFixture(t *testing.T, ctx context.Context, db *pgxpool.Pool) {
	t.Helper()
	stmts := []string{
		`INSERT INTO identity_workspaces (workspace_id, name) VALUES ('w', 'Workspace')`,
		`INSERT INTO catalog_projects (workspace_id, project_id, slug, name) VALUES ('w', 'p1', 'p1', 'P1'), ('w', 'p2', 'p2', 'P2')`,
		`INSERT INTO identity_access_clients (workspace_id, client_id, name) VALUES ('w', 'c1', 'Client 1')`,
		`INSERT INTO identity_project_grants (workspace_id, client_id, project_id) VALUES ('w', 'c1', 'p1'), ('w', 'c1', 'p2')`,
		`INSERT INTO identity_api_keys (workspace_id, client_id, key_id, key_hash) VALUES ('w', 'c1', 'k1', 'hash1')`,
		`INSERT INTO catalog_upstream_agents (workspace_id, project_id, agent_id, alias, name, connection_mode, role)
		 VALUES ('w', 'p1', 'a1', 'demo', 'Demo', 'outbound', 'worker'), ('w', 'p2', 'a2', 'demo2', 'Demo2', 'outbound', 'worker')`,
		`INSERT INTO catalog_published_targets (workspace_id, project_id, alias, agent_id)
		 VALUES ('w', 'p1', 'demo', 'a1'), ('w', 'p2', 'demo2', 'a2')`,
		`INSERT INTO catalog_publication_versions (workspace_id, project_id, alias, revision, agent_card)
		 VALUES ('w', 'p1', 'demo', 1, '{}'::jsonb), ('w', 'p2', 'demo2', 1, '{}'::jsonb)`,
		`INSERT INTO scheduler_contexts (workspace_id, project_id, client_id, tenant, context_id)
		 VALUES ('w', 'p1', 'c1', 't1', 'ctx1'), ('w', 'p2', 'c1', 't1', 'ctx2')`,
		`INSERT INTO scheduler_tasks (publication_project_id, workspace_id, project_id, task_id, client_id, tenant, context_id, alias, revision)
		 VALUES ('p1', 'w', 'p1', 'task-1', 'c1', 't1', 'ctx1', 'demo', 1),
		        ('p2', 'w', 'p2', 'task-2', 'c1', 't1', 'ctx2', 'demo2', 1)`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(ctx, stmt); err != nil {
			t.Fatalf("seed failed (%s): %v", stmt, err)
		}
	}
}

func TestUsageLedgerAndBudgetDB(t *testing.T) {
	ctx := t.Context()
	db, err := database.Open(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	seedBillingFixture(t, ctx, db)

	store, err := New(db, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	pol := BudgetPolicy{
		WorkspaceID: "w", PolicyID: "pol-ws", ProjectID: "p1", ClientID: "c1", KeyID: "k1",
		Amount: "10.0", Currency: "USD", Period: "month",
	}
	if err := store.PutBudgetPolicy(ctx, pol); err != nil {
		t.Fatal(err)
	}
	pol.Amount = "12.0"
	if err := store.PutBudgetPolicy(ctx, pol); err != nil {
		t.Fatal(err)
	}
	gotPol, err := store.GetBudgetPolicy(ctx, "w", "pol-ws")
	if err != nil || gotPol.Amount != "12.0" || gotPol.Mode != "hard" || gotPol.WarningAmount != "0" || gotPol.Version != 2 {
		t.Fatalf("GetBudgetPolicy = %+v, err=%v", gotPol, err)
	}
	policies, err := store.ListBudgetPolicies(ctx, "w", "p1")
	if err != nil || len(policies) != 1 {
		t.Fatalf("ListBudgetPolicies = %+v, err=%v", policies, err)
	}

	task1 := Task{WorkspaceID: "w", ProjectID: "p1", TaskID: "task-1"}
	task2 := Task{WorkspaceID: "w", ProjectID: "p2", TaskID: "task-2"}

	// RecordUsage idempotency on same (task_id, attempt_id, source) vs distinct attempt_id.
	rep1 := UsageReport{ModelProfile: "claude-sonnet-4", InputTokens: new(int64(100)), OutputTokens: new(int64(50)), EstimatedCost: "0.25", Currency: "USD"}
	recordUsage(t, db, task1, "a1", "att-1", rep1)
	recordUsage(t, db, task1, "a1", "att-1", rep1)
	rep2 := UsageReport{ModelProfile: "claude-sonnet-4", InputTokens: new(int64(200)), OutputTokens: new(int64(75)), EstimatedCost: "0.50", Currency: "USD"}
	recordUsage(t, db, task1, "a1", "att-2", rep2)
	rep3 := UsageReport{ModelProfile: "gpt-5", InputTokens: new(int64(300)), OutputTokens: new(int64(100)), EstimatedCost: "1.25", Currency: "EUR"}
	recordUsage(t, db, task2, "a2", "att-1", rep3)

	recordUsage(t, db, task1, "a1", "att-3", UsageReport{ModelProfile: "claude-sonnet-4", InputTokens: new(int64(10)), OutputTokens: new(int64(20)), EstimatedCost: "0.40", Currency: "USD"})
	relRes, err := store.Reserve(ctx, task1, "k1", "1.0", "USD", now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Release(ctx, relRes); err != nil {
		t.Fatal(err)
	}
	if err := store.Settle(ctx, relRes, "0.40"); !errors.Is(err, ErrReservation) {
		t.Fatalf("Settle after Release = %v, want ErrReservation", err)
	}

	// ListCostLedger filtering and pagination.
	p1Entries, err := store.ListCostLedger(ctx, "w", "p1", 2, 0)
	if err != nil || len(p1Entries) != 2 {
		t.Fatalf("ListCostLedger page 1 = %d entries, err=%v", len(p1Entries), err)
	}
	p1Next, err := store.ListCostLedger(ctx, "w", "p1", 2, 2)
	if err != nil || len(p1Next) != 1 {
		t.Fatalf("ListCostLedger page 2 = %d entries, err=%v", len(p1Next), err)
	}
	allEntries, err := store.ListCostLedger(ctx, "w", "", 10, 0)
	if err != nil || len(allEntries) != 4 {
		t.Fatalf("ListCostLedger all = %d entries, err=%v", len(allEntries), err)
	}

	// GetCostSummary aggregates per currency.
	summary, err := store.GetCostSummary(ctx, "w", "")
	if err != nil || len(summary) != 2 {
		t.Fatalf("GetCostSummary = %+v, err=%v", summary, err)
	}
	if summary[0].Currency != "EUR" || summary[0].TotalAmount != "1.25" || summary[0].EntryCount != 1 {
		t.Fatalf("EUR summary = %+v", summary[0])
	}
	if summary[1].Currency != "USD" || summary[1].TotalAmount != "1.15" || summary[1].EntryCount != 3 || summary[1].InputTokens != 310 || summary[1].OutputTokens != 145 {
		t.Fatalf("USD summary = %+v", summary[1])
	}
}

func TestListCostsPaginationTotals(t *testing.T) {
	ctx, db := t.Context(), (*pgxpool.Pool)(nil)
	var err error
	if db, err = database.Open(ctx, testdb.New(t)); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	seedBillingFixture(t, ctx, db)
	store, _ := New(db, make([]byte, 32))
	task1 := Task{WorkspaceID: "w", ProjectID: "p1", TaskID: "task-1"}
	task2 := Task{WorkspaceID: "w", ProjectID: "p2", TaskID: "task-2"}
	recordUsage(t, db, task1, "a1", "att-1", UsageReport{InputTokens: new(int64(100)), OutputTokens: new(int64(50)), EstimatedCost: "0.25", Currency: "USD"})
	recordUsage(t, db, task1, "a1", "att-2", UsageReport{InputTokens: new(int64(200)), OutputTokens: new(int64(75)), EstimatedCost: "0.50", Currency: "USD"})
	recordUsage(t, db, task2, "a2", "att-1", UsageReport{InputTokens: new(int64(300)), OutputTokens: new(int64(100)), EstimatedCost: "1.25", Currency: "EUR"})

	page, err := store.ListCosts(ctx, CostFilter{WorkspaceIDs: []string{"w"}, Limit: 1, Offset: 0})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Entries) != 1 || page.NextOffset == nil || *page.NextOffset != 1 {
		t.Fatalf("entries/nextOffset = %d / %v", len(page.Entries), page.NextOffset)
	}
	if len(page.Totals) != 2 || page.Totals[0].Currency != "EUR" || page.Totals[0].EstimatedCostMicros != "1250000" || page.Totals[0].EntryCount != 1 {
		t.Fatalf("EUR total = %+v", page.Totals)
	}
	if page.Totals[1].Currency != "USD" || page.Totals[1].EstimatedCostMicros != "750000" || page.Totals[1].InputTokens != "300" || page.Totals[1].OutputTokens != "125" || page.Totals[1].EntryCount != 2 {
		t.Fatalf("USD total = %+v", page.Totals[1])
	}
}

func TestTaskAndCostBudgetDB(t *testing.T) {
	ctx := t.Context()
	db, err := database.Open(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	seedBillingFixture(t, ctx, db)
	store, _ := New(db, make([]byte, 32))

	q := TaskBudgetQuery{WorkspaceID: "w", Scope: "parent", SubjectID: "p1", Period: "month", Currency: "USD"}
	empty, err := store.GetTaskBudget(ctx, q)
	if err != nil || empty.Mode != "none" || empty.Version != 0 {
		t.Fatalf("empty GetTaskBudget = %+v, err=%v", empty, err)
	}
	created, err := store.PutTaskBudget(ctx, TaskBudgetInput{
		WorkspaceID: "w", Scope: "parent", SubjectID: "p1", Period: "month", Currency: "USD",
		Mode: "hard", LimitMicros: "100000000", ExpectedVersion: 0, Reason: "init",
	})
	if err != nil || created.Version != 1 || created.Mode != "hard" || created.LimitMicros != "100000000" {
		t.Fatalf("PutTaskBudget create = %+v, err=%v", created, err)
	}
	if _, err := store.PutTaskBudget(ctx, TaskBudgetInput{
		WorkspaceID: "w", Scope: "parent", SubjectID: "p1", Period: "month", Currency: "USD",
		Mode: "shadow", LimitMicros: "200000000", ExpectedVersion: 0,
	}); !errors.Is(err, ErrReservation) || !errors.Is(err, ErrConflict) {
		t.Fatalf("stale v0 err = %v, want ErrReservation/ErrConflict", err)
	}
	task1 := Task{WorkspaceID: "w", ProjectID: "p1", TaskID: "task-1"}
	r1, err := store.Reserve(ctx, task1, "k1", "30", "USD", time.Now().UTC().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	r2, err := store.Reserve(ctx, task1, "k1", "40", "USD", time.Now().UTC().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Settle(ctx, r1, "25"); err != nil {
		t.Fatal(err)
	}
	_ = r2
	got, err := store.GetTaskBudget(ctx, q)
	if err != nil || got.SettledMicros != "25000000" || got.ReservedMicros != "40000000" || got.Version != 1 || got.Mode != "hard" {
		t.Fatalf("GetTaskBudget usage = %+v, err=%v", got, err)
	}
	updated, err := store.PutTaskBudget(ctx, TaskBudgetInput{
		WorkspaceID: "w", Scope: "parent", SubjectID: "p1", Period: "month", Currency: "USD",
		Mode: "shadow", LimitMicros: "200000000", ExpectedVersion: 1, Reason: "bump",
	})
	if err != nil || updated.Version != 2 || updated.Mode != "shadow" || updated.SettledMicros != "25000000" || updated.ReservedMicros != "40000000" {
		t.Fatalf("PutTaskBudget update = %+v, err=%v", updated, err)
	}
	cb, err := store.PutCostBudget(ctx, CostBudgetInput{
		WorkspaceID: "w", ProjectID: "p2", Currency: "EUR", ExpectedVersion: 0,
		Period: "day", Mode: "shadow", WarningMicros: "500", LimitMicros: "1000",
	})
	if err != nil || cb.Version != 1 || cb.Mode != "shadow" {
		t.Fatalf("PutCostBudget = %+v, err=%v", cb, err)
	}
	if _, err := store.PutCostBudget(ctx, CostBudgetInput{
		WorkspaceID: "w", ProjectID: "p2", Currency: "EUR", ExpectedVersion: 0,
		Period: "day", Mode: "hard", WarningMicros: "600", LimitMicros: "2000",
	}); !errors.Is(err, ErrReservation) {
		t.Fatalf("stale PutCostBudget err = %v, want ErrReservation", err)
	}
}

func recordUsage(t *testing.T, db *pgxpool.Pool, task Task, agentID, attemptID string, report UsageReport) {
	t.Helper()
	if err := pgx.BeginFunc(t.Context(), db, func(tx pgx.Tx) error {
		RecordUsage(t.Context(), tx, task, agentID, attemptID, report)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// PostgreSQL rejects these entries. The surrounding transaction must survive.
func TestRecordUsageKeepsTheTransaction(t *testing.T) {
	ctx := t.Context()
	db, err := database.Open(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	seedBillingFixture(t, ctx, db)
	task := Task{WorkspaceID: "w", ProjectID: "p1", TaskID: "task-1"}
	for name, report := range map[string]UsageReport{
		"nul byte": {ModelProfile: "a\x00b", EstimatedCost: "1", Currency: "USD"},
		"overflow": {EstimatedCost: strings.Repeat("9", 140000), Currency: "USD"},
		"invalid":  {EstimatedCost: "-1", Currency: "USD"},
	} {
		if err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `UPDATE scheduler_tasks SET version=version+1 WHERE task_id='task-1'`); err != nil {
				return err
			}
			RecordUsage(ctx, tx, task, "a1", name, report)
			return nil
		}); err != nil {
			t.Fatal(name, err)
		}
	}
	recordUsage(t, db, task, "a1", "zero", UsageReport{InputTokens: new(int64(0)), EstimatedCost: "0", Currency: "USD"})
	var version int64
	var input, output *int64
	if err := db.QueryRow(ctx, `SELECT t.version,u.input_tokens,u.output_tokens FROM scheduler_tasks t JOIN billing_cost_ledger u USING(workspace_id,project_id,task_id) WHERE t.task_id='task-1'`).
		Scan(&version, &input, &output); err != nil || version != 4 || input == nil || *input != 0 || output != nil {
		t.Fatal(version, input, output, err)
	}
}
