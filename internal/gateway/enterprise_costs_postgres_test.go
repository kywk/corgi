package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/modelmeter"
)

func ea5Fixtures(t *testing.T) (fixture, fixture) {
	t.Helper()
	one := newPostgresFixture(t)
	one.config.LeaseTTL = time.Minute
	one.base = one.start()
	two := one
	two.base = two.start()
	policy := basicPolicy("qa", "ops")
	policy.MaxConcurrency, policy.ModelRequestBudget = 8, 100
	one.project("alpha", policy, policy)
	one.project("beta", policy, policy)
	return one, two
}

func ea5Price(t *testing.T, f fixture, model Model, route, currency, binding string, version int64, effective time.Time, inputRate, outputRate string) {
	t.Helper()
	f.want(200, "POST", "/admin/projects/"+model.ProjectID+"/models/"+model.ID+"/prices", testAdmin, "", map[string]any{
		"model_version": model.Version, "model_route": route, "version": version, "effective_at": effective,
		"currency": currency, "input_micros_per_token": inputRate, "output_micros_per_token": outputRate,
		"input_token_limit": 10, "output_token_limit": 5, "output_limit_field": "max_completion_tokens", "binding_sha256": binding,
	})
}

func ea5Budget(f fixture, project, currency, period, mode, warning, limit string) {
	f.t.Helper()
	f.want(200, "PUT", "/admin/projects/"+project+"/cost-budgets/"+currency, testAdmin, "",
		map[string]string{"period": period, "mode": mode, "warning_micros": warning, "limit_micros": limit})
}

func ea5Costs(t *testing.T, f fixture, query string) costPage {
	t.Helper()
	return unpack[costPage](t, f.want(200, "GET", "/admin/costs?"+query, testAdmin, "", nil))
}

func ea5Entry(t *testing.T, page costPage, request string) costEntry {
	t.Helper()
	for _, entry := range page.Entries {
		if entry.RequestID == request {
			return entry
		}
	}
	t.Fatalf("missing cost receipt %s", request)
	return costEntry{}
}

func ea5Value(t *testing.T, value *string, expected string) {
	t.Helper()
	if value == nil || *value != expected {
		t.Fatalf("expected amount or token count %q, got %v", expected, value)
	}
}

func TestPostgresEA5GatewayCostLedger(t *testing.T) {
	f, other := ea5Fixtures(t)
	var calls atomic.Int64
	entered, proceed, timed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var dispatchOnce sync.Once
	releaseProvider := func() { dispatchOnce.Do(func() { close(proceed) }) }
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count := calls.Add(1)
		var payload struct {
			Model    string              `json:"model"`
			Max      int                 `json:"max_completion_tokens"`
			Legacy   *int                `json:"max_tokens"`
			Messages []map[string]string `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.Model != "approved-fixture" ||
			payload.Max != 5 || payload.Legacy != nil || r.Header.Get("Authorization") != "Bearer fixture-ea5-credential" {
			t.Error("Gateway did not send the approved provider binding and accounted output limit")
		}
		if count == 1 {
			close(entered)
			<-proceed
		}
		w.Header().Set("Content-Type", "application/json")
		switch payload.Messages[0]["content"] {
		case "partial":
			fmt.Fprint(w, `{"choices":[],"usage":{"prompt_tokens":2,"total_tokens":3}}`)
		case "timeout":
			close(timed)
			<-r.Context().Done()
		case "out-of-bounds":
			fmt.Fprint(w, `{"choices":[],"usage":{"prompt_tokens":9223372036854775807,"completion_tokens":1}}`)
		default:
			fmt.Fprint(w, `{"choices":[],"usage":{"prompt_tokens":2,"completion_tokens":1}}`)
		}
	}))
	defer provider.Close()
	defer releaseProvider()

	model := unpack[Model](t, f.want(200, "PUT", "/admin/projects/alpha/models/assist", testAdmin, "", map[string]any{
		"name": "Assist", "enabled": true, "model": "approved-fixture", "endpoint": provider.URL, "credential": "fixture-ea5-credential",
	}))
	now := time.Now().UTC()
	ea5Price(t, f, model, routeGateway, "TWD", "", 1, now.Add(-time.Hour), "20", "20")
	ea5Budget(f, "alpha", "TWD", "month", "hard", "120", "300")
	f.addAgent(testAgent, "work", routeGateway, 8)
	f.want(200, "PATCH", "/admin/company-agents/"+testAgent, testAdmin, "", map[string]any{
		"pricing": AgentPricing{Kind: "fixed", AmountMinor: 125, Currency: "TWD"},
	})
	f.assignAgent("alpha", "qa", testAgent)
	consumer := f.key("alpha", RoleProject, "qa")
	node := f.node("metered", "managed", "alpha")
	taskID := f.submit(consumer.Token, taskInput("priced-chat"))
	a := f.claim(200, "metered", node, "priced-claim")
	path := "/nodes/metered/attempts/" + a.AttemptID + "/model"
	request := func(id, text string) modelCall {
		return modelCall{Version: a.LeaseVersion, RequestID: id,
			Request: json.RawMessage(fmt.Sprintf(`{"messages":[{"role":"user","content":%q}],"max_tokens":9}`, text))}
	}

	type result struct {
		instance fixture
		id       string
		wire     wireResponse
		err      error
	}
	out := make(chan result, 2)
	for i, instance := range []fixture{f, other} {
		id := fmt.Sprintf("last-seat-%d", i)
		go func() {
			wire, err := instance.exchange("POST", path, node, "", request(id, "fixture"))
			out <- result{instance, id, wire, err}
		}()
	}
	waitFor := func(c <-chan struct{}) {
		t.Helper()
		select {
		case <-c:
		case <-time.After(5 * time.Second):
			t.Fatal("provider request did not start")
		}
	}
	waitFor(entered)
	loser := <-out
	if loser.err != nil || loser.wire.code != 409 {
		t.Fatalf("last seat allowed two reservations: %d %v %s", loser.wire.code, loser.err, loser.wire.body)
	}
	checkFault(t, loser.wire, errCostBudget.Code)
	page := ea5Costs(t, other, "project_id=alpha")
	if len(page.Entries) != 1 || page.Entries[0].State != ledgerStarted ||
		len(page.Budgets) != 1 || page.Budgets[0].Status != "hard_limit_reached" || page.Budgets[0].Hold != "300" {
		t.Fatalf("reservation did not consume the last seat atomically: %+v", page)
	}
	winnerID := page.Entries[0].RequestID
	checkFault(t, loser.instance.want(409, "POST", path, node, "", request(winnerID, "fixture")), "model_request_pending")
	ea5Price(t, f, model, routeGateway, "TWD", "", 2, now, "5", "10")
	ea5Price(t, f, model, routeGateway, "TWD", "", 3, now.Add(time.Hour), "100", "100")
	releaseProvider()
	winner := <-out
	if winner.err != nil || winner.wire.code != 200 || winner.id != winnerID {
		t.Fatalf("first reservation did not complete: %d %v %s", winner.wire.code, winner.err, winner.wire.body)
	}
	other.want(200, "POST", path, node, "", request(winnerID, "fixture"))
	checkFault(t, other.want(409, "POST", path, node, "", request(winnerID, "changed")), "idempotency_conflict")
	if calls.Load() != 1 {
		t.Fatal("a repeated receipt sent another provider request")
	}
	entry := ea5Entry(t, ea5Costs(t, f, "project_id=alpha"), winnerID)
	ea5Value(t, entry.EstimatedCost, "60")
	if entry.KeyID == nil || *entry.KeyID != consumer.Key.ID ||
		entry.KeyLineageID == nil || *entry.KeyLineageID != consumer.Key.LineageID {
		t.Fatal("settlement lost the original submitting Key or lineage")
	}
	if entry.PriceVersion == nil || *entry.PriceVersion != 1 || entry.Hold != nil {
		t.Fatalf("first receipt did not settle using its immutable price: %+v", entry)
	}
	multimodal := modelCall{Version: a.LeaseVersion, RequestID: "unsupported",
		Request: json.RawMessage(`{"messages":[{"role":"user","content":[{"type":"text","text":"legacy"}]}]}`)}
	checkFault(t, f.want(403, "POST", path, node, "", multimodal), errCostRoute.Code)

	f.want(200, "POST", path, node, "", request("partial", "partial"))
	entry = ea5Entry(t, ea5Costs(t, f, "project_id=alpha"), "partial")
	ea5Value(t, entry.InputTokens, "2")
	ea5Value(t, entry.Hold, "100")
	if entry.State != ledgerPending || entry.Outcome != modelSucceeded || entry.ReasonCode != "usage_unreported" ||
		entry.OutputTokens != nil || entry.EstimatedCost != nil || entry.PriceVersion == nil || *entry.PriceVersion != 2 {
		t.Fatalf("missing usage or scheduled price changed settlement: %+v", entry)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	callDone := make(chan error, 1)
	go func() {
		_, err := f.exchange("POST", path, node, "", request("timeout", "timeout"), func(r *http.Request) {
			*r = *r.WithContext(ctx)
		})
		callDone <- err
	}()
	waitFor(timed)
	if err := <-callDone; err == nil {
		t.Fatal("transport cancellation unexpectedly acknowledged a model result")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		unknown := ea5Entry(t, ea5Costs(t, other, "project_id=alpha"), "timeout")
		if unknown.State == ledgerPending && unknown.Outcome == modelUnknown {
			ea5Value(t, unknown.Hold, "100")
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("possibly sent call did not become unknown: %+v", unknown)
		}
		time.Sleep(15 * time.Millisecond)
	}
	checkFault(t, other.want(502, "POST", path, node, "", request("timeout", "timeout")), "model_provider_failed")
	if calls.Load() != 3 {
		t.Fatalf("retry dispatched a timed-out request: %d invocations", calls.Load())
	}
	reconcile := map[string]any{"attempt_id": a.AttemptID, "request_id": "timeout", "route_attempt": 1, "route_key": "primary",
		"status": "failed", "usage": map[string]int{"input_tokens": 0, "output_tokens": 0}}
	const reconcilePath = "/admin/projects/alpha/cost-reconciliations"
	f.want(200, "POST", reconcilePath, testAdmin, "", reconcile)
	other.want(200, "POST", reconcilePath, testAdmin, "", reconcile)
	entry = ea5Entry(t, ea5Costs(t, f, "project_id=alpha"), "timeout")
	ea5Value(t, entry.EstimatedCost, "0")
	if entry.Hold != nil || entry.State != ledgerSettled {
		t.Fatalf("authoritative evidence did not close the original hold: %+v", entry)
	}

	f.want(200, "POST", path, node, "", request("overflow", "out-of-bounds"))
	entry = ea5Entry(t, ea5Costs(t, other, "project_id=alpha"), "overflow")
	ea5Value(t, entry.InputTokens, "9223372036854775807")
	ea5Value(t, entry.Hold, "100")
	if entry.ReasonCode != "usage_out_of_bounds" || entry.EstimatedCost != nil {
		t.Fatalf("provider bound violation was not traceable: %+v", entry)
	}
	checkFault(t, other.want(403, "POST", path, node, "", request("fenced", "fixture")), errCostRoute.Code)

	f.finish(200, "metered", node, a, "succeeded", "ref:fixture")
	other.finish(200, "metered", node, a, "succeeded", "ref:fixture")
	all := ea5Costs(t, other, "project_id=alpha&currency=TWD")
	if len(all.Totals) != 1 || all.Totals[0].Unresolved != 2 || all.Totals[0].IncompleteUsage != 1 {
		t.Fatalf("cost categories were mixed: %+v", all.Totals)
	}
	ea5Value(t, all.Totals[0].TaskFees, "125")
	ea5Value(t, all.Totals[0].EstimatedCost, "60")
	if len(ea5Costs(t, other, "task_id="+taskID+"&limit=1").Entries) != 1 {
		t.Fatal("task-scoped pagination failed")
	}
}

func TestPostgresEA5DirectCancellationAndPeriod(t *testing.T) {
	f, other := ea5Fixtures(t)
	model := unpack[Model](t, f.want(200, "PUT", "/admin/projects/alpha/models/assist", testAdmin, "", map[string]any{
		"name": "Direct", "enabled": true, "routes": []string{"node_direct"},
	}))
	binding := modelmeter.BindingDigest("https://synthetic.invalid/chat/completions", "direct-fixture")
	ea5Price(t, f, model, routeNodeDirect, "USD", binding, 1, time.Now().AddDate(0, 0, -3), "20", "20")
	f.addAgent(testAgent, "work", routeNodeDirect, 3)
	f.assignAgent("alpha", "qa", testAgent)
	consumer := f.key("alpha", RoleProject, "qa").Token
	const node = "direct-metered"
	token := unpack[issuedKey](t, f.want(201, "POST", "/admin/nodes", testAdmin, "", map[string]any{
		"id": node, "name": node, "kind": "worker", "mode": "managed", "model_route": "node_direct",
		"pool_id": "shared", "capacity": 1, "project_ids": []string{"alpha"},
	})).Token
	setHeaders := func(r *http.Request) {
		r.Header.Set(modelmeter.AccountingHeader, "1")
		r.Header.Set(modelmeter.BindingHeader, binding)
	}
	request := func(f fixture, status int, path string, body any, headers ...func(*http.Request)) wireResponse {
		t.Helper()
		wire, err := f.exchange("POST", "/nodes/"+node+path, token, "", body, headers...)
		if err != nil || wire.code != status {
			t.Fatalf("%s returned %d: %v %s", path, wire.code, err, wire.body)
		}
		return wire
	}
	report := map[string]any{"kind": "worker", "model_route": "node_direct", "capabilities": []string{"work"},
		"ready_models": map[string][]string{"alpha": {"assist"}}}
	request(f, 200, "/register", report, setHeaders)
	ea5Budget(f, "alpha", "USD", "day", "hard", "240", "300")
	ea5Budget(f, "alpha", "TWD", "day", "hard", "240", "300")
	task := f.submit(consumer, taskInput("pre-send-cancel"))
	request(f, 204, "/claim", map[string]string{"request_id": "old-client"})
	claim := func(id string) assignment {
		wire := request(f, 200, "/claim", map[string]string{"request_id": id}, setHeaders)
		return unpack[map[string]assignment](t, wire)["assignment"]
	}
	a := claim("ready")
	path := func(endpoint string) string { return "/attempts/" + a.AttemptID + "/model/" + endpoint }
	digest := strings.Repeat("a", 64)
	reserve := func(requestID string) map[string]any {
		return map[string]any{"lease_version": a.LeaseVersion, "request_id": requestID, "request_sha256": digest}
	}
	start := func(requestID string) map[string]any {
		body := reserve(requestID)
		body["route_attempt"] = 1
		return body
	}
	checkFault(t, request(f, 403, path("reserve"), reserve("v1")), errCostRoute.Code)
	checkFault(t, request(f, 403, path("reserve"), reserve("wrong-binding"), func(r *http.Request) {
		r.Header.Set(modelmeter.AccountingHeader, "1")
		r.Header.Set(modelmeter.BindingHeader, strings.Repeat("b", 64))
	}), errCostRoute.Code)

	held := unpack[modelReserveReply](t, request(f, 200, path("reserve"), reserve("undispatched"), setHeaders))
	if held.Accounting != 1 || held.Dispatch || held.Limits == nil || held.Limits.OutputTokens != 5 {
		t.Fatalf("reserve granted early dispatch or omitted the enforced bound: %+v", held)
	}
	other.want(200, "POST", "/tasks/"+task+"/cancel", consumer, "alice", nil)
	startReply := unpack[modelReserveReply](t, request(other, 200, path("start"), start("undispatched"), setHeaders))
	if startReply.Dispatch || startReply.LedgerState != ledgerReleased {
		t.Fatalf("cancelled reservation allowed dispatch: %+v", startReply)
	}
	entry := ea5Entry(t, ea5Costs(t, f, "project_id=alpha"), "undispatched")
	if entry.Hold != nil || entry.Outcome != modelNotSent {
		t.Fatalf("cancellation did not release proven unsent reservation: %+v", entry)
	}
	f.finish(200, node, token, a, "cancelled", "")

	db := adminTaskFixtureDB(t, f)
	f.submit(consumer, taskInput("pre-send-expiry"))
	a = claim("expires")
	request(f, 200, path("reserve"), reserve("expired-before-send"), setHeaders)
	ea3Exec(t, db, `UPDATE gateway_attempts SET expires_at=clock_timestamp()-interval '1 second' WHERE id=$1`, a.AttemptID)
	expired := unpack[modelReserveReply](t, request(other, 200, path("start"), start("expired-before-send"), setHeaders))
	if expired.Dispatch || expired.LedgerState != ledgerReleased {
		t.Fatalf("lease expiry did not release the reservation: %+v", expired)
	}
	f.finish(200, node, token, a, "cancelled", "")

	task = f.submit(consumer, taskInput("cross-period"))
	a = claim("rollover")
	// Admit a synthetic reservation just before UTC rollover using the same
	// transaction as production. Settlement goes through another Gateway.
	periodStart, _ := (costBudget{Period: "day"}).window(time.Now())
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("SELECT pg_advisory_xact_lock(741409, 1)"); err != nil {
		t.Fatal(err)
	}
	op := operation{tx: tx, ctx: context.Background(), now: periodStart.Add(-time.Microsecond)}
	state, err := scanAttempt(op.row(attemptSelect+" WHERE id=$1", a.AttemptID))
	if err != nil {
		t.Fatal(err)
	}
	current, err := op.task(task)
	if err != nil {
		t.Fatal(err)
	}
	key := primaryRouteAttempt("old-period")
	opts := modelReservationOptions{requestHash: bytes.Repeat([]byte{0xaa}, 32), nodeAccounting: true, bindingDigest: binding}
	if _, created, err := op.reserveManagedModel(state, current, key, opts); err != nil || !created {
		t.Fatalf("reserve before period boundary: %v", err)
	}
	backupKey := modelRouteAttempt{RequestID: key.RequestID, Sequence: 2, RouteKey: "fixture-backup"}
	if _, _, err := op.reserveManagedModel(state, current, backupKey, opts); err != errState {
		t.Fatalf("a pending route attempt allowed fallback: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	request(f, 200, path("reserve"), reserve("new-period"), setHeaders)
	twoStarts := make(chan modelReserveReply, 2)
	for _, instance := range []fixture{f, other} {
		go func() {
			wire, err := instance.exchange("POST", "/nodes/"+node+path("start"), token, "", start("old-period"), setHeaders)
			if err != nil || wire.code != 200 {
				t.Errorf("start replay returned %d: %v %s", wire.code, err, wire.body)
			}
			var permit modelReserveReply
			if err := json.Unmarshal(wire.body, &permit); err != nil {
				t.Error(err)
			}
			twoStarts <- permit
		}()
	}
	first, second := <-twoStarts, <-twoStarts
	if first.Dispatch == second.Dispatch || first.DispatchToken == second.DispatchToken {
		t.Fatal("two Gateways did not grant a single direct dispatch permit")
	}
	started := unpack[modelReserveReply](t, request(f, 200, path("start"), start("new-period"), setHeaders))
	if !started.Dispatch {
		t.Fatal("the new period could not reserve its own final seat")
	}
	settle := func(requestID, status string, usage map[string]int) map[string]any {
		return map[string]any{"lease_version": a.LeaseVersion, "request_id": requestID, "route_attempt": 1, "status": status, "usage": usage}
	}
	request(other, 200, path("settle"), settle("old-period", "succeeded", map[string]int{"input_tokens": 2, "output_tokens": 1}), setHeaders)
	request(f, 200, path("settle"), settle("old-period", "succeeded", map[string]int{"input_tokens": 2, "output_tokens": 1}), setHeaders)
	other.want(200, "POST", "/tasks/"+task+"/cancel", consumer, "alice", nil)
	f.finish(200, node, token, a, "cancelled", "")

	page := ea5Costs(t, other, "project_id=alpha&from="+url.QueryEscape(periodStart.AddDate(0, 0, -1).Format(time.RFC3339)))
	historical := ea5Entry(t, page, "old-period")
	ea5Value(t, historical.EstimatedCost, "60")
	unknown := ea5Entry(t, page, "new-period")
	ea5Value(t, unknown.Hold, "300")
	if historical.PeriodEnd == nil || !historical.PeriodEnd.Equal(periodStart) || unknown.PeriodStart == nil ||
		!unknown.PeriodStart.Equal(periodStart) || unknown.Outcome != modelUnknown || unknown.State != ledgerPending {
		t.Fatalf("cross-period or cancelled in-flight reservation was misattributed: %+v %+v", historical, unknown)
	}
	if len(page.Budgets) != 2 || page.Budgets[0].Hold != "0" || page.Budgets[0].Currency != "TWD" ||
		page.Budgets[1].Currency != "USD" || page.Budgets[1].Hold != "300" || page.Budgets[1].Estimated != "0" {
		t.Fatalf("period/currency isolation failed: %+v", page.Budgets)
	}
}

func TestPostgresEA5ScopedHistoricalCosts(t *testing.T) {
	f, other := ea5Fixtures(t)
	f.gatewayModel("alpha", true)
	f.gatewayModel("beta", true)
	f.addAgent(testAgent, "work", routeGateway, 1)
	f.addAgent("external-agent", "work", routeExternal, 0)
	f.assignAgent("alpha", "qa", testAgent)
	f.assignAgent("alpha", "ops", "external-agent")
	f.assignAgent("beta", "qa", testAgent)
	ea5Budget(f, "alpha", "TWD", "month", "shadow", "0", "99")
	alpha := f.key("alpha", RoleProject, "qa", "ops").Token
	beta := f.key("beta", RoleProject, "qa").Token
	db := adminTaskFixtureDB(t, f)
	fixtureTask := func(p, consumer, id string) string {
		t.Helper()
		node := f.node(id, "managed", p)
		task := f.submit(consumer, taskInput(id))
		a := f.claim(200, id, node, "fixture-claim")
		ea3Exec(t, db, `INSERT INTO gateway_model_calls (attempt_id,request_id,request_hash,status,response)
			VALUES ($1,$2,$3,'succeeded',$3)`, a.AttemptID, id, []byte("synthetic-history-secret"))
		f.finish(200, id, node, a, "succeeded", "ref:fixture")
		// The immutable historical fee predates the E5 cost projection.
		ea3Exec(t, db, `INSERT INTO gateway_task_charges (task_id,amount_minor,currency,charged_at)
			VALUES ($1,77,'TWD',clock_timestamp())`, task)
		return task
	}
	alphaTask := fixtureTask("alpha", alpha, "alpha-history")
	betaTask := fixtureTask("beta", beta, "beta-history")
	external := unpack[issuedKey](t, f.want(201, "POST", "/admin/nodes", testAdmin, "", map[string]any{
		"id": "external-ea5", "name": "External", "kind": "worker", "mode": "self_managed", "model_route": "external",
		"pool_id": "shared", "capacity": 1, "project_ids": []string{"alpha"}, "workspace_ids": []string{"ops"},
	})).Token
	f.want(200, "POST", "/nodes/external-ea5/register", external, "", map[string]any{
		"kind": "worker", "model_route": "external", "capabilities": []string{"work"},
	})
	body := taskInput("external-history")
	body.AgentID, body.WorkspaceID = "external-agent", "ops"
	externalTask := f.submit(alpha, body)
	a := f.claim(200, "external-ea5", external, "external-claim")
	f.finish(200, "external-ea5", external, a, "succeeded", "external:fixture")

	identity := func(r *http.Request) (AdminIdentity, error) {
		id := r.Header.Get("X-EA3-Actor")
		if id == "scope-costs" {
			return AdminIdentity{Actor: Actor{Kind: "human", ID: id}, Grants: []Grant{
				{Role: RoleProjectAdmin, Scope: Scope{ProjectID: "alpha", WorkspaceID: "qa"}},
			}}, nil
		}
		return AdminIdentity{}, nil
	}
	scoped, _ := ea3OpenScoped(t, other, identity)
	checkFault(t, ea3Scoped(t, scoped, 404, "GET", "/admin/costs?project_id=beta&workspace_id=qa", "scope-costs", nil), "not_found")
	checkFault(t, ea3Scoped(t, scoped, 404, "GET", "/admin/costs?project_id=alpha&workspace_id=ops", "scope-costs", nil), "not_found")
	wire := ea3Scoped(t, scoped, 200, "GET", "/admin/costs", "scope-costs", nil)
	for _, hidden := range []string{betaTask, externalTask, "synthetic-history-secret"} {
		if bytes.Contains(wire.body, []byte(hidden)) {
			t.Fatalf("cost projection leaked %q", hidden)
		}
	}
	page := unpack[costPage](t, wire)
	if len(page.Entries) != 2 || len(page.Budgets) != 0 || !slices.ContainsFunc(page.Entries, func(e costEntry) bool {
		return e.TaskID == alphaTask && e.Source == "legacy_model" && e.RequestID == "alpha-history" &&
			e.PriceVersion == nil && e.Currency == nil && e.InputTokens == nil && e.OutputTokens == nil && e.EstimatedCost == nil
	}) {
		t.Fatalf("historical, scoped receipt mismatch: %+v", page)
	}
	project := ea5Costs(t, f, "project_id=alpha")
	if len(project.Budgets) != 1 || project.Budgets[0].Status != "warning" || !slices.ContainsFunc(project.Entries, func(e costEntry) bool {
		return e.TaskID == externalTask && e.Source == "external" && e.Outcome == modelUnknown &&
			e.Currency == nil && e.InputTokens == nil && e.OutputTokens == nil && e.EstimatedCost == nil
	}) {
		t.Fatalf("shadow warning or external unknown missing: %+v", project)
	}
	ea5Budget(f, "alpha", "TWD", "month", "hard", "0", "99")
	body.IdempotencyKey = "external-denied"
	f.submit(alpha, body)
	other.claim(204, "external-ea5", external, "external-hard")
}
