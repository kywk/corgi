package integration

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// Adapt a separate one-test credential to the named admin identity fixture.
// The consumer endpoint never accepts this credential as a project Key.
func spSDKAdmin(t *testing.T, owner api) (string, string) {
	t.Helper()
	target, err := url.Parse(owner.base)
	if err != nil {
		t.Fatal(err)
	}
	token := rand.Text()
	proxy := &httputil.ReverseProxy{Transport: owner.client.Transport, Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(target)
		r.Out.Header.Del("Authorization")
		r.Out.Header.Set("X-Integration-Actor", owner.actor)
	}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/v1/admin/") || r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", 401)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server.URL, token
}

func TestSubprojectLiveGovernance(t *testing.T) {
	if os.Getenv("CORGI_TEST_LIVE_SDK") != "1" {
		t.Skip("set CORGI_TEST_LIVE_SDK=1 to run the governance examples")
	}
	for _, lang := range []string{"go", "java", "node"} {
		t.Run(lang, func(t *testing.T) {
			f := newSPExecutionFixture(t)
			external := "governance-" + lang
			children := []project{f.create(t, external), f.create(t, external+"-B")}
			for _, p := range children {
				f.prepare(t, p, "writer")
			}
			endpoint, token := spSDKAdmin(t, f.owner)
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			proxy := f.h.proxy
			cmd := subprojectExample(ctx, lang, proxy.base, f.token, external, "0")
			cmd.Env = append(cmd.Env, "CORGI_SP3_LIVE=1", "CORGI_ADMIN_ENDPOINT="+endpoint, "CORGI_ADMIN_TOKEN="+token, "CORGI_WORKSPACE="+workspace)
			for i, p := range children {
				binding := f.proposal(t, p, "writer", "writer", true)
				cmd.Env = append(cmd.Env, fmt.Sprintf("CORGI_PUBLICATION_%c=%s", 'A'+i, binding["publicationId"]), fmt.Sprintf("CORGI_REVISION_%c=%d", 'A'+i, binding["publicationRevision"]))
			}
			out, err := cmd.CombinedOutput()
			if bytes.Contains(out, []byte(token)) || bytes.Contains(out, []byte(f.token)) {
				t.Fatal("example exposed a credential")
			}
			if err != nil || !bytes.Contains(out, []byte("SP3_OK "+children[0].id+" "+children[1].id)) {
				t.Fatalf("governance example: %v %s", err, out)
			}
			// The wire contract accepts both a parent Slug and its canonical ID.
			if proxy.count(spCollection+"/status-query", 200)+proxy.count(spRoot(f.parent)+"/subprojects/status-query", 200) != 2 {
				t.Fatal("missing status queries")
			}
			for i, p := range children {
				expect(t, "batch query did not open a heartbeat", proxy.count(spRoot(p)+"/availability", 0), 0)
				f.checkCounts(t, p, spExecutionCounts{})
				detail := readJSON[object](t, f.caller.want(t, 200, "GET", spDetail(p), nil))
				if i == 0 {
					spCheckFields(t, detail, object{"name": "Reviewed", "revision": float64(4), "status": "ARCHIVED"})
				} else {
					spCheckFields(t, detail, object{"revision": float64(2), "configured": float64(1)})
				}
				var count int
				if err := f.db.QueryRowContext(t.Context(), `SELECT count(*) FROM gateway_audit WHERE project_id=$1 AND actor_id='owner' AND action='subproject.bindings.apply' AND outcome='ok'`, p.id).Scan(&count); err != nil || count != 1 {
					t.Fatalf("apply count=%d err=%v", count, err)
				}
			}
		})
	}
}
