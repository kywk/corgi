package gateway

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lib/pq"
)

func TestTaskBudgetParallelAndFallback(t *testing.T) {
	f, _, db, key, source := pw06Setup(newPostgresFixture(t), 2, 10)
	scope := source.scope
	for _, ref := range source.fixture.Bindings {
		seedConsumerModel(t, db, scope.WorkspaceID, ProviderModelRef{ProviderID: ref.Provider, ModelID: ref.Model})
	}
	source.seedAgents(f, db)
	g := pw06Gateway(f, source)
	req := source.fixture.Submissions["group-fallback"].Request
	prepareDispatchBinding(t, g, key.Token, req)
	releaseExec(t, db, `INSERT INTO gateway_task_budgets VALUES
 ($1,'parent',$2,'month','TWD','hard',100,1,now()),
 ($1,'workspace',$1,'day','USD','shadow',0,1,now())`, scope.WorkspaceID, scope.ProjectID)
	// Exercise admission without the Gateway-wide scheduler lock.
	ctx := context.WithValue(t.Context(), lockFreeKey{}, true)
	type result struct {
		id, submission string
		err            error
	}
	results := make(chan result, 2)
	for _, name := range []string{"first", "second"} {
		go func(r WorkbenchTaskSubmission) {
			r.IdempotencyKey = name
			id, err := pw06Enqueue(ctx, g, key.Token, r)
			results <- result{id, name, err}
		}(req)
	}
	winner, loser := <-results, <-results
	if winner.err != nil {
		winner, loser = loser, winner
	}
	if winner.err != nil || loser.err != errTaskBudgetExhausted {
		t.Fatalf("admissions: %+v %+v", winner, loser)
	}
	req.IdempotencyKey = winner.submission
	if id, err := pw06Enqueue(ctx, g, key.Token, req); err != nil || id != winner.id {
		t.Fatalf("replay: %q %v", id, err)
	}
	advance := func(want bool) {
		t.Helper()
		if err := g.evaluationTx(ctx, func(op *operation) error {
			task, err := op.task(winner.id)
			if err != nil {
				return err
			}
			d, err := op.workbenchDispatchState(task.ID)
			if err != nil {
				return err
			}
			ok, err := op.advanceWorkbenchCandidate(task, d, 0, nil)
			if err == nil && ok != want {
				t.Fatalf("advanced=%v, want %v", ok, want)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	advance(false)
	releaseExec(t, db, "UPDATE gateway_task_budgets SET limit_minor=101 WHERE scope='parent'")
	advance(true)
	if err := g.evaluationTx(ctx, func(op *operation) error {
		task, err := op.task(winner.id)
		if err != nil {
			return err
		}
		from, before := (costBudget{Period: "month"}).window(task.CreatedAt)
		for _, s := range []feeSubject{{scope.WorkspaceID, "parent", scope.ProjectID}, {scope.WorkspaceID, "workspace", scope.WorkspaceID}, {scope.WorkspaceID, "key", task.keyLineageID}} {
			settled, reserved, unknown, err := op.taskBudgetUsage(s.workspace, s.scope, s.subject, "TWD", from, before)
			if err != nil || settled != 0 || reserved != 101 || unknown {
				t.Fatalf("%v: %d %d %v %v", s, settled, reserved, unknown, err)
			}
		}
		_, err = op.cancel(task.Task)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	req.IdempotencyKey = loser.submission
	id, err := pw06Enqueue(ctx, g, key.Token, req)
	if err != nil {
		t.Fatal(err)
	}
	// A late, replayed receipt replaces the original reservation in its
	// acceptance period without taking capacity in the next period.
	if err := g.evaluationTx(ctx, func(op *operation) error {
		task, err := op.task(id)
		if err != nil {
			return err
		}
		from, before := (costBudget{Period: "month"}).window(task.CreatedAt)
		op.now = before
		if _, err = op.exec("UPDATE gateway_tasks SET status='succeeded',updated_at=$2 WHERE id=$1", id, op.now); err != nil {
			return err
		}
		for range 2 {
			if err := op.chargeTask(task); err != nil {
				return err
			}
		}
		for _, want := range []int64{100, 0} {
			settled, reserved, unknown, err := op.taskBudgetUsage(scope.WorkspaceID, "parent", scope.ProjectID, "TWD", from, before)
			if err != nil || settled != want || reserved != 0 || unknown {
				t.Fatalf("period %v: %d %d %v %v", from, settled, reserved, unknown, err)
			}
			from, before = before, before.AddDate(0, 1, 0)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestTaskBudgetRemote(t *testing.T) {
	g, enqueue, _ := remoteFixture(t)
	releaseExec(t, g.db, `UPDATE gateway_company_agents SET pricing_kind='fixed',price_amount_minor=12,price_currency='TWD';
 INSERT INTO gateway_task_budgets VALUES ('w','workspace','w','day','USD','hard',12,1,now())`)
	enqueue("remote")
	reserve := func(op *operation) error { return op.reserveRemoteTask("remote") }
	if err := g.remoteTransaction(t.Context(), reserve); err != errTaskPriceUnavailable {
		t.Fatalf("currency: %v", err)
	}
	releaseExec(t, g.db, "UPDATE gateway_task_budgets SET currency='TWD'")
	if err := g.remoteTransaction(t.Context(), reserve); err != nil {
		t.Fatal(err)
	}
	if err := g.remoteTransaction(t.Context(), reserve); err != nil {
		t.Fatal(err)
	}
	releaseExec(t, g.db, "UPDATE gateway_tasks SET reconciliation_pending=true WHERE id='remote'")
	if err := g.remoteTransaction(t.Context(), func(op *operation) error {
		var at time.Time
		if err := op.row("SELECT created_at FROM gateway_tasks WHERE id='remote'").Scan(&at); err != nil {
			return err
		}
		from, before := (costBudget{Period: "day"}).window(at)
		check := func(currency string, want int64, unknown bool) {
			t.Helper()
			settled, reserved, unpriced, err := op.taskBudgetUsage("w", "workspace", "w", currency, from, before)
			if err != nil || settled != 0 || reserved != want || unpriced != unknown {
				t.Fatalf("%s: %d %d %v %v", currency, settled, reserved, unpriced, err)
			}
		}
		check("TWD", 12, false)
		check("USD", 0, true)
		if err := op.checkTaskFee("remote", AgentPricing{}); err != errTaskPriceUnavailable {
			t.Fatalf("missing: %v", err)
		}
		if err := op.checkTaskFee("remote", AgentPricing{"fixed", 13, "TWD"}); err != errTaskBudgetExhausted {
			t.Fatalf("fallback: %v", err)
		}
		if _, err := op.exec("UPDATE gateway_tasks SET reconciliation_pending=false,status='failed' WHERE id='remote'"); err != nil {
			return err
		}
		check("TWD", 0, false)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestTaskBudgetFirstSettingLock(t *testing.T) {
	g, enqueue, _ := remoteFixture(t)
	enqueue("queued")
	tx, err := g.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	writer := operation{ctx: t.Context(), tx: tx}
	if err := writer.lockTaskBudget("w", "parent", projectA, "month", "USD"); err != nil {
		t.Fatal(err)
	}
	err = g.remoteTransaction(t.Context(), func(op *operation) error {
		if _, err := op.exec("SET LOCAL lock_timeout='200ms'"); err != nil {
			return err
		}
		return op.checkTaskFee("queued", AgentPricing{"fixed", 1, "TWD"})
	})
	var lockErr *pq.Error
	if !errors.As(err, &lockErr) || lockErr.Code != "55P03" {
		t.Fatalf("expected lock timeout, got %v", err)
	}
}
