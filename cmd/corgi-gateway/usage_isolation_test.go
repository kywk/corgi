package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/dataplane/a2a"
	"github.com/whippet/corgi/internal/dataplane/a2a/store"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/protocol"
)

// session is what an authenticated caller gets, with a chosen tenant. API keys
// carry none, so only an OAuth front end would set it in a deployment.
func (f consumerFixture) session(ctx context.Context, project, token, tenant string) (a2a.Session, error) {
	d := a2a.Dispatcher{Identity: f.g.ids, Catalog: f.g.catalog, Scheduler: f.g.engine,
		Open: func(_ context.Context, c a2a.Caller) (a2a.Repository, error) {
			return store.Tasks{Pool: f.g.pool, Redis: f.g.redis, Caller: c, Objects: f.g.objects}, nil
		}}
	k, err := f.g.ids.AuthenticateKey(ctx, identity.Scope{WorkspaceID: "w", ProjectID: project}, token)
	if err != nil {
		return a2a.Session{}, protocol.ErrAuth
	}
	return d.Session(ctx, a2a.Caller{Key: k, KeyID: k.KeyID, Tenant: tenant,
		ProjectGrant: identity.ProjectGrant{WorkspaceID: "w", ProjectID: project, ClientID: k.ClientID}})
}

func (f consumerFixture) tenantServer() *httptest.Server {
	f.t.Helper()
	bind := func(r *http.Request, project string) (a2a.Session, error) {
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		return f.session(r.Context(), project, token, r.Header.Get("Test-Tenant"))
	}
	h, err := a2a.Handler(bind, f.g.public, f.g.engine.KeyID, f.g.engine.Key)
	if err != nil {
		f.t.Fatal(err)
	}
	mux := http.NewServeMux()
	a2a.Mount(mux, httpkit.WriteDeadline(f.g.writeTimeout(), h))
	srv := httptest.NewServer(mux)
	f.t.Cleanup(srv.Close)
	return srv
}

func TestTenantIsolation(t *testing.T) {
	f := newConsumerFixture(t)
	node, w := f.outbound("node", "worker")
	id := f.pairedTask("node", "k", w)
	other := f.withT(t)
	other.srv = f.tenantServer()
	g := consumerFixture{other}
	as := func(tenant string) consumerRequest {
		return consumerRequest{header: map[string]string{"Test-Tenant": tenant}}
	}
	check := func() {
		t.Helper()
		for _, path := range []string{"agents/node/http/v1/tasks/" + id, "agents/node/http/v1/tasks"} {
			r := as("other")
			r.method, r.path, r.ext = "GET", path, usageURI
			if res := g.do(r); res.status == 200 && (strings.Contains(string(res.body), id) || strings.Contains(string(res.body), "0.0125")) {
				t.Fatalf("another tenant read %s: %s", path, res.body)
			}
		}
		for _, key := range []string{"k-first", "k-reply"} {
			res := g.do(consumerRequest{method: "GET", path: "agents/node/http/v1/tasks?pageSize=1", ext: recoveryURI + "," + usageURI,
				header: map[string]string{"Test-Tenant": "other", "Corgi-Message-Id": encodeMessageID(key)}})
			if strings.Contains(string(res.body), id) || res.header.Get("Corgi-Lookup") == "found" {
				t.Fatalf("another tenant recovered %s: %s", key, res.body)
			}
		}
	}
	check()
	f.exec(`UPDATE catalog_upstream_agents SET enabled=false WHERE agent_id=$1`, node)
	check()
}

// The ledger reader has its own ownership check, the same one as Evidence, and
// does not rely on the caller having loaded the task first.
func TestUsageReaderChecksOwnership(t *testing.T) {
	f := newConsumerFixture(t)
	_, w := f.outbound("node", "worker")
	task := protocol.Task{ID: f.reported(w, "m1", fullReport())}
	if err := f.g.pool.QueryRow(t.Context(), `SELECT version FROM scheduler_tasks WHERE task_id=$1`, task.ID).Scan(&task.Version); err != nil {
		t.Fatal(err)
	}
	read := func(project, token, tenant string) *a2a.TaskUsage {
		t.Helper()
		s, err := f.session(t.Context(), project, token, tenant)
		if err != nil {
			t.Fatal(err)
		}
		u, err := s.Usage(t.Context(), task)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	res := f.do(consumerRequest{method: "POST", path: "subprojects", body: `{"externalProjectId":"ext","name":"Child"}`, header: map[string]string{"Idempotency-Key": "child"}})
	child, _ := res.json201(t)["id"].(string)
	if res.status != 201 || child == "" {
		t.Fatalf("child: %d %s", res.status, res.body)
	}
	if u := read(projectID, f.apiKey, ""); u == nil || u.EstimatedCost != "0.0125" {
		t.Fatalf("the owner: %+v", u)
	}
	if u := read(projectID, f.key("ac_other", "other-key"), ""); u != nil {
		t.Fatalf("another client: %+v", u)
	}
	if u := read(child, f.apiKey, ""); u != nil {
		t.Fatalf("another project: %+v", u)
	}
	if u := read(projectID, f.apiKey, "other"); u != nil {
		t.Fatalf("another tenant: %+v", u)
	}
}
