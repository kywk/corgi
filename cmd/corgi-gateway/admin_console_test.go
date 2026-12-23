package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	"github.com/whippet/corgi/internal/catalog"
	cp "github.com/whippet/corgi/internal/controlplane"
	"github.com/whippet/corgi/internal/governance"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/scheduler/dispatch"
)

// The console once offered 19 actions that no handler served. Every
// operation named in the page list must exist in the running Gateway.
func TestConsoleActionsAreServed(t *testing.T) {
	source, err := os.ReadFile("../../ui/admin/src/pages.ts")
	if err != nil {
		t.Fatal(err)
	}
	var contract struct {
		Paths map[string]map[string]struct{ OperationID string }
	}
	raw, err := os.ReadFile("../../contracts/openapi-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &contract); err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	for _, item := range contract.Paths {
		for _, op := range item {
			known[op.OperationID] = true
		}
	}
	served, used := (gateway{}).buildAdminOps(), 0
	for path, item := range contract.Paths {
		for _, op := range item {
			// The session endpoints are served by the admin handler itself.
			if strings.HasPrefix(path, "/v1/admin/") && !strings.HasPrefix(path, "/v1/admin/session") && served[op.OperationID] == nil {
				t.Errorf("the contract has %s but the Gateway has no handler", op.OperationID)
			}
		}
	}
	for _, m := range regexp.MustCompile(`'([a-z][A-Za-z0-9]+)'`).FindAllStringSubmatch(string(source), -1) {
		if !known[m[1]] {
			continue
		}
		used++
		if served[m[1]] == nil {
			t.Errorf("the console offers %s but the Gateway has no handler", m[1])
		}
	}
	if used < 20 {
		t.Fatalf("only %d operations found; has pages.ts changed format?", used)
	}
}

func TestAuditListAfterReview(t *testing.T) {
	f := newAccessFixture(t)
	ctx, scope := t.Context(), catalog.Scope{WorkspaceID: "w", ProjectID: accessProject}
	db := f.db
	gov, cat := governance.Store{Pool: db}, catalog.Store{Pool: db}
	if err := cat.CreateUpstreamAgent(ctx, catalog.UpstreamAgent{Agent: catalog.Agent{Scope: scope, AgentID: "agt", Name: "A"}, Alias: "summary", ConnectionMode: "outbound"}); err != nil {
		t.Fatal(err)
	}
	if err := gov.Submit(ctx, governance.Target{WorkspaceID: "w", ProjectID: accessProject, Alias: "summary", Revision: 1}, "rev", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := gov.AppendAudit(ctx, governance.AuditLog{AuditID: "aud", WorkspaceID: "w", Actor: "alice", Action: "workspace.note", Subject: "w"}); err != nil {
		t.Fatal(err)
	}
	h := cp.New(cp.Config{Admin: cp.Admin{
		Sessions:   identity.Admin{Store: f.ids, Origin: "http://localhost"},
		Authorize:  func(context.Context, cp.Command) error { return nil },
		Operations: map[string]cp.Operation{"listAuditEvents": cp.AuditEvents(gov)},
	}})
	for query, subject := range map[string]string{"&projectId=" + accessProject: "summary", "": "w"} {
		r := httptest.NewRequest("GET", "http://localhost/v1/admin/audit?workspaceId=w"+query, nil)
		r.AddCookie(&http.Cookie{Name: identity.SessionCookie, Value: f.cookie})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var out struct {
			Events []struct {
				Subject string
				Actor   struct{ ID string }
			}
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out.Events) != 1 || out.Events[0].Subject != subject || out.Events[0].Actor.ID != "alice" {
			t.Fatalf("%q: %d %s", query, w.Code, w.Body)
		}
	}
}

func TestDirectRunnerReusesConnections(t *testing.T) {
	var opened atomic.Int32
	srv := httptest.NewUnstartedServer(a2asrv.NewRESTHandler(&mockDirectHandler{state: sdk.TaskStateCompleted}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			opened.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()
	allow, err := httpkit.ParseUpstreamAllowlist("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	runner := newDirectRunner(nil, allow, 0)
	defer runner.client.CloseIdleConnections()
	for range 20 {
		if _, err := runner.RunDirect(t.Context(), dispatch.DirectDispatchInput{
			AttemptID: "att", Agent: dispatch.WorkerRecord{AgentID: "a", Endpoint: srv.URL, AuthType: "none"}, Input: json.RawMessage(`{}`),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if n := opened.Load(); n != 1 {
		t.Fatalf("20 dispatches opened %d connections", n)
	}
}
