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

// seedGroupAssignments stores role assignments for OIDC groups, as an
// operator would with PUT /v1/admin/role-assignments/{id}, so a test can sign
// in as a group member without first going through that route.
func seedGroupAssignments(t *testing.T, g *Gateway, grants map[string][]RoleAssignment) {
	t.Helper()
	for group, assignments := range grants {
		for _, a := range assignments {
			id, err := randomID("group-assignment-")
			if err != nil {
				t.Fatal(err)
			}
			_, err = g.db.Exec(`INSERT INTO gateway_role_assignments
				(id,role,issuer,group_id,workspace_id,audit_export,key_leak_report) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
				id, a.Role, g.oidc.issuer, group, a.Scope.WorkspaceID,
				slices.Contains(a.Permissions, PermissionAuditExport), slices.Contains(a.Permissions, PermissionKeyLeakReport))
			if err != nil {
				t.Fatal(err)
			}
		}
	}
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
	}})
	seedGroupAssignments(t, g, map[string][]RoleAssignment{
		"notes-qa":   {{Role: workbenchWorkspaceManager, Scope: Scope{WorkspaceID: "notes-project"}}},
		"notes-demo": {{Role: workbenchBusinessManager, Scope: Scope{WorkspaceID: "notes-project"}}},
		"audit-qa":   {{Role: workbenchAudit, Scope: Scope{WorkspaceID: "notes-project"}, Permissions: []string{PermissionAuditExport}}},
	})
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
	if result.Actor.Role != workbenchWorkspaceManager || result.Actor.Kind != "human" || !strings.HasPrefix(result.Actor.ID, "actor-oidc-") ||
		len(result.Assignments) != 3 {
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
	notes := basicPolicy()
	records := basicPolicy()
	f.project("notes-project", notes, notes, "qa", "staging", "demo")
	f.project("records-project", records, records, "qa")

	test := enterpriseOIDCGateway(t, f, "/corgi")
	f = test.fixture
	base := f.base + "/v1/admin"
	signIn := enterpriseBrowserClient(t)
	identity := signInTestOIDC(t, signIn, f.base, "/corgi")

	// The session lists only the Workspaces and Projects its assignments cover.
	if len(identity.Workspaces) != 1 || identity.Workspaces[0].ID != "notes-project" ||
		!slices.Equal(identity.Workspaces[0].ProjectIDs, []string{"demo", "qa", "staging"}) {
		t.Fatalf("session Workspaces: %+v", identity.Workspaces)
	}
	_, wire := enterpriseRequest(t, signIn, "GET", base+"/workspaces", nil, 200)
	if list := unpack[map[string][]WorkspaceRecord](t, wire)["workspaces"]; len(list) != 1 || list[0].ID != "notes-project" {
		t.Fatalf("leaked Workspace list: %s", wire.body)
	}
	// Another Workspace is 404; an action no assignment holds is 403.
	enterpriseRequest(t, signIn, "GET", base+"/workspaces/records-project", nil, 404)
	enterpriseRequest(t, signIn, "GET", base+"/workspaces/records-project/projects/qa", nil, 404)
	enterpriseRequest(t, signIn, "PATCH", base+"/workspaces/notes-project", map[string]any{"name": "x"}, 403)

	_, wire = enterpriseRequest(t, signIn, "GET", base+"/audit?limit=200", nil, 200)
	events := unpack[map[string][]AuditEvent](t, wire)["events"]
	if len(events) == 0 {
		t.Fatal("no scoped audit events")
	}
	for _, event := range events {
		if event.WorkspaceID != "notes-project" {
			t.Fatalf("audit leaked another scope: %+v", event)
		}
	}
	enterpriseRequest(t, signIn, "GET", base+"/audit?workspace_id=records-project", nil, 404)

	permission := func(status int, action, workspace string) {
		t.Helper()
		enterpriseRequest(t, signIn, "GET", base+"/effective-permissions?action="+action+"&workspace_id="+workspace, nil, status)
	}
	permission(200, PermissionAuditExport, "notes-project")
	permission(404, PermissionAuditExport, "records-project")
	permission(403, workbenchKeyIssue, "notes-project")

	// A per-action revocation removes one action and leaves the rest of the role.
	revoke := "/admin/actors/" + identity.Actor.ID + "/grant-revocations"
	scope := Scope{WorkspaceID: "notes-project"}
	f.want(204, "PUT", revoke, testAdmin, "", map[string]any{
		"permission": PermissionAuditExport, "scope": scope, "revoked": true, "reason": "fixture",
	})
	permission(403, PermissionAuditExport, "notes-project")
	enterpriseRequest(t, signIn, "GET", base+"/audit?workspace_id=notes-project", nil, 200)
	f.want(204, "PUT", revoke, testAdmin, "", map[string]any{
		"permission": PermissionAuditExport, "scope": scope, "revoked": false, "reason": "fixture",
	})
	permission(200, PermissionAuditExport, "notes-project")

	f.want(204, "DELETE", "/admin/actors/"+identity.Actor.ID+"/sessions", testAdmin, "", nil)
	enterpriseRequest(t, signIn, "GET", base+"/session", nil, 401)
}

func TestPostgresEnterpriseOIDCBrowser(t *testing.T) {
	const deepLink = "#tasks/task-notes-b?workspace_id=notes-project&project_id=qa"
	python := os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if python == "" {
		t.Skip("set GATEWAY_TEST_BROWSER_PYTHON to a Python interpreter with Playwright")
	}
	for _, prefix := range []string{"", "/corgi"} {
		t.Run(prefix+"/", func(t *testing.T) {
			f := postgresFixture(t)
			policy := basicPolicy()
			f.project("notes-project", policy, policy, "qa")
			f.project("records-project", policy, policy, "qa")
			f = enterpriseOIDCGateway(t, f, prefix).fixture
			ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, python, "testdata/enterprise_oidc_browser.py", f.base, deepLink)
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
