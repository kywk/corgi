package identity

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/testdb"
)

func TestScopedRoles(t *testing.T) {
	project := Assignment{Scope{"w", "p"}, "manager"}
	workspace := Assignment{Scope{"w", ""}, "admin"}
	if !project.Allows(project.Scope, "manager") || !workspace.Allows(project.Scope, "admin") {
		t.Fatal("denied assigned scope")
	}
	for _, target := range []Scope{{"other", "p"}, {"w", "other"}, {"w", ""}, {}} {
		if project.Allows(target, "manager") {
			t.Errorf("granted outside project: %+v", target)
		}
	}
	if workspace.Allows(Scope{"other", "p"}, "admin") || project.Allows(project.Scope, "admin") || workspace.Allows(workspace.Scope) {
		t.Fatal("unexpected role grant")
	}
}

func TestCookieOriginCSRF(t *testing.T) {
	a := Admin{Origin: "http://admin.example"}
	for _, tc := range []struct {
		url, proto string
		secure     bool
	}{
		{"http://admin.example", "", false},
		{"https://admin.example", "http", true},
		{"http://admin.example", "HTTPS", true},
	} {
		r := httptest.NewRequest(http.MethodPost, tc.url, nil)
		r.Header.Set("X-Forwarded-Proto", tc.proto)
		c := a.Cookie(r, "x", time.Now())
		if c.Secure != tc.secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/v1/admin" {
			t.Errorf("cookie: %v", c)
		}
	}
	r := httptest.NewRequest(http.MethodPost, a.Origin, nil)
	for _, origin := range []string{"", "null", a.Origin + ".evil", a.Origin + "/", "https://admin.example"} {
		r.Header.Set("Origin", origin)
		if a.validOrigin(r) {
			t.Errorf("accepted origin %q", origin)
		}
	}
	r.Header.Set("Origin", a.Origin)
	if !a.validOrigin(r) || validCSRF(r, digest("token")) {
		t.Fatal("origin or missing CSRF")
	}
	r.Header.Set("X-CSRF-Token", "token")
	if !validCSRF(r, digest("token")) || validCSRF(r, digest("other")) {
		t.Fatal("CSRF mismatch")
	}
	r.Header.Add("Origin", a.Origin)
	r.Header.Add("X-CSRF-Token", "token")
	if a.validOrigin(r) || validCSRF(r, digest("token")) {
		t.Fatal("duplicate headers")
	}
}

// The key format is public: secret scanners rely on it. See
// docs/guides/consumer-key-governance.md.
func TestKeyChecksum(t *testing.T) {
	if got := checksum(strings.Repeat("A", 43)); got != "0DofJ8" {
		t.Errorf("checksum = %q", got)
	}
	format := regexp.MustCompile(`^corgi_(live|test)_([A-Za-z0-9_-]{43})_([0-9A-Za-z]{6})$`)
	for _, production := range []bool{true, false} {
		key := newToken(production)
		m := format.FindStringSubmatch(key.value)
		if m == nil || len(key.value) != 61 || (m[1] == "live") != production {
			t.Fatalf("key of %d characters does not match the format", len(key.value))
		}
		if checksum(m[2]) != m[3] || key.mask != "corgi_"+m[1]+"_…"+m[3] {
			t.Errorf("checksum %q, mask %q", m[3], key.mask)
		}
	}
}

func TestSessionOrigin(t *testing.T) {
	a := Admin{Origin: "https://admin.example"}
	for _, method := range []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE"} {
		r := httptest.NewRequest(method, a.Origin, nil)
		if a.sessionOriginOK(r) != (method == "GET" || method == "HEAD") {
			t.Errorf("%s missing Origin", method)
		}
		r.Header.Set("Origin", "https://other.example")
		if a.sessionOriginOK(r) {
			t.Errorf("%s foreign Origin", method)
		}
		r.Header.Set("Origin", a.Origin)
		if !a.sessionOriginOK(r) {
			t.Errorf("%s same origin", method)
		}
		r.Header.Add("Origin", a.Origin)
		if a.sessionOriginOK(r) {
			t.Errorf("%s duplicate Origin", method)
		}
	}
}

func TestSessionCSRFRefresh(t *testing.T) {
	cookie := secret()
	stored := digest(sessionCSRF(cookie))
	r := httptest.NewRequest(http.MethodPatch, "https://admin.example", nil)
	for _, token := range []string{cookie, sessionCSRF(secret()), ""} {
		r.Header.Set("X-CSRF-Token", token)
		if validCSRF(r, stored) {
			t.Fatal("accepted cookie, unrelated session, or missing CSRF")
		}
	}
	r.Header.Set("X-CSRF-Token", sessionCSRF(cookie))
	if !validCSRF(r, stored) {
		t.Fatal("refreshed CSRF rejected")
	}
}

func TestAdminQueriesDB(t *testing.T) {
	ctx := t.Context()
	db, err := database.Open(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := New(db)
	if err := store.PutWorkspace(ctx, Workspace{ID: "w1", Name: "WS One", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutWorkspace(ctx, Workspace{ID: "w2", Name: "WS Off", Enabled: false}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateAdmin(ctx, AdminUser{ID: "u1", Login: "alice", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetRole(ctx, "u1", Assignment{Scope: Scope{WorkspaceID: "w1"}, Role: "workspace admin"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetRole(ctx, "u1", Assignment{Scope: Scope{WorkspaceID: "w2"}, Role: "workspace admin"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO catalog_projects(workspace_id,project_id,slug,name) VALUES('w1','p1','p1','P1'),('w2','p2','p2','P2')`); err != nil {
		t.Fatal(err)
	}
	if err := store.PutClient(ctx, AccessClient{WorkspaceID: "w1", ClientID: "c1", Name: "Cli", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceGrants(ctx, ClientRef{WorkspaceID: "w1", ClientID: "c1"}, []string{"p1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.IssueKey(ctx, APIKey{ClientRef: ClientRef{WorkspaceID: "w1", ClientID: "c1"}, KeyID: "k1", Projects: []string{"p1"}}); err != nil {
		t.Fatal(err)
	}

	ws, err := store.ListAdminWorkspaces(ctx, "u1")
	if err != nil || len(ws) != 2 || ws[0].ID != "w1" || ws[0].Role != "workspace admin" || !ws[0].Enabled || ws[1].Enabled {
		t.Fatalf("ListAdminWorkspaces = %+v, err=%v", ws, err)
	}
	scopes, err := store.ListAdminScopes(ctx, "u1")
	if err != nil || len(scopes) != 1 || scopes[0] != (Scope{WorkspaceID: "w1", ProjectID: "p1"}) {
		t.Fatalf("ListAdminScopes = %+v, err=%v", scopes, err)
	}
	cid, err := store.LookupAPIKeyClient(ctx, "w1", "k1")
	if err != nil || cid != "c1" {
		t.Fatalf("LookupAPIKeyClient = %q, err=%v", cid, err)
	}
	if _, err := store.LookupAPIKeyClient(ctx, "w1", "missing"); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("LookupAPIKeyClient missing err = %v, want pgx.ErrNoRows", err)
	}
}
