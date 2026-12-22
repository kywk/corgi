package billing

import (
	"testing"
	"time"

	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/testdb"
)

func TestListCostsReportsBudgets(t *testing.T) {
	ctx := t.Context()
	db, err := database.Open(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	seedBillingFixture(t, ctx, db)
	store, _ := New(db, make([]byte, 32))
	filter := CostFilter{WorkspaceIDs: []string{"w"}, ProjectID: "p1"}

	in := CostBudgetInput{WorkspaceID: "w", ProjectID: "p1", Currency: "USD", Period: "month", Mode: "hard", WarningMicros: "50000000", LimitMicros: "100000000"}
	if _, err := store.PutCostBudget(ctx, in); err != nil {
		t.Fatal(err)
	}
	other := CostBudgetInput{WorkspaceID: "w", ProjectID: "p2", Currency: "USD", Period: "day", Mode: "shadow", WarningMicros: "0", LimitMicros: "1"}
	if _, err := store.PutCostBudget(ctx, other); err != nil {
		t.Fatal(err)
	}
	task := Task{WorkspaceID: "w", ProjectID: "p1", TaskID: "task-1"}
	settled, err := store.Reserve(ctx, task, "k1", "30", "USD", time.Now().UTC().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Settle(ctx, settled, "20.5"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Reserve(ctx, task, "k1", "40", "USD", time.Now().UTC().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	page, err := store.ListCosts(ctx, filter)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Budgets) != 1 {
		t.Fatalf("budgets = %+v", page.Budgets)
	}
	got := page.Budgets[0]
	if got.Period != "month" || got.Mode != "hard" || got.Version != 1 || got.LimitMicros != "100000000" ||
		got.EstimatedCostMicros != "20500000" || got.HeldMicros != "40000000" || got.Status != "warning" {
		t.Fatalf("budget = %+v", got)
	}

	// The listed version is what an update must present.
	in.ExpectedVersion, in.LimitMicros = got.Version, "60000000"
	if _, err := store.PutCostBudget(ctx, in); err != nil {
		t.Fatal(err)
	}
	if page, err = store.ListCosts(ctx, filter); err != nil || page.Budgets[0].Status != "hard_limit_reached" || page.Budgets[0].Version != 2 {
		t.Fatalf("budgets = %+v, err=%v", page.Budgets, err)
	}
}
