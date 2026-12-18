package integration

import (
	"database/sql"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/gateway"
)

const (
	spSource        = "ac_erp"
	spOtherProvider = "fixture-secondary"
	spBindingPath   = "/v1/admin/workspaces/" + workspace + "/subproject-bindings"
)

type spExecutionFixture struct {
	h                    harness
	db                   *sql.DB
	parent               project
	caller, other, owner api
	token, lineage       string
	workers              map[string]api
	renewProvider        func()
	renewProviderAt      func(string)
	hosts                []gateway.AgentResourcePolicyHostApproval
	backend              atomic.Pointer[url.URL]
}

func newSPExecutionFixture(t *testing.T) *spExecutionFixture {
	t.Helper()
	cfg := governanceTestConfig(t)
	cfg.HeartbeatInterval, cfg.LeaseTTL = time.Minute, 3*time.Minute
	h, p := workerHarness(t, cfg, "", workspace, "testing", "default", []string{modelID}, nil, "gateway", "parent-worker")
	db, err := sql.Open("postgres", cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	f := &spExecutionFixture{h: h, db: db, parent: p, owner: spControlAdmins(t, cfg)("owner"), workers: map[string]api{}}
	f.renewProviderAt = h.providerHeartbeat(t, workspace, gatewayProviderID, modelID)
	base := h.admin.base
	f.renewProvider = func() { f.renewProviderAt(base) }
	h.externalProvider(t, workspace, spOtherProvider, modelID)
	agents := []string{"writer", "reviewer", "auditor", "editor"}
	for _, id := range agents {
		h.createAgent(t, id, "gateway", gatewayProviderID, modelID, nil, fixedPrice(priceMinor))
		h.assignAgent(t, p, id)
	}
	h.createAgent(t, "alternate", "gateway", spOtherProvider, modelID, nil, fixedPrice(2*priceMinor))
	h.publish(t, p, agents...)
	registerGatewayFixtureNode(t, h, p, "parent-worker")
	k := spIssueClient(t, h, p, spSource)
	f.token, f.lineage = k.Token, k.Key.LineageID
	// SDK probes retain the original URL and counters as immutable host
	// approvals change. Direct fixture traffic bypasses only the counters.
	f.hosts = []gateway.AgentResourcePolicyHostApproval{fixtureResourceHost(p, "parent-worker", "gateway")}
	f.route(t, h)
	endpoint := httptest.NewServer(&httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) { r.SetURL(f.backend.Load()) }})
	t.Cleanup(endpoint.Close)
	endpoint.Client().Timeout = 3 * time.Second
	f.h.proxy = newGatewayProxy(t, endpoint.URL)
	f.caller = api{base: endpoint.URL, client: endpoint.Client(), token: k.Token}
	f.parent.consumer = f.caller
	f.other = f.caller
	f.other.token = spIssueClient(t, h, p, "ac_audit").Token
	h.assignDefault(t, f.parent, "writer")
	h.assignDefault(t, f.parent, "reviewer")
	p.consumer = f.other
	h.assignDefault(t, p, "auditor")
	f.owner.want(t, 200, "PATCH", projectPath(workspace, p.id)+"/subproject-policy", object{"revision": 1, "accessClient": spSource, "createSubproject": true})
	return f
}

func spIssueClient(t *testing.T, h harness, p project, client string) consumerEventKey {
	t.Helper()
	gs := grants(p.id)
	gs[0]["actions"] = append(gs[0]["actions"].([]string), "requestAgent")
	h.admin.want(t, 200, "PUT", "/v1/admin/workspaces/"+p.workspace+"/access-clients/"+client, object{"name": client, "enabled": true, "revision": h.admin.revision(t, p.workspace), "grants": gs})
	body := h.admin.keyBody(t, client, p)
	body["accessClient"], body["grants"] = client, gs
	return readJSON[consumerEventKey](t, h.admin.want(t, 201, "POST", workspaceKeys(p.workspace), body))
}

func (f *spExecutionFixture) route(t *testing.T, h harness) {
	t.Helper()
	target, err := url.Parse(h.admin.base)
	if err != nil {
		t.Fatal(err)
	}
	f.backend.Store(target)
}

func (f *spExecutionFixture) child(id string) project {
	return project{id: id, workspace: workspace, pool: "default", consumer: f.caller, admin: f.h.admin}
}

func (f *spExecutionFixture) create(t *testing.T, external string) project {
	t.Helper()
	req := spControlCase{Body: object{"externalProjectId": external, "name": external}, Headers: map[string]string{"Idempotency-Key": "create-" + external}}
	result := req.post(t, f.caller, "/v1/projects/testing/subprojects", 201, "")
	spCheckFields(t, result, object{"status": "PENDING_CONFIGURATION", "total": float64(2), "available": float64(0), "configured": float64(0)})
	return f.child(result["id"].(string))
}

func spWorker(p project) string { return "worker-" + p.id }

func (f *spExecutionFixture) renew(t *testing.T) {
	t.Helper()
	f.renewProvider()
	for id, node := range f.workers {
		node.want(t, 200, "POST", "/v1/nodes/"+spWorker(f.child(id))+"/register", gatewayFixtureRegistration())
	}
}

// Approve the new worker host on a second Gateway without reconnecting the SDK.
func (f *spExecutionFixture) prepare(t *testing.T, p project, alias string) {
	t.Helper()
	if alias != "writer" && alias != "alternate" && alias != "reviewer" {
		t.Fatalf("unknown publication %s", alias)
	}
	if _, ok := f.workers[p.id]; ok {
		return
	}
	node := spWorker(p)
	f.hosts = append(f.hosts, fixtureResourceHost(p, node, "gateway"))
	h := openHarness(t, f.h.cfg, "", f.hosts...)
	policy := fixturePolicy(p.pool, []string{modelID}, nil)
	// Keep one slot available while the removed requirement has queued work.
	policy["max_concurrency"] = 2
	h.admin.want(t, 200, "PUT", projectPath(workspace, p.id)+"/policy", object{"expected_version": 1, "limits": policy, "policy": policy})
	for _, id := range []string{"writer", "reviewer", "alternate"} {
		h.assignAgent(t, p, id)
	}
	h.publishTargets(t, p, object{"team": object{"strategy": "ordered", "agent_ids": []string{"writer", "reviewer"}}}, "writer", "reviewer", "alternate")
	worker := registerGatewayFixtureNode(t, h, p, node)
	// Finish and fetch artifacts on the same backend after another child is added.
	worker.base, worker.client = f.caller.base, f.caller.client
	f.workers[p.id] = worker
	f.owner = spControlAdmins(t, h.cfg, f.hosts...)("owner")
	f.route(t, h)
	f.h.admin = h.admin
}

func (f *spExecutionFixture) proposal(t *testing.T, p project, name, alias string, enabled bool) object {
	t.Helper()
	var id string
	var revision int64
	if err := f.db.QueryRowContext(t.Context(), `SELECT id,current_revision FROM gateway_publications
 WHERE workspace_id=$1 AND project_id=$2 AND alias=$3 AND enabled`, p.workspace, p.id, alias).Scan(&id, &revision); err != nil {
		t.Fatal(err)
	}
	return object{"name": name, "publicationId": id, "publicationRevision": revision, "enabled": enabled}
}

func spBindingsPath(w string) string { return "/v1/admin/workspaces/" + w + "/subproject-bindings" }

func (f *spExecutionFixture) preview(t *testing.T, p project, rows ...object) object {
	t.Helper()
	detail := readJSON[struct{ Revision int64 }](t, f.caller.want(t, 200, "GET", spDetail(p), nil))
	body := object{"projectId": p.id, "revision": detail.Revision, "bindings": rows}
	plan := readJSON[struct{ PreviewHash string }](t, f.owner.want(t, 200, "POST", spBindingsPath(p.workspace)+"/preview", body))
	if plan.PreviewHash == "" {
		t.Fatal("missing preview hash")
	}
	body["previewHash"] = plan.PreviewHash
	return body
}

func (f *spExecutionFixture) configure(t *testing.T, p project, name, alias string, enabled bool) {
	t.Helper()
	body := f.preview(t, p, f.proposal(t, p, name, alias, enabled))
	result := readJSON[struct {
		Revision int64
		AuditID  string
	}](t, f.owner.want(t, 200, "POST", spBindingsPath(p.workspace)+"/apply", body))
	if result.Revision <= body["revision"].(int64) || result.AuditID == "" {
		t.Fatalf("missing revision or audit reference: %+v", result)
	}
}

func (f *spExecutionFixture) enable(t *testing.T, p project, name string) {
	t.Helper()
	f.prepare(t, p, name)
	f.configure(t, p, name, name, true)
}

func (f *spExecutionFixture) finish(t *testing.T, p project, id string) {
	t.Helper()
	before := f.counts(t, p)
	node := f.workers[p.id]
	work := claimFixtureTask(t, node, spWorker(p), id)
	expect(t, "worker scope", work.ProjectID, p.id)
	running := before
	running.Reservations++
	f.checkCounts(t, p, running)
	finishFixtureTask(t, node, spWorker(p), work, "succeeded")
	before.Receipts++
	f.checkCounts(t, p, before)
}

// Reservations is the outstanding model request count. Each fixture task
// reserves exactly one request and releases it at completion.
type spExecutionCounts struct{ Tasks, Dispatches, Reservations, Receipts int }

func (f *spExecutionFixture) counts(t *testing.T, p project) spExecutionCounts {
	t.Helper()
	return executionCounts(t, f.db, p)
}

func executionCounts(t *testing.T, db *sql.DB, p project) spExecutionCounts {
	t.Helper()
	var c spExecutionCounts
	if err := db.QueryRowContext(t.Context(), `SELECT
 (SELECT count(*) FROM gateway_tasks WHERE workspace_id=$1 AND project_id=$2),
 (SELECT count(*) FROM gateway_dispatches WHERE workspace_id=$1 AND project_id=$2),
 model_reserved,
 (SELECT count(*) FROM gateway_task_charges c JOIN gateway_tasks t ON t.id=c.task_id WHERE t.workspace_id=$1 AND t.project_id=$2)
 FROM gateway_projects WHERE workspace_id=$1 AND id=$2`, workspace, p.id).Scan(&c.Tasks, &c.Dispatches, &c.Reservations, &c.Receipts); err != nil {
		t.Fatal(err)
	}
	return c
}

func spRoot(p project) string   { return "/v1/projects/" + p.id }
func spDetail(p project) string { return "/v1/projects/testing/subprojects/" + p.id }

func (f *spExecutionFixture) checkCounts(t *testing.T, p project, want spExecutionCounts) {
	t.Helper()
	got := f.counts(t, p)
	t.Logf("%s %+v", p.id, got)
	expect(t, "execution counts", got, want)
	expect(t, "no parent fallback", f.counts(t, f.parent), spExecutionCounts{})
}

func (f *spExecutionFixture) mutate(t *testing.T, query string, args ...any) {
	t.Helper()
	res, err := f.db.ExecContext(t.Context(), query, args...)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := res.RowsAffected(); n != 1 || err != nil {
		t.Fatalf("fixture changed %d rows: %v", n, err)
	}
}
