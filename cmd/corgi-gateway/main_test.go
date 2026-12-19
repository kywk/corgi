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
	"github.com/whippet/corgi/runtime"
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
			if mode == config.Worker {
				if h != nil {
					t.Fatal("worker exposes HTTP")
				}
				return
			}
			s := httptest.NewServer(h)
			defer s.Close()
			for path, status := range map[string]int{"/v1/.well-known/jwks.json": 200, "/v1/projects/p/mcp": 401, "/v1/projects/p/agents/a/a2a": 401} {
				if mode == config.DataPlane && status == 200 || mode == config.ControlPlane && status == 401 {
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
	cmd.Operation = "createWorkspace"
	if !errors.Is(c.Admin.Authorize(t.Context(), cmd), identity.ErrDenied) {
		t.Fatal("unexpected write access")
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
		}))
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
	ids := identity.New(db)
	if err = ids.PutWorkspace(ctx, identity.Workspace{ID: "w", Name: "Workspace", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	cat := catalog.Store{Pool: db}
	if err = cat.CreateProject(ctx, catalog.Project{Scope: catalog.Scope{WorkspaceID: "w", ProjectID: "parent"}, Slug: "parent", Name: "Parent", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	c := cp.Caller{ClientRef: identity.ClientRef{WorkspaceID: "w", ClientID: "creator"}, ProjectID: "parent", KeyID: "key", CanCreate: true}
	if err = ids.PutClient(ctx, identity.AccessClient{WorkspaceID: c.WorkspaceID, ClientID: c.ClientID, Name: "client", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(ids.ReplaceGrants(ctx, c.ClientRef, []string{"parent"}))
	token, err := ids.IssueKey(ctx, identity.APIKey{ClientRef: c.ClientRef, KeyID: "key", Projects: []string{"parent"}})
	must(err)
	otherKey, err := ids.IssueKey(ctx, identity.APIKey{ClientRef: c.ClientRef, KeyID: "other-key", Projects: []string{"parent"}})
	must(err)
	q := catalog.Scope{WorkspaceID: "w", ProjectID: "parent"}
	must(cat.CreateManagedAgent(ctx, catalog.ManagedAgent{Agent: catalog.Agent{Scope: q, AgentID: "agent", Name: "agent"}}))
	must(cat.CreateTarget(ctx, catalog.PublishedTarget{Scope: q, Alias: "demo", AgentID: "agent", Card: []byte(`{"businessContractSchema":{"type":"object"}}`)}))
	for _, actor := range []string{"publisher", "reviewer"} {
		must(ids.CreateAdmin(ctx, identity.AdminUser{ID: actor, Login: actor, Enabled: true}, ""))
	}
	gov := governance.Store{Pool: db}
	target := governance.Target{WorkspaceID: "w", ProjectID: "parent", Alias: "demo", Revision: 1}
	must(gov.Submit(ctx, target, "review", "publisher"))
	must(gov.Review(ctx, target, "review", "reviewer", true))
	must(gov.Transition(ctx, target, "reviewer", governance.Enabled))
	_, key, err := ed25519.GenerateKey(nil)
	must(err)
	engine := &scheduler.Engine{DB: db, Key: key, KeyID: "test", TaskTimeout: time.Hour}
	must(ids.SetRole(ctx, "publisher", identity.Assignment{Scope: identity.Scope{WorkspaceID: "w"}, Role: "workspace admin"}))
	must(ids.PutWorkspace(ctx, identity.Workspace{ID: "hidden", Name: "Hidden", Enabled: true}))
	t.Setenv("GATEWAY_ADMIN_USER", "publisher")
	t.Setenv("GATEWAY_ADMIN_TOKEN", "test-bootstrap")
	t.Setenv("GATEWAY_SUBPROJECT_CREATORS", "creator")
	srv := httptest.NewUnstartedServer(nil)
	g := gateway{pool: db, ids: ids, catalog: cat, engine: engine, public: "http://" + srv.Listener.Addr().String()}
	h, err := g.handler(config.All)
	must(err)
	srv.Config.Handler = h
	srv.Start()
	defer srv.Close()
	srv.Client().CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	t.Run("bootstrap workspaces", func(t *testing.T) {
		login, err := http.NewRequestWithContext(ctx, "POST", srv.URL+"/v1/admin/session", strings.NewReader(`{"adminToken":"test-bootstrap"}`))
		if err != nil {
			t.Fatal(err)
		}
		login.Header.Set("Origin", g.public)
		login.Header.Set("Content-Type", "application/json")
		resp, err := srv.Client().Do(login)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 || len(resp.Cookies()) != 1 {
			t.Fatal(resp.Status)
		}
		req, err := http.NewRequestWithContext(ctx, "GET", srv.URL+"/v1/admin/workspaces", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(resp.Cookies()[0])
		resp, err = srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out struct{ Workspaces []struct{ ID, Status string } }
		if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&out) != nil || len(out.Workspaces) != 1 || out.Workspaces[0].ID != "w" || out.Workspaces[0].Status != "active" {
			t.Fatal(resp.Status, out)
		}
	})
	for path, want := range map[string]int{"parent/agents": 200, "parent/agents/demo": 200, "parent/agents/demo/.well-known/agent-card.json": 200, "other/agents/demo/.well-known/agent-card.json": 401} {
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
	repo := store.Tasks{Pool: db, Caller: a2a.Caller{ProjectGrant: identity.ProjectGrant{WorkspaceID: "w", ProjectID: "parent", ClientID: "creator"}}}
	route, err := repo.Lookup(ctx, protocol.Target{Alias: "demo", Action: "invoke"})
	must(err)
	local, err := engine.Submit(ctx, scheduler.Task{TaskKey: scheduler.TaskKey{WorkspaceID: "w", ProjectID: "parent"}, Alias: "demo", ClientID: "creator", ContextID: "ctx", Revision: route.Revision}, []byte(`{}`), nil)
	must(err)
	_, err = repo.Get(ctx, "demo", local.TaskID, false)
	must(err)
	{
		node := scheduler.NodeKey{WorkspaceID: "w", NodeID: "worker"}
		if err := engine.RegisterNode(ctx, scheduler.Node{NodeKey: node, Name: "worker", Capacity: 1, Projects: []string{"parent"}}); err != nil {
			t.Fatal(err)
		}
		_, err := db.Exec(ctx, `INSERT INTO scheduler_node_credentials(workspace_id,node_id,credential_id,token_hash,expires_at) VALUES('w','worker','cred',$1,now()+interval '1 hour')`, fmt.Sprintf("%x", sha256.Sum256([]byte("node-token"))))
		if err != nil {
			t.Fatal(err)
		}
		send := func(method, path, auth, body string, want int) []byte {
			t.Helper()
			r, err := http.NewRequestWithContext(ctx, method, srv.URL+path, strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			r.Header.Set("Authorization", "Bearer "+auth)
			r.Header.Set("Content-Type", "application/json")
			if strings.HasSuffix(path, "/subprojects") {
				r.Header.Set("Idempotency-Key", "once")
			}
			r.Header.Set("A2A-Extensions", a2a.ReceiptURI)
			resp, err := srv.Client().Do(r)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			data, err := io.ReadAll(resp.Body)
			if err != nil || resp.StatusCode != want {
				t.Fatalf("%s got %d want %d %s %v", path, resp.StatusCode, want, data, err)
			}
			return data
		}
		complete := func(taskID, project string) {
			t.Helper()
			var claim struct{ Assignment runtime.Assignment }
			if err := json.Unmarshal(send("POST", "/v1/nodes/worker/claim", "node-token", "{}", 200), &claim); err != nil {
				t.Fatal(err)
			}
			a := claim.Assignment
			if a.ProjectID != project || a.TargetAlias != "demo" || len(a.Input) == 0 || a.ExpiresAt.IsZero() || a.TaskID != taskID || a.LeaseVersion == 0 || a.AttemptID == "" {
				t.Fatal(a)
			}
			output := `{"z":1e3,"answer":{"z":9007199254740993,"first":true}}`
			outcome := runtime.Outcome{Status: runtime.Succeeded, Output: &output}
			finish := func(version int64, want int) {
				req, err := json.Marshal(outcome.FinishRequest(version, false))
				if err != nil {
					t.Fatal(err)
				}
				send("POST", "/v1/nodes/worker/attempts/"+a.AttemptID+"/finish", "node-token", string(req), want)
			}
			finish(a.LeaseVersion+1, 409)
			finish(a.LeaseVersion, 200)
			finish(a.LeaseVersion, 409)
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
		complete(local.TaskID, "parent")
		client := corgi.NewClient(srv.URL, token)
		const request = `{"externalProjectId":"ext","name":"Child"}`
		var child struct{ ID, Status string }
		must(json.Unmarshal(send("POST", "/v1/projects/parent/subprojects", token, request, 201), &child))
		if child.Status != "AVAILABLE" || child.ID == "" {
			t.Fatal(child)
		}
		id := child.ID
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
		send("GET", "/v1/projects/parent/agents/demo/http/v1/tasks/"+taskID, token, "", 404)
	}
	result, err := repo.RecordRemote(ctx, route, protocol.Message{Alias: "demo", Input: []byte(`{}`)}, &sdk.Task{ID: "upstream", ContextID: "external", Status: sdk.TaskStatus{State: sdk.TaskStateWorking}})
	must(err)
	if result.ID == "upstream" || result.Status != "running" {
		t.Fatal("remote mapping")
	}
	repo.ClientID = "other"
	if _, err = repo.Get(ctx, "demo", result.ID, false); !errors.Is(err, protocol.ErrMissing) {
		t.Fatal("remote ownership", err)
	}
	s := children{db}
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
	if _, err = s.Rename(ctx, c, ch.ProjectID, ch.Version+1, "renamed"); !errors.Is(err, scheduler.ErrConflict) {
		t.Fatal("revision", err)
	}
	c.ClientID = "other"
	if _, err = s.Get(ctx, c, ch.ProjectID); err == nil {
		t.Fatal("other client could read child")
	}
}
