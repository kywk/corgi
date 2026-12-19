package identity

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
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
		c := a.cookie(r, "x", time.Now())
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

func TestRotateAndWithdraw(t *testing.T) {
	now := time.Now()
	exp := now.Add(time.Hour)
	old := APIKey{ClientRef: ClientRef{"w", "c"}, KeyID: "old", ExpiresAt: &exp, Projects: []string{"p", "q"}}
	sibling := old
	sibling.KeyID = "sibling"
	next, err := old.rotate("new", now)
	if err != nil || old.RevokedAt == nil || next.KeyID != "new" || next.RevokedAt != nil || next.ClientRef != old.ClientRef || !next.ExpiresAt.Equal(exp) || !slices.Equal(next.Projects, old.Projects) {
		t.Fatalf("rotation: %+v %v", next, err)
	}
	if _, err = old.rotate("again", now); err != ErrDenied {
		t.Fatal("reused revoked key")
	}
	if err = next.replace(nil, now); err != ErrInvalid || len(next.Projects) != 2 {
		t.Fatal("missing list changed grants")
	}
	if err = next.replace([]string{}, now); err != nil || len(next.Projects) != 0 || len(sibling.Projects) != 2 || sibling.RevokedAt != nil {
		t.Fatal("withdrawal affected sibling or retained access")
	}
	empty, err := next.rotate("third", now)
	if err != nil || len(empty.Projects) != 0 {
		t.Fatal("rotation restored access")
	}
	if _, err = sibling.rotate("fourth", exp); err != ErrDenied {
		t.Fatal("rotated expired key")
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
