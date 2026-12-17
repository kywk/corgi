package integration

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/gateway"
)

func TestSP6AC18LastSlot(t *testing.T) {
	f := newSPExecutionFixture(t)
	sp4Price(t, f, 1000)
	pool := sp6Source(f, "parent", f.parent.id)
	pool.put(t, "hard", 10000, 0)
	var children [3]project
	var pins [3]availabilityAgent
	var limits [3]sp6Budget
	for i, limit := range []int{3000, 5000, 5000} {
		p := f.create(t, fmt.Sprintf("slot-%d", i))
		f.enable(t, p, "writer")
		children[i], pins[i] = p, sp6Pin(t, f, p)
		limits[i] = sp6Source(f, "child", p.id)
		limits[i].put(t, "hard", limit, 0)
	}
	// Both contenders have 2,000 left locally. The pool has 1,000 left
	// only if the queued ninth task counts alongside the eight paid tasks.
	for i, p := range children {
		for n := 0; n < 3; n++ {
			id := f.send(t, p, pins[i], fmt.Sprintf("seed-%d-%d", i, n))
			if i == 2 && n == 2 {
				continue
			}
			j := sp4Job{workspace, 1, 1000, pins[i], id, f.workers[p.id]}
			j.run(t, f, p, "succeeded")
		}
		if i == 0 {
			sp6Reject(t, f, p, pins[i], "child-full", 409, "task_budget_exhausted")
			limits[i].totals(t, 3000, 0, "hard_limit_reached")
		}
	}
	pool.totals(t, 8000, 1000, "normal")
	winner := sp6Race(t, f, children, pins)
	pool.totals(t, 8000, 2000, "hard_limit_reached")
	for i := 1; i <= 2; i++ {
		settled := 3000
		if i == 2 {
			settled = 2000
		}
		total := 3000
		if i == winner {
			total += 1000
		}
		limits[i].totals(t, settled, total-settled, "normal")
	}
	sp4Totals(t, f, 10, 8, 0, 8, 8000)
}

// Hold both child rows until both HTTP requests are blocked, directly
// or through one another. This also works if they share a key lock.
func sp6Race(t *testing.T, f *spExecutionFixture, children [3]project, pins [3]availabilityAgent) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	gate, err := f.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Rollback()
	var pid int
	for _, p := range children[1:] {
		if err := gate.QueryRowContext(ctx, "SELECT pg_backend_pid() FROM gateway_subprojects WHERE project_id=$1 FOR UPDATE", p.id).Scan(&pid); err != nil {
			t.Fatal(err)
		}
	}
	type result struct {
		i   int
		r   response
		err error
	}
	done := make(chan result, 2)
	for i := 1; i <= 2; i++ {
		go func() {
			r, err := f.caller.request(ctx, "POST", spRoot(children[i])+"/messages:send", spMessage(pins[i], fmt.Sprintf("last-%d", i)))
			done <- result{i, r, err}
		}()
	}
	for {
		select {
		case early := <-done:
			t.Fatalf("child %d exited before barrier HTTP %d err=%v", early.i, early.r.status, early.err)
		default:
		}
		var count int
		if err := f.db.QueryRowContext(ctx, `WITH RECURSIVE waiting(pid) AS (
 SELECT $1::int UNION SELECT a.pid FROM pg_stat_activity a JOIN waiting w ON w.pid=ANY(pg_blocking_pids(a.pid))
 WHERE a.datname=current_database() AND a.wait_event_type='Lock')
 SELECT count(*)-1 FROM waiting`, pid).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count >= 2 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if err := gate.Commit(); err != nil {
		t.Fatal(err)
	}
	first, second := <-done, <-done
	if first.err != nil || second.err != nil {
		t.Fatalf("race: %v, %v", first.err, second.err)
	}
	if first.r.status != 200 {
		first, second = second, first
	}
	expect(t, "winner", first.r.status, 200)
	expect(t, "loser", second.r.status, 409)
	expect(t, "last slot", readJSON[struct{ Error struct{ Code string } }](t, second.r).Error.Code, "task_budget_exhausted")
	id := readJSON[struct{ TaskID string }](t, first.r).TaskID
	expect(t, "replay at limit", f.send(t, children[first.i], pins[first.i], fmt.Sprintf("last-%d", first.i)), id)
	return first.i
}

func TestSP6AC18Transfer(t *testing.T) {
	f := newSPExecutionFixture(t)
	sp4Target(t, f)
	p := f.create(t, "transfer")
	sp4Price(t, f, 1000)
	f.enable(t, p, "writer")
	pool := sp6Source(f, "parent", f.parent.id)
	key := sp6Source(f, "key", f.lineage)
	source := sp6Source(f, "workspace", workspace)
	local := sp6Source(f, "child", p.id)
	pool.put(t, "hard", 1500, 0)
	key.put(t, "hard", 1499, 0)
	source.put(t, "hard", 1000, 0)
	local.put(t, "hard", 1000, 0)
	old := sp6Pin(t, f, p)
	a := sp4Job{workspace, 1, 1000, old, f.send(t, p, old, "billable"), f.workers[p.id]}
	sp4Move(t, f, p, workspace, otherWorkspace)
	sp4Price(t, f, 500)
	worker := sp4Prepare(t, f, p, otherWorkspace)
	pin := sp6Pin(t, f, p)
	target := f.h.admin
	target.actor = "fixture-target"
	remote := sp6Budget{target, otherWorkspace, "child", p.id, "day", priceCurrency}
	destination := sp6Budget{target, otherWorkspace, "workspace", otherWorkspace, "day", priceCurrency}
	remote.put(t, "hard", 1500, 0)
	destination.put(t, "hard", 1500, 0)
	remote.totals(t, 0, 0, "normal")
	sp6Reject(t, f, p, pin, "billable", 409, "task_budget_exhausted")
	key.totals(t, 0, 1000, "normal")
	remote.totals(t, 0, 0, "normal")
	key.put(t, "hard", 2000, 1)
	b := sp4Job{otherWorkspace, 2, 500, pin, f.send(t, p, pin, "billable"), worker}
	pool.totals(t, 0, 1500, "hard_limit_reached")
	key.totals(t, 0, 1500, "normal")
	sp6Reject(t, f, p, pin, "over-remote", 409, "task_budget_exhausted")
	b.run(t, f, p, "succeeded")
	b.retry(t, f, p, "billable")
	pool.totals(t, 500, 1000, "hard_limit_reached")
	local.totals(t, 0, 1000, "hard_limit_reached")
	a.run(t, f, p, "succeeded")
	pool.totals(t, 1500, 0, "hard_limit_reached")
	key.totals(t, 1500, 0, "normal")
	for _, budget := range []sp6Budget{source, local} {
		budget.totals(t, 1000, 0, "hard_limit_reached")
	}
	for _, budget := range []sp6Budget{destination, remote} {
		budget.totals(t, 500, 0, "normal")
	}
	a.cost(t, f, p)
	b.cost(t, f, p)
	sp4Totals(t, f, 2, 2, 0, 2, 1500)
}

func TestSP6AC18LateReceipt(t *testing.T) {
	f := newSPExecutionFixture(t)
	// Keep the lease valid while only the finishing Gateway advances to
	// next month. No changes to database timestamps or the system clock.
	f.h.cfg.LeaseTTL = 32 * 24 * time.Hour
	p := f.create(t, "late")
	f.enable(t, p, "writer")
	pin := sp6Pin(t, f, p)
	day := sp6Source(f, "parent", f.parent.id)
	month := day
	month.period = "month"
	day.put(t, "hard", priceMinor, 0)
	month.put(t, "hard", priceMinor, 0)
	accepted := time.Now().UTC()
	next := time.Date(accepted.Year(), accepted.Month()+1, 1, 0, 0, 1, 0, time.UTC)
	id := f.send(t, p, pin, "late")
	node := spWorker(p)
	worker := f.workers[p.id]
	work := claimFixtureTask(t, worker, node, id)
	if !work.ExpiresAt.After(next) {
		t.Fatalf("lease expires %v before settlement %v", work.ExpiresAt, next)
	}
	for _, b := range []sp6Budget{day, month} {
		b.at(t, accepted, 0, priceMinor, "hard_limit_reached")
	}
	cfg := f.h.cfg
	cfg.BootstrapToken = rand.Text()
	admin := gateway.AdminConfig{AgentResourcePolicyHostApprovals: f.hosts}
	app, err := gateway.OpenWithClock(t.Context(), cfg, admin, func() time.Time { return next })
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	server := httptest.NewServer(app.Handler())
	defer server.Close()
	worker.base = server.URL
	// Provider availability expires after 60 seconds, independently of the node lease.
	f.renewProviderAt(server.URL)
	for i := range 2 {
		var status, reason string
		if err := f.db.QueryRowContext(t.Context(), "SELECT status,coalesce(reason_code,'') FROM gateway_tasks WHERE id=$1", id).Scan(&status, &reason); err != nil {
			t.Fatal(err)
		}
		t.Logf("finish %d status=%s reason=%s expiry=%s", i, status, reason, work.ExpiresAt)
		finishFixtureTask(t, worker, node, work, "succeeded")
		for _, b := range []sp6Budget{day, month} {
			b.at(t, accepted, priceMinor, 0, "hard_limit_reached")
			b.at(t, next, 0, 0, "normal")
		}
	}
	sp4Totals(t, f, 1, 1, 0, 1, priceMinor)
}
