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

// tenantServer is the data plane with a tenant taken from a test header. API
// keys carry none, so only an OAuth front end would set it in a deployment.
func (f acc) tenantServer() *httptest.Server {
	f.t.Helper()
	d := a2a.Dispatcher{Identity: f.g.ids, Catalog: f.g.catalog, Scheduler: f.g.engine,
		Open: func(_ context.Context, c a2a.Caller) (a2a.Repository, error) {
			return store.Tasks{Pool: f.g.pool, Redis: f.g.redis, Caller: c, Objects: f.g.objects}, nil
		}}
	bind := func(r *http.Request, project string) (a2a.Session, error) {
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		k, err := f.g.ids.AuthenticateKey(r.Context(), identity.Scope{WorkspaceID: "w", ProjectID: project}, token)
		if err != nil {
			return a2a.Session{}, protocol.ErrAuth
		}
		return d.Session(r.Context(), a2a.Caller{Key: k, KeyID: k.KeyID, Tenant: r.Header.Get("Test-Tenant"),
			ProjectGrant: identity.ProjectGrant{WorkspaceID: "w", ProjectID: project, ClientID: k.ClientID}})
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

func TestAcceptanceTenantIsolation(t *testing.T) { // A2, B5
	f := newAcc(t)
	node, w := f.outbound("node", "worker")
	id := f.pairedTask("node", "k", w)
	other := f.withT(t)
	other.srv = f.tenantServer()
	g := acc{other}
	as := func(tenant string) accReq {
		return accReq{header: map[string]string{"Test-Tenant": tenant}}
	}
	check := func() {
		t.Helper()
		for _, path := range []string{"agents/node/http/v1/tasks/" + id, "agents/node/http/v1/tasks"} {
			r := as("other")
			r.method, r.path, r.ext = "GET", path, accUsage
			if res := g.do(r); res.status == 200 && (strings.Contains(string(res.body), id) || strings.Contains(string(res.body), "0.0125")) {
				t.Fatalf("another tenant read %s: %s", path, res.body)
			}
		}
		for _, key := range []string{"k-first", "k-reply"} {
			res := g.do(accReq{method: "GET", path: "agents/node/http/v1/tasks?pageSize=1", ext: accRecovery + "," + accUsage,
				header: map[string]string{"Test-Tenant": "other", "Corgi-Message-Id": accEncode(key)}})
			if strings.Contains(string(res.body), id) || res.header.Get("Corgi-Lookup") == "found" {
				t.Fatalf("another tenant recovered %s: %s", key, res.body)
			}
		}
	}
	check()
	f.exec(`UPDATE catalog_upstream_agents SET enabled=false WHERE agent_id=$1`, node)
	check()
}
