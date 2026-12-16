package integration

import "testing"

// Keep A1 queued across both transfers. The projection and alias are reused
// in A3, but a new consumer, policy revision and price must not alter A1.
func TestSP4ExecutionReturn(t *testing.T) {
	f := newSPExecutionFixture(t)
	sp4Target(t, f)
	p := f.create(t, "return-execution")
	sp4Price(t, f, 1000)
	f.enable(t, p, "writer")
	writer := func() availabilityAgent {
		return f.state(t, p, "PARTIALLY_AVAILABLE", 1, 1, "writer", "reviewer")["writer"]
	}
	first := writer()
	a1 := f.send(t, p, first, "same-message")
	spToggle(t, f.owner, p, "", false)
	f.workers[p.id].want(t, 204, "POST", "/v1/nodes/"+spWorker(p)+"/claim", object{"request_id": "paused", "task_id": a1})
	spToggle(t, f.owner, p, "", true)
	sp4Move(t, f, p, workspace, otherWorkspace)
	sp4Move(t, f, p, otherWorkspace, workspace)
	sp4Price(t, f, 250)
	node := sp4Prepare(t, f, p, workspace)
	f.reject(t, p, first, "stale-pin")
	current := writer()
	a3 := f.send(t, p, current, "same-message")
	if a1 == a3 {
		t.Fatal("replayed another epoch's message")
	}
	work := claimFixtureTask(t, node, sp4Worker(p, 3), a3)
	finishFixtureTask(t, node, sp4Worker(p, 3), work, "succeeded")
	f.finish(t, p, a1)
	f.checkCounts(t, p, spExecutionCounts{Tasks: 2, Dispatches: 2, Receipts: 2})
	var ok bool
	err := f.db.QueryRowContext(t.Context(), `SELECT count(DISTINCT t.consumer_id)=2 AND
 bool_and((t.id=$1 AND t.subproject_epoch=1 AND c.amount_minor=1000) OR
 (t.id=$2 AND t.subproject_epoch=3 AND c.amount_minor=250))
 FROM gateway_tasks t JOIN gateway_task_charges c ON c.task_id=t.id WHERE t.id IN ($1,$2)`, a1, a3).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("wrong epoch, consumer or price: %v", err)
	}
}
