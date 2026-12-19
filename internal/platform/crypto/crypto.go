package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
)

func gcm(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, errors.New("AES-256 requires a 32-byte key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// Encrypt prepends a random nonce. Decrypt requires identical associated data.
func Encrypt(key, plaintext, aad []byte) ([]byte, error) {
	a, err := gcm(key)
	if err != nil {
		return nil, err
	}
	return a.Seal(nil, nil, plaintext, aad), nil
}

func Decrypt(key, ciphertext, aad []byte) ([]byte, error) {
	a, err := gcm(key)
	if err != nil {
		return nil, err
	}
	return a.Open(nil, nil, ciphertext, aad)
}

var url64 = base64.RawURLEncoding.Strict()
var ErrInvalidJWS = errors.New("invalid Ed25519 JWS")

type header struct {
	Alg string `json:"alg"`
	Kid string `json:"kid"`
}

func SignJWS(key ed25519.PrivateKey, kid string, payload []byte) (string, error) {
	if len(key) != ed25519.PrivateKeySize || kid == "" {
		return "", ErrInvalidJWS
	}
	h, err := json.Marshal(header{"EdDSA", kid})
	if err != nil {
		return "", err
	}
	input := url64.EncodeToString(h) + "." + url64.EncodeToString(payload)
	return input + "." + url64.EncodeToString(ed25519.Sign(key, []byte(input))), nil
}

// VerifyJWS accepts compact EdDSA signatures with a pinned key and key ID.
func VerifyJWS(key ed25519.PublicKey, kid, token string) ([]byte, error) {
	if len(key) != ed25519.PublicKeySize || kid == "" || strings.ContainsAny(token, "\r\n") {
		return nil, ErrInvalidJWS
	}
	parts := strings.SplitN(token, ".", 3)
	if len(parts) != 3 {
		return nil, ErrInvalidJWS
	}
	sig, err := url64.DecodeString(parts[2])
	if err != nil || !ed25519.Verify(key, []byte(parts[0]+"."+parts[1]), sig) {
		return nil, ErrInvalidJWS
	}
	raw, err := url64.DecodeString(parts[0])
	var h struct {
		header
		Crit json.RawMessage `json:"crit"`
		B64  json.RawMessage `json:"b64"`
	}
	if err != nil || json.Unmarshal(raw, &h) != nil || h.Alg != "EdDSA" || h.Kid != kid || h.Crit != nil || h.B64 != nil {
		return nil, ErrInvalidJWS
	}
	payload, err := url64.DecodeString(parts[1])
	if err != nil {
		return nil, ErrInvalidJWS
	}
	return payload, nil
}

func JWKS(key ed25519.PublicKey, kid string) ([]byte, error) {
	if len(key) != ed25519.PublicKeySize || kid == "" {
		return nil, ErrInvalidJWS
	}
	return json.Marshal(map[string]any{"keys": []map[string]string{{
		"kty": "OKP", "crv": "Ed25519", "alg": "EdDSA", "use": "sig", "kid": kid, "x": url64.EncodeToString(key),
	}}})
}
