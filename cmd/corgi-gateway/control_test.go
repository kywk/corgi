package main

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"iter"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/config"
	"github.com/whippet/corgi/internal/platform/crypto"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/scheduler"
	"github.com/whippet/corgi/internal/scheduler/dispatch"
	"github.com/whippet/corgi/internal/testdb"
)

func newAdminTestServer(t *testing.T, g gateway, actor string) (*httptest.Server, *http.Cookie, string) {
	t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	g.public = "http://" + srv.Listener.Addr().String()
	h, err := g.handler(config.ControlPlane)
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler = checked(t, h)
	srv.Start()
	t.Cleanup(srv.Close)
	sess, tok, err := g.ids.StartSession(t.Context(), actor)
	if err != nil {
		t.Fatal(err)
	}
	return srv, &http.Cookie{Name: identity.SessionCookie, Value: tok, Path: "/v1/admin"}, sess.CSRF
}

func doAdminJSON(t *testing.T, srv *httptest.Server, origin string, ck *http.Cookie, csrf, method, path, body string, want int) map[string]any {
	t.Helper()
	var out map[string]any
	if b := sendAdmin(t, srv, origin, ck, csrf, method, path, body, want); len(b) > 0 {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

func sendAdmin(t *testing.T, srv *httptest.Server, origin string, ck *http.Cookie, csrf, method, path, body string, want int) []byte {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(ck)
	req.Header.Set("Origin", origin)
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		t.Fatalf("%s %s got %d want %d: %s", method, path, resp.StatusCode, want, b)
	}
	return b
}

func TestProjectOperationsAndAuthorization(t *testing.T) {
	ctx := t.Context()
	db, err := database.Open(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	ids, cat := identity.New(db), catalog.Store{Pool: db}
	for _, err := range []error{
		ids.PutWorkspace(ctx, identity.Workspace{ID: "w", Name: "WS", Enabled: true}),
		ids.CreateAdmin(ctx, identity.AdminUser{ID: "ws-admin", Login: "ws-admin", Enabled: true}),
		ids.CreateAdmin(ctx, identity.AdminUser{ID: "proj-admin", Login: "proj-admin", Enabled: true}),
		ids.SetRole(ctx, "ws-admin", identity.Assignment{Scope: identity.Scope{WorkspaceID: "w"}, Role: "workspace admin"}),
		ids.SetRole(ctx, "proj-admin", identity.Assignment{Scope: identity.Scope{WorkspaceID: "w"}, Role: "member"}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	_, signKey, _ := ed25519.GenerateKey(nil)
	g := gateway{pool: db, ids: ids, catalog: cat, engine: &scheduler.Engine{DB: db, Key: signKey, KeyID: "k"}}
	srv, wsCK, wsCSRF := newAdminTestServer(t, g, "ws-admin")
	origin := "http://" + srv.Listener.Addr().String()

	created := doAdminJSON(t, srv, origin, wsCK, wsCSRF, "POST", "/v1/admin/workspaces/w/projects",
		`{"name":"Alpha","slug":"alpha-proj","limits":{"maxConcurrency":4,"rateLimitRps":25}}`, 201)
	pid, _ := created["id"].(string)
	if !strings.HasPrefix(pid, "prj_") || created["slug"] != "alpha-proj" || created["status"] != "active" {
		t.Fatalf("unexpected created project: %+v", created)
	}
	doAdminJSON(t, srv, origin, wsCK, wsCSRF, "POST", "/v1/admin/workspaces/w/projects",
		`{"name":"Dup","slug":"alpha-proj"}`, 409)

	full := doAdminJSON(t, srv, origin, wsCK, wsCSRF, "GET", "/v1/admin/workspaces/w/projects", "", 200)
	if len(full["projects"].([]any)) != 1 {
		t.Fatalf("expected 1 project: %+v", full)
	}
	menu := doAdminJSON(t, srv, origin, wsCK, wsCSRF, "GET", "/v1/admin/workspaces/w/projects?view=menu", "", 200)
	menuItem := menu["projects"].([]any)[0].(map[string]any)
	if _, hasLimits := menuItem["limits"]; hasLimits || menuItem["id"] != pid {
		t.Fatalf("unexpected menu item: %+v", menuItem)
	}

	upd := doAdminJSON(t, srv, origin, wsCK, wsCSRF, "PATCH", "/v1/admin/workspaces/w/projects/"+pid,
		`{"name":"Alpha v2","slug":"alpha-v2"}`, 200)
	if upd["name"] != "Alpha v2" || upd["slug"] != "alpha-v2" || upd["revision"].(float64) != 2 {
		t.Fatalf("unexpected updated project: %+v", upd)
	}

	if limits := upd["limits"].(map[string]any); limits["maxConcurrency"].(float64) != 4 || limits["rateLimitRps"].(float64) != 25 {
		t.Fatalf("a rename changed the limits: %+v", limits)
	}
	upd = doAdminJSON(t, srv, origin, wsCK, wsCSRF, "PATCH", "/v1/admin/workspaces/w/projects/"+pid, `{"limits":{"maxConcurrency":0}}`, 200)
	if limits := upd["limits"].(map[string]any); limits["maxConcurrency"].(float64) != 0 || limits["rateLimitRps"].(float64) != 25 {
		t.Fatalf("limits = %+v", limits)
	}

	other := doAdminJSON(t, srv, origin, wsCK, wsCSRF, "POST", "/v1/admin/workspaces/w/projects", `{"name":"Beta"}`, 201)["id"].(string)
	if err := ids.SetRole(ctx, "proj-admin", identity.Assignment{Scope: identity.Scope{WorkspaceID: "w", ProjectID: pid}, Role: "project admin"}); err != nil {
		t.Fatal(err)
	}
	paSess, paTok, err := ids.StartSession(ctx, "proj-admin")
	if err != nil {
		t.Fatal(err)
	}
	paCK := &http.Cookie{Name: identity.SessionCookie, Value: paTok, Path: "/v1/admin"}
	own := doAdminJSON(t, srv, origin, paCK, paSess.CSRF, "GET", "/v1/admin/workspaces/w/projects", "", 200)["projects"].([]any)
	if len(own) != 1 || own[0].(map[string]any)["id"] != pid {
		t.Fatalf("a project admin sees %+v", own)
	}
	doAdminJSON(t, srv, origin, paCK, paSess.CSRF, "GET", "/v1/admin/workspaces/w/projects/"+pid, "", 200)
	doAdminJSON(t, srv, origin, paCK, paSess.CSRF, "GET", "/v1/admin/workspaces/w/projects/"+other, "", 403)
	doAdminJSON(t, srv, origin, paCK, paSess.CSRF, "POST", "/v1/admin/workspaces/w/projects", `{"name":"Denied"}`, 403)
	doAdminJSON(t, srv, origin, paCK, paSess.CSRF, "PATCH", "/v1/admin/workspaces/w/projects/"+pid, `{"name":"Denied"}`, 403)
	doAdminJSON(t, srv, origin, paCK, paSess.CSRF, "PUT", "/v1/admin/workspaces/w/projects/"+pid+"/status", `{"status":"archived","reason":"nope"}`, 403)

	arch := doAdminJSON(t, srv, origin, wsCK, wsCSRF, "PUT", "/v1/admin/workspaces/w/projects/"+pid+"/status",
		`{"status":"archived","reason":"retired"}`, 200)
	if arch["status"] != "archived" || arch["statusChangedAt"] == nil {
		t.Fatalf("unexpected archived project: %+v", arch)
	}
}

type mockDirectHandler struct {
	a2asrv.RequestHandler
	lastReq *sdk.SendMessageRequest
	state   sdk.TaskState
}

func (m *mockDirectHandler) SendMessage(_ context.Context, req *sdk.SendMessageRequest) (sdk.SendMessageResult, error) {
	m.lastReq = req
	return &sdk.Task{ID: "remote-task-1", ContextID: "remote-ctx-1", Status: sdk.TaskStatus{State: m.state}}, nil
}

func (m *mockDirectHandler) SendStreamingMessage(context.Context, *sdk.SendMessageRequest) iter.Seq2[sdk.Event, error] {
	return func(func(sdk.Event, error) bool) {}
}

func TestDirectRunnerOperationAndStates(t *testing.T) {
	up := &mockDirectHandler{}
	srv := httptest.NewServer(a2asrv.NewRESTHandler(up))
	defer srv.Close()

	allow, err := httpkit.ParseUpstreamAllowlist("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	runner := newDirectRunner(nil, allow, 0)
	agent := dispatch.WorkerRecord{AgentID: "ag-1", Endpoint: srv.URL, AuthType: "none"}

	cases := []struct {
		op, taskID, ctxID string
		state             sdk.TaskState
		wantStatus        scheduler.Status
		wantMsgTaskID     sdk.TaskID
	}{
		{op: "", state: sdk.TaskStateWorking, wantStatus: scheduler.Working},
		{op: "send", state: sdk.TaskStateSubmitted, wantStatus: scheduler.Submitted},
		{op: "input", taskID: "remote-task-1", ctxID: "remote-ctx-1", state: sdk.TaskStateCompleted, wantStatus: scheduler.Completed, wantMsgTaskID: "remote-task-1"},
		{op: "send", state: sdk.TaskStateInputRequired, wantStatus: scheduler.InputRequired},
		{op: "send", state: sdk.TaskStateFailed, wantStatus: scheduler.Failed},
	}
	for i, tc := range cases {
		up.state = tc.state
		res, err := runner.RunDirect(t.Context(), dispatch.DirectDispatchInput{
			Operation: tc.op, AttemptID: "att-" + string(rune('a'+i)),
			TaskID: tc.taskID, ContextID: tc.ctxID, Agent: agent, Input: json.RawMessage(`{"x":1}`),
		})
		if err != nil {
			t.Fatalf("case %d err=%v", i, err)
		}
		if res.Status != tc.wantStatus {
			t.Fatalf("case %d status=%q want %q", i, res.Status, tc.wantStatus)
		}
		if up.lastReq == nil || up.lastReq.Message == nil || up.lastReq.Message.TaskID != tc.wantMsgTaskID {
			t.Fatalf("case %d message TaskID=%v want %q", i, up.lastReq, tc.wantMsgTaskID)
		}
	}
}

func TestBillingAdaptersWireResponses(t *testing.T) {
	ctx := t.Context()
	db, err := database.Open(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	ids, cat := identity.New(db), catalog.Store{Pool: db}
	pid := "prj_11111111-1111-4111-8111-111111111111"
	for _, err := range []error{
		ids.PutWorkspace(ctx, identity.Workspace{ID: "w", Name: "WS", Enabled: true}),
		cat.CreateProject(ctx, catalog.Project{Scope: catalog.Scope{WorkspaceID: "w", ProjectID: pid}, Slug: "bill-proj", Name: "Bill", Enabled: true}),
		ids.CreateAdmin(ctx, identity.AdminUser{ID: "admin", Login: "admin", Enabled: true}),
		ids.SetRole(ctx, "admin", identity.Assignment{Scope: identity.Scope{WorkspaceID: "w"}, Role: "workspace admin"}),
		ids.PutClient(ctx, identity.AccessClient{WorkspaceID: "w", ClientID: "cli-1", Name: "Cli", Enabled: true}),
		ids.ReplaceGrants(ctx, identity.ClientRef{WorkspaceID: "w", ClientID: "cli-1"}, []string{pid}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ids.IssueKey(ctx, identity.APIKey{ClientRef: identity.ClientRef{WorkspaceID: "w", ClientID: "cli-1"}, KeyID: "key-1", Projects: []string{pid}}); err != nil {
		t.Fatal(err)
	}
	q := catalog.Scope{WorkspaceID: "w", ProjectID: pid}
	_, signKey, _ := ed25519.GenerateKey(nil)
	bills, err := billing.New(db, []byte("12345678901234567890123456789012"))
	if err != nil {
		t.Fatal(err)
	}
	engine := &scheduler.Engine{DB: db, Key: signKey, KeyID: "k", TaskTimeout: 10 * time.Minute}
	for _, err := range []error{
		cat.CreateUpstreamAgent(ctx, catalog.UpstreamAgent{Agent: catalog.Agent{Scope: q, AgentID: "ag1", Name: "Ag1"}, Alias: "demo", ConnectionMode: "outbound", Role: "worker"}),
		cat.CreateTarget(ctx, catalog.PublishedTarget{Scope: q, Alias: "demo", AgentID: "ag1", Card: []byte(`{}`)}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	task, err := engine.Submit(ctx, scheduler.Task{
		TaskKey: scheduler.TaskKey{WorkspaceID: "w", ProjectID: pid}, Alias: "demo", ClientID: "cli-1", ContextID: "ctx-1", Revision: 1,
	}, []byte(`{}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		bills.RecordUsage(ctx, tx, billing.Task{WorkspaceID: "w", ProjectID: pid, TaskID: task.TaskID}, "ag1", "a1", billing.UsageReport{EstimatedCost: "0.005", Currency: "USD"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	kr, _ := crypto.NewKeyRing(1, map[int][]byte{1: []byte("12345678901234567890123456789012")})
	g := gateway{pool: db, ids: ids, catalog: cat, billing: bills, keyRing: kr, engine: engine}
	srv, ck, csrf := newAdminTestServer(t, g, "admin")
	origin := "http://" + srv.Listener.Addr().String()

	costs := doAdminJSON(t, srv, origin, ck, csrf, "GET", "/v1/admin/costs", "", 200)
	entries := costs["entries"].([]any)
	if len(entries) != 1 || entries[0].(map[string]any)["estimatedCostMicros"] != "5000" || entries[0].(map[string]any)["inputTokens"] != "0" {
		t.Fatalf("unexpected ListCosts response: %+v", costs)
	}

	tb0 := doAdminJSON(t, srv, origin, ck, csrf, "GET", "/v1/admin/workspaces/w/task-budgets?scope=key&subjectId=key-1&period=day&currency=USD", "", 200)
	if tb0["mode"] != "none" || tb0["version"].(float64) != 0 {
		t.Fatalf("unexpected empty task budget: %+v", tb0)
	}
	tb1 := doAdminJSON(t, srv, origin, ck, csrf, "PUT", "/v1/admin/workspaces/w/task-budgets",
		`{"scope":"key","subjectId":"key-1","period":"day","currency":"USD","mode":"hard","limitMicros":"500","expectedVersion":0,"reason":"cap"}`, 200)
	if tb1["limitMicros"] != "500" || tb1["version"].(float64) != 1 {
		t.Fatalf("unexpected PutTaskBudget: %+v", tb1)
	}
	doAdminJSON(t, srv, origin, ck, csrf, "PUT", "/v1/admin/workspaces/w/task-budgets",
		`{"scope":"key","subjectId":"key-1","period":"day","currency":"USD","mode":"hard","limitMicros":"600","expectedVersion":0,"reason":"stale"}`, 409)

	cb := doAdminJSON(t, srv, origin, ck, csrf, "PUT", "/v1/admin/workspaces/w/projects/"+pid+"/cost-budgets/USD",
		`{"expectedVersion":0,"period":"month","mode":"hard","warningMicros":"100","limitMicros":"1000"}`, 200)
	if cb["limitMicros"] != "1000" || cb["version"].(float64) != 1 {
		t.Fatalf("unexpected PutCostBudget: %+v", cb)
	}
	budgets := doAdminJSON(t, srv, origin, ck, csrf, "GET", "/v1/admin/costs?workspaceId=w", "", 200)["budgets"].([]any)
	if len(budgets) != 1 || budgets[0].(map[string]any)["limitMicros"] != "1000" {
		t.Fatalf("unexpected budgets: %+v", budgets)
	}
}
