package gateway

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testOIDCClient = "fixture-gateway"
	testOIDCSecret = "fixture-client-secret"
	testDeepLink   = "#tasks/task-notes-b?tab=attempt"
)

type pendingOIDCCode struct {
	nonce, challenge, mode string
	subject                string
	groups                 []string
}

type enterpriseOIDCProvider struct {
	t           *testing.T
	issuer      *url.URL
	callback    string
	key         *rsa.PrivateKey
	mu          sync.Mutex
	nextMode    string
	nextSubject string
	nextGroups  []string
	pending     map[string]pendingOIDCCode
}

func newEnterpriseOIDCProvider(t *testing.T, callback string) *enterpriseOIDCProvider {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &enterpriseOIDCProvider{t: t, callback: callback, key: key, pending: make(map[string]pendingOIDCCode)}
	server := httptest.NewUnstartedServer(http.HandlerFunc(p.serveHTTP))
	t.Cleanup(server.Close)
	origin := strings.Replace("http://"+server.Listener.Addr().String(), "127.0.0.1", "localhost", 1)
	p.issuer, _ = url.Parse(origin)
	server.Start()
	return p
}

func (p *enterpriseOIDCProvider) mode(mode string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.nextMode = mode
}

func (p *enterpriseOIDCProvider) workbenchIdentity(subject string, groups []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.nextSubject, p.nextGroups = subject, slices.Clone(groups)
}

func (p *enterpriseOIDCProvider) serveHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		issuer := p.issuer.String()
		writeReply(w, respond(200, map[string]any{
			"issuer": issuer, "authorization_endpoint": issuer + "/authorize",
			"token_endpoint": issuer + "/token", "jwks_uri": issuer + "/jwks",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		}))
	case "/jwks":
		writeReply(w, respond(200, map[string]any{"keys": []map[string]string{{
			"kid": "fixture-signing-key", "kty": "RSA", "alg": "RS256", "use": "sig",
			"n": base64.RawURLEncoding.EncodeToString(p.key.N.Bytes()), "e": "AQAB",
		}}}))
	case "/authorize":
		p.authorize(w, r)
	case "/token":
		p.token(w, r)
	default:
		writeError(w, errNotFound)
	}
}

func (p *enterpriseOIDCProvider) authorize(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	if query.Get("client_id") != testOIDCClient || query.Get("redirect_uri") != p.callback ||
		query.Get("response_type") != "code" || !slices.Contains(strings.Fields(query.Get("scope")), "openid") ||
		query.Get("code_challenge_method") != "S256" || len(query.Get("code_challenge")) != 43 ||
		query.Get("state") == "" || query.Get("nonce") == "" {
		p.t.Error("fixture received an incomplete OIDC authorization request")
		writeError(w, errUnauthenticated)
		return
	}
	code, err := randomID("test-code-")
	if err != nil {
		writeError(w, errInternal)
		return
	}
	p.mu.Lock()
	p.pending[code] = pendingOIDCCode{nonce: query.Get("nonce"), challenge: query.Get("code_challenge"), mode: p.nextMode,
		subject: p.nextSubject, groups: p.nextGroups}
	p.mu.Unlock()
	callback := p.callback + "?" + url.Values{"code": {code}, "state": {query.Get("state")}, "iss": {p.issuer.String()}}.Encode()
	http.Redirect(w, r, callback, http.StatusFound)
}

func (p *enterpriseOIDCProvider) token(w http.ResponseWriter, r *http.Request) {
	user, password, ok := r.BasicAuth()
	if r.Method != http.MethodPost || !ok || user != testOIDCClient || password != testOIDCSecret ||
		r.ParseForm() != nil || r.PostForm.Get("redirect_uri") != p.callback ||
		r.PostForm.Get("grant_type") != "authorization_code" {
		p.t.Error("fixture received an incomplete OIDC token exchange")
		writeError(w, errUnauthenticated)
		return
	}
	code := r.PostForm.Get("code")
	p.mu.Lock()
	pending, exists := p.pending[code]
	delete(p.pending, code)
	p.mu.Unlock()
	challenge := base64.RawURLEncoding.EncodeToString(tokenHash(r.PostForm.Get("code_verifier")))
	if !exists || pending.challenge != challenge {
		writeError(w, errUnauthenticated)
		return
	}
	now := time.Now()
	claims := map[string]any{
		"iss": p.issuer.String(), "sub": "fixture-stable-subject", "aud": testOIDCClient,
		"nonce": pending.nonce, "iat": now.Add(-time.Second).Unix(), "exp": now.Add(time.Minute).Unix(),
		"email": "fixture@example.invalid", "groups": []string{"notes-qa", "notes-demo", "audit-qa", "unapproved"},
	}
	if pending.subject != "" {
		claims["sub"], claims["groups"] = pending.subject, append([]string{}, pending.groups...)
	}
	switch pending.mode {
	case "issuer":
		claims["iss"] = p.issuer.String() + "/other"
	case "audience":
		claims["aud"] = "other-client"
	case "extra-audience":
		claims["aud"] = []string{testOIDCClient, "other-client"}
	case "authorized-party":
		claims["azp"] = "other-client"
	case "nonce":
		claims["nonce"] = "other-nonce"
	case "expired":
		claims["exp"] = now.Add(-time.Minute).Unix()
	case "future-issued":
		claims["iat"] = now.Add(20 * time.Second).Unix()
	case "future-valid":
		claims["nbf"] = now.Add(20 * time.Second).Unix()
	case "unapproved":
		claims["groups"] = []string{"unapproved"}
	case "new-email":
		claims["email"] = "different@example.invalid"
	case "new-subject":
		claims["sub"] = "another-fixture-subject"
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		p.t.Error(err)
		writeError(w, errInternal)
		return
	}
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","kid":"fixture-signing-key"}`))
	signingData := header + "." + base64.RawURLEncoding.EncodeToString(payload)
	digest := sha256.Sum256([]byte(signingData))
	sig, err := rsa.SignPKCS1v15(rand.Reader, p.key, crypto.SHA256, digest[:])
	if err != nil {
		p.t.Error(err)
		writeError(w, errInternal)
		return
	}
	if pending.mode == "signature" {
		sig[0] ^= 1
	}
	writeReply(w, respond(200, map[string]string{
		"token_type": "Bearer", "access_token": "fixture-access-token",
		"id_token": signingData + "." + base64.RawURLEncoding.EncodeToString(sig),
	}))
}

func enterpriseBrowserClient(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Jar: jar, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

func enterpriseRequest(t *testing.T, client *http.Client, method, location string, payload any, status int) (*http.Response, wireResponse) {
	t.Helper()
	var data []byte
	if payload != nil {
		var err error
		data, err = json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, location, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != status {
		u := req.URL
		t.Fatalf("%s %s got %d %s (%v), want %d", method, u.Path, resp.StatusCode, body, err, status)
	}
	return resp, wireResponse{resp.StatusCode, body}
}

type oidcTestGateway struct {
	g        *Gateway
	provider *enterpriseOIDCProvider
	fixture  fixture
}

func enterpriseOIDCGateway(t *testing.T, f fixture, prefix string) oidcTestGateway {
	t.Helper()
	mux := http.NewServeMux()
	browser := httptest.NewUnstartedServer(mux)
	t.Cleanup(browser.Close)
	origin := "http://" + browser.Listener.Addr().String()
	provider := newEnterpriseOIDCProvider(t, origin+prefix+oidcCallbackPath)
	g := openEnterprise(t, f.config, AdminConfig{OIDC: &OIDCConfig{
		Issuer: provider.issuer.String(), ClientID: testOIDCClient, ClientSecret: testOIDCSecret, RedirectURL: provider.callback,
		GroupGrants: map[string][]Grant{
			"notes-qa":   {{Role: RoleOperator, Scope: Scope{WorkspaceID: "qa", ProjectID: "notes-project"}}},
			"notes-demo": {{Role: RoleOperator, Scope: Scope{WorkspaceID: "demo", ProjectID: "notes-project"}}},
			"audit-qa":   {{Role: RoleAuditor, Scope: Scope{WorkspaceID: "qa", ProjectID: "notes-project"}, Permissions: []string{PermissionAuditExport}}},
		},
	}})
	mountExportAuthorizationFixture(g)
	mux.Handle(prefix+"/v1/", http.StripPrefix(prefix, g))
	mux.HandleFunc("GET "+prefix+"/{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<!doctype html><title>Corgi fixture</title>")
	})
	browser.Start()
	f.base = origin + prefix
	return oidcTestGateway{g, provider, f}
}

func beginTestOIDC(t *testing.T, client *http.Client, base string) string {
	t.Helper()
	start := base + "/v1/admin/session/oidc?return_to=" + url.QueryEscape(testDeepLink)
	resp, _ := enterpriseRequest(t, client, "GET", start, nil, 302)
	if len(resp.Cookies()) != 1 || resp.Cookies()[0].SameSite != http.SameSiteLaxMode || !resp.Cookies()[0].HttpOnly {
		t.Fatal("OIDC state cookie did not use HttpOnly and SameSite=Lax")
	}
	resp, _ = enterpriseRequest(t, client, "GET", resp.Header.Get("Location"), nil, 302)
	return resp.Header.Get("Location")
}

func signInTestOIDC(t *testing.T, client *http.Client, base, prefix string) adminSessionView {
	t.Helper()
	callback := beginTestOIDC(t, client, base)
	resp, _ := enterpriseRequest(t, client, "GET", callback, nil, 303)
	if resp.Header.Get("Location") != prefix+"/"+testDeepLink {
		t.Fatalf("callback destination: %q", resp.Header.Get("Location"))
	}
	var found bool
	for _, cookie := range resp.Cookies() {
		if cookie.Name == adminCookie && cookie.Path == prefix+adminCookiePath && cookie.HttpOnly &&
			cookie.SameSite == http.SameSiteStrictMode && cookie.MaxAge == int(adminSessionTTL.Seconds()) {
			found = true
		}
	}
	if !found {
		t.Fatal("missing admin cookie for browser prefix")
	}
	_, wire := enterpriseRequest(t, client, "GET", base+"/v1/admin/session", nil, 200)
	result := unpack[adminSessionView](t, wire)
	if result.Role != RoleOperator || result.Actor.Kind != "human" || !strings.HasPrefix(result.Actor.ID, "actor-oidc-") ||
		len(result.Grants) != 3 {
		t.Fatalf("unexpected oidc actor: %+v", result)
	}
	return result
}

func TestPostgresEnterpriseOIDCValidation(t *testing.T) {
	test := enterpriseOIDCGateway(t, postgresFixture(t), "")
	base := test.fixture.base
	client := enterpriseBrowserClient(t)
	_, wire := enterpriseRequest(t, client, "GET", base+"/v1/admin/session/oidc?return_to=https%3A%2F%2Fother.invalid", nil, 400)
	checkFault(t, wire, "invalid_request")
	callback := beginTestOIDC(t, client, base)
	noCookie := enterpriseBrowserClient(t)
	_, wire = enterpriseRequest(t, noCookie, "GET", callback, nil, 401)
	checkFault(t, wire, "unauthenticated")
	changed, _ := url.Parse(callback)
	query := changed.Query()
	query.Set("state", strings.Repeat("a", 43))
	changed.RawQuery = query.Encode()
	enterpriseRequest(t, client, "GET", changed.String(), nil, 401)
	enterpriseRequest(t, client, "GET", callback, nil, 303)
	enterpriseRequest(t, client, "GET", callback, nil, 401)
	expired := beginTestOIDC(t, client, base)
	if _, err := test.g.db.Exec("UPDATE gateway_oidc_transactions SET expires_at=clock_timestamp()"); err != nil {
		t.Fatal(err)
	}
	enterpriseRequest(t, client, "GET", expired, nil, 401)

	for _, mode := range []string{"signature", "issuer", "audience", "extra-audience", "authorized-party",
		"nonce", "expired", "future-issued", "future-valid", "unapproved"} {
		t.Run(mode, func(t *testing.T) {
			test.provider.mode(mode)
			client := enterpriseBrowserClient(t)
			status, fault := 401, "unauthenticated"
			if mode == "unapproved" {
				status, fault = 403, "forbidden"
			}
			_, response := enterpriseRequest(t, client, "GET", beginTestOIDC(t, client, base), nil, status)
			checkFault(t, response, fault)
			enterpriseRequest(t, client, "GET", base+"/v1/admin/session", nil, 401)
		})
	}
	test.provider.mode("")
	firstClient := enterpriseBrowserClient(t)
	first := signInTestOIDC(t, firstClient, base, "")
	test.provider.mode("new-email")
	second := signInTestOIDC(t, enterpriseBrowserClient(t), base, "")
	test.provider.mode("new-subject")
	third := signInTestOIDC(t, enterpriseBrowserClient(t), base, "")
	if first.Actor.ID != second.Actor.ID || first.Actor.ID == third.Actor.ID {
		t.Fatalf("actor did not follow the stable OIDC subject: %s %s %s", first.Actor.ID, second.Actor.ID, third.Actor.ID)
	}
	otherIssuer := enterpriseOIDCGateway(t, test.fixture, "")
	enterpriseRequest(t, firstClient, "GET", otherIssuer.fixture.base+"/v1/admin/session", nil, 401)
	if other := signInTestOIDC(t, enterpriseBrowserClient(t), otherIssuer.fixture.base, ""); other.Actor.ID == first.Actor.ID {
		t.Fatal("the same subject from a different issuer inherited the first actor ID")
	}
}

func TestPostgresEnterpriseOIDCScope(t *testing.T) {
	f := postgresFixture(t)
	notes := basicPolicy("qa", "staging", "demo")
	records := basicPolicy("qa")
	f.project("notes-project", notes, notes)
	f.project("records-project", records, records)
	for _, project := range []string{"notes-project", "records-project"} {
		f.want(200, "PUT", "/admin/projects/"+project+"/workspaces/qa", testAdmin, "",
			map[string]any{"name": "QA", "enabled": true})
	}
	f.addAgent(testAgent, "work", routeNone, 0, "records.read")
	f.assignAgent("notes-project", "qa", testAgent)
	f.assignAgent("notes-project", "staging", testAgent)
	f.assignAgent("records-project", "qa", testAgent)
	notesKey := f.key("notes-project", RoleProject, "qa", "staging").Token
	recordsKey := f.key("records-project", RoleProject, "qa").Token
	notesTask := f.submit(notesKey, taskInput("scoped-notes"))
	otherTask := f.submit(recordsKey, taskInput("scoped-records"))
	input := taskInput("scoped-staging")
	input.WorkspaceID = "staging"
	stagingTask := f.submit(notesKey, input)

	f.config.Identity = func(r *http.Request) (Identity, error) {
		if r.Header.Get("X-Fixture-Identity") != "legacy-admin" {
			return Identity{}, nil
		}
		return Identity{Role: RoleProjectAdmin, ProjectID: "records-project", UserID: "verified-embedded"}, nil
	}
	test := enterpriseOIDCGateway(t, f, "/corgi")
	f = test.fixture
	base := f.base + "/v1/admin"
	signIn := enterpriseBrowserClient(t)
	identity := signInTestOIDC(t, signIn, f.base, "/corgi")

	_, wire := enterpriseRequest(t, signIn, "GET", base+"/projects?view=menu", nil, 200)
	projectMenu := unpack[map[string][]map[string]string](t, wire)["projects"]
	if len(projectMenu) != 1 || len(projectMenu[0]) != 2 || projectMenu[0]["id"] != "notes-project" {
		t.Fatalf("leaked project menu fields: %s", wire.body)
	}
	_, wire = enterpriseRequest(t, signIn, "GET", base+"/projects/notes-project/workspaces", nil, 200)
	workspaceMenu := unpack[map[string][]map[string]string](t, wire)["workspaces"]
	if len(workspaceMenu) != 2 || workspaceMenu[1]["id"] != "qa" || workspaceMenu[1]["name"] != "QA" ||
		len(workspaceMenu[1]) != 3 || workspaceMenu[1]["project_id"] != "notes-project" {
		t.Fatalf("leaked workspace menu fields: %s", wire.body)
	}
	enterpriseRequest(t, signIn, "GET", base+"/projects/records-project/workspaces", nil, 404)
	enterpriseRequest(t, signIn, "PUT", base+"/projects/notes-project/policy", map[string]any{}, 403)
	enterpriseRequest(t, signIn, "GET", base+"/projects/notes-project", nil, 403)
	enterpriseRequest(t, signIn, "GET", base+"/nodes", nil, 403)
	_, wire = enterpriseRequest(t, signIn, "GET", base+"/tasks?limit=1", nil, 200)
	page := unpack[adminTaskPage](t, wire)
	if len(page.Tasks) != 1 || page.Tasks[0].ID != notesTask || page.Tasks[0].UserID != "" || page.NextCursor != "" {
		t.Fatalf("tasks leaked across the project/workspace boundary: %s", wire.body)
	}
	_, missing := enterpriseRequest(t, signIn, "GET", base+"/tasks/missing", nil, 404)
	for _, id := range []string{otherTask, stagingTask} {
		_, denied := enterpriseRequest(t, signIn, "GET", base+"/tasks/"+id, nil, 404)
		if !bytes.Equal(denied.body, missing.body) {
			t.Fatalf("not_found differs for an inaccessible task: %s", denied.body)
		}
	}
	enterpriseRequest(t, signIn, "GET", base+"/tasks?project_id=records-project&workspace_id=qa", nil, 404)
	enterpriseRequest(t, signIn, "GET", base+"/tasks?workspace_id=qa", nil, 400)

	_, wire = enterpriseRequest(t, signIn, "GET", base+"/audit?limit=200", nil, 200)
	events := unpack[map[string][]AuditEvent](t, wire)["events"]
	if len(events) == 0 {
		t.Fatal("no scoped audit events")
	}
	for _, event := range events {
		if event.ProjectID != "notes-project" || event.WorkspaceID != "qa" {
			t.Fatalf("audit leaked another scope: %+v", event)
		}
	}
	export := base + "/_fixture/audit/export?project_id=notes-project&workspace_id=qa"
	_, wire = enterpriseRequest(t, signIn, "GET", export, nil, 200)
	if count := unpack[map[string]int](t, wire)["count"]; count != len(events) {
		t.Fatalf("scoped audit count: %d (want %d)", count, len(events))
	}
	enterpriseRequest(t, signIn, "GET", base+"/_fixture/audit/export?project_id=records-project&workspace_id=qa", nil, 404)
	revoke := "/admin/actors/" + identity.Actor.ID + "/grant-revocations"
	scope := Scope{WorkspaceID: "qa", ProjectID: "notes-project"}
	f.want(204, "PUT", revoke, testAdmin, "", map[string]any{
		"role": RoleAuditor, "scope": scope, "revoked": true, "permission": PermissionAuditExport,
	})
	enterpriseRequest(t, signIn, "GET", export, nil, 403)
	enterpriseRequest(t, signIn, "GET", base+"/audit?project_id=notes-project&workspace_id=qa", nil, 200)
	f.want(204, "PUT", revoke, testAdmin, "", map[string]any{"role": RoleOperator, "scope": scope, "revoked": true})
	enterpriseRequest(t, signIn, "GET", base+"/tasks/"+notesTask, nil, 404)
	f.want(204, "DELETE", "/admin/actors/"+identity.Actor.ID+"/sessions", testAdmin, "", nil)
	enterpriseRequest(t, signIn, "GET", base+"/session", nil, 401)

	legacy := func(r *http.Request) { r.Header.Set("X-Fixture-Identity", "legacy-admin") }
	response, err := f.exchange("GET", "/admin/session", "", "", nil, legacy)
	if err != nil || response.code != 200 {
		t.Fatalf("legacy embedded admin session: %d %s %v", response.code, response.body, err)
	}
	if got := unpack[adminSessionView](t, response).Actor; got.ID != "verified-embedded" || got.Kind != "human" {
		t.Fatalf("legacy embedded admin actor: %+v", got)
	}
}

func TestPostgresEnterpriseOIDCBrowser(t *testing.T) {
	python := os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if python == "" {
		t.Skip("set GATEWAY_TEST_BROWSER_PYTHON to a Python interpreter with Playwright")
	}
	for _, prefix := range []string{"", "/corgi"} {
		t.Run(prefix+"/", func(t *testing.T) {
			f := postgresFixture(t)
			policy := basicPolicy("qa")
			f.project("notes-project", policy, policy)
			f.project("records-project", policy, policy)
			f = enterpriseOIDCGateway(t, f, prefix).fixture
			ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, python, "testdata/enterprise_oidc_browser.py", f.base, testDeepLink)
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "PYTHONDONTWRITEBYTECODE=1", "TMPDIR=" + t.TempDir()}
			if browsers := os.Getenv("PLAYWRIGHT_BROWSERS_PATH"); browsers != "" {
				cmd.Env = append(cmd.Env, "PLAYWRIGHT_BROWSERS_PATH="+browsers)
			}
			if browser := os.Getenv("GATEWAY_TEST_BROWSER_EXECUTABLE"); browser != "" {
				cmd.Env = append(cmd.Env, "GATEWAY_TEST_BROWSER_EXECUTABLE="+browser)
			}
			body, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, body)
			}
			fmt.Print(string(body))
		})
	}
}
