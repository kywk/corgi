package integration

import (
	"net/url"
	"strconv"
	"testing"
	"time"
)

// AC18 uses only the public aggregate. SP4's independent database counters
// also catch a rejected request accidentally queued under another project.
type sp6Budget struct {
	admin                                       api
	workspace, scope, subject, period, currency string
}

func sp6Source(f *spExecutionFixture, scope, subject string) sp6Budget {
	return sp6Budget{f.owner, workspace, scope, subject, "day", priceCurrency}
}

func (b sp6Budget) path() string {
	return "/v1/admin/workspaces/" + b.workspace + "/task-budgets"
}

func (b sp6Budget) query(at time.Time) string {
	q := url.Values{"scope": {b.scope}, "subject_id": {b.subject}, "period": {b.period}, "currency": {b.currency}}
	if !at.IsZero() {
		q.Set("at", at.Format(time.RFC3339))
	}
	return b.path() + "?" + q.Encode()
}

func (b sp6Budget) body(mode string, limit, version int) object {
	return object{"scope": b.scope, "subject_id": b.subject, "period": b.period, "currency": b.currency,
		"mode": mode, "limit_minor": strconv.Itoa(limit), "expected_version": version, "reason": "AC18"}
}

func (b sp6Budget) check(t *testing.T, r response, at time.Time) object {
	t.Helper()
	row := readJSON[object](t, r)
	spCheckFields(t, row, object{"scope": b.scope, "subject_id": b.subject, "period": b.period, "currency": b.currency})
	expect(t, "aggregate fields", len(row), 12)
	if at.IsZero() {
		at = time.Now()
	}
	at = at.UTC()
	start := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 1)
	if b.period == "month" {
		start = start.AddDate(0, 0, 1-start.Day())
		end = start.AddDate(0, 1, 0)
	}
	for k, want := range map[string]time.Time{"from": start, "before": end} {
		raw, _ := row[k].(string)
		got, err := time.Parse(time.RFC3339, raw)
		if err != nil || !got.Equal(want) {
			t.Fatalf("%s %s=%q, want %s", b.scope, k, raw, want)
		}
	}
	return row
}

func (b sp6Budget) put(t *testing.T, mode string, limit, version int) {
	t.Helper()
	row := b.check(t, b.admin.want(t, 200, "PUT", b.path(), b.body(mode, limit, version)), time.Time{})
	spCheckFields(t, row, object{"mode": mode, "limit_minor": strconv.Itoa(limit), "version": float64(version + 1)})
}

func (b sp6Budget) totals(t *testing.T, settled, reserved int, state string) {
	t.Helper()
	b.at(t, time.Time{}, settled, reserved, state)
}

func (b sp6Budget) at(t *testing.T, at time.Time, settled, reserved int, state string) {
	t.Helper()
	row := b.check(t, b.admin.want(t, 200, "GET", b.query(at), nil), at)
	spCheckFields(t, row, object{"settled_minor": strconv.Itoa(settled), "reserved_minor": strconv.Itoa(reserved), "state": state})
}

func sp6Pin(t *testing.T, f *spExecutionFixture, p project) availabilityAgent {
	t.Helper()
	return f.state(t, p, "PARTIALLY_AVAILABLE", 1, 1, "writer", "reviewer")["writer"]
}

func sp6Reject(t *testing.T, f *spExecutionFixture, p project, pin availabilityAgent, id string, status int, code string) {
	t.Helper()
	before := sp4Effects(t, f)
	problem := readJSON[struct {
		Error struct {
			Code, Message, ActionRequired, TraceID string
			Retryable                              *bool
		}
	}](t, f.caller.want(t, status, "POST", spRoot(p)+"/messages:send", spMessage(pin, id))).Error
	expect(t, "budget error", problem.Code, code)
	expect(t, "action required", problem.ActionRequired, map[string]string{"task_budget_exhausted": "consumer", "task_price_unavailable": "admin"}[code])
	if problem.Message == "" || problem.TraceID == "" || problem.Retryable == nil || *problem.Retryable {
		t.Fatalf("incomplete or retryable budget rejection: %s", code)
	}
	expect(t, "rejection side effects", sp4Effects(t, f), before)
	expect(t, "binding after rejection", sp6Pin(t, f, p).BindingID, pin.BindingID)
}

func TestSP6AC18Permissions(t *testing.T) {
	f := newSPExecutionFixture(t)
	b := sp6Source(f, "workspace", workspace)
	actors := spControlAdmins(t, f.h.cfg, f.hosts...)
	reader := actors("reader")
	row := b.check(t, reader.want(t, 200, "GET", b.query(time.Time{}), nil), time.Time{})
	spCheckFields(t, row, object{"mode": "none", "limit_minor": "0", "version": float64(0), "reserved_minor": "0", "settled_minor": "0", "state": "normal"})
	parent := sp6Source(f, "parent", f.parent.id)
	reader.want(t, 403, "GET", parent.query(time.Time{}), nil)
	actors("manager").want(t, 403, "GET", b.query(time.Time{}), nil)
	for _, actor := range []string{"manager", "reader"} {
		actors(actor).want(t, 403, "PUT", b.path(), b.body("hard", 1, 0))
	}
	for _, method := range []string{"GET", "PUT"} {
		path := b.query(time.Time{})
		var body any
		if method == "PUT" {
			path, body = b.path(), b.body("hard", 1, 0)
		}
		r, err := actors("outside").request(t.Context(), method, path, body)
		if err != nil || (r.status != 403 && r.status != 404) {
			t.Fatalf("outside %s HTTP %d err=%v", method, r.status, err)
		}
	}
	b.put(t, "hard", 10000, 0)
	b.admin.want(t, 409, "PUT", b.path(), b.body("shadow", 1, 0))
	row = b.check(t, reader.want(t, 200, "GET", b.query(time.Time{}), nil), time.Time{})
	spCheckFields(t, row, object{"mode": "hard", "limit_minor": "10000", "version": float64(1)})
}

func sp6A2ADenied(t *testing.T, f *spExecutionFixture, code string) {
	t.Helper()
	before := sp4Effects(t, f)
	r := f.parent.consumer.want(t, 403, "POST", f.parent.httpPath("writer")+"/message:send", noteMessage("denied-"+code))
	out := readJSON[struct {
		Error struct{ Details []struct{ Reason string } }
	}](t, r)
	if len(out.Error.Details) == 0 || out.Error.Details[0].Reason != code {
		t.Fatalf("A2A budget reason: %s", r.body)
	}
	expect(t, "A2A rejection side effects", sp4Effects(t, f), before)
}

func TestSP6AC18ParentOwnTask(t *testing.T) {
	f := newSPExecutionFixture(t)
	p := f.create(t, "own")
	f.enable(t, p, "writer")
	pin := sp6Pin(t, f, p)
	pool := sp6Source(f, "parent", f.parent.id)
	pool.put(t, "hard", 0, 0)
	sp6A2ADenied(t, f, "task_budget_exhausted")
	pool.put(t, "hard", priceMinor, 1)
	id := f.parent.submit(t, "parent-own", "writer")
	expect(t, "parent replay", f.parent.submit(t, "parent-own", "writer"), id)
	sp6Reject(t, f, p, pin, "over-pool", 409, "task_budget_exhausted")
	pool.totals(t, 0, priceMinor, "hard_limit_reached")
	sp4Totals(t, f, 1, 0, 0, 0, 0)
}

func TestSP6AC18LayersAndShadow(t *testing.T) {
	f := newSPExecutionFixture(t)
	p := f.create(t, "layers")
	f.enable(t, p, "writer")
	pin := sp6Pin(t, f, p)
	ws := sp6Source(f, "workspace", workspace)
	key := sp6Source(f, "key", f.lineage)
	key.period = "month"
	child := sp6Source(f, "child", p.id)
	layers := []sp6Budget{ws, key, child}
	for _, b := range layers {
		b.put(t, "hard", priceMinor-1, 0)
		sp6Reject(t, f, p, pin, "retry-"+b.scope, 409, "task_budget_exhausted")
		b.totals(t, 0, 0, "normal")
		b.put(t, "hard", priceMinor, 1)
	}
	for i, status := range []string{"failed", "cancelled", "succeeded"} {
		msg := "retry-" + layers[i].scope
		j := sp4Job{workspace, 1, priceMinor, pin, f.send(t, p, pin, msg), f.workers[p.id]}
		j.retry(t, f, p, msg)
		for _, b := range layers {
			b.totals(t, 0, priceMinor, "hard_limit_reached")
		}
		j.run(t, f, p, status)
		j.retry(t, f, p, msg)
		for _, b := range layers {
			if status == "succeeded" {
				b.totals(t, priceMinor, 0, "hard_limit_reached")
			} else {
				b.totals(t, 0, 0, "normal")
			}
		}
	}
	for _, b := range layers {
		b.put(t, "shadow", priceMinor, 2)
	}
	j := sp4Job{workspace, 1, priceMinor, pin, f.send(t, p, pin, "shadow"), f.workers[p.id]}
	for _, b := range layers {
		b.totals(t, priceMinor, priceMinor, "shadow_limit_reached")
	}
	j.run(t, f, p, "succeeded")
	for _, b := range layers {
		b.totals(t, 2*priceMinor, 0, "shadow_limit_reached")
	}
	sp4Totals(t, f, 4, 4, 0, 2, 2*priceMinor)
}

func TestSP6AC18Currency(t *testing.T) {
	f := newSPExecutionFixture(t)
	p := f.create(t, "currency")
	f.enable(t, p, "writer")
	pin := sp6Pin(t, f, p)
	pool := sp6Source(f, "parent", f.parent.id)
	pool.currency = "USD"
	pool.put(t, "hard", 10000, 0)
	sp6A2ADenied(t, f, "task_price_unavailable")
	sp6Reject(t, f, p, pin, "currency", 403, "task_price_unavailable")
	pool.put(t, "shadow", 10000, 1)
	j := sp4Job{workspace, 1, priceMinor, pin, f.send(t, p, pin, "currency"), f.workers[p.id]}
	pool.totals(t, 0, 0, "unpriced")
	j.run(t, f, p, "succeeded")
	sp4Totals(t, f, 1, 1, 0, 1, priceMinor)
}
