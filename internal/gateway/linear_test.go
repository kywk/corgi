package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/testdb"
)

func linearFixture(t *testing.T) linearSave {
	t.Helper()
	data, err := os.ReadFile("../../contracts/fixtures/linear-workflow/save.json")
	if err != nil {
		t.Fatal(err)
	}
	var save linearSave
	if err := json.Unmarshal(data, &save); err != nil {
		t.Fatal(err)
	}
	return save
}

func TestLinearRoutes(t *testing.T) {
	g := Gateway{mux: http.NewServeMux()}
	g.routes()
	for _, path := range []string{
		"/v1/projects/" + fixtureQA + "/workflow-runs", "/v1/projects/" + fixtureQA + "/workflow-runs/r/cancel", "/v1/projects/" + fixtureQA + "/workflow-runs/r/steps/1/resume",
		"/v1/projects/" + fixtureQA + "/linear-runs", "/v1/admin/workspaces/a/projects/" + fixtureQA + "/workflow-definitions/d/publish",
	} {
		_, pattern := g.mux.Handler(httptest.NewRequest("POST", path, nil))
		if pattern == "" || pattern == "/" {
			t.Fatal(path)
		}
	}
}

func TestLinearGraph(t *testing.T) {
	g := linearFixture(t).Graph
	slices.Reverse(g.Nodes)
	slices.Reverse(g.Edges)
	path, err := g.path()
	if err != nil || path[1].ID != "summary" || path[3].ID != "draft" {
		t.Fatal(path, err)
	}
	for name, mutate := range map[string]func(*linearGraph){
		"duplicate":   func(g *linearGraph) { g.Nodes[1].ID = "start" },
		"broken":      func(g *linearGraph) { g.Edges = g.Edges[1:] },
		"cycle":       func(g *linearGraph) { g.Edges[1].To = "end"; g.Edges[3].To = "check" },
		"branch":      func(g *linearGraph) { g.Edges = append(g.Edges, linearEdge{"summary", "draft"}) },
		"type":        func(g *linearGraph) { g.Nodes[3].Input = "json" },
		"timeout":     func(g *linearGraph) { g.Nodes[2].Timeout = 0 },
		"unpublished": func(g *linearGraph) { g.Nodes[1].Publication = 0 },
		"script":      func(g *linearGraph) { g.Nodes[1].Kind = "script" },
	} {
		t.Run(name, func(t *testing.T) {
			g := linearFixture(t).Graph
			mutate(&g)
			if name == "broken" {
				if _, err := g.index(); err != nil {
					t.Fatal("disconnected draft rejected", err)
				}
			}
			if _, err := g.path(); err == nil {
				t.Fatal("accepted invalid path")
			}
		})
	}
}

func TestLinearDeadlineAndReports(t *testing.T) {
	path, err := linearFixture(t).Graph.path()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	r := linearState{path: path}
	r.enter(path[1], now)
	r.advance(now)
	if r.Status != "waiting_approval" || !r.Deadline.Equal(now.Add(600*time.Second)) {
		t.Fatal(r)
	}
	op := operation{now: *r.Deadline}
	if err := op.syncLinear(&r); err != nil || r.Status != "expired" {
		t.Fatal(r, err)
	}
	r.Status, r.Stop = "reconciliation_required", "cancelled"
	r.Steps = []linearStep{{Task: "task", Attempt: "attempt"}}
	report := func(outcome string) error {
		op.request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"task_id":"task","attempt_id":"attempt","outcome":"`+outcome+`"}`))
		op.request.Header.Set("Content-Type", "application/json")
		op.event.Action = "linear.report"
		return op.reportLinear(&r)
	}
	if err := report("unknown"); err != nil || r.Status != "reconciliation_required" {
		t.Fatal(r, err)
	}
	if err := report("not_applied"); err != nil || r.Status != "cancelled" {
		t.Fatal(r, err)
	}
	if err := report("not_applied"); err != nil || op.event.Action != "" {
		t.Fatal("duplicate audit", err)
	}
	if err := report("applied"); err != errConflict {
		t.Fatal(err)
	}
}

func TestPostgresLinearWorkflow(t *testing.T) {
	scope := Scope{WorkspaceID: "alpha", ProjectID: fixtureQA}
	const worker = "linear-worker"
	f := newPostgresFixture(t).withResourceHosts(routeGateway, []Scope{scope}, worker)
	f.config.LeaseTTL = time.Minute
	admin := releaseTestAdmin(map[string][]RoleAssignment{"editor": superadmin, "manager": superadmin, policyTestAuthor: superadmin, policyTestReviewer: superadmin})
	admin.AgentResourcePolicyHostApprovals = f.resourceHosts
	admin.EvaluationScopes = []Scope{scope}
	f, app := startConsumerLineageFixture(f, admin, nil)
	snapshot := consumerFixtureSnapshot(testAgent, "work", 1)
	snapshot.Pricing = AgentPricing{Kind: "fixed", Currency: "TWD", AmountMinor: 10}

	policy := basicPolicy()
	policy.ModelRequestBudget = 10
	f.project("alpha", policy, policy, fixtureQA, fixtureOther)
	seedConsumerModel(t, app.db, scope.WorkspaceID, ProviderModelRef{ProviderID: snapshot.ProviderID, ModelID: snapshot.ModelID})
	f.addConsumerAgent(snapshot)
	seedConsumerAgent(t, app.db, scope, testAgent)
	publishResourceTestAgents(t, f, scope, 0, testAgent)
	owner := f.key("alpha", fixtureQA)
	approvedBinding(t, app, testdb.BindingTarget{WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, LineageID: owner.Key.LineageID, Alias: testAgent})
	key := owner.Token
	other := f.key("alpha", fixtureOther).Token
	token := f.node(worker, "managed", "alpha")
	project := releaseProjectPath(scope)
	d := project + "/workflow-definitions/handoff"
	b := linearFixture(t)
	b.Graph.Nodes[1].Target.ID = testAgent
	b.Graph.Nodes[3].Target.ID = testAgent
	rev := map[string]int{"revision": 1}
	f.releaseWant(200, "PUT", d, "editor", b)
	f.releaseWant(409, "PUT", d, "editor", b)
	f.releaseWant(200, "POST", d+"/validate", "editor", rev)
	f.releaseWant(409, "POST", d+"/publish", "editor", rev)
	f.releaseWant(200, "POST", d+"/trial", "editor", rev)
	f.releaseWant(403, "POST", d+"/approve", "editor", rev)
	f.releaseWant(200, "POST", d+"/approve", "manager", rev)
	f.releaseWant(200, "POST", d+"/publish", "editor", rev)
	start := map[string]any{"definition_id": "handoff", "version": 1, "input": "demo", "idempotency_key": "first"}
	host := func(path string, body any) linearRun {
		t.Helper()
		method := "POST"
		if body == nil {
			method = "GET"
		}
		return unpack[linearRun](t, f.want(200, method, "/projects/"+fixtureQA+path, key, "", body))
	}
	run := host("/linear-runs", start)
	if run.ID == "" || host("/linear-runs", start).ID != run.ID {
		t.Fatal(run)
	}
	path := "/linear-runs/" + run.ID
	f.want(404, "GET", "/projects/"+fixtureOther+path, other, "", nil)
	f.want(404, "GET", "/projects/"+fixtureQA+path, f.key("alpha", fixtureQA).Token, "", nil)
	*b.Expected = 1
	*b.Graph.Limit = 0
	f.releaseWant(200, "PUT", d, "editor", b)
	f.releaseWant(409, "POST", d+"/validate", "editor", map[string]int{"revision": 2})
	frozen := unpack[linearDefinition](t, f.releaseWant(200, "GET", d+"/versions/1", "editor", nil))
	if *frozen.Graph.Limit != 10 {
		t.Fatal("published snapshot changed")
	}
	dispatch := func(node string) linearRun { return host(path+"/dispatch", map[string]string{"node_id": node}) }
	step := dispatch("summary").Steps[0]
	if replay := dispatch("summary"); len(replay.Steps) != 1 || replay.Steps[0] != step {
		t.Fatal(replay)
	}
	a := f.claimLoaded(worker, token, "summary")
	var reserved int64
	if err := app.db.QueryRow("SELECT model_reserved FROM gateway_projects WHERE workspace_id=$1 AND id=$2", scope.WorkspaceID, scope.ProjectID).Scan(&reserved); err != nil || reserved != 1 {
		t.Fatal(reserved, err)
	}
	f.finish(200, worker, token, a, "succeeded", "fixture:summary")
	pending := host(path, nil)
	if pending.Status != "waiting_approval" {
		t.Fatal(pending)
	}
	approval := linearApproval{Node: "check", Task: a.TaskID, Version: a.LeaseVersion}
	f.releaseWant(403, "POST", project+path+"/approval", "editor", approval)
	f.releaseWant(200, "POST", project+path+"/approval", "manager", approval)
	f.releaseWant(200, "POST", project+path+"/approval", "manager", approval)
	dispatch("draft")
	next := f.claimLoaded(worker, token, "draft")
	if !strings.Contains(string(next.Input), "fixture:summary") {
		t.Fatal(string(next.Input))
	}
	f.finish(200, worker, token, next, "succeeded", "fixture:draft")
	if got := host(path, nil); got.Status != "succeeded" || len(got.Steps) != 2 {
		t.Fatal(got)
	}
	var count int
	if err := app.db.QueryRow("SELECT count(*) FROM gateway_audit WHERE request_id=$1 AND action='linear.dispatch' AND outcome='ok'", run.ID).Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
	if err := app.db.QueryRow(`SELECT count(*) FROM gateway_linear_steps s
 JOIN gateway_task_charges c ON c.task_id=s.task_id JOIN gateway_attempts a ON a.task_id=s.task_id
 WHERE s.run_id=$1 AND c.amount_minor=10 AND a.reclaimed_at IS NOT NULL`, run.ID).Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
	start["idempotency_key"] = "cancel"
	path = "/linear-runs/" + host("/linear-runs", start).ID
	dispatch("summary")
	active := f.claimLoaded(worker, token, "cancel")
	if got := host(path+"/cancel", struct{}{}); got.Status != "reconciliation_required" {
		t.Fatal(got)
	}
	f.finish(200, worker, token, active, "cancelled", "")
	report := map[string]string{"task_id": active.TaskID, "attempt_id": active.AttemptID, "outcome": "not_applied"}
	if got := host(path+"/reports", report); got.Status != "cancelled" {
		t.Fatal(got)
	}
}
