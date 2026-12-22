package controlplane

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/dataplane/a2a"
	"github.com/whippet/corgi/internal/governance"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/crypto"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/scheduler"
)

func request(h http.Handler, method, url, body string, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, url, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	for i := 0; i < len(headers); i += 2 {
		r.Header.Add(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func checkProblem(t *testing.T, w *httptest.ResponseRecorder, code int) {
	t.Helper()
	var p httpkit.ProblemDetail
	if w.Code != code || w.Header().Get("Content-Type") != "application/problem+json" || json.Unmarshal(w.Body.Bytes(), &p) != nil || p.Status != code || p.Type != "about:blank" || p.Title != http.StatusText(code) {
		t.Fatalf("%d %v %s", w.Code, w.Header(), w.Body)
	}
}
func TestRoutes(t *testing.T) {
	data, err := os.ReadFile("../../contracts/openapi-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]struct{ OperationID string }
	}
	if err = json.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}
	count := 0
	for path, methods := range spec.Paths {
		for method, op := range methods {
			count++
			if routes()[strings.ToUpper(method)+" "+path].Name != op.OperationID {
				t.Errorf("regenerate %s %s", method, path)
			}
		}
	}
	if count != len(routes()) {
		t.Fatal("stale contract")
	}
}

type fixture struct {
	parent  catalog.Project
	child   Child
	creates int
}

func (f *fixture) Project(context.Context, string, string) (catalog.Project, error) {
	return f.parent, nil
}
func (f *fixture) ListAvailableAgents(_ context.Context, a catalog.Access, id, base string) ([]catalog.AvailableAgent, string, error) {
	if !a.Projects[id] || id != f.parent.ProjectID {
		return nil, "", identity.ErrDenied
	}
	return []catalog.AvailableAgent{{Alias: "demo", AgentCardURL: base + "/card"}}, "", nil
}
func (f *fixture) Create(_ context.Context, who Caller, key, external, name string) (Child, bool, error) {
	if key != "once" || who.WorkspaceID != "w" {
		return Child{}, false, identity.ErrDenied
	}
	f.creates++
	p, err := f.parent.Subproject("prj_00000000-0000-0000-0000-000000000002", external, "child", name)
	p.Version = 1
	p.Enabled = true
	f.child = Child{Project: p, Rename: true, Archive: true}
	return f.child, f.creates == 1, err
}
func (f *fixture) Get(context.Context, Caller, string) (Child, error) { return f.child, nil }
func (f *fixture) List(context.Context, Caller, Filter) ([]Child, string, error) {
	return []Child{f.child}, "", nil
}
func (f *fixture) Rename(_ context.Context, _ Caller, _ string, _ int64, name string) (Child, error) {
	f.child.Name = name
	f.child.Version++
	return f.child, nil
}
func (f *fixture) Archive(context.Context, Caller, string, int64, string) (Child, error) {
	panic("unexpected archive")
}
func (f *fixture) handler() http.Handler {
	f.parent = catalog.Project{Scope: catalog.Scope{WorkspaceID: "w", ProjectID: "prj_00000000-0000-0000-0000-000000000001"}, Slug: "demo", Enabled: true}
	return New(Config{Directory: f, Subprojects: f, PublicURL: "https://example.org", Consumer: func(_ context.Context, token, ref, op string) (Caller, error) {
		return Caller{ClientRef: identity.ClientRef{WorkspaceID: token, ClientID: "client"}, ProjectID: f.parent.ProjectID, CanCreate: true}, nil
	}})
}
func TestDiscovery(t *testing.T) {
	h := http.NewServeMux()
	h.Handle("/", new(fixture).handler())
	a2a.Mount(h, http.NotFoundHandler())
	const url = "/v1/projects/demo/agents"
	w := request(h, "GET", url, "", "Authorization", "Bearer w")
	tag := w.Header().Get("ETag")
	if w.Code != 200 || len(tag) != 66 || tag[0] != '"' || !strings.Contains(w.Body.String(), `"cardUrl":"https://example.org/card"`) {
		t.Fatal(w)
	}
	for _, cond := range []string{tag, "*", `"old", W/` + tag} {
		w = request(h, "GET", url, "", "Authorization", "Bearer w", "If-None-Match", cond)
		if w.Code != 304 || w.Body.Len() != 0 || w.Header().Get("ETag") != tag {
			t.Fatal(w)
		}
	}
	checkProblem(t, request(h, "GET", url, "", "If-None-Match", tag), 401)
	checkProblem(t, request(h, "GET", url+"/missing", "", "Authorization", "Bearer w"), 404)
	checkProblem(t, request(h, "POST", url, ""), 405)
	if w = request(h, "GET", url+"/demo", "", "Authorization", "Bearer w"); w.Code != 200 {
		t.Fatal(w)
	}
}
func TestJWKS(t *testing.T) {
	h := New(Config{KeyID: "one", PublicKey: make(ed25519.PublicKey, ed25519.PublicKeySize)})
	w := request(h, "GET", "/v1/.well-known/jwks.json", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"kid":"one"`) {
		t.Fatal(w)
	}
}
func TestProvision(t *testing.T) {
	f := new(fixture)
	h := f.handler()
	const root = "/v1/projects/demo/subprojects"
	const body = `{"externalProjectId":"external","name":"child"}`
	create := func(token string) *httptest.ResponseRecorder {
		return request(h, "POST", root, body, "Authorization", "Bearer "+token, "Idempotency-Key", "once")
	}
	checkProblem(t, create("other"), 403)
	if f.creates != 0 {
		t.Fatal("cross-tenant create")
	}
	checkProblem(t, request(h, "POST", root, body, "Authorization", "Bearer w"), 400)
	for _, code := range []int{201, 200} {
		if w := create("w"); w.Code != code || !strings.Contains(w.Body.String(), `"externalProjectId":"external"`) {
			t.Fatal(w)
		}
	}
	url := root + "/" + f.child.ProjectID
	if w := request(h, "PATCH", url, `{"name":"new","revision":1}`, "Authorization", "Bearer w"); w.Code != 200 || f.child.Name != "new" {
		t.Fatal(w)
	}
	checkProblem(t, request(h, "PATCH", url, `{"name":"old","revision":1}`, "Authorization", "Bearer w"), 409)
	if w := request(h, "GET", url, "", "Authorization", "Bearer w"); w.Code != 200 || !strings.Contains(w.Body.String(), `"agents":[]`) {
		t.Fatal(w)
	}
	f.child.WorkspaceID = "other"
	checkProblem(t, request(h, "GET", url, "", "Authorization", "Bearer w"), 403)
	checkProblem(t, request(h, "GET", root, "", "Authorization", "Bearer w"), 403)
	checkProblem(t, request(h, "POST", url+"/archive", `{"reason":"x","revision":2}`, "Authorization", "Bearer w"), 403)
}
func TestStatic(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("SPA"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "outside")); err != nil {
		t.Fatal(err)
	}
	h := New(Config{AdminDir: dir, AdminBasePath: "/admin/"})
	for _, p := range []string{"/", "/index.html", "/admin/assets", "/admin/assets/", "/admin/missing.js", "/admin/outside", "/v1/missing", "/administrator"} {
		checkProblem(t, request(h, "GET", p, ""), 404)
	}
	checkProblem(t, request(h, "GET", "/admin/index.html", "", "Range", "bytes=99-100"), 416)
	for _, p := range []string{"/admin", "/admin/", "/admin/projects/one"} {
		if w := request(h, "GET", p, ""); w.Code != 200 || w.Body.String() != "SPA" {
			t.Fatal(w)
		}
	}
}
func TestOrigin(t *testing.T) {
	h := New(Config{Admin: Admin{Sessions: identity.Admin{Origin: "https://admin.example"}}})
	for _, headers := range [][]string{nil, {"Origin", "https://evil.example"}, {"Origin", "https://admin.example", "Origin", "https://admin.example"}} {
		checkProblem(t, request(h, "POST", "/v1/admin/session", `{"adminToken":"abc"}`, headers...), 403)
	}
}

type grantSpy struct{ projects []string }

func (s *grantSpy) ReplaceGrants(_ context.Context, _ identity.ClientRef, p []string) error {
	s.projects = p
	return nil
}
func (s *grantSpy) ReplaceKeyProjects(_ context.Context, _ identity.ClientRef, _ string, p []string) error {
	s.projects = p
	return nil
}

func TestGrantReplacement(t *testing.T) {
	const pattern = "PATCH /v1/admin/workspaces/{workspaceId}/api-keys/{lineage}"
	op := routes()[pattern]
	for _, tc := range []struct {
		body    string
		code    int
		replace bool
	}{
		{`{"revision":1}`, 200, false},
		{`{"revision":1,"grants":[]}`, 200, true},
		{`{"revision":1,"grants":null}`, 400, false},
	} {
		spy := new(grantSpy)
		r := httptest.NewRequest("PATCH", "/v1/admin/workspaces/w/api-keys/key", strings.NewReader(tc.body))
		r.SetPathValue("workspaceId", "w")
		r.SetPathValue("lineage", "key")
		r.Header.Set("Content-Type", "application/json")
		in, err := op.input(r)
		if tc.code == 400 {
			if err != status(400) {
				t.Fatal(err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		cmd, err := op.command(in, "admin")
		if err != nil {
			t.Fatal(err)
		}
		err = cmd.ReplaceProjects(r.Context(), spy, identity.ClientRef{WorkspaceID: "w", ClientID: "client"}, "key")
		if err != nil || tc.replace != (spy.projects != nil) || len(spy.projects) != 0 {
			t.Fatalf("%s %v %v", tc.body, err, spy.projects)
		}
	}
}
func TestSecureLogin(t *testing.T) {
	const origin = "http://example.org"
	h := New(Config{Admin: Admin{Sessions: identity.Admin{Origin: origin}, Login: func(context.Context, string, json.RawMessage) (identity.Session, string, error) {
		return identity.Session{UserID: "admin", CSRF: "csrf"}, "opaque", nil
	}}})
	w := request(h, "POST", "/v1/admin/session", `{"adminToken":"abc"}`, "Origin", origin, "X-Forwarded-Proto", "https")
	cookies := w.Result().Cookies()
	if w.Code != 200 || len(cookies) != 1 || !cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode || w.Header().Get("X-CSRF-Token") != "csrf" {
		t.Fatal(w)
	}
	checkProblem(t, request(h, "DELETE", "/v1/admin/session", "", "Origin", origin, "Cookie", cookies[0].Name+"=opaque"), 403)
}

func TestSelfReviewRejected(t *testing.T) {
	decide := ReviewDecision(governance.Store{}, func(_ context.Context, q catalog.Scope, id string) (governance.DualReview, json.RawMessage, error) {
		return governance.DualReview{Target: governance.Target{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID}, ReviewID: id, RequestedBy: "author", Status: "pending"}, nil, nil
	})
	_, err := decide(context.Background(), Command{Actor: "author", Operation: "approveReleaseReview", Input: Input{Path: map[string]string{"workspaceId": "w", "projectId": "p", "reviewId": "r"}}})
	if err != governance.ErrReview {
		t.Fatal(err)
	}
}

type memUpstreamStore struct {
	agents   map[string]catalog.UpstreamAgent
	creds    map[string][]scheduler.AgentCredential
	conflict bool
}

func (m *memUpstreamStore) CreateUpstreamAgent(_ context.Context, a catalog.UpstreamAgent) error {
	if m.agents == nil {
		m.agents = map[string]catalog.UpstreamAgent{}
	}
	m.agents[a.AgentID] = a
	return nil
}
func (m *memUpstreamStore) GetUpstreamAgent(_ context.Context, _ catalog.Scope, id string) (catalog.UpstreamAgent, error) {
	a, ok := m.agents[id]
	if !ok {
		return catalog.UpstreamAgent{}, pgx.ErrNoRows
	}
	return a, nil
}
func (m *memUpstreamStore) ListUpstreamAgents(_ context.Context, _ catalog.Scope) ([]catalog.UpstreamAgent, error) {
	out := make([]catalog.UpstreamAgent, 0, len(m.agents))
	for _, a := range m.agents {
		out = append(out, a)
	}
	return out, nil
}
func (m *memUpstreamStore) UpdateUpstreamAgent(_ context.Context, u catalog.UpstreamAgentUpdate) (catalog.UpstreamAgent, error) {
	a, ok := m.agents[u.AgentID]
	if !ok {
		return catalog.UpstreamAgent{}, pgx.ErrNoRows
	}
	if a.Version != u.ExpectedVersion {
		return catalog.UpstreamAgent{}, catalog.ErrConflict
	}
	if u.Name != nil {
		a.Name = *u.Name
	}
	if u.Endpoint != nil {
		a.Endpoint = *u.Endpoint
	}
	if u.ClearCredentialRef {
		a.CredentialRef = ""
	} else if u.CredentialRef != nil {
		a.CredentialRef = *u.CredentialRef
	}
	if u.Enabled != nil {
		a.Enabled = *u.Enabled
	}
	a.Version++
	m.agents[u.AgentID] = a
	return a, nil
}
func (m *memUpstreamStore) DeleteUpstreamAgent(_ context.Context, _ catalog.Scope, id string) error {
	if m.conflict {
		return catalog.ErrConflict
	}
	if _, ok := m.agents[id]; !ok {
		return pgx.ErrNoRows
	}
	delete(m.agents, id)
	return nil
}
func (m *memUpstreamStore) Publications(context.Context, catalog.Scope, string) (map[string]catalog.Publication, error) {
	return nil, nil
}
func (m *memUpstreamStore) SetAgentEnabled(_ context.Context, _ catalog.Scope, id string, on bool) error {
	a := m.agents[id]
	a.Enabled = on
	m.agents[id] = a
	return nil
}
func (m *memUpstreamStore) ListAgentCredentials(_ context.Context, k scheduler.AgentKey) ([]scheduler.AgentCredential, error) {
	return m.creds[k.AgentID], nil
}
func (m *memUpstreamStore) IssueAgentCredential(_ context.Context, k scheduler.AgentKey, _ string, exp time.Time) (scheduler.AgentCredential, string, error) {
	if m.creds == nil {
		m.creds = map[string][]scheduler.AgentCredential{}
	}
	c := scheduler.AgentCredential{WorkspaceID: k.WorkspaceID, ProjectID: k.ProjectID, AgentID: k.AgentID, CredentialID: "cred-1", ExpiresAt: exp, CreatedAt: time.Now().UTC()}
	m.creds[k.AgentID] = append(m.creds[k.AgentID], c)
	return c, "corgi_agt_tok1", nil
}
func (m *memUpstreamStore) RotateAgentCredential(_ context.Context, k scheduler.AgentKey, oldID, _ string, exp time.Time) (scheduler.AgentCredential, string, error) {
	now := time.Now().UTC()
	list := m.creds[k.AgentID]
	for i := range list {
		if list[i].CredentialID == oldID {
			list[i].RevokedAt = &now
		}
	}
	c := scheduler.AgentCredential{WorkspaceID: k.WorkspaceID, ProjectID: k.ProjectID, AgentID: k.AgentID, CredentialID: "cred-2", ExpiresAt: exp, CreatedAt: now}
	m.creds[k.AgentID] = append(list, c)
	return c, "corgi_agt_tok2", nil
}
func (m *memUpstreamStore) RevokeAgentCredential(_ context.Context, k scheduler.AgentKey, id string) error {
	now := time.Now().UTC()
	for i := range m.creds[k.AgentID] {
		if m.creds[k.AgentID][i].CredentialID == id {
			m.creds[k.AgentID][i].RevokedAt = &now
			return nil
		}
	}
	return pgx.ErrNoRows
}

func TestOutboundBypassesProblemWriterAndPreservesHijacker(t *testing.T) {
	var hijackerOK bool
	h := New(Config{Outbound: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, hijackerOK = w.(http.Hijacker)
		w.WriteHeader(http.StatusNoContent)
	})})
	srv := httptest.NewServer(h)
	defer srv.Close()
	resp, err := srv.Client().Get(srv.URL + "/v1/upstream/outbound/connect")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent || !hijackerOK {
		t.Fatalf("status=%d hijackerOK=%v", resp.StatusCode, hijackerOK)
	}
}

func TestUpstreamAgentOperationsAndProbe(t *testing.T) {
	var cardSrvURL string
	cardSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Upstream-Key") != "secret-1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"Billing Agent","version":"1.0.0","capabilities":{"streaming":true,"extensions":[{"uri":"https://corgi.internal/ext/usage/v1"}]},"supportedInterfaces":[{"url":"` + cardSrvURL + `","protocolBinding":"HTTP+JSON","protocolVersion":"1.0"}]}`))
	}))
	defer cardSrv.Close()
	cardSrvURL = cardSrv.URL

	kr, err := crypto.NewKeyRing(1, map[int][]byte{1: []byte("12345678901234567890123456789012")})
	if err != nil {
		t.Fatal(err)
	}
	allow, err := httpkit.ParseUpstreamAllowlist("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	store := &memUpstreamStore{}
	now := time.Now().UTC()
	rtReader := func(_ context.Context, _ catalog.Scope, ids []string) (map[string]RuntimeSnapshot, error) {
		out := map[string]RuntimeSnapshot{}
		if slices.Contains(ids, "out-busy") {
			out["out-busy"] = RuntimeSnapshot{AvailableSlots: 0, MaxSlots: 2, ModelProfile: "sonnet", UpdatedAt: now}
		}
		return out, nil
	}
	ops := UpstreamOperations(UpstreamConfig{Catalog: store, Credentials: store, KeyRing: kr, Allowlist: allow, Runtime: rtReader})
	callRoute := func(pattern, method, path, body string, pathVals map[string]string, want int) map[string]any {
		t.Helper()
		op := routes()[pattern]
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		for k, v := range pathVals {
			r.SetPathValue(k, v)
		}
		w := httptest.NewRecorder()
		in, err := op.input(r)
		if err == nil {
			var out any
			out, err = ops[op.Name](r.Context(), Command{Input: in, Actor: "admin", Operation: op.Name})
			if err == nil {
				err = op.respond(w, out)
			}
		}
		if err != nil {
			problem(w, err)
		}
		if w.Code != want {
			t.Fatalf("%s %s got %d want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		if w.Code == 204 {
			return nil
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal %s: %v", w.Body.String(), err)
		}
		return out
	}

	const base = "/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents"
	pv := map[string]string{"workspaceId": "w", "projectId": "p"}
	probeOK := callRoute("POST "+base+"/probe", "POST", "/v1/admin/workspaces/w/projects/p/upstream-agents/probe",
		`{"cardUrl":"`+cardSrv.URL+`/.well-known/agent-card.json","authType":"api_key_header","authConfig":{"headerName":"X-Upstream-Key"},"credential":"secret-1"}`, pv, 200)
	if probeOK["valid"] != true || probeOK["endpoint"] != cardSrv.URL {
		t.Fatalf("probe failed: %+v", probeOK)
	}
	probeBad := callRoute("POST "+base+"/probe", "POST", "/v1/admin/workspaces/w/projects/p/upstream-agents/probe",
		`{"cardUrl":"`+cardSrv.URL+`/.well-known/agent-card.json"}`, pv, 200)
	if probeBad["valid"] != false || probeBad["error"] == nil {
		t.Fatalf("expected invalid probe on 401: %+v", probeBad)
	}

	created := callRoute("POST "+base, "POST", "/v1/admin/workspaces/w/projects/p/upstream-agents",
		`{"alias":"bill","name":"Billing","connectionMode":"direct","role":"worker","cardUrl":"`+cardSrv.URL+`/.well-known/agent-card.json","authType":"api_key_header","authConfig":{"headerName":"X-Upstream-Key"},"credential":"secret-1"}`, pv, 201)
	id := created["id"].(string)
	if created["credentialConfigured"] != true || strings.Contains(created["endpoint"].(string), "secret-1") {
		t.Fatalf("unexpected created: %+v", created)
	}
	saved := store.agents[id]
	aad := []byte("catalog_upstream_agents\x00w\x00p\x00" + id + "\x00" + cardSrv.URL)
	if plain, err := kr.Open(saved.CredentialRef, aad); err != nil || string(plain) != "secret-1" {
		t.Fatalf("decrypt mismatch: %q %v", plain, err)
	}

	_ = store.CreateUpstreamAgent(t.Context(), catalog.UpstreamAgent{
		Agent: catalog.Agent{Scope: catalog.Scope{WorkspaceID: "w", ProjectID: "p"}, AgentID: "out-busy", Name: "Busy"},
		Alias: "busy", ConnectionMode: "outbound", Role: "worker", Capacity: 2, Enabled: true, Version: 1,
	})
	listed := callRoute("GET "+base, "GET", "/v1/admin/workspaces/w/projects/p/upstream-agents", "", pv, 200)
	if len(listed["items"].([]any)) != 2 {
		t.Fatalf("expected 2 agents, got %+v", listed)
	}

	pvid := map[string]string{"workspaceId": "w", "projectId": "p", "agentId": id}
	callRoute("PUT "+base+"/{agentId}", "PUT", "/v1/admin/workspaces/w/projects/p/upstream-agents/"+id, `{"expectedRevision":99,"name":"X"}`, pvid, 409)
	upd := callRoute("PUT "+base+"/{agentId}", "PUT", "/v1/admin/workspaces/w/projects/p/upstream-agents/"+id, `{"expectedRevision":1,"name":"Billing v2","enabled":null,"credential":""}`, pvid, 200)
	if upd["enabled"] != true || upd["credentialConfigured"] != false || upd["revision"].(float64) != 2 {
		t.Fatalf("unexpected update result: %+v", upd)
	}

	issued := callRoute("POST "+base+"/{agentId}/credentials", "POST", "/v1/admin/workspaces/w/projects/p/upstream-agents/"+id+"/credentials", `{}`, pvid, 201)
	if issued["token"] != "corgi_agt_tok1" {
		t.Fatalf("unexpected issued: %+v", issued)
	}
	creds := callRoute("GET "+base+"/{agentId}/credentials", "GET", "/v1/admin/workspaces/w/projects/p/upstream-agents/"+id+"/credentials", "", pvid, 200)
	if len(creds["items"].([]any)) != 1 {
		t.Fatalf("expected 1 credential: %+v", creds)
	}
	pvc1 := map[string]string{"workspaceId": "w", "projectId": "p", "agentId": id, "credentialId": "cred-1"}
	rotated := callRoute("POST "+base+"/{agentId}/credentials/{credentialId}/rotate", "POST", "/v1/admin/workspaces/w/projects/p/upstream-agents/"+id+"/credentials/cred-1/rotate", `{}`, pvc1, 200)
	if rotated["token"] != "corgi_agt_tok2" {
		t.Fatalf("unexpected rotated: %+v", rotated)
	}
	pvc2 := map[string]string{"workspaceId": "w", "projectId": "p", "agentId": id, "credentialId": "cred-2"}
	callRoute("DELETE "+base+"/{agentId}/credentials/{credentialId}", "DELETE", "/v1/admin/workspaces/w/projects/p/upstream-agents/"+id+"/credentials/cred-2", "", pvc2, 204)

	store.conflict = true
	callRoute("DELETE "+base+"/{agentId}", "DELETE", "/v1/admin/workspaces/w/projects/p/upstream-agents/"+id, "", pvid, 409)
	store.conflict = false
	callRoute("DELETE "+base+"/{agentId}", "DELETE", "/v1/admin/workspaces/w/projects/p/upstream-agents/"+id, "", pvid, 204)

	noAllow := UpstreamOperations(UpstreamConfig{Catalog: store, Credentials: store, KeyRing: kr})
	res, err := noAllow["probeUpstreamAgentCard"](t.Context(), Command{Input: Input{Body: json.RawMessage(`{"cardUrl":"` + cardSrv.URL + `"}`)}})
	if err != nil {
		t.Fatal(err)
	}
	if m := res.(map[string]any); m["valid"] != false {
		t.Fatalf("expected SSRF rejection, got %+v", m)
	}
}

type fakeGroupReviewBilling struct{}

func (fakeGroupReviewBilling) ListGroups(context.Context, catalog.Scope) ([]AgentGroupDTO, error) {
	return []AgentGroupDTO{{ID: "g1", Revision: 1, PublicationRevision: 1, Enabled: true, Alias: "g1", Name: "G1", AgentIDs: []string{"a1"}}}, nil
}
func (fakeGroupReviewBilling) GetGroup(context.Context, catalog.Scope, string) (AgentGroupDTO, error) {
	return AgentGroupDTO{ID: "g1", Revision: 1, PublicationRevision: 1, Enabled: true, Alias: "g1", Name: "G1", AgentIDs: []string{"a1"}}, nil
}
func (fakeGroupReviewBilling) UpdateGroup(_ context.Context, _ catalog.Scope, id string, rev int64, d AgentGroupDraft) (AgentGroupDTO, error) {
	return AgentGroupDTO{ID: id, Revision: rev + 1, PublicationRevision: rev, Enabled: true, Alias: d.Alias, Name: d.Name, AgentIDs: d.AgentIDs}, nil
}
func (fakeGroupReviewBilling) ResolveTargetAlias(context.Context, catalog.Scope, string, string) (string, error) {
	return "g1", nil
}
func (fakeGroupReviewBilling) ListReviews(context.Context, catalog.Scope) ([]ReleaseReviewDTO, error) {
	return []ReleaseReviewDTO{{ReviewID: "rev-1", Request: ReviewRequestDTO{TargetType: "group", TargetID: "g1", Revision: 1, Action: "publish", Reason: "go"}, RequestedBy: "alice", Status: "pending"}}, nil
}
func (fakeGroupReviewBilling) ListCosts(context.Context, string, url.Values) (any, error) {
	now := time.Now().UTC()
	return map[string]any{"entries": []any{}, "totals": []any{}, "budgets": []any{}, "byPriceVersion": []any{}, "from": now, "before": now.Add(time.Hour)}, nil
}
func (fakeGroupReviewBilling) GetTaskBudget(context.Context, string, url.Values) (any, error) {
	now := time.Now().UTC()
	return map[string]any{"scope": "workspace", "subjectId": "w", "period": "day", "currency": "USD", "mode": "none", "limitMicros": "0", "version": 0, "settledMicros": "0", "reservedMicros": "0", "state": "normal", "from": now, "before": now.Add(24 * time.Hour)}, nil
}
func (fakeGroupReviewBilling) PutTaskBudget(context.Context, string, json.RawMessage) (any, error) {
	now := time.Now().UTC()
	return map[string]any{"scope": "workspace", "subjectId": "w", "period": "day", "currency": "USD", "mode": "hard", "limitMicros": "100", "version": 1, "settledMicros": "0", "reservedMicros": "0", "state": "normal", "from": now, "before": now.Add(24 * time.Hour)}, nil
}
func (fakeGroupReviewBilling) PutCostBudget(context.Context, catalog.Scope, string, json.RawMessage) (any, error) {
	return map[string]any{"period": "month", "mode": "hard", "warningMicros": "100", "limitMicros": "1000", "version": 1}, nil
}

func TestGroupReviewAndCostBudgetOperations(t *testing.T) {
	fake := fakeGroupReviewBilling{}
	ops := map[string]Operation{}
	for k, v := range GroupOperations(fake) {
		ops[k] = v
	}
	for k, v := range ReviewOperations(governance.Store{}, fake) {
		ops[k] = v
	}
	for k, v := range CostBudgetOperations(fake) {
		ops[k] = v
	}
	call := func(pattern, method, path, body string, pv map[string]string) {
		t.Helper()
		op := routes()[pattern]
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		for k, v := range pv {
			r.SetPathValue(k, v)
		}
		w := httptest.NewRecorder()
		in, err := op.input(r)
		if err == nil {
			var out any
			out, err = ops[op.Name](r.Context(), Command{Input: in, Actor: "admin", Operation: op.Name})
			if err == nil {
				err = op.respond(w, out)
			}
		}
		if err != nil {
			problem(w, err)
		}
		if w.Code != 200 {
			t.Fatalf("%s %s got %d: %s", method, path, w.Code, w.Body.String())
		}
	}
	pv := map[string]string{"workspaceId": "w", "projectId": "p"}
	pvg := map[string]string{"workspaceId": "w", "projectId": "p", "groupId": "g1"}
	call("GET /v1/admin/workspaces/{workspaceId}/projects/{projectId}/groups", "GET", "/v1/admin/workspaces/w/projects/p/groups", "", pv)
	call("GET /v1/admin/workspaces/{workspaceId}/projects/{projectId}/groups/{groupId}", "GET", "/v1/admin/workspaces/w/projects/p/groups/g1", "", pvg)
	call("PUT /v1/admin/workspaces/{workspaceId}/projects/{projectId}/groups/{groupId}", "PUT", "/v1/admin/workspaces/w/projects/p/groups/g1", `{"expectedRevision":1,"draft":{"alias":"g1","name":"G2","agentIds":["a1"]}}`, pvg)
	call("GET /v1/admin/workspaces/{workspaceId}/projects/{projectId}/reviews", "GET", "/v1/admin/workspaces/w/projects/p/reviews", "", pv)
	call("GET /v1/admin/costs", "GET", "/v1/admin/costs", "", nil)
	call("GET /v1/admin/workspaces/{workspaceId}/task-budgets", "GET", "/v1/admin/workspaces/w/task-budgets?scope=workspace&subjectId=w&period=day&currency=USD", "", map[string]string{"workspaceId": "w"})
	call("PUT /v1/admin/workspaces/{workspaceId}/task-budgets", "PUT", "/v1/admin/workspaces/w/task-budgets", `{"scope":"workspace","subjectId":"w","period":"day","currency":"USD","mode":"hard","limitMicros":"100","expectedVersion":0,"reason":"test"}`, map[string]string{"workspaceId": "w"})
	call("PUT /v1/admin/workspaces/{workspaceId}/projects/{projectId}/cost-budgets/{currency}", "PUT", "/v1/admin/workspaces/w/projects/p/cost-budgets/USD", `{"expectedVersion":0,"period":"month","mode":"hard","warningMicros":"100","limitMicros":"1000"}`, map[string]string{"workspaceId": "w", "projectId": "p", "currency": "USD"})
}
