package crypto

import (
	"crypto/ed25519"
	"encoding/json"
	"strings"
	"testing"
)

func TestGCM(t *testing.T) {
	key := make([]byte, 32)
	aad := []byte("scope")
	ct, err := Encrypt(key, []byte("secret"), aad)
	if err != nil {
		t.Fatal(err)
	}
	if p, err := Decrypt(key, ct, aad); err != nil || string(p) != "secret" {
		t.Fatal(err)
	}
	if _, err := Decrypt(key, ct, nil); err == nil {
		t.Fatal("accepted missing AAD")
	}
	ct[0] ^= 1
	if _, err := Decrypt(key, ct, aad); err == nil {
		t.Fatal("accepted tampering")
	}
	if _, err := Encrypt(key[:16], nil, nil); err == nil {
		t.Fatal("accepted short key")
	}
}

func TestJWS(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	token, err := SignJWS(priv, "k", []byte("abc"))
	if err != nil {
		t.Fatal(err)
	}
	if p, err := VerifyJWS(pub, "k", token); err != nil || string(p) != "abc" {
		t.Fatal(err)
	}
	if _, err := VerifyJWS(pub, "k", strings.Replace(token, ".YWJj.", ".YWJk.", 1)); err == nil {
		t.Fatal("accepted tampering")
	}
	if _, err := VerifyJWS(pub, "other", token); err == nil {
		t.Fatal("accepted wrong kid")
	}
	raw, err := JWKS(pub, "k")
	var set struct{ Keys []map[string]string }
	if err != nil || json.Unmarshal(raw, &set) != nil || len(set.Keys) != 1 || set.Keys[0]["x"] != url64.EncodeToString(pub) || set.Keys[0]["d"] != "" {
		t.Fatal("invalid JWKS")
	}
}
