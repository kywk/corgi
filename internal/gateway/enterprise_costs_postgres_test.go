package gateway

import (
	"bytes"
	"context"
	"database/sql"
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

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/internal/modelmeter"
)

func ea5Fixtures(one fixture) (fixture, fixture, *Gateway, *Gateway, *sql.DB) {
	t := one.t
	t.Helper()
	one.config.LeaseTTL = time.Minute
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	g1, err := OpenWithAdmin(ctx, one.config, one.adminConfig())
	if err != nil {
		t.Fatal(err)
	}
	s1 := httptest.NewServer(g1.Handler())
	t.Cleanup(func() {
		s1.Close()
		g1.Close()
	})
	one.base = s1.URL

	two := one
	g2, err := OpenWithAdmin(ctx, two.config, two.adminConfig())
	if err != nil {
		t.Fatal(err)
	}
	s2 := httptest.NewServer(g2.Handler())
	t.Cleanup(func() {
		s2.Close()
		g2.Close()
	})
	two.base = s2.URL

	db := one.releaseDB()
	policy := Policy{
		Capabilities: []string{"work"}, Tools: []string{"records.read"}, ResourcePools: []string{"shared"},
		MaxConcurrency: 8, ModelRequestBudget: 100, ModelIDs: []string{"assist", "m-twd", "m-usd"},
	}
	one.project("ws-alpha", policy, policy, fixtureAlpha, fixtureGamma)
	one.project("ws-beta", policy, policy, fixtureBeta, fixtureAlpha)
	return one, two, g1, g2, db
}

func ea5SetupOpenAIModel(t *testing.T, f fixture, providerID, endpoint, credential, modelID string, routes []string, fallback any) workbenchProviderModel {
	t.Helper()
	providerBody := map[string]any{
		"kind": providerOpenAI, "name": providerID, "endpoint": endpoint, "enabled": true,
		"credential": credential, "expected_version": 0,
	}
	f.want(200, "PUT", providerAdminPath+"/"+providerID, testAdmin, "", providerBody)
	if slices.Contains(routes, routeGateway) {
		var synced bool
		if endpoint != "" {
			res := f.want(200, "POST", providerAdminPath+"/"+providerID+"/sync", testAdmin, "", nil)
			synced = unpack[workbenchProvider](t, res).Available
		}
		if !synced {
			// When primary endpoint is intentionally unreachable at setup (e.g. fallback tests),
			// insert the catalog row directly as discovered.
			db := adminTaskFixtureDB(t, f)
			if _, err := db.Exec(`INSERT INTO gateway_provider_models (provider_id,model_id,enabled,present)
				VALUES ($1,$2,true,true) ON CONFLICT (provider_id,model_id) DO NOTHING`, providerID, modelID); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`UPDATE gateway_providers SET catalog_verified=true,sync_status='succeeded' WHERE id=$1`, providerID); err != nil {
				t.Fatal(err)
			}
		}
	}
	modelReq := map[string]any{"enabled": true}
	if len(routes) > 0 {
		modelReq["routes"] = routes
	}
	if fallback != nil {
		modelReq["fallback"] = fallback
	}
	return unpack[workbenchProviderModel](t, f.want(200, "PUT", providerAdminPath+"/"+providerID+"/models/"+modelID, testAdmin, "", modelReq))
}

func ea5Price(t *testing.T, f fixture, model workbenchProviderModel, route, routeKey, currency, binding string, version int64, effective time.Time, inputRate, outputRate string, outputLimit int) {
	t.Helper()
	f.want(200, "PUT", providerAdminPath+"/"+model.ProviderID+"/models/"+model.ModelID+"/prices", testAdmin, "", map[string]any{
		"model_version": model.Version, "model_route": route, "route_key": routeKey, "version": version, "effective_at": effective,
		"currency": currency, "input_micros_per_token": inputRate, "output_micros_per_token": outputRate,
		"input_token_limit": 10, "output_token_limit": outputLimit, "output_limit_field": "max_completion_tokens", "binding_sha256": binding,
	})
}

func ea5Budget(f fixture, workspace, project, currency, period, mode, warning, limit string) {
	f.t.Helper()
	var version int64
	for _, b := range ea5Costs(f.t, f, "workspace_id="+workspace+"&project_id="+project+"&currency="+currency).Budgets {
		if b.Currency == currency {
			version = b.Version
		}
	}
	f.want(200, "PUT", "/admin/workspaces/"+workspace+"/projects/"+project+"/cost-budgets/"+currency, testAdmin, "",
		map[string]any{"expected_version": version, "period": period, "mode": mode, "warning_micros": warning, "limit_micros": limit})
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
	f, other, g1, _, _ := ea5Fixtures(newPostgresFixture(t).
		withResourceHosts(routeGateway, []Scope{{WorkspaceID: "ws-alpha", ProjectID: fixtureAlpha}}, "metered"))
	var calls atomic.Int64
	entered, proceed, timed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var dispatchOnce sync.Once
	releaseProvider := func() { dispatchOnce.Do(func() { close(proceed) }) }
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/models" {
			fmt.Fprint(w, `{"data":[{"id":"assist"}]}`)
			return
		}
		count := calls.Add(1)
		var payload struct {
			Model    string              `json:"model"`
			Max      int                 `json:"max_completion_tokens"`
			Legacy   *int                `json:"max_tokens"`
			Messages []map[string]string `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.Model != "assist" ||
			payload.Max != 5 || payload.Legacy != nil || r.Header.Get("Authorization") != "Bearer fixture-ea5-credential" {
			t.Error("Gateway did not send the approved provider binding and accounted output limit")
		}
		if count == 1 {
			close(entered)
			<-proceed
		}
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

	model := ea5SetupOpenAIModel(t, f, "ea5-gw", provider.URL, "fixture-ea5-credential", "assist", []string{routeGateway}, nil)
	f.want(200, "PUT", "/admin/workspaces/ws-alpha/provider-grants/ea5-gw", testAdmin, "", map[string]bool{"enabled": true})
	now := time.Now().UTC()
	ea5Price(t, f, model, routeGateway, primaryModelRoute, "TWD", "", 1, now.Add(-time.Hour), "20", "20", 5)
	ea5Budget(f, "ws-alpha", fixtureAlpha, "TWD", "month", "hard", "120", "300")
	// Same Project ID in another Workspace stays isolated.
	ea5Budget(f, "ws-beta", fixtureAlpha, "TWD", "month", "hard", "500", "900")

	consumer := f.key("ws-alpha", fixtureAlpha).Key
	node := stNodeWithReady(f, "metered", routeGateway, []string{"assist"}, NodeProject{WorkspaceID: "ws-alpha", ProjectID: fixtureAlpha})
	taskID, err := stSubmitTask(t, g1, consumer, "agent-ea5", "work", model.ProviderModelRef, routeGateway, 8,
		AgentPricing{Kind: "fixed", AmountMinor: 125, Currency: "TWD"}, "priced-chat")
	if err != nil {
		t.Fatal(err)
	}
	a := f.claimLoaded("metered", node, "priced-claim")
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
	page := ea5Costs(t, other, "workspace_id=ws-alpha&project_id="+fixtureAlpha)
	if len(page.Entries) != 1 || page.Entries[0].State != ledgerStarted ||
		len(page.Budgets) != 1 || page.Budgets[0].Status != "hard_limit_reached" || page.Budgets[0].Hold != "300" ||
		page.Entries[0].ProviderID == nil || *page.Entries[0].ProviderID != "ea5-gw" {
		t.Fatalf("reservation did not consume the last seat atomically or omitted provider_id: %+v", page)
	}
	winnerID := page.Entries[0].RequestID
	checkFault(t, loser.instance.want(409, "POST", path, node, "", request(winnerID, "fixture")), "model_request_pending")
	ea5Price(t, f, model, routeGateway, primaryModelRoute, "TWD", "", 2, now, "5", "10", 5)
	ea5Price(t, f, model, routeGateway, primaryModelRoute, "TWD", "", 3, now.Add(time.Hour), "100", "100", 5)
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
	entry := ea5Entry(t, ea5Costs(t, f, "workspace_id=ws-alpha&project_id="+fixtureAlpha), winnerID)
	ea5Value(t, entry.EstimatedCost, "60")
	if entry.KeyID == nil || *entry.KeyID != consumer.ID ||
		entry.KeyLineageID == nil || *entry.KeyLineageID != consumer.LineageID {
		t.Fatal("settlement lost the original submitting Key or lineage")
	}
	if entry.PriceVersion == nil || *entry.PriceVersion != 1 || entry.Hold != nil {
		t.Fatalf("first receipt did not settle using its immutable price: %+v", entry)
	}
	multimodal := modelCall{Version: a.LeaseVersion, RequestID: "unsupported",
		Request: json.RawMessage(`{"messages":[{"role":"user","content":[{"type":"text","text":"legacy"}]}]}`)}
	checkFault(t, f.want(403, "POST", path, node, "", multimodal), errCostRoute.Code)

	f.want(200, "POST", path, node, "", request("partial", "partial"))
	entry = ea5Entry(t, ea5Costs(t, f, "workspace_id=ws-alpha&project_id="+fixtureAlpha), "partial")
	ea5Value(t, entry.InputTokens, "2")
	ea5Value(t, entry.Hold, "100")
	if entry.State != ledgerPending || entry.Outcome != modelSucceeded || entry.ReasonCode != "usage_unreported" ||
		entry.OutputTokens != nil || entry.EstimatedCost != nil || entry.PriceVersion == nil || *entry.PriceVersion != 2 {
		t.Fatalf("missing usage or scheduled price changed settlement: %+v", entry)
	}

	// Cancel only after dispatch so a slow database cannot turn this into a pre-send rejection.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	callDone := make(chan error, 1)
	go func() {
		_, err := f.exchange("POST", path, node, "", request("timeout", "timeout"), func(r *http.Request) {
			*r = *r.WithContext(ctx)
		})
		callDone <- err
	}()
	waitFor(timed)
	cancel()
	if err := <-callDone; err == nil {
		t.Fatal("transport cancellation unexpectedly acknowledged a model result")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		unknown := ea5Entry(t, ea5Costs(t, other, "workspace_id=ws-alpha&project_id="+fixtureAlpha), "timeout")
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
	// Same project_id under another Workspace rejects reconciliation.
	checkFault(t, f.want(404, "POST", "/admin/workspaces/ws-beta/projects/"+fixtureAlpha+"/cost-reconciliations", testAdmin, "", reconcile), "not_found")
	const reconcilePath = "/admin/workspaces/ws-alpha/projects/" + fixtureAlpha + "/cost-reconciliations"
	f.want(200, "POST", reconcilePath, testAdmin, "", reconcile)
	other.want(200, "POST", reconcilePath, testAdmin, "", reconcile)
	entry = ea5Entry(t, ea5Costs(t, f, "workspace_id=ws-alpha&project_id="+fixtureAlpha), "timeout")
	ea5Value(t, entry.EstimatedCost, "0")
	if entry.Hold != nil || entry.State != ledgerSettled {
		t.Fatalf("authoritative evidence did not close the original hold: %+v", entry)
	}

	f.want(200, "POST", path, node, "", request("overflow", "out-of-bounds"))
	entry = ea5Entry(t, ea5Costs(t, other, "workspace_id=ws-alpha&project_id="+fixtureAlpha), "overflow")
	ea5Value(t, entry.InputTokens, "9223372036854775807")
	ea5Value(t, entry.Hold, "100")
	if entry.ReasonCode != "usage_out_of_bounds" || entry.EstimatedCost != nil {
		t.Fatalf("provider bound violation was not traceable: %+v", entry)
	}
	checkFault(t, other.want(403, "POST", path, node, "", request("fenced", "fixture")), errCostRoute.Code)

	f.finish(200, "metered", node, a, "succeeded", "ref:fixture")
	other.finish(200, "metered", node, a, "succeeded", "ref:fixture")
	all := ea5Costs(t, other, "workspace_id=ws-alpha&project_id="+fixtureAlpha+"&currency=TWD")
	if len(all.Totals) != 1 || all.Totals[0].Unresolved != 2 || all.Totals[0].IncompleteUsage != 1 {
		t.Fatalf("cost categories were mixed: %+v", all.Totals)
	}
	ea5Value(t, all.Totals[0].TaskFees, "125")
	ea5Value(t, all.Totals[0].EstimatedCost, "60")
	if len(ea5Costs(t, other, "workspace_id=ws-alpha&project_id="+fixtureAlpha+"&task_id="+taskID+"&limit=1").Entries) != 1 {
		t.Fatal("task-scoped pagination failed")
	}

	// Single-track scope enforcement & isolation between projects in the same Workspace.
	checkFault(t, f.want(400, "GET", "/admin/costs?project_id="+fixtureAlpha, testAdmin, "", nil), "invalid_request")
	sibling := ea5Costs(t, f, "workspace_id=ws-alpha&project_id="+fixtureGamma)
	if len(sibling.Entries) != 0 || len(sibling.Totals) != 0 || len(sibling.Budgets) != 0 {
		t.Fatalf("same-workspace sibling project leaked alpha costs or budgets: %+v", sibling)
	}
	otherWS := ea5Costs(t, f, "workspace_id=ws-beta&project_id="+fixtureAlpha)
	if len(otherWS.Entries) != 0 || len(otherWS.Budgets) != 1 || otherWS.Budgets[0].Estimated != "0" || otherWS.Budgets[0].Limit != 900 {
		t.Fatalf("other-workspace same project_id leaked alpha costs: %+v", otherWS)
	}
}

func TestPostgresEA5MultiCurrencyAndStatisticsReconciliation(t *testing.T) {
	f, _, g1, _, db := ea5Fixtures(newPostgresFixture(t).
		withResourceHosts(routeGateway, []Scope{{WorkspaceID: "ws-alpha", ProjectID: fixtureAlpha}}, "multi-node").
		withResourceHosts(routeGateway, []Scope{{WorkspaceID: "ws-alpha", ProjectID: fixtureGamma}}, "gamma-node"))
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/models" {
			switch r.Header.Get("Authorization") {
			case "Bearer twd-secret":
				fmt.Fprint(w, `{"data":[{"id":"m-twd"}]}`)
			case "Bearer usd-secret":
				fmt.Fprint(w, `{"data":[{"id":"m-usd"}]}`)
			}
			return
		}
		var body struct {
			Model    string              `json:"model"`
			Messages []map[string]string `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Messages[0]["content"] == "pending" {
			fmt.Fprint(w, `{"choices":[],"usage":{"prompt_tokens":2}}`)
			return
		}
		fmt.Fprint(w, `{"choices":[],"usage":{"prompt_tokens":2,"completion_tokens":1}}`)
	}))
	defer provider.Close()

	mTWD := ea5SetupOpenAIModel(t, f, "p-twd", provider.URL, "twd-secret", "m-twd", []string{routeGateway}, nil)
	mUSD := ea5SetupOpenAIModel(t, f, "p-usd", provider.URL, "usd-secret", "m-usd", []string{routeGateway}, nil)
	f.want(200, "PUT", "/admin/workspaces/ws-alpha/provider-grants/p-twd", testAdmin, "", map[string]bool{"enabled": true})
	f.want(200, "PUT", "/admin/workspaces/ws-alpha/provider-grants/p-usd", testAdmin, "", map[string]bool{"enabled": true})

	now := time.Now().UTC()
	ea5Price(t, f, mTWD, routeGateway, primaryModelRoute, "TWD", "", 1, now.Add(-time.Hour), "10", "20", 5)
	ea5Price(t, f, mUSD, routeGateway, primaryModelRoute, "USD", "", 1, now.Add(-time.Hour), "4", "6", 5)
	ea5Budget(f, "ws-alpha", fixtureAlpha, "TWD", "month", "hard", "200", "500")
	ea5Budget(f, "ws-alpha", fixtureAlpha, "USD", "month", "hard", "100", "500")

	consumer := f.key("ws-alpha", fixtureAlpha).Key
	node := stNodeWithReady(f, "multi-node", routeGateway, []string{"m-twd", "m-usd"}, NodeProject{WorkspaceID: "ws-alpha", ProjectID: fixtureAlpha})

	// TWD task + model call + fixed TWD fee.
	if _, err := stSubmitTask(t, g1, consumer, "agent-twd", "work", mTWD.ProviderModelRef, routeGateway, 2,
		AgentPricing{Kind: "fixed", AmountMinor: 90, Currency: "TWD"}, "task-twd"); err != nil {
		t.Fatal(err)
	}
	aTWD := f.claimLoaded("multi-node", node, "claim-twd")
	f.want(200, "POST", "/nodes/multi-node/attempts/"+aTWD.AttemptID+"/model", node, "",
		modelCall{Version: aTWD.LeaseVersion, RequestID: "req-twd", Request: json.RawMessage(`{"messages":[{"role":"user","content":"ok"}]}`)})
	f.finish(200, "multi-node", node, aTWD, "succeeded", "ref:twd")

	// USD task + 1 settled + 1 incomplete usage hold + fixed USD fee.
	if _, err := stSubmitTask(t, g1, consumer, "agent-usd", "work", mUSD.ProviderModelRef, routeGateway, 2,
		AgentPricing{Kind: "fixed", AmountMinor: 25, Currency: "USD"}, "task-usd"); err != nil {
		t.Fatal(err)
	}
	aUSD := f.claimLoaded("multi-node", node, "claim-usd")
	usdPath := "/nodes/multi-node/attempts/" + aUSD.AttemptID + "/model"
	f.want(200, "POST", usdPath, node, "",
		modelCall{Version: aUSD.LeaseVersion, RequestID: "req-usd-ok", Request: json.RawMessage(`{"messages":[{"role":"user","content":"ok"}]}`)})
	f.want(200, "POST", usdPath, node, "",
		modelCall{Version: aUSD.LeaseVersion, RequestID: "req-usd-hold", Request: json.RawMessage(`{"messages":[{"role":"user","content":"pending"}]}`)})
	f.finish(200, "multi-node", node, aUSD, "succeeded", "ref:usd")

	// Seed a sibling Project charge to confirm project isolation on ledger & statistics.
	siblingKey := f.key("ws-alpha", fixtureGamma).Key
	sibTask, err := stSubmitTask(t, g1, siblingKey, "agent-twd", "work", mTWD.ProviderModelRef, routeGateway, 1,
		AgentPricing{Kind: "fixed", AmountMinor: 999, Currency: "TWD"}, "task-gamma")
	if err != nil {
		t.Fatal(err)
	}
	sibNode := stNodeWithReady(f, "gamma-node", routeGateway, []string{"m-twd"}, NodeProject{WorkspaceID: "ws-alpha", ProjectID: fixtureGamma})
	aSib := f.claimLoaded("gamma-node", sibNode, "claim-gamma")
	f.finish(200, "gamma-node", sibNode, aSib, "cancelled", "")
	ea3Exec(t, db, `INSERT INTO gateway_task_charges (task_id,amount_minor,currency,charged_at) VALUES ($1,999,'TWD',$2)`, sibTask, now)

	page := ea5Costs(t, f, "workspace_id=ws-alpha&project_id="+fixtureAlpha)
	if len(page.Totals) != 2 || len(page.ByPriceVersion) != 2 || len(page.Budgets) != 2 {
		t.Fatalf("expected 2 isolated currencies across totals/prices/budgets, got: %+v", page)
	}
	twdTotal, usdTotal := page.Totals[0], page.Totals[1]
	if *twdTotal.Currency != "TWD" || *usdTotal.Currency != "USD" {
		t.Fatalf("unexpected currency order/values: %+v", page.Totals)
	}
	ea5Value(t, twdTotal.TaskFees, "90")
	ea5Value(t, twdTotal.EstimatedCost, "40") // 2*10 + 1*20
	if twdTotal.Hold != nil || twdTotal.Unresolved != 0 {
		t.Fatalf("unexpected TWD unresolved hold: %+v", twdTotal)
	}
	ea5Value(t, usdTotal.TaskFees, "25")
	ea5Value(t, usdTotal.EstimatedCost, "14") // 2*4 + 1*6
	ea5Value(t, usdTotal.Hold, "70")          // 10*4 + 5*6
	if usdTotal.Unresolved != 1 || usdTotal.IncompleteUsage != 1 {
		t.Fatalf("unexpected USD unresolved/incomplete counts: %+v", usdTotal)
	}

	// Reconcile ledger totals with admin statistics for the exact same (workspace_id, project_id) and window.
	win := url.Values{
		"workspace_id": {"ws-alpha"},
		"project_id":   {fixtureAlpha},
		"from":         {page.From.Format(time.RFC3339Nano)},
		"before":       {page.Before.Format(time.RFC3339Nano)},
	}
	stats := unpack[adminStatistics](t, f.want(200, "GET", "/admin/statistics?"+win.Encode(), testAdmin, "", nil))
	if stats.Current.Tasks.TaskCount != 2 || len(stats.ByPriceVersion.Current) != len(page.ByPriceVersion) ||
		len(stats.Budgets) != len(page.Budgets) {
		t.Fatalf("statistics diverge from ledger summary: stats=%+v page=%+v", stats, page)
	}
	statByCur := make(map[string]struct{ fees, est, hold int64 })
	for _, sc := range stats.Current.Costs {
		if sc.Currency == nil {
			continue
		}
		acc := statByCur[*sc.Currency]
		var fAmt, eAmt, hAmt int64
		if sc.TaskFees != nil {
			fmt.Sscan(*sc.TaskFees, &fAmt)
		}
		if sc.EstimatedCost != nil {
			fmt.Sscan(*sc.EstimatedCost, &eAmt)
		}
		if sc.Hold != nil {
			fmt.Sscan(*sc.Hold, &hAmt)
		}
		acc.fees += fAmt
		acc.est += eAmt
		acc.hold += hAmt
		statByCur[*sc.Currency] = acc
	}
	if statByCur["TWD"].fees != 90 || statByCur["TWD"].est != 40 || statByCur["TWD"].hold != 0 ||
		statByCur["USD"].fees != 25 || statByCur["USD"].est != 14 || statByCur["USD"].hold != 70 {
		t.Fatalf("statistics currency reconciliation failed: %+v", statByCur)
	}
}

func TestPostgresEA5DirectCancellationAndPeriod(t *testing.T) {
	f, other, g1, _, db := ea5Fixtures(newPostgresFixture(t).
		withResourceHosts(routeNodeDirect, []Scope{{WorkspaceID: "ws-alpha", ProjectID: fixtureAlpha}}, "direct-metered"))
	model := ea5SetupOpenAIModel(t, f, "ea5-direct", "https://synthetic.invalid/v1", "", "assist", []string{routeNodeDirect}, nil)
	f.want(200, "PUT", "/admin/workspaces/ws-alpha/provider-grants/ea5-direct", testAdmin, "", map[string]bool{"enabled": true})
	binding := modelmeter.BindingDigest("https://synthetic.invalid/chat/completions", "direct-fixture")
	ea5Price(t, f, model, routeNodeDirect, primaryModelRoute, "USD", binding, 1, time.Now().AddDate(0, 0, -3), "20", "20", 5)

	consumer := f.key("ws-alpha", fixtureAlpha).Key
	const node = "direct-metered"
	token := unpack[issuedKey](t, f.want(201, "POST", "/admin/nodes", testAdmin, "", map[string]any{
		"id": node, "name": node, "kind": "worker", "mode": "managed", "model_route": "node_direct",
		"pool_id": "shared", "capacity": 1, "projects": []NodeProject{{WorkspaceID: "ws-alpha", ProjectID: fixtureAlpha}},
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
		"ready_models": []ProjectReadyModels{{NodeProject: NodeProject{WorkspaceID: "ws-alpha", ProjectID: fixtureAlpha}, ModelIDs: []string{"assist"}}}}
	report["agent_resource_capabilities"] = resourceCapabilities(agentresources.MaxResolveBytes)
	request(f, 200, "/register", report, setHeaders)
	ea5Budget(f, "ws-alpha", fixtureAlpha, "USD", "day", "hard", "240", "300")
	ea5Budget(f, "ws-alpha", fixtureAlpha, "TWD", "day", "hard", "240", "300")

	submitDirect := func(idempKey string) string {
		id, err := stSubmitTask(t, g1, consumer, "direct-agent", "work", model.ProviderModelRef, routeNodeDirect, 3,
			AgentPricing{Kind: "free"}, idempKey)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	task := submitDirect("pre-send-cancel")
	request(f, 204, "/claim", map[string]string{"request_id": "old-client"})
	claim := func(id string) assignment {
		wire := request(f, 200, "/claim", map[string]string{"request_id": id}, setHeaders)
		a := unpack[map[string]assignment](t, wire)["assignment"]
		f.loadTaskResources(node, token, a)
		return a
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
	checkFault(t, request(f, 400, path("reserve"), reserve("missing-accounting")), "invalid_request")
	checkFault(t, request(f, 403, path("reserve"), reserve("wrong-binding"), func(r *http.Request) {
		r.Header.Set(modelmeter.AccountingHeader, "1")
		r.Header.Set(modelmeter.BindingHeader, strings.Repeat("b", 64))
	}), errCostRoute.Code)

	held := unpack[modelReserveReply](t, request(f, 200, path("reserve"), reserve("undispatched"), setHeaders))
	if held.Accounting != 1 || held.Dispatch || held.Limits == nil || held.Limits.OutputTokens != 5 {
		t.Fatalf("reserve granted early dispatch or omitted the enforced bound: %+v", held)
	}
	if err := g1.providerTx(context.Background(), func(op *operation) error {
		state, err := op.task(task)
		if err != nil {
			return err
		}
		_, err = op.cancel(state.Task)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	checkFault(t, request(other, 409, path("start"), start("undispatched"), setHeaders), "stale_lease")
	entry := ea5Entry(t, ea5Costs(t, f, "workspace_id=ws-alpha&project_id="+fixtureAlpha), "undispatched")
	if entry.Hold != nil || entry.Outcome != modelNotSent {
		t.Fatalf("cancellation did not release proven unsent reservation: %+v", entry)
	}
	f.finish(200, node, token, a, "cancelled", "")

	submitDirect("pre-send-expiry")
	a = claim("expires")
	request(f, 200, path("reserve"), reserve("expired-before-send"), setHeaders)
	ea3Exec(t, db, `UPDATE gateway_attempts SET expires_at=clock_timestamp()-interval '1 second' WHERE id=$1`, a.AttemptID)
	checkFault(t, request(other, 409, path("start"), start("expired-before-send"), setHeaders), "stale_lease")
	f.finish(200, node, token, a, "cancelled", "")
	expired := ea5Entry(t, ea5Costs(t, f, "workspace_id=ws-alpha&project_id="+fixtureAlpha), "expired-before-send")
	if expired.State != ledgerReleased || expired.Outcome != modelNotSent {
		t.Fatalf("lease expiry did not release the reservation: %+v", expired)
	}

	task = submitDirect("cross-period")
	a = claim("rollover")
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
	opts := modelReservationOptions{ref: model.ProviderModelRef, requestHash: bytes.Repeat([]byte{0xaa}, 32), bindingDigest: binding}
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
	if _, err := db.Exec(`UPDATE gateway_tasks SET status='cancelling',reason_code='user_cancelled' WHERE id=$1`, task); err != nil {
		t.Fatal(err)
	}
	f.finish(200, node, token, a, "cancelled", "")

	page := ea5Costs(t, other, "workspace_id=ws-alpha&project_id="+fixtureAlpha+"&from="+url.QueryEscape(periodStart.AddDate(0, 0, -1).Format(time.RFC3339)))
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

func TestPostgresEA5ScopedCosts(t *testing.T) {
	f, _, _, g2, db := ea5Fixtures(newPostgresFixture(t))
	ea5Budget(f, "ws-alpha", fixtureAlpha, "TWD", "month", "shadow", "10", "99")
	ea5Budget(f, "ws-beta", fixtureBeta, "TWD", "month", "shadow", "0", "99")

	// Rejected legacy_model filter and missing workspace_id.
	checkFault(t, f.want(400, "GET", "/admin/costs?source=legacy_model", testAdmin, "", nil), "invalid_request")
	checkFault(t, f.want(400, "GET", "/admin/costs?project_id="+fixtureAlpha, testAdmin, "", nil), "invalid_request")

	// Seed settled managed_model and task_fee receipts across ws-alpha/alpha, ws-alpha/gamma, and ws-beta/beta.
	at := time.Now().UTC().Add(-time.Minute)
	seedHistory := func(ws, p, taskID string, fee int64, route string) string {
		seedScopedTask(t, db, f.key(ws, p).Key, Task{ID: taskID, CreatedAt: at, Status: "succeeded"})
		attemptID := seedStatisticsAttempt(t, db, taskID, 1, at, route)
		if fee > 0 {
			ea3Exec(t, db, `INSERT INTO gateway_task_charges (task_id,amount_minor,currency,charged_at) VALUES ($1,$2,'TWD',$3)`, taskID, fee, at)
		}
		return attemptID
	}
	_ = stNodeWithReady(f, "statistics-node", routeGateway, nil, NodeProject{WorkspaceID: "ws-alpha", ProjectID: fixtureAlpha})
	alphaAttempt := seedHistory("ws-alpha", fixtureAlpha, "t-alpha", 77, routeGateway)
	_ = seedHistory("ws-alpha", fixtureGamma, "t-gamma", 55, routeGateway)
	_ = seedHistory("ws-beta", fixtureBeta, "t-beta", 88, routeGateway)
	_ = seedHistory("ws-alpha", fixtureAlpha, "t-ext", 0, routeExternal)

	ea3Exec(t, db, `INSERT INTO gateway_providers (id,kind,name,endpoint,enabled) VALUES ('p-alpha','openai_compatible','Alpha','https://example.invalid/v1',true)`)
	ea3Exec(t, db, `INSERT INTO gateway_provider_models (provider_id,model_id) VALUES ('p-alpha','assist')`)
	ea3Exec(t, db, `INSERT INTO gateway_model_calls (attempt_id,request_id,request_hash,status) VALUES ($1,'alpha-managed','h','succeeded')`, alphaAttempt)
	ea3Exec(t, db, `INSERT INTO gateway_model_ledger (attempt_id,request_id,route_attempt,route_key,workspace_id,project_id,
		provider_id,model_id,model_version,model_route,reserved_at,period_start,period_end,currency,price_snapshot,
		reserved_cost_micros,state,outcome,reason_code,input_tokens,output_tokens,estimated_cost_micros)
		VALUES ($1,'alpha-managed',1,'primary','ws-alpha','`+fixtureAlpha+`','p-alpha','assist',1,'gateway',$2,$2,$3,'TWD',
		'{"version":1,"input_micros_per_token":"3","output_micros_per_token":"8"}',40,'settled','succeeded','estimated',2,1,14)`,
		alphaAttempt, at, at.Add(time.Hour))

	scoped := testAdminPrefix + workbenchBusinessManager + "|ws-alpha"
	loadScoped := func(query string) costPage {
		t.Helper()
		return unpack[costPage](t, f.want(200, "GET", "/admin/costs?"+query, scoped, "", nil))
	}
	checkFault(t, f.want(404, "GET", "/admin/costs?workspace_id=ws-beta&project_id="+fixtureBeta, scoped, "", nil), "not_found")
	checkFault(t, f.want(404, "GET", "/admin/costs?workspace_id=ws-beta&project_id="+fixtureAlpha, scoped, "", nil), "not_found")
	checkFault(t, f.want(403, "GET", "/admin/costs?workspace_id=ws-alpha&project_id="+fixtureAlpha,
		testAdminPrefix+workbenchAudit+"|ws-alpha", "", nil), "forbidden")
	alphaPage := loadScoped("workspace_id=ws-alpha&project_id=" + fixtureAlpha)

	if len(alphaPage.Entries) != 3 || len(alphaPage.Budgets) != 1 || alphaPage.Budgets[0].Status != "warning" ||
		!slices.ContainsFunc(alphaPage.Entries, func(e costEntry) bool {
			return e.TaskID == "t-alpha" && e.Source == "managed_model" && e.RequestID == "alpha-managed" &&
				e.ProviderID != nil && *e.ProviderID == "p-alpha"
		}) ||
		!slices.ContainsFunc(alphaPage.Entries, func(e costEntry) bool {
			return e.TaskID == "t-ext" && e.Source == "external" && e.Outcome == modelUnknown
		}) {
		t.Fatalf("scoped alpha cost projection mismatch: %+v", alphaPage)
	}
	for _, e := range alphaPage.Entries {
		if e.TaskID == "t-gamma" || e.TaskID == "t-beta" {
			t.Fatalf("alpha cost query leaked sibling/foreign task: %+v", e)
		}
	}
	wsAll := loadScoped("")
	if !slices.ContainsFunc(wsAll.Entries, func(e costEntry) bool { return e.TaskID == "t-gamma" }) ||
		slices.ContainsFunc(wsAll.Entries, func(e costEntry) bool { return e.TaskID == "t-beta" }) {
		t.Fatalf("workspace-level query leaked foreign workspace or missed sibling project: %+v", wsAll.Entries)
	}

	// Hard budget rejects external route claims.
	ea5Budget(f, "ws-alpha", fixtureAlpha, "TWD", "month", "hard", "0", "99")
	extNode := unpack[issuedKey](t, f.want(201, "POST", "/admin/nodes", testAdmin, "", map[string]any{
		"id": "external-ea5", "name": "External", "kind": "worker", "mode": "self_managed", "model_route": "external",
		"pool_id": "shared", "capacity": 1, "projects": []NodeProject{{WorkspaceID: "ws-alpha", ProjectID: fixtureAlpha}},
	})).Token
	f.want(200, "POST", "/nodes/external-ea5/register", extNode, "", map[string]any{
		"kind": "worker", "model_route": "external", "capabilities": []string{"work"},
	})
	extConsumer := f.key("ws-alpha", fixtureAlpha).Key
	f.externalProvider("ws-alpha", "cost-fixture-manager", "assist")
	ref := ProviderModelRef{ProviderID: "cost-fixture-manager", ModelID: "assist"}
	if _, err := stSubmitTask(t, g2, extConsumer, "external-agent", "work", ref, routeExternal, 0,
		AgentPricing{Kind: "free"}, "external-denied"); err != nil {
		t.Fatal(err)
	}
	f.claim(204, "external-ea5", extNode, "external-hard")
}
