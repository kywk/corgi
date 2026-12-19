package main

import (
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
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
	c := cp.Caller{ClientRef: identity.ClientRef{WorkspaceID: "w", ClientID: "creator"}, ProjectID: "parent", CanCreate: true}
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
	engine := &scheduler.Engine{DB: db, Key: key, KeyID: "test", LeaseTTL: time.Minute, TaskTimeout: time.Hour}
	g := gateway{pool: db, ids: ids, catalog: cat, engine: engine, public: "https://example.org"}
	h, err := g.handler(config.All)
	must(err)
	srv := httptest.NewServer(h)
	defer srv.Close()
	for path, want := range map[string]int{"parent/agents": 200, "parent/agents/demo/.well-known/agent-card.json": 200, "other/agents/demo/.well-known/agent-card.json": 401} {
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
	if err != nil || !created {
		t.Fatal(err)
	}
	if _, created, err = s.Create(ctx, c, "once", "ext", "Child"); err != nil || created {
		t.Fatal("duplicate", err)
	}
	if _, err = s.Rename(ctx, c, ch.ProjectID, ch.Version+1, "renamed"); !errors.Is(err, scheduler.ErrConflict) {
		t.Fatal("revision", err)
	}
	c.ClientID = "other"
	if _, err = s.Get(ctx, c, ch.ProjectID); err == nil {
		t.Fatal("other client could read child")
	}
}
