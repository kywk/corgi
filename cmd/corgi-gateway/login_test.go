package main

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	ber "github.com/go-asn1-ber/asn1-ber"
	"github.com/go-ldap/ldap/v3"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/config"
)

const directoryDN = "cn=Alice,dc=example"

// newDirectory serves one account, alice with the password "correct".
func newDirectory(t *testing.T) (string, *x509.CertPool) {
	t.Helper()
	certs := httptest.NewTLSServer(nil)
	defer certs.Close()
	roots := x509.NewCertPool()
	roots.AddCert(certs.Certificate())
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: certs.TLS.Certificates})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveDirectory(conn)
		}
	}()
	return "ldaps://" + ln.Addr().String(), roots
}

func serveDirectory(conn net.Conn) {
	defer conn.Close()
	for {
		request, err := ber.ReadPacket(conn)
		if err != nil || len(request.Children) < 2 {
			return
		}
		id, op := request.Children[0].Value, request.Children[1]
		reply := func(tag ber.Tag, build func(*ber.Packet)) {
			out := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSequence, nil, "")
			out.AppendChild(ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagInteger, id, ""))
			body := ber.Encode(ber.ClassApplication, ber.TypeConstructed, tag, nil, "")
			build(body)
			out.AppendChild(body)
			_, _ = conn.Write(out.Bytes())
		}
		result := func(code uint16) func(*ber.Packet) {
			return func(body *ber.Packet) {
				body.AppendChild(ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagEnumerated, uint64(code), ""))
				body.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, "", ""))
				body.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, "", ""))
			}
		}
		switch op.Tag {
		case ldap.ApplicationBindRequest:
			code := uint16(ldap.LDAPResultSuccess)
			if op.Children[1].Value != "cn=reader" && op.Children[2].Data.String() != "correct" {
				code = ldap.LDAPResultInvalidCredentials
			}
			reply(ldap.ApplicationBindResponse, result(code))
		case ldap.ApplicationSearchRequest:
			if filter, _ := ldap.DecompileFilter(op.Children[6]); filter == "(sAMAccountName=alice)" {
				reply(ldap.ApplicationSearchResultEntry, func(body *ber.Packet) {
					body.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, directoryDN, ""))
					body.AppendChild(ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSequence, nil, ""))
				})
			}
			reply(ldap.ApplicationSearchResultDone, result(ldap.LDAPResultSuccess))
		default:
			return
		}
	}
}

type loginFixture struct {
	t   *testing.T
	g   gateway
	srv *httptest.Server
}

func newLoginFixture(t *testing.T) loginFixture {
	t.Helper()
	g, _ := newConsoles(t, map[string]identity.Assignment{"root": {Scope: identity.Scope{WorkspaceID: "w"}, Role: "superadmin"}})
	url, roots := newDirectory(t)
	g.redis = openTestRedis(t)
	g.cfg = config.Config{
		HTTP:  config.HTTP{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}},
		Redis: config.Redis{KeyPrefix: "login-" + strings.ToLower(t.Name())},
		Admin: config.Admin{User: "root", Token: "deployment-token", Login: config.Login{AccountLimit: 3, SourceLimit: 5, Window: time.Minute},
			LDAP: config.LDAP{URL: url, BaseDN: "dc=example", BindDN: "cn=reader", Password: "x", UserAttribute: "sAMAccountName", Roots: roots}},
	}
	subject := directoryDN
	if _, err := g.ids.AddUser(t.Context(), url, identity.AdminUser{ID: "u1", Login: "Alice", Directory: &subject}, "root"); err != nil {
		t.Fatal(err)
	}
	if err := g.ids.SetRole(t.Context(), "u1", identity.Assignment{Scope: identity.Scope{WorkspaceID: "w"}, Role: "audit"}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(nil)
	g.public = "http://" + srv.Listener.Addr().String()
	h, err := g.handler(config.All)
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler = checked(t, h)
	srv.Start()
	t.Cleanup(srv.Close)
	return loginFixture{t, g, srv}
}

func (f loginFixture) post(path, source, body string) *http.Response {
	f.t.Helper()
	req, _ := http.NewRequestWithContext(f.t.Context(), "POST", f.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Origin", f.g.public)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-For", source)
	resp, err := f.srv.Client().Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp
}

func (f loginFixture) ldap(source, password string, want int) *http.Response {
	f.t.Helper()
	resp := f.post("/v1/admin/session/ldap", source, fmt.Sprintf(`{"username":"alice","password":%q}`, password))
	if resp.StatusCode != want {
		f.t.Fatalf("LDAP login with %q got %d, want %d", password, resp.StatusCode, want)
	}
	return resp
}

func (f loginFixture) token(source, token string, want int) *http.Response {
	f.t.Helper()
	resp := f.post("/v1/admin/session", source, fmt.Sprintf(`{"adminToken":%q,"reason":"directory is down"}`, token))
	if resp.StatusCode != want {
		f.t.Fatalf("token login with %q got %d, want %d", token, resp.StatusCode, want)
	}
	return resp
}

func (f loginFixture) audited() string {
	f.t.Helper()
	rows, err := f.g.pool.Query(f.t.Context(), `SELECT action||' '||actor_kind||' '||subject||' '||coalesce(details->>'method','-')||' '||coalesce(details->>'source','-') FROM governance_audit_logs ORDER BY created_at`)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func TestLoginLimitsByAccount(t *testing.T) {
	f := newLoginFixture(t)
	for range 2 {
		f.ldap("198.51.100.1", "wrong", 403)
	}
	resp := f.ldap("198.51.100.1", "correct", 200) // Success clears the count.
	for i := range 3 {
		f.ldap(fmt.Sprintf("198.51.100.%d", 10+i), "wrong", 403)
	}
	for range 2 {
		blocked := f.ldap("198.51.100.20", "correct", 429)
		if wait := blocked.Header.Get("Retry-After"); wait != "60" {
			t.Fatalf("Retry-After = %q", wait)
		}
	}
	f.token("198.51.100.20", "deployment-token", 200) // Other accounts still work.

	out, _ := http.NewRequestWithContext(t.Context(), "DELETE", f.srv.URL+"/v1/admin/session", nil)
	out.Header.Set("Origin", f.g.public)
	out.Header.Set("X-CSRF-Token", resp.Header.Get("X-CSRF-Token"))
	out.AddCookie(resp.Cookies()[0])
	for _, want := range []int{204, 403} { // The session is gone after the first request.
		done, err := f.srv.Client().Do(out)
		if err != nil {
			t.Fatal(err)
		}
		_ = done.Body.Close()
		if done.StatusCode != want {
			t.Fatalf("logout got %d, want %d", done.StatusCode, want)
		}
	}
	want := `loginAdminLDAP human u1 ldap 198.51.100.1
login.blocked system u1 ldap 198.51.100.20
loginAdminSession human root token 198.51.100.20
logoutAdminSession human u1 - -`
	if got := f.audited(); got != want {
		t.Fatalf("audit:\n%s", got)
	}
}

func TestLoginLimitsBySource(t *testing.T) {
	f := newLoginFixture(t)
	for range 5 {
		f.token("2001:db8::1", "guess", 403)
	}
	f.token("2001:db8::2", "deployment-token", 429) // The same /64.
	f.ldap("2001:db8::3", "correct", 429)
	f.token("2001:db8:0:1::1", "deployment-token", 200)
	f.ldap("198.51.100.1", "correct", 200) // The blocked address did not use up the account.
}

func TestLoginWithoutDirectoryAccount(t *testing.T) {
	f := newLoginFixture(t)
	disabled := false
	if _, err := f.g.ids.UpdateUser(t.Context(), f.g.cfg.Admin.LDAP.URL, identity.UserUpdate{Actor: "root", ID: "u1", Enabled: &disabled}); err != nil {
		t.Fatal(err)
	}
	f.ldap("198.51.100.1", "correct", 403)
	if resp := f.post("/v1/admin/session/ldap", "198.51.100.1", `{"username":"*","password":"correct"}`); resp.StatusCode != 403 {
		t.Fatalf("wildcard login got %d", resp.StatusCode)
	}
}
