package billing

import (
	"errors"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/testdb"
)

// A budget keeps applying after its first day or month ends, and usage starts
// from zero in every window.
func TestBudgetRenewsEveryPeriod(t *testing.T) {
	ctx := t.Context()
	db, err := database.Open(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	seedBillingFixture(t, ctx, db)
	store, _ := New(db, make([]byte, 32))
	task := Task{WorkspaceID: "w", ProjectID: "p1", TaskID: "task-1"}
	expires := time.Now().Add(time.Hour)
	reserve := func(amount string) (Reservation, error) {
		return store.Reserve(ctx, task, "k1", amount, "USD", expires)
	}
	for _, period := range []string{"day", "month"} {
		if _, err := store.PutTaskBudget(ctx, TaskBudgetInput{
			WorkspaceID: "w", Scope: "parent", SubjectID: "p1", Period: period, Currency: "USD", Mode: "hard", LimitMicros: "10000000",
		}); err != nil {
			t.Fatal(err)
		}
	}
	held, err := reserve("8")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reserve("3"); !errors.Is(err, ErrBudget) {
		t.Fatalf("over the current window: %v", err)
	}

	// Move the first task to the previous month. It settles only now, yet its
	// cost belongs to the month in which it was accepted.
	month, _ := periodWindow("month", time.Now())
	if _, err := db.Exec(ctx, `UPDATE billing_budget_reservations SET created_at=$1`, month.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := store.Settle(ctx, held, "9"); err != nil {
		t.Fatal(err)
	}
	if _, err := reserve("10"); err != nil {
		t.Fatalf("a new window must start empty: %v", err)
	}
	for at, want := range map[time.Time][2]string{month.Add(-time.Hour): {"9000000", "0"}, time.Now(): {"0", "10000000"}} {
		got, err := store.GetTaskBudget(ctx, TaskBudgetQuery{WorkspaceID: "w", Scope: "parent", SubjectID: "p1", Period: "month", Currency: "USD", At: at})
		if err != nil || got.SettledMicros != want[0] || got.ReservedMicros != want[1] || at.Before(got.From) || !at.Before(got.Before) {
			t.Fatalf("at %v: %+v err=%v", at, got, err)
		}
	}
}

func TestShadowBudgetOnlyObserves(t *testing.T) {
	ctx := t.Context()
	db, err := database.Open(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	seedBillingFixture(t, ctx, db)
	store, _ := New(db, make([]byte, 32))
	in := CostBudgetInput{WorkspaceID: "w", ProjectID: "p1", Currency: "USD", Period: "month", Mode: "shadow", WarningMicros: "0", LimitMicros: "12500"}
	if _, err := store.PutCostBudget(ctx, in); err != nil {
		t.Fatal(err)
	}
	task, expires := Task{WorkspaceID: "w", ProjectID: "p1", TaskID: "task-1"}, time.Now().Add(time.Hour)
	// 12500 micros are exactly the 0.0125 USD an Agent would report.
	if _, err := store.Reserve(ctx, task, "k1", "0.0126", "USD", expires); err != nil {
		t.Fatalf("a shadow budget rejected a task: %v", err)
	}
	page, err := store.ListCosts(ctx, CostFilter{WorkspaceIDs: []string{"w"}})
	if err != nil || len(page.Budgets) != 1 || page.Budgets[0].HeldMicros != "12600" || page.Budgets[0].Status != "shadow_limit_reached" {
		t.Fatalf("budgets = %+v, err=%v", page.Budgets, err)
	}
	in.Mode, in.ExpectedVersion = "hard", 1
	if _, err := store.PutCostBudget(ctx, in); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Reserve(ctx, task, "k1", "0.0001", "USD", expires); !errors.Is(err, ErrBudget) {
		t.Fatalf("a hard budget accepted a task over the limit: %v", err)
	}
}
