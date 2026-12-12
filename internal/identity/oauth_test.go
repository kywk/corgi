package identity

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"maps"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestVerify(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	encode := base64.RawURLEncoding.EncodeToString
	marshal := func(v any) []byte {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	type fields = map[string]any
	jwk := fields{"kid": "one", "kty": "RSA", "use": "sig", "n": encode(key.N.Bytes()), "e": "AQAB"}
	const issuer = "https://issuer.example"
	v, err := NewVerifier(issuer, "gateway", marshal(fields{"keys": []fields{jwk}}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewVerifier(issuer, "gateway", marshal(fields{"keys": []fields{jwk, jwk}})); err == nil {
		t.Fatal("accepted duplicate kid")
	}
	now := time.Unix(1700000000, 0)
	header := fields{"alg": "RS256", "kid": "one", "typ": "at+jwt"}
	claims := fields{"iss": issuer, "aud": "gateway", "client_id": "app", "sub": "app", "grant_type": "client_credentials", "jti": "unique", "iat": now.Unix(), "exp": now.Unix() + 60, "scope": "read write"}
	sign := func(h, c fields) string {
		input := encode(marshal(h)) + "." + encode(marshal(c))
		hash := sha256.Sum256([]byte(input))
		sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, hash[:])
		if err != nil {
			t.Fatal(err)
		}
		return input + "." + encode(sig)
	}
	want := Principal{Issuer: issuer, ClientID: "app", Scopes: []string{"read", "write"}, ExpiresAt: now.Add(time.Minute).UTC()}
	service := sign(header, claims)
	if got, err := v.Verify(service, now); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("service: %+v %v", got, err)
	}
	delegated := maps.Clone(claims)
	delegated["sub"], delegated["grant_type"], delegated["aud"] = "user", "authorization_code", []string{"other", "gateway"}
	want.UserSubject = "user"
	if got, err := v.Verify(sign(header, delegated), now); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("delegation: %+v %v", got, err)
	}
	reject := func(name, token string) {
		if _, err := v.Verify(token, now); err != ErrInvalidToken {
			t.Errorf("%s: got %v", name, err)
		}
	}
	reject("tampered payload", strings.Replace(service, encode(marshal(claims)), encode(marshal(delegated)), 1))
	for k, val := range (fields{"alg": "none", "typ": "JWT", "kid": "unknown", "crit": []string{"extra"}}) {
		h := maps.Clone(header)
		h[k] = val
		reject(k, sign(h, claims))
	}
	for k, val := range (fields{"iss": "other", "aud": "gateway2", "exp": now.Unix(), "nbf": now.Unix() + 1, "iat": now.Unix() + 1, "client_id": "", "azp": "other", "sub": "user", "grant_type": nil, "token_use": "id", "scope": "read\twrite"}) {
		c := maps.Clone(claims)
		c[k] = val
		reject(k, sign(header, c))
	}
}
