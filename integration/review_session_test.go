package integration

import (
	"crypto/rand"
	"crypto/tls"
	"database/sql"
	"encoding/pem"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	ber "github.com/go-asn1-ber/asn1-ber"
	"github.com/whippet/corgi/internal/gateway"
)

// Supply a loopback directory so the real Gateway issues and revalidates
// named sessions. A host identity or bootstrap token is not a review session.
func reviewSession(t *testing.T, cfg gateway.Config, ws string, hosts ...gateway.AgentResourcePolicyHostApproval) api {
	t.Helper()
	login, closeReview := reviewDirectory(t, cfg, ws, hosts...)
	t.Cleanup(closeReview)
	return login("reviewer")
}

func reviewDirectory(t *testing.T, cfg gateway.Config, ws string, hosts ...gateway.AgentResourcePolicyHostApproval) (func(string) api, func()) {
	return reviewDirectoryRole(t, cfg, ws, "workspace admin", hosts...)
}

func reviewDirectoryRole(t *testing.T, cfg gateway.Config, ws, role string, hosts ...gateway.AgentResourcePolicyHostApproval) (func(string) api, func()) {
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	ca := t.TempDir() + "/directory.pem"
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: server.TLS.Certificates, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	directory := &gateway.LDAPConfig{URL: "ldaps://" + listener.Addr().String(), BaseDN: "dc=example", BindDN: "cn=reader,dc=example", BindPassword: rand.Text(), CAFile: ca}
	password := rand.Text()
	go func() {
		for {
			c, e := listener.Accept()
			if e != nil {
				return
			}
			go directoryExchange(c, directory, password)
		}
	}()
	db, err := sql.Open("postgres", cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("INSERT INTO gateway_role_assignments(id,role,issuer,group_id,workspace_id) VALUES($1,$4,$2,'reviewers',$3)", "review-"+rand.Text(), directory.URL, ws, role); err != nil {
		t.Fatal(err)
	}
	app, err := gateway.OpenWithAdmin(gateway.WithEventLoopbackHTTP(t.Context()), cfg, gateway.AdminConfig{LDAP: directory, AgentResourcePolicyHostApprovals: hosts})
	if err != nil {
		t.Fatal(err)
	}

	web := httptest.NewTLSServer(app.Handler())

	return func(name string) api {
		client := &http.Client{Transport: web.Client().Transport, Timeout: 5 * time.Second}
		jar, err := cookiejar.New(nil)
		client.Jar = jar
		if err != nil {
			t.Fatal(err)
		}
		a := api{base: web.URL, client: client}
		a.want(t, 200, "POST", "/v1/admin/session/ldap", object{"username": name, "password": password})
		return a
	}, func() { web.Close(); app.Close() }
}

// Only the three requests made by the test login are supported.
func directoryExchange(conn net.Conn, cfg *gateway.LDAPConfig, password string) {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	octet := func(s string) *ber.Packet {
		return ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, s, "")
	}
	var dn string
	for step, tag := range []ber.Tag{0, 3, 0} {
		req, err := ber.ReadPacket(conn)
		if err != nil || len(req.Children) < 2 {
			return
		}
		op := req.Children[1]
		if op.Tag != tag {
			return
		}
		send := func(tag ber.Tag, fields ...*ber.Packet) error {
			packet := ber.NewSequence("")
			packet.AppendChild(req.Children[0])
			response := ber.Encode(ber.ClassApplication, ber.TypeConstructed, tag, nil, "")
			for _, field := range fields {
				response.AppendChild(field)
			}
			packet.AppendChild(response)
			_, err := conn.Write(packet.Bytes())
			return err
		}
		if step == 1 {
			if len(op.Children) < 7 || len(op.Children[6].Children) != 2 {
				return
			}
			user := op.Children[6].Children[1].Data.String()
			if user != "reviewer" && user != "second" && user != "third" {
				return
			}
			dn = "uid=" + user + ",dc=example"
			attrs := ber.NewSequence("")
			for k, v := range map[string]string{"entryUUID": "review-fixture-" + user, "memberOf": "reviewers"} {
				attribute := ber.NewSequence("")
				attribute.AppendChild(octet(k))
				values := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSet, nil, "")
				values.AppendChild(octet(v))
				attribute.AppendChild(values)
				attrs.AppendChild(attribute)
			}
			if send(4, octet(dn), attrs) != nil {
				return
			}
			tag = 5
		} else {
			name, secret := cfg.BindDN, cfg.BindPassword
			if step == 2 {
				name, secret = dn, password
			}
			if len(op.Children) != 3 || op.Children[1].Data.String() != name || op.Children[2].Data.String() != secret {
				return
			}
			tag = 1
		}
		if send(tag, ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagEnumerated, 0, ""), octet(""), octet("")) != nil {
			return
		}
	}
}
