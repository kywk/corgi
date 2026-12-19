package controlplane

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/dataplane/a2a"
	"github.com/whippet/corgi/internal/governance"
	"github.com/whippet/corgi/internal/identity"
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

func TestNodeBoundary(t *testing.T) {
	const url = "/v1/nodes/node/attempts/attempt/model"
	invoked := false
	h := New(Config{Nodes: Nodes{
		Authenticate: func(_ context.Context, token string) (scheduler.NodeKey, error) {
			return scheduler.NodeKey{WorkspaceID: "w", NodeID: token}, nil
		},
		Model: func(_ context.Context, key scheduler.NodeKey, id, action string, body json.RawMessage) (any, error) {
			invoked = true
			if id != "attempt" || key.NodeID != "node" || string(body) != "{}" {
				t.Fatal(key, id, string(body))
			}
			return map[string]string{"modelId": "model"}, nil
		},
	}})
	const finish = "/v1/nodes/node/attempts/attempt/finish"
	checkProblem(t, request(h, "POST", finish, "{}", "Authorization", "Bearer other"), 403)
	checkProblem(t, request(h, "POST", finish, `{"status":"completed","version":1}`, "Authorization", "Bearer node"), 400)
	checkProblem(t, request(h, "POST", url, "{}", "Authorization", "Bearer other"), 403)
	if invoked {
		t.Fatal("cross-node dispatch")
	}
	if w := request(h, "POST", url, "{}", "Authorization", "Bearer node"); w.Code != 200 || !invoked {
		t.Fatal(w)
	}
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

type claimScheduler struct {
	Scheduler
	lease time.Duration
}

func (s *claimScheduler) ClaimNextTask(_ context.Context, key scheduler.NodeKey, lease time.Duration) (scheduler.Attempt, error) {
	s.lease = lease
	return scheduler.Attempt{Task: scheduler.Task{TaskKey: scheduler.TaskKey{WorkspaceID: key.WorkspaceID, ProjectID: "p", TaskID: "task"}, Alias: "demo", Version: 2}, NodeID: key.NodeID, AttemptID: "run", LeaseExpiresAt: time.Unix(0, 0).UTC().Add(lease), Input: json.RawMessage(`{"text":"hello","data":{"n":9007199254740993}}`)}, nil
}

func TestClaimTask(t *testing.T) {
	s := new(claimScheduler)
	h := New(Config{Nodes: Nodes{Scheduler: s, Authenticate: func(context.Context, string) (scheduler.NodeKey, error) {
		return scheduler.NodeKey{WorkspaceID: "w", NodeID: "worker"}, nil
	}}})
	for body, seconds := range map[string]int{"": 180, "{}": 180, `{"leaseSeconds":600}`: 600, `{"leaseSeconds":601}`: 0, `{"leaseSeconds":0}`: 0, `{"leaseSeconds":null}`: 0} {
		s.lease = 0
		w := request(h, "POST", "/v1/nodes/worker/claim", body, "Authorization", "Bearer node")
		if seconds == 0 {
			if w.Code != 400 || s.lease != 0 {
				t.Fatal(body, w)
			}
			continue
		}
		var out struct {
			Assignment struct {
				ProjectID, TargetAlias string
				Input                  json.RawMessage
				LeaseExpiresAt         time.Time
			}
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || s.lease != time.Duration(seconds)*time.Second || out.Assignment.LeaseExpiresAt.Unix() != int64(seconds) || out.Assignment.ProjectID != "p" || out.Assignment.TargetAlias != "demo" || string(out.Assignment.Input) != `{"text":"hello","data":{"n":9007199254740993}}` {
			t.Fatal(body, w)
		}
	}
}
