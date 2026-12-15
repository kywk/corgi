package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/whippet/corgi/internal/artifact"
	"github.com/whippet/corgi/internal/protocol"
)

func invocationProject(t *testing.T, f fixture, slug string) Scope {
	t.Helper()
	policy := basicPolicy()
	policy.ModelRequestBudget = 32
	p := unpack[Project](t, f.releaseWant(201, "POST", "/admin/workspaces/team/projects", policyTestAuthor, map[string]any{"name": slug, "slug": slug, "policy": policy, "limits": policy}))
	return Scope{WorkspaceID: "team", ProjectID: p.ID}
}

func invocationFixture(t *testing.T) (fixture, *Gateway, Scope, Scope) {
	t.Helper()
	f := newPostgresFixture(t).withReleaseAdmin(releaseTestAdmin(map[string][]RoleAssignment{policyTestAuthor: superadmin, policyTestReviewer: superadmin}))
	f.project("team", basicPolicy(), basicPolicy())
	a := invocationProject(t, f, "work")
	b := invocationProject(t, f, "other")
	db := f.releaseDB()
	settings := aliasFixture(t, f, db, aliasTestContract())
	releaseExec(t, db, `INSERT INTO gateway_project_agents(workspace_id,project_id,agent_id,kind,provider_id,model_id,company_revision,remote_revision,allow_project_customization)
 SELECT workspace_id,$1,agent_id,kind,provider_id,model_id,company_revision,remote_revision,allow_project_customization FROM gateway_project_agents WHERE workspace_id=$2 AND project_id=$3`, b.ProjectID, a.WorkspaceID, a.ProjectID)
	for _, s := range []Scope{a, b} {
		path := pw07PublicationPath(s)
		draft := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", path+"/drafts", policyTestAuthor, releaseBody(0, "publish", settings)))
		pw07Publish(t, f, draft, path, policyTestAuthor, policyTestReviewer)
	}
	g := &Gateway{db: f.releaseDB(), mux: http.NewServeMux(), keyRateLimits: newKeyRateLimiter(), publicBase: "https://example.invalid"}
	g.protocolRoutes()
	return f, g, a, b
}

func pa22Service(g *Gateway, key issuedKey, s Scope) *protocolService {
	r := httptest.NewRequest("POST", "/v1/projects/"+s.ProjectID+"/mcp", nil)
	r.SetPathValue("project", s.ProjectID)
	r.Header.Set("Authorization", "Bearer "+key.Token)
	return &protocolService{g: g, r: r}
}

func TestAT24Invocation(t *testing.T) {
	f, g, a, b := invocationFixture(t)
	ctx := t.Context()
	key := invocationKey(t, f, a, b)
	svc := pa22Service(g, key, a)
	change := func(alias string, enabled bool) {
		t.Helper()
		path := releaseProjectPath(a)
		if alias != "" {
			path += "/publications/" + alias
		}
		path += "/availability"
		state := unpack[availabilityState](t, f.releaseWant(200, "GET", path, policyTestAuthor, nil))
		f.releaseWant(200, "PUT", path, policyTestAuthor, map[string]any{"revision": state.Revision, "enabled": enabled})
	}
	msg := protocol.Message{Alias: "upstream", MessageID: "first", Input: []byte(`{"text":"hello"}`)}
	first, err := svc.Send(ctx, msg)
	if err != nil {
		t.Fatal(err)
	}
	change("upstream", false)
	releaseExec(t, g.db, "UPDATE gateway_tasks SET status='waiting_input' WHERE id=$1", first.ID)
	if _, err := svc.Send(ctx, protocol.Message{TaskID: first.ID, ContextID: first.ContextID, MessageID: "continue", Input: []byte(`{}`)}); !errors.Is(err, protocol.ErrDenied) {
		t.Errorf("resume: %v", err)
	}
	msg.MessageID = "stale"
	if _, err = svc.Send(ctx, msg); !errors.Is(err, protocol.ErrDenied) {
		t.Errorf("stale invocation: %v", err)
	}
	msg.Alias = "mixed"
	group, err := svc.Send(ctx, msg)
	if err != nil {
		t.Fatal(err)
	}
	var agent string
	if err = g.db.QueryRow("SELECT agent_id FROM gateway_tasks WHERE id=$1", group.ID).Scan(&agent); err != nil || agent != "local" {
		t.Errorf("selected %s: %v", agent, err)
	}
	change("mixed", false)
	msg.MessageID = "blocked"
	if _, err = svc.Send(ctx, msg); !errors.Is(err, protocol.ErrDenied) {
		t.Errorf("group: %v", err)
	}
	change("", false)
	if page, e := svc.List(ctx, protocol.Query{Alias: "upstream", Limit: 1}); e != nil || page.Total != 1 {
		t.Errorf("list: %+v %v", page, e)
	}
	if _, e := svc.Send(ctx, protocol.Message{Alias: "direct", MessageID: "suspended", Input: msg.Input}); !errors.Is(e, protocol.ErrDenied) {
		t.Errorf("suspended: %v", e)
	}
	if _, err = svc.Get(ctx, "", first.ID, false); err != nil {
		t.Errorf("read: %v", err)
	}
	if _, err = svc.Cancel(ctx, "", first.ID); err != nil {
		t.Errorf("cancel: %v", err)
	}
	if _, err = pa22Service(g, key, b).Send(ctx, msg); err != nil {
		t.Errorf("sibling: %v", err)
	}
	var count int
	if err = g.db.QueryRow("SELECT count(*) FROM gateway_tasks WHERE project_id=$1", a.ProjectID).Scan(&count); err != nil || count != 2 {
		t.Errorf("tasks=%d: %v", count, err)
	}
}

func TestAT24InvokeWithoutDiscover(t *testing.T) {
	f, g, a, _ := invocationFixture(t)
	key := invocationKey(t, f, a)
	card := func(want int) {
		t.Helper()
		r := httptest.NewRequest("GET", "/v1/projects/work/agents/direct/.well-known/agent-card.json", nil)
		r.Header.Set("Authorization", "Bearer "+key.Token)
		w := httptest.NewRecorder()
		g.mux.ServeHTTP(w, r)
		if w.Code != want || want == 200 && !strings.Contains(w.Body.String(), "/v1/projects/"+a.ProjectID+"/agents/direct/http") {
			t.Fatalf("card %d %s", w.Code, w.Body.String())
		}
	}
	card(200)
	releaseExec(t, g.db, `UPDATE gateway_consumers SET actions='{invoke}',targets='{direct}'`)
	card(404)
	const send = `{"message":{"messageId":"first","role":"ROLE_USER","parts":[{"data":{"text":"hello"}}]},"configuration":{"returnImmediately":true}}`
	request := func(path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/v1/projects/work/agents/direct/"+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+key.Token)
		r.Header.Set("A2A-Version", "1.0")
		r.Header.Set("Content-Type", "application/a2a+json")
		r.Header.Set("Accept", "application/a2a+json")
		w := httptest.NewRecorder()
		g.mux.ServeHTTP(w, r)
		return w
	}
	w := request("http/message:send", send)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"task"`) {
		t.Fatalf("HTTP %d %s", w.Code, w.Body.String())
	}
	tool := func(name string) string {
		const version = "2026-07-28"
		meta := map[string]any{sdk.MetaKeyProtocolVersion: version, sdk.MetaKeyClientInfo: map[string]string{"name": "test", "version": "1"}, sdk.MetaKeyClientCapabilities: map[string]any{"extensions": map[string]any{"io.modelcontextprotocol/tasks": map[string]any{}}}}
		raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"_meta": meta, "name": name, "arguments": map[string]string{"text": "hello"}}})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "/v1/projects/work/mcp", strings.NewReader(string(raw)))
		r.Header.Set("Authorization", "Bearer "+key.Token)
		r.Header.Set("Mcp-Protocol-Version", version)
		r.Header.Set("Mcp-Method", "tools/call")
		r.Header.Set("Mcp-Name", name)
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		g.mux.ServeHTTP(w, r)
		return w.Body.String()
	}
	if got := tool("direct"); !strings.Contains(got, `"taskId"`) {
		t.Fatal("MCP invoke", got)
	}
	if got := tool("upstream"); !strings.Contains(got, "-32602") {
		t.Fatal("MCP target", got)
	}
	path := releaseProjectPath(a) + "/publications/direct/availability"
	f.releaseWant(200, "PUT", path, policyTestAuthor, map[string]any{"revision": invocationRevision(t, f), "enabled": false})
	stale := strings.Replace(send, "first", "stale", 1)
	if w = request("http/message:send", stale); w.Code != 403 || !strings.Contains(w.Body.String(), `"reason":"target_disabled"`) {
		t.Errorf("stale HTTP %d %s", w.Code, w.Body.String())
	}
	if w = request("a2a", `{"jsonrpc":"2.0","id":1,"method":"SendMessage","params":`+stale+`}`); !strings.Contains(w.Body.String(), `"error"`) {
		t.Errorf("stale RPC %d %s", w.Code, w.Body.String())
	}
	if got := tool("direct"); !strings.Contains(got, "-32602") {
		t.Fatal("stale MCP", got)
	}
	var tasks, attempts int
	if err := g.db.QueryRow("SELECT count(*),(SELECT count(*) FROM gateway_attempts) FROM gateway_tasks").Scan(&tasks, &attempts); err != nil || tasks != 2 || attempts != 0 {
		t.Fatalf("tasks=%d attempts=%d err=%v", tasks, attempts, err)
	}
	calls := 0
	if ok, err := g.dispatchRemote(t.Context(), remoteTestExchange(func(RemoteRequest) (RemoteReport, error) { calls++; return RemoteReport{}, nil })); ok || err != nil || calls != 0 {
		t.Fatalf("remote %v calls=%d err=%v", ok, calls, err)
	}

}

const invocationKeys = "/admin/workspaces/team/api-keys"

func invocationGrant(s Scope) keyGrant {
	return keyGrant{ProjectID: s.ProjectID, Enabled: true, Actions: []string{"invoke", "read", "resume", "cancel", "discover"}, Targets: []string{"*"}}
}

func invocationKey(t *testing.T, f fixture, scopes ...Scope) issuedKey {
	t.Helper()
	var grants []keyGrant
	for _, s := range scopes {
		grants = append(grants, invocationGrant(s))
	}
	return unpack[issuedKey](t, f.releaseWant(201, "POST", invocationKeys, policyTestAuthor, map[string]any{"revision": invocationRevision(t, f), "name": "test", "environment": "non_prod", "owner": "alice", "owningTeam": "team", "grants": grants}))
}

func invocationRevision(t *testing.T, f fixture) int64 {
	t.Helper()
	var r int64
	if err := f.app.db.QueryRow("SELECT availability_revision FROM gateway_workspaces WHERE id='team'").Scan(&r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestAT25Invocation(t *testing.T) {
	f, g, a, b := invocationFixture(t)
	ctx := t.Context()
	key := invocationKey(t, f, a, b)
	other := unpack[issuedKey](t, f.releaseWant(201, "POST", invocationKeys, policyTestAuthor, map[string]any{
		"revision": invocationRevision(t, f), "name": "peer", "environment": "non_prod", "owner": "alice", "owningTeam": "team",
		"accessClient": key.Key.AccessClient, "grants": []keyGrant{invocationGrant(a), invocationGrant(b)},
	}))
	if other.Key.AccessClient != key.Key.AccessClient || key.Key.AccessClient == "" {
		t.Fatal("expected shared Client")
	}
	sa, sb := pa22Service(g, key, a), pa22Service(g, key, b)
	msg := protocol.Message{Alias: "direct", MessageID: "one", Input: []byte(`{"text":"hello"}`)}
	task, err := sa.Send(ctx, msg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = sb.Get(ctx, "", task.ID, false); !errors.Is(err, protocol.ErrMissing) {
		t.Fatal("cross-project read", err)
	}
	if _, err = pa22Service(g, other, a).Get(ctx, "", task.ID, false); !errors.Is(err, protocol.ErrMissing) {
		t.Fatal("cross-consumer read", err)
	}
	path := invocationKeys + "/" + key.Key.LineageID
	f.releaseWant(200, "PATCH", path, policyTestAuthor, map[string]any{"revision": invocationRevision(t, f), "grants": []keyGrant{invocationGrant(b)}})
	msg.MessageID = "two"
	if _, err = sa.Send(ctx, msg); !errors.Is(err, protocol.ErrMissing) {
		t.Fatal("grant", err)
	}
	if _, err = sa.Get(ctx, "", task.ID, false); !errors.Is(err, protocol.ErrMissing) {
		t.Fatal("read", err)
	}
	if _, err = sb.Send(ctx, msg); err != nil {
		t.Fatal(err)
	}
	if err = g.evaluationTx(ctx, func(op *operation) error {
		state, e := op.task(task.ID)
		if e != nil {
			return e
		}
		d, e := op.workbenchDispatchState(task.ID)
		if e != nil {
			return e
		}
		return op.checkWorkbenchConsumer(state, d)
	}); err != nil {
		t.Errorf("accepted task: %v", err)
	}
	for _, change := range []string{"suspend", "revoke", "expire"} {
		k := invocationKey(t, f, a, b)
		if change == "expire" {
			releaseExec(t, g.db, `UPDATE gateway_keys SET expires_at=clock_timestamp()-interval '1 second' WHERE id=$1`, k.Key.ID)
		} else {
			f.releaseWant(200, "POST", invocationKeys+"/"+k.Key.LineageID+"/"+change, policyTestAuthor, map[string]any{"revision": invocationRevision(t, f), "reason": "test"})
		}
		msg.MessageID = change
		for _, s := range []Scope{a, b} {
			if _, err = pa22Service(g, k, s).Send(ctx, msg); !errors.Is(err, protocol.ErrAuth) {
				t.Errorf("%s: %v", change, err)
			}
			if _, err = pa22Service(g, other, s).Send(ctx, msg); err != nil {
				t.Fatal("control", err)
			}
		}
	}
	f.releaseWant(200, "PUT", releaseProjectPath(a)+"/status", policyTestAuthor, map[string]any{"status": "archived", "reason": "test"})
	msg.MessageID = "archive"
	if _, err = pa22Service(g, other, a).Send(ctx, msg); !errors.Is(err, protocol.ErrMissing) {
		t.Fatal("archive", err)
	}
	if _, err = pa22Service(g, other, b).Send(ctx, msg); err != nil {
		t.Fatal("archive sibling", err)
	}
}

func TestAT25ArtifactIdentity(t *testing.T) {
	f, g, a, b := invocationFixture(t)
	key := invocationKey(t, f, a, b)
	g.artifacts = &artifact.Store{}
	ctx, owner, err := g.artifactRequest(pa22Service(g, key, a).r, "direct")
	if err != nil || owner.Project != a.ProjectID {
		t.Fatal("owner", err)
	}
	f.releaseWant(200, "PATCH", invocationKeys+"/"+key.Key.LineageID, policyTestAuthor, map[string]any{"revision": invocationRevision(t, f), "grants": []keyGrant{invocationGrant(b)}})
	if _, err = g.artifactIdentity(ctx, nil); !errors.Is(err, artifact.ErrDenied) {
		t.Fatal("recheck", err)
	}
}

func TestAT25RemoteAcceptedBeforeRevoke(t *testing.T) {
	f, g, a, _ := invocationFixture(t)
	key := invocationKey(t, f, a)
	svc := pa22Service(g, key, a)
	ctx := t.Context()
	g.remoteConfig = RemoteConfig{"https://example.invalid/card": {Client: http.DefaultClient, AllowedEndpoints: []string{"https://example.invalid/http"}, ConnectionMode: "direct", CostPolicyID: "fixed", Pricing: AgentPricing{Kind: "free"}}}
	releaseExec(t, g.db, "UPDATE gateway_remote_agents SET health='healthy'")
	msg := protocol.Message{Alias: "upstream", MessageID: "accepted", Input: []byte(`{"text":"hello"}`)}
	task, err := svc.Send(ctx, msg)
	if err != nil {
		t.Fatal(err)
	}
	f.releaseWant(200, "POST", invocationKeys+"/"+key.Key.LineageID+"/revoke", policyTestAuthor, map[string]any{"revision": invocationRevision(t, f), "reason": "test"})
	msg.MessageID = "new"
	if _, err = svc.Send(ctx, msg); !errors.Is(err, protocol.ErrAuth) {
		t.Fatal("new", err)
	}
	if _, err = svc.Get(ctx, "", task.ID, false); !errors.Is(err, protocol.ErrAuth) {
		t.Fatal("read", err)
	}
	calls := 0
	transport := remoteTestExchange(func(r RemoteRequest) (RemoteReport, error) {
		calls++
		if r.AgentID != "remote" || r.Operation != "send" {
			t.Errorf("unexpected %s/%s", r.AgentID, r.Operation)
		}
		return RemoteReport{Delivery: "delivered", Status: "failed"}, nil
	})
	if ok, err := g.dispatchRemote(ctx, transport); !ok || err != nil || calls != 1 {
		t.Fatalf("accepted task: worked=%v calls=%d err=%v", ok, calls, err)
	}
	if ok, err := g.dispatchRemote(ctx, transport); ok || err != nil || calls != 1 {
		t.Fatalf("extra work: worked=%v calls=%d err=%v", ok, calls, err)
	}
}
