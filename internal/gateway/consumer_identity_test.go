package gateway

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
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
	f := newPostgresFixture(t)
	now := time.Now().UTC().Truncate(time.Second)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	encode := base64.RawURLEncoding.EncodeToString
	const issuer = "https://idp.example"
	jwks := json.RawMessage(`{"keys":[{"kid":"test","kty":"RSA","e":"AQAB","n":"` + encode(key.N.Bytes()) + `"}]}`)
	f.config.OAuth = &OAuthConfig{Issuer: issuer, Audience: "gateway", JWKS: jwks}
	f, app := startConsumerLineageFixture(f, AdminConfig{Identity: testAdminIdentity}, func() time.Time { return now })
	f.project("alpha", basicPolicy(), basicPolicy(), "qa", "ops")
	const path = "/admin/workspaces/alpha/projects/qa/consumers"
	const other = "/admin/workspaces/alpha/projects/ops/consumers"
	grant := consumerGrant{Enabled: true, Actions: []string{"read", "invoke"}, Targets: []string{"summary"}, Issuer: issuer, ClientID: "client"}
	f.want(404, "PUT", path+"/app", f.workspaceAdmin("beta"), "", grant)
	f.want(200, "PUT", path+"/app", testAdmin, "", grant)
	f.want(409, "PUT", other+"/another", testAdmin, "", grant)
	f.want(404, "GET", other+"/app", testAdmin, "", nil)
	list := unpack[struct{ Consumers []consumerView }](t, f.want(200, "GET", other, testAdmin, "", nil))
	if len(list.Consumers) != 0 {
		t.Fatal("binding conflict left a consumer in another project")
	}
	view := unpack[consumerView](t, f.want(200, "GET", path+"/app", testAdmin, "", nil))
	if view.ClientID != "client" || !view.Enabled {
		t.Fatal(view)
	}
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
	resolve := func(token string, want error) principal {
		t.Helper()
		tx, at, err := app.transaction(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		r := httptest.NewRequest("GET", "/agents/summary?project_id=ops", nil)
		r.Header.Set("X-Gateway-User-ID", "forged")
		op := operation{ctx: t.Context(), request: r, gateway: app, tx: tx, now: at}
		p, err := op.resolveConsumer(token)
		if err != want {
			t.Fatalf("resolveConsumer returned %v, want %v", err, want)
		}
		if err == nil {
			if p.WorkspaceID != "alpha" || p.ProjectID != "qa" || p.principalID == "" || p.UserID != p.principalID {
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
	grant.Enabled = false
	f.want(200, "PUT", path+"/app", testAdmin, "", grant)
	resolve(token, errUnauthenticated)

	old := f.scopeKey("alpha", "qa")
	first := resolve(old.Token, nil)
	if first.consumerID != old.Key.LineageID || first.principalKind != "service" || first.keyID != old.Key.ID || !first.allows("cancel", "other") {
		t.Fatal("incorrect Key service")
	}
	grant = consumerGrant{Enabled: true, Actions: []string{"read"}, Targets: []string{"summary"}}
	f.want(200, "PUT", path+"/"+first.consumerID, testAdmin, "", grant)
	oldPath := rotationKeysPath + "/" + old.Key.ID
	next := unpack[issuedKey](t, f.want(201, "POST", oldPath+"/rotate", testAdmin, "", map[string]int{"overlap_days": 1}))
	rotated := resolve(next.Token, nil)
	if rotated.principalID != first.principalID || rotated.keyID != next.Key.ID || rotated.allows("cancel", "summary") || rotated.allows("read", "other") {
		t.Fatal("rotation changed ownership or widened permissions")
	}
	f.want(200, "POST", rotationKeysPath+"/"+next.Key.ID+"/suspend", testAdmin, "", map[string]string{"reason": "test pause"})
	resolve(next.Token, errCredentialSuspended)
	f.want(204, "DELETE", oldPath, testAdmin, "", nil)
	resolve(old.Token, errUnauthenticated)
}
