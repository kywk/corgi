package gateway

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAT05ConsumerGrant(t *testing.T) {
	if _, err := configureConsumerOAuth(&OAuthConfig{Issuer: "issuer", Audience: "gateway"}); err == nil {
		t.Fatal("accepted empty JWKS")
	}
	for _, g := range []consumerGrant{
		{Actions: []string{"admin"}, Targets: []string{"*"}},
		{Actions: []string{"read"}, Targets: []string{"*", "summary"}},
		{Actions: []string{"invoke"}, Targets: []string{"../other"}},
	} {
		if g.validate() == nil {
			t.Fatal("accepted invalid grant", g)
		}
	}
	p := principal{consumerActions: []string{"read", "unknown"}, consumerTargets: []string{"*"}}
	if !p.allows("read", "summary") || p.allows("invoke", "summary") || p.allows("unknown", "summary") || p.allows("read", "") {
		t.Fatal("wildcard widened permissions")
	}
}

func TestPostgresAT05ConsumerIdentity(t *testing.T) {
	app := keyFixture(t)
	now := time.Now().UTC().Truncate(time.Second)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	encode := base64.RawURLEncoding.EncodeToString
	const issuer = "https://idp.example"
	jwks := json.RawMessage(`{"keys":[{"kid":"test","kty":"RSA","e":"AQAB","n":"` + encode(key.N.Bytes()) + `"}]}`)
	app.oauth, err = configureConsumerOAuth(&OAuthConfig{Issuer: issuer, Audience: "gateway", JWKS: jwks})
	if err != nil {
		t.Fatal(err)
	}
	app.clock = func() time.Time { return now }
	const path = "/v1/admin/workspaces/one/projects/" + projectA + "/consumers/app"
	const grant = `{"enabled":true,"actions":["read","invoke"],"targets":["summary"],"issuer":"https://idp.example","client_id":"client"}`
	client := keyCall(t, app, "alice", "PUT", path, grant, 200)["accessClient"].(string)
	if !clientReferencePattern.MatchString(client) {
		t.Fatal("missing OAuth Client")
	}
	bind := strings.Replace(grant, `"enabled"`, `"accessClient":"`+client+`","enabled"`, 1)
	keyCall(t, app, "alice", "PUT", path, strings.Replace(bind, client, "ac_other", 1), 409)
	keyCall(t, app, "alice", "PUT", path, strings.Replace(grant, "summary", "*", 1), 403)
	second := strings.Replace(bind, `"client"`, `"second"`, 1)
	keyCall(t, app, "alice", "PUT", strings.Replace(path, projectA, projectB, 1)+"2", second, 404)
	keyCall(t, app, "alice", "PUT", path+"2", second, 200)
	keyCall(t, app, "alice", "PUT", strings.Replace(path, projectA, projectB, 1)+"2", grant, 409)
	project := "alpha"
	suffix := "/agents/summary/"
	sign := func(client, sub, aud, scope string, expires int64) string {
		t.Helper()
		grantType := "client_credentials"
		if client != sub {
			grantType = "authorization_code"
		}
		body, err := json.Marshal(map[string]any{"iss": issuer, "client_id": client, "sub": sub, "aud": aud, "grant_type": grantType, "scope": scope, "iat": now.Unix() - 1, "exp": expires, "jti": "test"})
		if err != nil {
			t.Fatal(err)
		}
		input := encode([]byte(`{"kid":"test","typ":"at+jwt","alg":"RS256"}`)) + "." + encode(body)
		digest := sha256.Sum256([]byte(input))
		sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		return input + "." + encode(sig)
	}
	override := ""
	internal := false
	resolve := func(token string, want error) principal {
		t.Helper()
		tx, at, err := app.transaction(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		r := httptest.NewRequest("GET", "/v1/projects/"+project+suffix, nil)
		r.SetPathValue("project", project)
		if override != "" {
			r.URL.Path = override
		}
		op := operation{ctx: t.Context(), request: r, gateway: app, tx: tx, now: at}
		if internal {
			op.ctx = context.WithValue(op.ctx, protocolInternal{}, true)
		}
		p, err := op.resolveConsumer(token)
		if err != want {
			t.Fatalf("resolveConsumer returned %v, want %v", err, want)
		}
		if err == nil {
			if p.WorkspaceID != "one" || p.ProjectID != projectA || p.principalID == "" || p.UserID != p.principalID {
				t.Fatal("incorrect scope or principal")
			}
			if err := op.commit(); err != nil {
				t.Fatal(err)
			}
		}
		return p
	}
	exp := now.Unix() + 60
	resolve(sign("client", "client", "other", "read", exp), errUnauthenticated)
	resolve(sign("client", "client", "gateway", "read", now.Unix()), errUnauthenticated)
	resolve(sign("unknown", "unknown", "gateway", "read", exp), errUnauthenticated)
	resolve(sign("client", "client", "gateway", "cancel", exp), errForbidden)
	token := sign("client", "client", "gateway", "read cancel", exp)
	service := resolve(token, nil)
	peer := resolve(sign("second", "second", "gateway", "read", exp), nil)
	if service.accessClientID != client || peer.accessClientID != client || peer.principalID == service.principalID {
		t.Fatal("OAuth Client binding or principal isolation")
	}
	if service.consumerID != "app" || service.principalKind != "service" || service.keyID != "" || service.keyLineageID != "" ||
		!service.allows("read", "summary") || service.allows("invoke", "summary") || service.allows("cancel", "summary") || service.allows("read", "other") {
		t.Fatal("incorrect OAuth service grant")
	}
	user := sign("client", "alice", "gateway", "invoke", exp)
	delegated := resolve(user, nil)
	if delegated.principalKind != "delegated" || delegated.consumerID != service.consumerID || delegated.principalID == service.principalID ||
		delegated.principalID != resolve(user, nil).principalID || delegated.principalID == resolve(sign("client", "bob", "gateway", "invoke", exp), nil).principalID {
		t.Fatal("delegation was not isolated or stable")
	}
	project = "beta"
	resolve(token, errUnauthenticated)
	project = projectA
	suffix = "/availability"
	resolve(token, errUnauthenticated)
	suffix = "/mcp"
	override = "/agents/summary/"
	resolve(token, errUnauthenticated)
	internal = true
	resolve(token, nil)
	override = "/v1/projects/alpha/mcp"
	resolve(token, nil)
	internal = false
	override = "/artifacts/download"
	resolve(token, nil)
	override = "/v1/admin"
	resolve(token, errUnauthenticated)
	override = ""
	resolve(token, nil)
	releaseExec(t, app.db, `UPDATE gateway_access_client_projects SET actions='{read}' WHERE access_client_id=$1`, client)
	resolve(user, errForbidden)
	resolve(token, nil)
	releaseExec(t, app.db, `UPDATE gateway_access_client_projects SET targets='{other}' WHERE access_client_id=$1`, client)
	resolve(token, errForbidden)
	releaseExec(t, app.db, `UPDATE gateway_access_client_projects SET targets='{summary}' WHERE access_client_id=$1`, client)
	keyCall(t, app, "alice", "PUT", path, strings.Replace(grant, "true", "false", 1), 200)
	resolve(token, errUnauthenticated)
}
