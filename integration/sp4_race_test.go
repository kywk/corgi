package integration

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/whippet/corgi/runtime"
)

func TestSP4RaceAC16(t *testing.T) {
	for _, order := range []string{"send-first", "transfer-first"} {
		t.Run(order, func(t *testing.T) {
			f := newSPExecutionFixture(t)
			sp4Target(t, f)
			p := f.create(t, "race")
			sp4Price(t, f, 1000)
			f.enable(t, p, "writer")
			writer := func() availabilityAgent {
				return f.state(t, p, "PARTIALLY_AVAILABLE", 1, 1, "writer", "reviewer")["writer"]
			}
			old := writer()
			a := sp4Job{workspace, 1, 1000, old, "", f.workers[p.id]}
			// Both runs must retain exactly one old job. In the second run the
			// competing message has a fresh ID so it cannot hit a replay cache.
			message := "billable"
			if order == "transfer-first" {
				a.id = f.send(t, p, old, message)
				message = "racing-stale"
			}
			sent := sp4Race(t, f, p, old, message, order == "transfer-first")
			if order == "send-first" {
				a.id = sent
			}
			a.check(t, f, p, "queued")
			sp4Totals(t, f, 1, 0, 0, 0, 0)
			f.state(t, p, "PENDING_CONFIGURATION", 0, 0, "writer", "reviewer")
			reject := func(label string, pin availabilityAgent) {
				before := sp4Effects(t, f)
				wantError(t, f.caller, 409, "agent_not_configured", "POST", spRoot(p)+"/messages:send", spMessage(pin, label))
				expect(t, "stale send effects", sp4Effects(t, f), before)
				t.Logf("%s rejected HTTP 409 agent_not_configured, unchanged %+v", label, before)
			}
			reject("before-approval", old)
			sp4Price(t, f, 500)
			worker := sp4Prepare(t, f, p, otherWorkspace)
			current := writer()
			if current.BindingID == old.BindingID {
				t.Fatal("reused A1 binding")
			}
			reject("after-approval", old)
			// The same message ID belongs to a new local consumer in B2.
			b := sp4Job{otherWorkspace, 2, 500, current, f.send(t, p, current, "billable"), worker}
			if b.id == a.id {
				t.Fatal("B2 replayed A1 task")
			}
			b.check(t, f, p, "queued")
			sp4Totals(t, f, 2, 0, 0, 0, 0)
			b.run(t, f, p, "succeeded")
			sp4Totals(t, f, 2, 1, 0, 1, 500)
			b.retry(t, f, p, "billable")
			a.check(t, f, p, "queued")
			a.run(t, f, p, "succeeded")
			sp4Totals(t, f, 2, 2, 0, 2, 1500)
			for i, status := range []string{"failed", "cancelled"} {
				job := b
				job.id = f.send(t, p, current, status)
				job.run(t, f, p, status)
				sp4Totals(t, f, 3+i, 3+i, 0, 2, 1500)
				job.retry(t, f, p, status)
			}
			sp4Move(t, f, p, otherWorkspace, workspace)
			reject("returned-a1", old)
			reject("returned-b2", current)
			sp4RaceHistory(t, f, p)
			a.cost(t, f, p)
			b.cost(t, f, p)
			a.check(t, f, p, "succeeded")
			b.check(t, f, p, "succeeded")
			sp4Totals(t, f, 4, 4, 0, 2, 1500)
		})
	}
}

// Hold only the child row. The first transaction must block on this
// backend. The second can wait on either the tuple or a lock held by
// the first (e.g. the parent). Never infer ordering from HTTP timing.
func sp4Race(t *testing.T, f *spExecutionFixture, p project, pin availabilityAgent, message string, transferFirst bool) string {
	t.Helper()
	path := projectPath(workspace, p.id) + "/transfers"
	source := f.h.admin
	source.actor = "fixture-source"
	preview := readJSON[struct{ Epoch, Revision int }](t, source.want(t, 200, "GET", path, nil))
	expect(t, "source epoch", preview.Epoch, 1)
	apply := spControlCase{Headers: map[string]string{"Idempotency-Key": "move-" + p.id}, Body: object{
		"targetWorkspaceId": otherWorkspace, "reason": "race", "epoch": preview.Epoch, "revision": preview.Revision, "acceptImmediately": false}}
	pending := apply.post(t, source, path, 200, "")
	spCheckFields(t, pending, object{"status": "pending", "epoch": float64(1), "revision": float64(preview.Revision)})
	id, _ := pending["transferId"].(string)
	if id == "" {
		t.Fatal("missing pending transfer ID")
	}
	target := openHarness(t, f.h.cfg, "", f.hosts...).admin
	target.actor = "fixture-target"
	accept := "/v1/admin/workspaces/" + otherWorkspace + "/transfers/" + id + "/accept"
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	gate, err := f.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Rollback()
	var pid int
	if err := gate.QueryRowContext(ctx, "SELECT pg_backend_pid() FROM gateway_subprojects WHERE project_id=$1 FOR UPDATE", p.id).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	type result struct {
		response
		err error
	}
	send, move := make(chan result, 1), make(chan result, 1)
	start := func(transfer bool, first int) int {
		t.Helper()
		dest, client, url, body := send, f.caller, spRoot(p)+"/messages:send", spMessage(pin, message)
		if transfer {
			dest, client, url, body = move, target, accept, object{"epoch": 1, "revision": preview.Revision, "reason": "accept race"}
		}
		go func() {
			r, err := client.request(ctx, "POST", url, body)
			dest <- result{r, err}
		}()
		for {
			select {
			case r := <-dest:
				t.Fatalf("transfer=%v exited before barrier HTTP %d err=%v", transfer, r.status, r.err)
			default:
			}
			var waiter int
			err := f.db.QueryRowContext(ctx, `SELECT coalesce(min(pid),0) FROM pg_stat_activity
 WHERE datname=current_database() AND pid<>$2 AND wait_event_type='Lock'
 AND pg_blocking_pids(pid) && ARRAY[$1::int,$2::int]`, pid, first).Scan(&waiter)
			if err != nil {
				t.Fatal(err)
			}
			if waiter != 0 {
				t.Logf("child=%s transfer=%s revision=%d gate=%d first=%d blocked=%d accepting=%v", p.id, id, preview.Revision, pid, first, waiter, transfer)
				return waiter
			}
		}
	}
	first := start(transferFirst, 0)
	start(!transferFirst, first)
	if err := gate.Commit(); err != nil {
		t.Fatal(err)
	}
	decision, sent := <-move, <-send
	if decision.err != nil || sent.err != nil {
		t.Fatalf("accept=%v send=%v", decision.err, sent.err)
	}
	t.Logf("accept HTTP %d, message=%s HTTP %d", decision.status, message, sent.status)
	expect(t, "accept", decision.status, 200)
	spCheckFields(t, readJSON[object](t, decision.response), object{"transferId": id, "status": "accepted", "projectId": p.id, "epoch": float64(1)})
	if transferFirst {
		expect(t, "stale HTTP", sent.status, 409)
		failure := readJSON[struct{ Error struct{ Code string } }](t, sent.response)
		expect(t, "stale pin", failure.Error.Code, "agent_not_configured")
		t.Logf("rejected %s", failure.Error.Code)
		return ""
	}
	expect(t, "accepted HTTP", sent.status, 200)
	return readJSON[struct{ TaskID string }](t, sent.response).TaskID
}

type sp4Job struct {
	w            string
	epoch, price int
	pin          availabilityAgent
	id           string
	worker       api
}

func (j sp4Job) retry(t *testing.T, f *spExecutionFixture, p project, message string) {
	t.Helper()
	before := sp4Effects(t, f)
	expect(t, "replayed task", f.send(t, p, j.pin, message), j.id)
	expect(t, "task retry effects", sp4Effects(t, f), before)
	t.Logf("message=%s replay task=%s unchanged %+v", message, j.id, before)
}

func (j sp4Job) run(t *testing.T, f *spExecutionFixture, p project, status string) {
	t.Helper()
	prior := sp4Effects(t, f)
	node := sp4Worker(p, j.epoch)
	work := claimFixtureTask(t, j.worker, node, j.id)
	expect(t, "workspace", work.WorkspaceID, j.w)
	expect(t, "project", work.ProjectID, p.id)
	expect(t, "model requests", work.ModelRequests, int64(1))
	replay := readJSON[struct{ Assignment runtime.Assignment }](t, j.worker.want(t, 200, "POST", "/v1/nodes/"+node+"/claim", object{"request_id": "claim-" + j.id, "task_id": j.id})).Assignment
	expect(t, "same claim", replay.AttemptID, work.AttemptID)
	expect(t, "same lease", replay.LeaseVersion, work.LeaseVersion)
	j.check(t, f, p, "running")
	sp4Totals(t, f, prior.Tasks, prior.Attempts+1, 1, prior.Charges, prior.Minor)
	if status == "cancelled" {
		f.caller.want(t, 200, "POST", p.httpPath("writer")+"/tasks/"+j.id+":cancel", object{})
		j.check(t, f, p, "cancelling")
	}
	path := "/v1/nodes/" + node + "/attempts/" + work.AttemptID + "/finish"
	body := object{"lease_version": work.LeaseVersion, "status": status, "reclaimed": true}
	if status == "succeeded" {
		expect(t, "published output", work.OutputRequired, true)
		body["output"] = `{"summary":"fixture result"}`
	}
	receipt := readJSON[object](t, j.worker.want(t, 200, "POST", path, body))
	spCheckFields(t, receipt, object{"task_id": j.id, "status": status})
	j.check(t, f, p, status)
	before := sp4Effects(t, f)
	again, err := j.worker.request(t.Context(), "POST", path, body)
	if err != nil {
		t.Fatal(err)
	}
	if again.status != 200 || !reflect.DeepEqual(receipt, readJSON[object](t, again)) {
		t.Errorf("finish replay task=%s HTTP %d, expected original receipt", j.id, again.status)
	}
	expect(t, "finish replay", sp4Effects(t, f), before)
	j.check(t, f, p, status)
	t.Logf("finish replay task=%s attempt=%s lease=%d status=%s HTTP %d", j.id, work.AttemptID, work.LeaseVersion, status, again.status)
}

func (j sp4Job) fee(status string) int {
	if status == "succeeded" {
		return j.price
	}
	return 0
}
