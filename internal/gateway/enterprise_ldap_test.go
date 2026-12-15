package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Keep the HTTP, session and authorization paths real. Only the directory
// lookup and password verification are replaced for these PostgreSQL fixtures.
type enterpriseLDAPProvider struct {
	mu       sync.Mutex
	identity ldapIdentity
}

func openTestLDAP(t *testing.T, cfg Config, admin AdminConfig, origin string) (*Gateway, *enterpriseLDAPProvider) {
	t.Helper()
	cfg.AdminOrigin = origin
	admin.LDAP = &LDAPConfig{
		URL: "ldaps://" + strings.TrimPrefix(origin, "http://"), BaseDN: "dc=example",
		BindDN: "cn=reader,dc=example", BindPassword: "fixture-reader-password",
	}
	g := openEnterprise(t, cfg, admin)
	p := &enterpriseLDAPProvider{}
	p.workbenchIdentity("fixture-stable-subject", []string{"notes-qa", "notes-demo", "audit-qa", "unapproved"})
	g.ldap.authenticate = func(_ context.Context, username, password string) (ldapIdentity, error) {
		if username != "operator" || password != "test-password" {
			return ldapIdentity{}, errUnauthenticated
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		identity := p.identity
		identity.issued = time.Now().UTC()
		return identity, nil
	}
	return g, p
}

func (p *enterpriseLDAPProvider) workbenchIdentity(subject string, groups []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.identity = ldapIdentity{subject: subject, groups: slices.Clone(groups)}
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

type ldapTestGateway struct {
	g        *Gateway
	provider *enterpriseLDAPProvider
	fixture  fixture
}

// seedGroupAssignments stores role assignments for LDAP groups, as an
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
				id, a.Role, g.ldap.issuer, group, a.Scope.WorkspaceID,
				slices.Contains(a.Permissions, PermissionAuditExport), slices.Contains(a.Permissions, PermissionKeyLeakReport))
			if err != nil {
				t.Fatal(err)
			}
		}
	}
}

func enterpriseLDAPGateway(t *testing.T, f fixture, prefix string) ldapTestGateway {
	t.Helper()
	mux := http.NewServeMux()
	browser := httptest.NewUnstartedServer(mux)
	t.Cleanup(browser.Close)
	origin := "http://" + browser.Listener.Addr().String()
	g, provider := openTestLDAP(t, f.config, AdminConfig{BasePath: prefix}, origin)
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
	return ldapTestGateway{g, provider, f}
}

func testLDAPLogin(t *testing.T, client *http.Client, base string, status int) (*http.Response, wireResponse) {
	t.Helper()
	return enterpriseRequest(t, client, "POST", base+"/v1/admin/session/ldap", map[string]string{"username": "operator", "password": "test-password"}, status)
}

func signInTestLDAP(t *testing.T, client *http.Client, base, prefix string) adminSessionView {
	t.Helper()
	resp, login := testLDAPLogin(t, client, base, 200)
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
	if unpack[adminSessionView](t, login).Actor.ID != result.Actor.ID || result.Actor.Role != workbenchWorkspaceManager || result.Actor.Kind != "human" || !strings.HasPrefix(result.Actor.ID, "actor-ldap-") ||
		len(result.Assignments) != 3 {
		t.Fatalf("unexpected LDAP actor: %+v", result)
	}
	return result
}

func TestPostgresEnterpriseLDAPValidation(t *testing.T) {
	test := enterpriseLDAPGateway(t, postgresFixture(t), "")
	base := test.fixture.base
	client := enterpriseBrowserClient(t)
	for _, credentials := range []map[string]string{
		{"username": "unknown", "password": "test-password"},
		{"username": "operator", "password": "wrong-password"},
	} {
		_, wire := enterpriseRequest(t, client, "POST", base+"/v1/admin/session/ldap", credentials, 401)
		checkFault(t, wire, "unauthenticated")
		if bytes.Contains(wire.body, []byte(credentials["password"])) {
			t.Fatal("LDAP error exposed the password")
		}
		enterpriseRequest(t, client, "GET", base+"/v1/admin/session", nil, 401)
	}
	test.provider.workbenchIdentity("unassigned", []string{"unapproved"})
	_, denied := testLDAPLogin(t, client, base, 403)
	checkFault(t, denied, "forbidden")
	enterpriseRequest(t, client, "GET", base+"/v1/admin/session", nil, 401)
	groups := []string{"notes-qa", "notes-demo", "audit-qa"}
	test.provider.workbenchIdentity("fixture-stable-subject", groups)
	firstClient := enterpriseBrowserClient(t)
	first := signInTestLDAP(t, firstClient, base, "")
	var audited, leaked bool
	if err := test.g.db.QueryRow(`SELECT
        EXISTS (SELECT 1 FROM gateway_audit WHERE action='auth.login' AND actor_id=$1),
        EXISTS (SELECT 1 FROM gateway_audit a WHERE row_to_json(a)::text ~ '(wrong|test)-password')`, first.Actor.ID).Scan(&audited, &leaked); err != nil || !audited || leaked {
		t.Fatalf("LDAP login audit recorded=%v password leaked=%v err=%v", audited, leaked, err)
	}
	second := signInTestLDAP(t, enterpriseBrowserClient(t), base, "")
	test.provider.workbenchIdentity("another-fixture-subject", groups)
	third := signInTestLDAP(t, enterpriseBrowserClient(t), base, "")
	if first.Actor.ID != second.Actor.ID || first.Actor.ID == third.Actor.ID {
		t.Fatalf("actor did not follow the stable LDAP subject: %s %s %s", first.Actor.ID, second.Actor.ID, third.Actor.ID)
	}
	otherIssuer := enterpriseLDAPGateway(t, test.fixture, "")
	enterpriseRequest(t, firstClient, "GET", otherIssuer.fixture.base+"/v1/admin/session", nil, 401)
	if other := signInTestLDAP(t, enterpriseBrowserClient(t), otherIssuer.fixture.base, ""); other.Actor.ID == first.Actor.ID {
		t.Fatal("the same subject from a different issuer inherited the first actor ID")
	}

	// A directory group change must revoke access even for an older cookie.
	test.provider.workbenchIdentity("fixture-stable-subject", []string{"notes-demo"})
	restricted := enterpriseBrowserClient(t)
	testLDAPLogin(t, restricted, base, 200)
	_, current := enterpriseRequest(t, firstClient, "GET", base+"/v1/admin/session", nil, 200)
	if who := unpack[adminSessionView](t, current); who.Actor.Role != workbenchBusinessManager || len(who.Assignments) != 1 {
		t.Fatalf("removed directory groups retained access: %+v", who)
	}

	// A new grant cannot expand the group snapshot of an existing cookie.
	test.provider.workbenchIdentity("fixture-stable-subject", groups)
	signInTestLDAP(t, enterpriseBrowserClient(t), base, "")
	_, current = enterpriseRequest(t, restricted, "GET", base+"/v1/admin/session", nil, 200)
	if who := unpack[adminSessionView](t, current); who.Actor.Role != workbenchBusinessManager || len(who.Assignments) != 1 {
		t.Fatalf("older session inherited newly granted groups: %+v", who)
	}
}

func TestPostgresEnterpriseLDAPScope(t *testing.T) {
	f := postgresFixture(t)
	notes := basicPolicy()
	records := basicPolicy()
	f.project("notes-project", notes, notes, fixtureQA, fixtureStaging, fixtureDemo)
	f.project("records-project", records, records, fixtureQA)

	test := enterpriseLDAPGateway(t, f, "/corgi")
	f = test.fixture
	base := f.base + "/v1/admin"
	signIn := enterpriseBrowserClient(t)
	identity := signInTestLDAP(t, signIn, f.base, "/corgi")

	// The session lists only the Workspaces and Projects its assignments cover.
	if len(identity.Workspaces) != 1 || identity.Workspaces[0].ID != "notes-project" ||
		!slices.Equal(identity.Workspaces[0].ProjectIDs, []string{fixtureDemo, fixtureQA, fixtureStaging}) {
		t.Fatalf("session Workspaces: %+v", identity.Workspaces)
	}
	_, wire := enterpriseRequest(t, signIn, "GET", base+"/workspaces", nil, 200)
	if list := unpack[map[string][]WorkspaceRecord](t, wire)["workspaces"]; len(list) != 1 || list[0].ID != "notes-project" {
		t.Fatalf("leaked Workspace list: %s", wire.body)
	}
	// Another Workspace is 404; an action no assignment holds is 403.
	enterpriseRequest(t, signIn, "GET", base+"/workspaces/records-project", nil, 404)
	enterpriseRequest(t, signIn, "GET", base+"/workspaces/records-project/projects/"+fixtureQA, nil, 404)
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

func TestPostgresEnterpriseLDAPBrowser(t *testing.T) {
	const deepLink = "#tasks/task-notes-b?workspace_id=notes-project&project_id=" + fixtureQA
	python := os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if python == "" {
		t.Skip("set GATEWAY_TEST_BROWSER_PYTHON to a Python interpreter with Playwright")
	}
	for _, prefix := range []string{"", "/corgi"} {
		t.Run(prefix+"/", func(t *testing.T) {
			f := postgresFixture(t)
			policy := basicPolicy()
			f.project("notes-project", policy, policy, fixtureQA)
			f.project("records-project", policy, policy, fixtureQA)
			f = enterpriseLDAPGateway(t, f, prefix).fixture
			ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, python, "testdata/enterprise_ldap_browser.py", f.base, deepLink)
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

func TestLDAPLoginRequestValidation(t *testing.T) {
	const valid = `{"username":"operator","password":"test-password"}`
	const jsonType = "application/json"
	for _, tc := range []struct {
		name        string
		contentType string
		body        string
		status      int
	}{
		{"disabled", jsonType, valid, 404},
		{"cross-origin", jsonType, valid, 403},
		{"text", "text/plain", valid, 400},
		{"form", "application/x-www-form-urlencoded", "username=operator&password=test-password", 400},
		{"invalid-json", jsonType, "{", 400},
		{"empty-user", jsonType, `{"username":"  ","password":"test-password"}`, 400},
		{"empty-password", jsonType, `{"username":"operator","password":""}`, 400},
		{"injected-groups", jsonType, `{"username":"operator","password":"test-password","groups":["admins"]}`, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := &Gateway{mux: http.NewServeMux()}
			if tc.name != "disabled" {
				g.ldap = &ldapLogin{authenticate: func(context.Context, string, string) (ldapIdentity, error) {
					t.Fatal("invalid login reached LDAP")
					return ldapIdentity{}, errUnauthenticated
				}}
			}
			g.routes()
			req := httptest.NewRequest(http.MethodPost, "https://gateway.example/v1/admin/session/ldap", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", tc.contentType)
			if tc.name == "cross-origin" {
				req.Header.Set("Origin", "https://other.example")
			}
			rec := httptest.NewRecorder()
			g.ServeHTTP(rec, req)
			if rec.Code != tc.status || rec.Header().Get("Set-Cookie") != "" || strings.Contains(rec.Body.String(), "test-password") {
				t.Fatalf("LDAP rejection status=%d, want %d without cookie or password", rec.Code, tc.status)
			}
		})
	}
}

func TestLDAPConfigValidation(t *testing.T) {
	valid := LDAPConfig{
		URL: "ldaps://directory.example", BaseDN: "dc=example",
		BindDN: "cn=reader,dc=example", BindPassword: "fixture-secret",
	}
	for _, tc := range []struct {
		name   string
		change func(*LDAPConfig)
	}{
		{"plaintext", func(c *LDAPConfig) { c.URL = "ldap://directory.example" }},
		{"url-credentials", func(c *LDAPConfig) { c.URL = "ldaps://user:pass@directory.example" }},
		{"missing-base", func(c *LDAPConfig) { c.BaseDN = "" }},
		{"invalid-reader", func(c *LDAPConfig) { c.BindDN = "reader" }},
		{"anonymous-bind", func(c *LDAPConfig) { c.BindPassword = "" }},
		{"invalid-attribute", func(c *LDAPConfig) { c.UsernameAttribute = "uid=bad" }},
		{"missing-ca", func(c *LDAPConfig) { c.CAFile = t.TempDir() + "/missing.pem" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := valid
			tc.change(&cfg)
			if _, _, _, err := configureLDAP(AdminConfig{LDAP: &cfg}, ""); err == nil || strings.Contains(err.Error(), valid.BindPassword) {
				t.Fatal("expected LDAP configuration rejection without disclosing credentials")
			}
		})
	}
}

func TestLDAPSessionConfigBinding(t *testing.T) {
	cfg := LDAPConfig{URL: "ldaps://directory.example", BaseDN: "dc=example", BindDN: "cn=reader,dc=example", BindPassword: "fixture-secret"}
	configID := func() string {
		t.Helper()
		_, _, flow, err := configureLDAP(AdminConfig{LDAP: &cfg}, "")
		if err != nil {
			t.Fatal(err)
		}
		return flow.configID
	}
	before := configID()
	cfg.BindPassword = "rotated-secret"
	if before == "" || configID() != before {
		t.Fatal("rotating reader credentials changed LDAP identity mapping")
	}
	cfg.SubjectAttribute = "customUUID"
	if configID() == before {
		t.Fatal("changing the subject attribute retained old session scope")
	}
}
