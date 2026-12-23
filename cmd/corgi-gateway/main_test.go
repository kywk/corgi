package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/catalog"
	cp "github.com/whippet/corgi/internal/controlplane"
	"github.com/whippet/corgi/internal/dataplane/a2a"
	"github.com/whippet/corgi/internal/dataplane/a2a/store"
	"github.com/whippet/corgi/internal/governance"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/config"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/protocol"
	"github.com/whippet/corgi/internal/scheduler"
	"github.com/whippet/corgi/internal/testdb"
	corgi "github.com/whippet/corgi/sdks/go"
)

func TestModes(t *testing.T) {
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	g := gateway{engine: &scheduler.Engine{Key: key, KeyID: "test"}, ids: identity.New(nil), public: "https://example.org"}
	for _, mode := range []config.Mode{config.Worker, config.ControlPlane, config.DataPlane, config.All} {
		t.Run(string(mode), func(t *testing.T) {
			h, err := g.handler(mode)
			if err != nil {
				t.Fatal(err)
			}
			s := httptest.NewServer(h)
			defer s.Close()
			for path, status := range map[string]int{"/v1/.well-known/jwks.json": 200, "/v1/projects/p/mcp": 401, "/v1/projects/p/agents/a/a2a": 401} {
				if mode == config.Worker || mode == config.DataPlane && status == 200 || mode == config.ControlPlane && status == 401 {
					status = 404
				}
				resp, err := s.Client().Get(s.URL + path)
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				if resp.StatusCode != status || resp.Header.Get("X-Request-ID") == "" {
					t.Errorf("%s got %d want %d", path, resp.StatusCode, status)
				}
			}
		})
	}
}

func TestWorkspaceListAuthorization(t *testing.T) {
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	g := gateway{engine: &scheduler.Engine{Key: key}, ids: identity.New(nil), public: "https://example.org"}
	c, err := g.control()
	if err != nil {
		t.Fatal(err)
	}
	cmd := cp.Command{Actor: "admin", Operation: "listWorkspaces"}
	if c.Admin.Operations[cmd.Operation] == nil {
		t.Fatal("missing listWorkspaces")
	}
	if err := c.Admin.Authorize(t.Context(), cmd); err != nil {
		t.Fatal(err)
	}
	cmd.Operation = "unlistedOperation"
	if !errors.Is(c.Admin.Authorize(t.Context(), cmd), identity.ErrDenied) {
		t.Fatal("an operation without a rule is allowed")
	}
}

func TestSecretsAreScoped(t *testing.T) {
	k := make(eventSecrets, 32)
	ref, secret, err := k.issue(t.Context(), catalog.Scope{WorkspaceID: "w", ProjectID: "p"}, "s")
	if err != nil {
		t.Fatal(err)
	}
	got, err := k.resolve(t.Context(), "w", "p", ref)
	if err != nil || string(got) != secret {
		t.Fatal("secret round trip failed")
	}
	if _, err = k.resolve(t.Context(), "w", "other", ref); err == nil {
		t.Fatal("cross-project secret accepted")
	}
}

func TestGracefulShutdown(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cancel()
			time.Sleep(20 * time.Millisecond)
			_, _ = io.WriteString(w, "drained")
		}), config.HTTP{Stop: 20 * time.Second})
	}()
	client := http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil || string(b) != "drained" {
		t.Fatalf("shutdown interrupted request: %v", err)
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
}

func TestV1Isolation(t *testing.T) {
	ctx := t.Context()
	db, err := database.Open(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ids, cat := identity.New(db), catalog.Store{Pool: db}
	must(ids.PutWorkspace(ctx, identity.Workspace{ID: "w", Name: "Workspace", Enabled: true}))
	must(cat.CreateProject(ctx, catalog.Project{Scope: catalog.Scope{WorkspaceID: "w", ProjectID: projectID}, Slug: "parent", Name: "Parent", Enabled: true}))
	c := cp.Caller{ClientRef: identity.ClientRef{WorkspaceID: "w", ClientID: "creator"}, ProjectID: projectID, KeyID: "key", CanCreate: true}
	must(ids.PutClient(ctx, identity.AccessClient{WorkspaceID: c.WorkspaceID, ClientID: c.ClientID, Name: "client", Enabled: true}))
	must(ids.ReplaceGrants(ctx, c.ClientRef, []string{projectID}))
	token, err := ids.IssueKey(ctx, identity.APIKey{ClientRef: c.ClientRef, KeyID: "key", Projects: []string{projectID}})
	must(err)
	otherKey, err := ids.IssueKey(ctx, identity.APIKey{ClientRef: c.ClientRef, KeyID: "other-key", Projects: []string{projectID}})
	must(err)
	q := catalog.Scope{WorkspaceID: "w", ProjectID: projectID}
	must(cat.CreateUpstreamAgent(ctx, catalog.UpstreamAgent{Agent: catalog.Agent{Scope: q, AgentID: "agent", Name: "agent"}, Alias: "demo", ConnectionMode: "outbound", Role: "worker"}))
	must(cat.CreateTarget(ctx, catalog.PublishedTarget{Scope: q, Alias: "demo", AgentID: "agent", Card: []byte(`{"businessContractSchema":{"type":"object"}}`)}))
	for _, actor := range []string{"publisher", "reviewer"} {
		must(ids.CreateAdmin(ctx, identity.AdminUser{ID: actor, Login: actor, Enabled: true}))
	}
	gov := governance.Store{Pool: db}
	target := governance.Target{WorkspaceID: "w", ProjectID: projectID, Alias: "demo", Revision: 1}
	must(gov.Submit(ctx, target, "review", "publisher"))
	must(gov.Review(ctx, target, governance.Decision{ID: "review", Actor: "reviewer", Approve: true}))
	must(gov.Transition(ctx, target, "reviewer", governance.Enabled))
	_, key, err := ed25519.GenerateKey(nil)
	must(err)
	engine := &scheduler.Engine{DB: db, Key: key, KeyID: "test", TaskTimeout: time.Hour}
	must(ids.SetRole(ctx, "publisher", identity.Assignment{Scope: identity.Scope{WorkspaceID: "w"}, Role: "workspace admin"}))
	must(ids.PutWorkspace(ctx, identity.Workspace{ID: "hidden", Name: "Hidden", Enabled: true}))
	cfg := config.Config{Admin: config.Admin{User: "publisher", Token: "test-bootstrap"}, SubprojectCreators: []string{"creator"}}
	srv := httptest.NewUnstartedServer(nil)
	g := gateway{cfg: cfg, pool: db, ids: ids, catalog: cat, engine: engine, public: "http://" + srv.Listener.Addr().String()}
	h, err := g.handler(config.All)
	must(err)
	srv.Config.Handler = checked(t, h)
	srv.Start()
	defer srv.Close()
	srv.Client().CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	t.Run("bootstrap workspaces", func(t *testing.T) {
		login, err := http.NewRequestWithContext(ctx, "POST", srv.URL+"/v1/admin/session", strings.NewReader(`{"adminToken":"test-bootstrap"}`))
		must(err)
		login.Header.Set("Origin", g.public)
		login.Header.Set("Content-Type", "application/json")
		resp, err := srv.Client().Do(login)
		must(err)
		resp.Body.Close()
		if resp.StatusCode != 200 || len(resp.Cookies()) != 1 {
			t.Fatal(resp.Status)
		}
		req, err := http.NewRequestWithContext(ctx, "GET", srv.URL+"/v1/admin/workspaces", nil)
		must(err)
		req.AddCookie(resp.Cookies()[0])
		resp, err = srv.Client().Do(req)
		must(err)
		defer resp.Body.Close()
		var out struct{ Workspaces []struct{ ID, Status string } }
		if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&out) != nil || len(out.Workspaces) != 1 || out.Workspaces[0].ID != "w" || out.Workspaces[0].Status != "active" {
			t.Fatal(resp.Status, out)
		}
	})
	for path, want := range map[string]int{projectID + "/agents": 200, projectID + "/agents/demo": 200, projectID + "/agents/demo/.well-known/agent-card.json": 200, "other/agents/demo/.well-known/agent-card.json": 401} {
		req, err := http.NewRequestWithContext(ctx, "GET", srv.URL+"/v1/projects/"+path, nil)
		must(err)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := srv.Client().Do(req)
		must(err)
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("%s got %d want %d", path, resp.StatusCode, want)
		}
	}
	repo := store.Tasks{Pool: db, Caller: a2a.Caller{ProjectGrant: identity.ProjectGrant{WorkspaceID: "w", ProjectID: projectID, ClientID: "creator"}}}
	route, err := repo.Lookup(ctx, protocol.Target{Alias: "demo", Action: "invoke"})
	must(err)
	local, err := engine.Submit(ctx, scheduler.Task{TaskKey: scheduler.TaskKey{WorkspaceID: "w", ProjectID: projectID}, Alias: "demo", ClientID: "creator", ContextID: "ctx", Revision: route.Revision}, []byte(`{}`), nil)
	must(err)
	_, err = repo.Get(ctx, "demo", local.TaskID, false)
	must(err)

	_, err = db.Exec(ctx, `INSERT INTO scheduler_agent_credentials(workspace_id,project_id,agent_id,credential_id,token_hash,expires_at) VALUES('w','`+projectID+`','agent','cred',$1,now()+interval '1 hour')`, fmt.Sprintf("%x", sha256.Sum256([]byte("agent-token"))))
	must(err)
	agentKey, err := engine.AuthenticateAgent(ctx, "agent-token")
	if err != nil || agentKey.WorkspaceID != "w" || agentKey.ProjectID != projectID || agentKey.AgentID != "agent" || agentKey.Role != "worker" {
		t.Fatal(agentKey, err)
	}
	send := func(method, path, auth, body string, want int) []byte {
		t.Helper()
		r, err := http.NewRequestWithContext(ctx, method, srv.URL+path, strings.NewReader(body))
		must(err)
		r.Header.Set("Authorization", "Bearer "+auth)
		r.Header.Set("Content-Type", "application/json")
		if strings.HasSuffix(path, "/subprojects") {
			r.Header.Set("Idempotency-Key", "once")
		}
		r.Header.Set("A2A-Extensions", a2a.ReceiptURI)
		resp, err := srv.Client().Do(r)
		must(err)
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != want {
			t.Fatalf("%s got %d want %d %s %v", path, resp.StatusCode, want, data, err)
		}
		return data
	}
	complete := func(taskID, project string) {
		t.Helper()
		a, err := engine.StartAttempt(ctx, scheduler.TaskKey{WorkspaceID: "w", ProjectID: project, TaskID: taskID}, projectID, "agent", 180*time.Second)
		must(err)
		output := json.RawMessage(`{"z":1e3,"answer":{"z":9007199254740993,"first":true}}`)
		if _, _, err := engine.FinishAttempt(ctx, agentKey, a.AttemptID, a.Version+1, scheduler.Completed, output); !errors.Is(err, scheduler.ErrConflict) {
			t.Fatalf("expected conflict on stale version, got %v", err)
		}
		if _, _, err := engine.FinishAttempt(ctx, agentKey, a.AttemptID, a.Version, scheduler.Completed, output); err != nil {
			t.Fatal(err)
		}
		if _, _, err := engine.FinishAttempt(ctx, agentKey, a.AttemptID, a.Version, scheduler.Completed, output); !errors.Is(err, scheduler.ErrConflict) {
			t.Fatalf("expected conflict on finished attempt, got %v", err)
		}
		body := send("GET", "/v1/projects/"+project+"/agents/demo/http/v1/tasks/"+taskID, token, "", 200)
		var result struct {
			Metadata  map[string]corgi.Object
			Artifacts []struct {
				Parts []struct{ Data json.RawMessage }
			}
		}
		if json.Unmarshal(body, &result) != nil || len(result.Artifacts) != 1 || len(result.Artifacts[0].Parts) != 1 {
			t.Fatal(string(body))
		}
		keys, err := corgi.NewClient(srv.URL, token).FetchJWKS(ctx)
		must(err)
		data := result.Artifacts[0].Parts[0].Data
		if string(data) != `{"answer":{"first":true,"z":9007199254740993},"z":1000}` || !corgi.VerifyReceipt(result.Metadata[a2a.ReceiptURI], keys, taskID, data) {
			t.Fatal(string(body))
		}
	}
	complete(local.TaskID, projectID)
	client := corgi.NewClient(srv.URL, token)
	const request = `{"externalProjectId":"ext","name":"Child"}`
	var child struct{ ID, Status string }
	must(json.Unmarshal(send("POST", "/v1/projects/"+projectID+"/subprojects", token, request, 201), &child))
	if child.Status != "AVAILABLE" || child.ID == "" {
		t.Fatal(child)
	}
	id := child.ID
	logs, err := gov.AuditLogs(ctx, "w", id, 10)
	if err != nil || len(logs) != 1 || logs[0].Action != "createSubproject" || logs[0].ActorKind != governance.ActorConsumer || logs[0].Actor != "creator" {
		t.Fatalf("audit = %+v, err=%v", logs, err)
	}
	agent, err := client.GetAgent(ctx, id, "demo")
	must(err)
	response, err := client.SendMessage(ctx, agent, corgi.Object{
		"configuration": corgi.Object{"returnImmediately": true},
		"message":       corgi.Object{"messageId": "child-message", "role": "ROLE_USER", "parts": []corgi.Object{{"data": corgi.Object{"text": "hello"}}}},
	})
	must(err)
	taskID := response["task"].(map[string]any)["id"].(string)
	complete(taskID, id)
	send("POST", "/v1/projects/"+id+"/subprojects", token, request, 403)
	if _, err := ids.AuthenticateKey(ctx, identity.Scope{WorkspaceID: "w", ProjectID: id}, otherKey); !errors.Is(err, identity.ErrDenied) {
		t.Fatal("unrelated key", err)
	}
	send("GET", "/v1/projects/"+projectID+"/agents/demo/http/v1/tasks/"+taskID, token, "", 404)

	result, err := repo.RecordRemote(ctx, route, protocol.Message{Alias: "demo", Input: []byte(`{}`)}, &sdk.Task{ID: "upstream", ContextID: "external", Status: sdk.TaskStatus{State: sdk.TaskStateWorking}})
	must(err)
	if result.ID == "upstream" || result.Status != "running" {
		t.Fatal("remote mapping")
	}
	repo.ClientID = "other"
	if _, err = repo.Get(ctx, "demo", result.ID, false); !errors.Is(err, protocol.ErrMissing) {
		t.Fatal("remote ownership", err)
	}
	s := children{store: cat.Subprojects()}
	ch, created, err := s.Create(ctx, c, "once", "ext", "Child")
	if err != nil || created {
		t.Fatal(err)
	}
	if ch.Status() != "AVAILABLE" || len(ch.Agents) != 1 || ch.Agents[0].Alias != "demo" {
		t.Fatal(ch)
	}
	for status, want := range map[string]int{"AVAILABLE": 1, "PENDING_CONFIGURATION": 0} {
		items, _, err := s.List(ctx, c, cp.Filter{Status: status, Limit: 1})
		must(err)
		if len(items) != want {
			t.Fatal(status, items)
		}
	}
	if _, err = s.Rename(ctx, c, ch.ProjectID, ch.Version+1, "renamed"); !errors.Is(err, catalog.ErrConflict) {
		t.Fatal("revision", err)
	}
	c.ClientID = "other"
	if _, err = s.Get(ctx, c, ch.ProjectID); err == nil {
		t.Fatal("other client could read child")
	}
}
