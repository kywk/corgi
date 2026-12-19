// Package identity authenticates administrators and consumers and checks scoped access.
package identity

import (
	"bytes"
	"crypto"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	platformcrypto "github.com/whippet/corgi/internal/platform/crypto"
)

var ErrInvalidToken = errors.New("invalid OAuth access token")

type Verifier struct {
	issuer, audience string
	keys             map[string]*rsa.PublicKey
	kid              string
	edKey            ed25519.PublicKey
}

// Principal identifies a service when UserSubject is empty. Resolve the active
// consumer by (Issuer, ClientID) and intersect Scopes with current grants.
type Principal struct {
	Issuer, ClientID, UserSubject string
	Scopes                        []string
	ExpiresAt                     time.Time
}

// NewVerifier pins one issuer to a deployment-provided public JWKS snapshot.
// Replace the verifier to rotate keys. No token-controlled URLs are consulted.
func NewVerifier(issuer, audience string, jwks []byte) (*Verifier, error) {
	var set struct {
		Keys []struct {
			Kty, Kid, Alg, Use, N, E string
			Ops                      []string `json:"key_ops"`
		}
	}
	invalid := errors.New("invalid OAuth issuer, audience or RS256 JWKS")
	if !validID(issuer) || !validID(audience) || json.Unmarshal(jwks, &set) != nil {
		return nil, invalid
	}
	v := &Verifier{issuer: issuer, audience: audience, keys: make(map[string]*rsa.PublicKey)}
	for _, k := range set.Keys {
		if k.Kty != "RSA" || (k.Alg != "" && k.Alg != "RS256") ||
			(k.Use != "" && k.Use != "sig") || (k.Ops != nil && !slices.Contains(k.Ops, "verify")) {
			continue
		}
		n, errN := decode(k.N)
		e, errE := decode(k.E)
		if !validID(k.Kid) || v.keys[k.Kid] != nil || errN != nil || errE != nil ||
			len(n) == 0 || n[0] == 0 || len(e) == 0 || len(e) > 4 || e[0] == 0 {
			return nil, invalid
		}
		modulus := new(big.Int).SetBytes(n)
		exponent := new(big.Int).SetBytes(e).Int64()
		if modulus.BitLen() < 2048 || modulus.Bit(0) == 0 || exponent < 3 || exponent > 1<<31-1 || exponent%2 == 0 {
			return nil, invalid
		}
		v.keys[k.Kid] = &rsa.PublicKey{N: modulus, E: int(exponent)}
	}
	if len(v.keys) == 0 {
		return nil, invalid
	}
	return v, nil
}

// NewEd25519Verifier pins a single EdDSA issuer independently of RS256 JWKS.
func NewEd25519Verifier(issuer, audience, kid string, key ed25519.PublicKey) (*Verifier, error) {
	if !validID(issuer) || !validID(audience) || !validID(kid) || len(key) != ed25519.PublicKeySize {
		return nil, ErrInvalidToken
	}
	return &Verifier{issuer: issuer, audience: audience, kid: kid, edKey: slices.Clone(key)}, nil
}

func decode(s string) ([]byte, error) {
	if strings.ContainsAny(s, "\r\n") {
		return nil, ErrInvalidToken
	}
	return base64.RawURLEncoding.Strict().DecodeString(s)
}

func validID(s string) bool {
	return s != "" && strings.TrimSpace(s) == s && !strings.ContainsRune(s, 0)
}

// Keep JOSE names case-sensitive and reject duplicate headers or claims.
type object map[string]json.RawMessage

func parse(s string) object {
	b, err := decode(s)
	if err != nil || !utf8.Valid(b) || !json.Valid(b) {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(b))
	if start, _ := d.Token(); start != json.Delim('{') {
		return nil
	}
	o := make(object)
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		var value json.RawMessage
		if err != nil || !ok || o[name] != nil || d.Decode(&value) != nil {
			return nil
		}
		o[name] = value
	}
	return o
}

func (o object) str(name string) string {
	var s string
	if json.Unmarshal(o[name], &s) != nil {
		return ""
	}
	return s
}

// Verify accepts a compact RFC 9068 access token with integer dates.
// The issuer must attest grant_type: client_credentials (sub = client_id)
// or authorization_code (sub = a distinct user). Unknown grants fail closed.
func (v *Verifier) Verify(token string, now time.Time) (Principal, error) {
	protected, rest, ok := strings.Cut(token, ".")
	body, signature, found := strings.Cut(rest, ".")
	if !ok || !found || strings.Contains(signature, ".") {
		return Principal{}, ErrInvalidToken
	}
	header := parse(protected)
	typ := header.str("typ")
	if header["crit"] != nil || header["b64"] != nil ||
		(!strings.EqualFold(typ, "at+jwt") && !strings.EqualFold(typ, "application/at+jwt")) {
		return Principal{}, ErrInvalidToken
	}
	if v.edKey != nil {
		if header.str("alg") != "EdDSA" || header.str("kid") != v.kid {
			return Principal{}, ErrInvalidToken
		}
		if _, err := platformcrypto.VerifyJWS(v.edKey, v.kid, token); err != nil {
			return Principal{}, ErrInvalidToken
		}
		return v.validate(parse(body), now.Unix())
	}
	key := v.keys[header.str("kid")]
	if key == nil || header.str("alg") != "RS256" {
		return Principal{}, ErrInvalidToken
	}
	sig, err := decode(signature)
	digest := sha256.Sum256([]byte(token[:len(token)-len(signature)-1]))
	if err != nil || rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], sig) != nil {
		return Principal{}, ErrInvalidToken
	}
	return v.validate(parse(body), now.Unix())
}

func (v *Verifier) validate(c object, now int64) (Principal, error) {
	client, sub := c.str("client_id"), c.str("sub")
	if c.str("iss") != v.issuer || !c.hasAudience(v.audience) || !validID(client) || !validID(sub) || !validID(c.str("jti")) ||
		(c["token_use"] != nil && c.str("token_use") != "access") ||
		(c["azp"] != nil && c.str("azp") != client) {
		return Principal{}, ErrInvalidToken
	}
	var exp, iat int64
	var nbf *int64
	if json.Unmarshal(c["exp"], &exp) != nil || exp <= now ||
		json.Unmarshal(c["iat"], &iat) != nil || iat <= 0 || iat > now ||
		(c["nbf"] != nil && (json.Unmarshal(c["nbf"], &nbf) != nil || nbf == nil || *nbf > now)) {
		return Principal{}, ErrInvalidToken
	}
	p := Principal{Issuer: v.issuer, ClientID: client, ExpiresAt: time.Unix(exp, 0).UTC()}
	switch c.str("grant_type") {
	case "client_credentials":
		if sub != client {
			return Principal{}, ErrInvalidToken
		}
	case "authorization_code":
		if sub == client {
			return Principal{}, ErrInvalidToken
		}
		p.UserSubject = sub
	default:
		return Principal{}, ErrInvalidToken
	}
	if c["scope"] != nil {
		p.Scopes = strings.Split(c.str("scope"), " ")
		for _, scope := range p.Scopes {
			if scope == "" || strings.IndexFunc(scope, func(r rune) bool { return r < '!' || r > '~' || r == '"' || r == '\\' }) >= 0 {
				return Principal{}, ErrInvalidToken
			}
		}
	}
	return p, nil
}

func (o object) hasAudience(want string) bool {
	if o.str("aud") == want {
		return true
	}
	var aud []string
	if json.Unmarshal(o["aud"], &aud) != nil {
		return false
	}
	for _, a := range aud {
		if !validID(a) {
			return false
		}
	}
	return slices.Contains(aud, want)
}
