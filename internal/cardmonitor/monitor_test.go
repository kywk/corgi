package cardmonitor

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/governance"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/audit"
	"github.com/whippet/corgi/internal/platform/crypto"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/testdb"
)

var scope = catalog.Scope{WorkspaceID: "w", ProjectID: "p"}

// upstream serves one card and remembers the credentials it was sent.
type upstream struct {
	*httptest.Server
	mu     sync.Mutex
	status int
	body   string
	auth   []string
}

func newUpstream(t *testing.T) *upstream {
	u := &upstream{status: http.StatusOK}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.mu.Lock()
		defer u.mu.Unlock()
		u.auth = append(u.auth, r.Header.Get("Authorization"))
		w.WriteHeader(u.status)
		_, _ = io.WriteString(w, u.body)
	}))
	t.Cleanup(u.Close)
	return u
}

func (u *upstream) serve(status int, body string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.status, u.body = status, body
}

func (u *upstream) sent() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.auth)
}

func (u *upstream) card(description string) string {
	return `{"description":"` + description + `","name":"A","supportedInterfaces":[{"protocolBinding":"JSONRPC","protocolVersion":"1.0","url":"` + u.URL + `/a2a"}],"version":"1.10"}`
}

type fixture struct {
	t     *testing.T
	db    *pgxpool.Pool
	store catalog.Store
	keys  *crypto.KeyRing
	m     Monitor
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	db, err := database.Open(t.Context(), testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	keys, err := crypto.NewKeyRing(1, map[int][]byte{1: []byte("12345678901234567890123456789012")})
	if err != nil {
		t.Fatal(err)
	}
	allow, err := httpkit.ParseUpstreamAllowlist("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	f := fixture{t: t, db: db, store: catalog.Store{Pool: db}, keys: keys}
	f.m = Monitor{Store: f.store, Keys: keys, Allowlist: allow, Interval: time.Hour, Client: &http.Client{}}
	ids := identity.New(db)
	f.must(ids.PutWorkspace(t.Context(), identity.Workspace{ID: "w", Name: "W", Enabled: true}))
	for _, id := range []string{"alice", "bob"} {
		f.must(ids.CreateAdmin(t.Context(), identity.AdminUser{ID: id, Login: id, Enabled: true}))
	}
	f.must(f.store.CreateProject(t.Context(), catalog.Project{Scope: scope, Slug: "project", Name: "P", Enabled: true}))
	return f
}

func (f fixture) must(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f fixture) addAgent(id, cardURL, endpoint, card string) {
	f.t.Helper()
	ref, err := f.keys.Seal([]byte("secret-"+id), catalog.CredentialAAD(scope, id, endpoint))
	f.must(err)
	f.must(f.store.CreateUpstreamAgent(f.t.Context(), catalog.UpstreamAgent{
		Agent: catalog.Agent{Scope: scope, AgentID: id, Name: id}, Alias: id, ConnectionMode: "direct", Endpoint: endpoint,
		AuthType: "bearer", CredentialRef: ref, AgentCard: []byte(card), CardURL: cardURL, FetchedCard: card,
	}))
}

func (f fixture) approve(alias string, revision int64) {
	f.t.Helper()
	gov, target := governance.Store{Pool: f.db}, governance.Target{WorkspaceID: "w", ProjectID: "p", Alias: alias, Revision: revision}
	id := alias + time.Now().String()
	f.must(gov.Submit(f.t.Context(), target, id, "alice"))
	f.must(gov.Review(f.t.Context(), target, governance.Decision{ID: id, Actor: "bob", Approve: true}))
}

// sweep makes every card due and checks all of them once.
func (f fixture) sweep() {
	f.t.Helper()
	_, err := f.db.Exec(f.t.Context(), "UPDATE catalog_upstream_card_checks SET next_check_at=now()")
	f.must(err)
	ctx := audit.With(f.t.Context(), governance.Recorder(governance.Actor{Kind: governance.ActorSystem, ID: "card-monitor"}, ""))
	f.must(f.m.drain(ctx))
}

func (f fixture) check(id string) catalog.CardCheck {
	f.t.Helper()
	checks, err := f.store.CardChecks(f.t.Context(), scope, id)
	f.must(err)
	return checks[id]
}

func (f fixture) events() []string {
	f.t.Helper()
	logs, err := governance.Store{Pool: f.db}.AuditLogs(f.t.Context(), "w", "p", 100)
	f.must(err)
	out := []string{}
	for _, l := range slices.Backward(logs) {
		if l.ActorKind == governance.ActorSystem {
			out = append(out, l.Subject+" "+strings.TrimPrefix(l.Action, "upstreamAgent."))
		}
	}
	return out
}

func TestDriftIsReportedOnce(t *testing.T) {
	f, up := newFixture(t), newUpstream(t)
	up.serve(200, up.card("first"))
	f.addAgent("a", up.URL+"/card", up.URL+"/a2a", up.card("first"))
	f.sweep()
	if len(up.sent()) != 0 {
		t.Fatal("checked a card nobody approved")
	}
	f.approve("a", 1)

	f.sweep()
	if c := f.check("a"); c.Version != 1 || c.CheckedAt.IsZero() || len(c.Changes) != 0 || c.Failure != "" {
		t.Fatalf("unchanged card: %+v", c)
	}
	up.serve(200, up.card("second"))
	f.sweep()
	f.sweep()
	if c := f.check("a"); !slices.Equal(c.Changes, []string{"description"}) {
		t.Fatalf("changed card: %+v", c)
	}
	up.serve(500, "")
	f.sweep()
	if c := f.check("a"); c.Failure != failHTTPStatus || len(c.Changes) != 1 {
		t.Fatalf("an outage hid the difference: %+v", c)
	}
	// The Gateway could not call this card, but it still replaced the approved one.
	up.serve(200, `{"name":"other"}`)
	f.sweep()
	if c := f.check("a"); c.Failure != "" || !slices.Contains(c.Changes, "supportedInterfaces") {
		t.Fatalf("replaced card: %+v", c)
	}
	up.serve(200, up.card("first"))
	f.sweep()
	if c := f.check("a"); len(c.Changes) != 0 || c.Failure != "" {
		t.Fatalf("restored card: %+v", c)
	}
	if got, want := f.events(), []string{"a cardDrifted", "a cardDrifted", "a cardRestored"}; !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

func TestNewApprovalBecomesTheBaseline(t *testing.T) {
	f, up := newFixture(t), newUpstream(t)
	f.addAgent("a", up.URL+"/card", up.URL+"/a2a", up.card("first"))
	f.approve("a", 1)
	up.serve(200, up.card("second"))
	f.sweep()
	_, err := f.store.UpdateUpstreamAgent(t.Context(), catalog.UpstreamAgentUpdate{
		Scope: scope, AgentID: "a", ExpectedVersion: 1, AgentCard: []byte(up.card("second")), CardURL: up.URL + "/card", FetchedCard: up.card("second"),
	})
	f.must(err)
	if f.sweep(); len(f.check("a").Changes) == 0 {
		t.Fatal("an unreviewed version replaced the baseline")
	}
	f.approve("a", 2)
	if c := f.check("a"); !c.CheckedAt.IsZero() {
		t.Fatalf("showed the result of the previous version: %+v", c)
	}
	f.sweep()
	if c := f.check("a"); c.Version != 2 || len(c.Changes) != 0 {
		t.Fatalf("after approval: %+v", c)
	}
	f.must(f.store.SetAgentEnabled(t.Context(), scope, "a", false))
	before := len(up.sent())
	if f.sweep(); len(up.sent()) != before {
		t.Fatal("checked a disabled Agent")
	}
}

func TestCredentialStaysOnTheApprovedOrigin(t *testing.T) {
	f, home, elsewhere := newFixture(t), newUpstream(t), newUpstream(t)
	card := home.card("x")
	home.serve(200, card)
	elsewhere.serve(200, card)
	f.addAgent("same", home.URL+"/card", home.URL+"/a2a", card)
	f.addAgent("other", elsewhere.URL+"/card", home.URL+"/a2a", card)
	f.approve("same", 1)
	f.approve("other", 1)
	f.sweep()
	if got := home.sent(); !slices.Equal(got, []string{"Bearer secret-same"}) {
		t.Fatalf("approved origin got %q", got)
	}
	if got := elsewhere.sent(); !slices.Equal(got, []string{""}) {
		t.Fatalf("another origin got %q", got)
	}

	// The stored credential now belongs to an endpoint nobody approved.
	moved := elsewhere.URL + "/a2a"
	ref, err := f.keys.Seal([]byte("secret-new"), catalog.CredentialAAD(scope, "same", moved))
	f.must(err)
	_, err = f.store.UpdateUpstreamAgent(t.Context(), catalog.UpstreamAgentUpdate{Scope: scope, AgentID: "same", ExpectedVersion: 1, Endpoint: &moved, CredentialRef: &ref})
	f.must(err)
	f.sweep()
	if got := home.sent(); got[len(got)-1] != "" {
		t.Fatalf("sent %q after the endpoint moved", got)
	}
}

func TestReplicasShareTheWork(t *testing.T) {
	f, up := newFixture(t), newUpstream(t)
	up.serve(200, up.card("x"))
	const agents = 20
	for i := range agents {
		id := "a" + string(rune('a'+i))
		f.addAgent(id, up.URL+"/card", up.URL+"/a2a", up.card("x"))
		f.approve(id, 1)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := f.m.drain(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := len(up.sent()); n != agents {
		t.Fatalf("%d agents were checked %d times", agents, n)
	}
}

func TestRunStopsWithItsContext(t *testing.T) {
	f, up := newFixture(t), newUpstream(t)
	up.serve(200, up.card("x"))
	f.addAgent("a", up.URL+"/card", up.URL+"/a2a", up.card("x"))
	f.approve("a", 1)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- f.m.Run(ctx) }()
	for deadline := time.Now().Add(5 * time.Second); f.check("a").CheckedAt.IsZero(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no check within 5 seconds")
		}
	}
	cancel()
	if err := <-done; err != context.Canceled {
		t.Fatal(err)
	}
}
