//go:build ignore

// Generates evidence.json, the signed Agent Cards and the Task with a receipt
// that the three SDKs verify.
// Run from the repository root:
//
//	go run sdks/testdata/generate.go > sdks/testdata/evidence.json
package main

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"log"
	"os"
	"strings"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2acrypto"
	platform "github.com/whippet/corgi/internal/platform/crypto"
	"github.com/whippet/corgi/internal/scheduler"
)

type testCase struct {
	Name  string `json:"name"`
	Card  string `json:"card"`
	Valid bool   `json:"valid"`
}

const recovery = `"capabilities":{"extensions":[{"params":{"lookupByMessageId":true,"retention":"taskLifetime"},"uri":"https://corgi.internal/ext/recovery/v1"}]}`

// Each card is an open JSON object. finish adds the signatures and the brace.
const (
	plain = `{` + recovery + `,"name":"bot"`
	// Keys sort differently by UTF-16 code unit and by code point.
	unicode = ` { "name" : "甲\u4e59 \ud83d\ude00", "\uffee":1, "😀":2, "description":"\"\\\/\b\f\n\r\t\u0001\u001f\u007f\u2028<&>é",
 ` + recovery + `, "empty":[{},[],"",null,true,false] `
	numbers = `{` + recovery + `,"n":[0,-0,-0.0,1,1.0,-1.50,1E+2,1e20,1e21,1.5e300,0.1,1e-6,1e-7,123456789.125,
9007199254740992,9007199254740993,1152921504606846976,123456789012345678901234567890,5e-324,1e-400,
2.2250738585072014e-308,1.7976931348623157e308,5.6843418860808015e-14,2e-3,1e23,4.35,0.000001234]`
	replacement = `{` + recovery + `,"name":"\ufffd"`
	duplicate   = `{` + recovery + `,"name":"evil","name":"bot"`
	// Parsing and encoding this value again would change it.
	output = `{ "large" : 9007199254740993, "price":1.00,"sum":1E+2 ,"text":"甲\u4e59 } ] \"\\"}`
	nested = `{` + recovery + `,"x":{"a":1,"\u0061":2}`
)

func key(seed string) ed25519.PrivateKey {
	return ed25519.NewKeyFromSeed([]byte(strings.Repeat(seed, ed25519.SeedSize)))
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

// sign uses a2acrypto and confirms the result with its verifier.
func sign(card, kid, jku string) *a2a.AgentCardSignature {
	private, raw := key("c"), json.RawMessage(card+"}")
	signer, err := a2acrypto.NewSigner(a2acrypto.SignerConfig{PrivateKey: private, KeyID: kid, JWKSURL: jku})
	check(err)
	signature, err := signer.Sign(context.Background(), raw)
	check(err)
	resolve := func(context.Context, string) (crypto.PublicKey, error) { return private.Public(), nil }
	verifier := a2acrypto.NewVerifier(a2acrypto.VerifierConfig{KeyResolver: a2acrypto.KeyResolverFunc(resolve)})
	check(verifier.Verify(context.Background(), raw, signature))
	return signature
}

// signHeader signs headers that a2acrypto cannot write. The plain card is
// already canonical.
func signHeader(header string) *a2a.AgentCardSignature {
	encode := base64.RawURLEncoding.EncodeToString
	protected := encode([]byte(header))
	signature := ed25519.Sign(key("c"), []byte(protected+"."+encode([]byte(plain+"}"))))
	return &a2a.AgentCardSignature{Protected: protected, Signature: encode(signature)}
}

func finish(card string, signatures ...*a2a.AgentCardSignature) string {
	raw, err := json.Marshal(signatures)
	check(err)
	return card + `,"signatures":` + string(raw) + `}`
}

func cases() []testCase {
	good := sign(plain, "card", "")
	signed := finish(plain, good)
	unknown := sign(plain, "unknown", "")
	return []testCase{
		{"plain", signed, true},
		{"unicode", finish(unicode, sign(unicode, "card", "")), true},
		{"numbers", finish(numbers, sign(numbers, "card", "")), true},
		{"replacement character", finish(replacement, sign(replacement, "card", "")), true},
		{"jku is ignored", finish(plain, sign(plain, "card", "https://attacker.example.invalid/jwks")), true},
		{"second signature", finish(plain, unknown, good), true},
		{"control for hand-made headers", finish(plain, signHeader(`{"alg":"EdDSA","kid":"card"}`)), true},
		{"tampered value", strings.Replace(signed, `"bot"`, `"bat"`, 1), false},
		{"added field", strings.Replace(signed, `"name"`, `"x":1,"name"`, 1), false},
		{"tampered signature", strings.Replace(signed, good.Signature[:8], "AAAAAAAA", 1), false},
		{"signature of another card", finish(numbers, good), false},
		{"unknown kid", finish(plain, unknown), false},
		{"kid of another key", finish(plain, sign(plain, "other", "")), false},
		{"no signatures", plain + `}`, false},
		{"empty signatures", plain + `,"signatures":[]}`, false},
		{"signatures not a list", plain + `,"signatures":{}}`, false},
		{"crit", finish(plain, signHeader(`{"alg":"EdDSA","crit":["b64"],"kid":"card"}`)), false},
		{"b64", finish(plain, signHeader(`{"alg":"EdDSA","b64":true,"kid":"card"}`)), false},
		{"other alg", finish(plain, signHeader(`{"alg":"none","kid":"card"}`)), false},
		{"no kid", finish(plain, signHeader(`{"alg":"EdDSA"}`)), false},
		{"duplicate header key", finish(plain, signHeader(`{"alg":"none","alg":"EdDSA","kid":"card"}`)), false},
		{"duplicate key", finish(duplicate, sign(duplicate, "card", "")), false},
		{"nested duplicate key", finish(nested, sign(nested, "card", "")), false},
		{"lone surrogate", strings.Replace(finish(replacement, sign(replacement, "card", "")), `\ufffd`, `\ud800`, 1), false},
		{"number out of range", finish(plain+`,"n":1e400`, sign(plain+`,"n":1e400`, "card", "")), false},
		{"trailing content", signed + ` {}`, false},
		{"byte order mark", "\ufeff" + signed, false},
		{"not an object", `[` + signed + `]`, false},
		{"empty", ``, false},
	}
}

// The fixture holds no complete JWS, which secret scanners report. Tests join
// the parts with "." and put them in place of this text.
const placeholder = "JWS_PARTS"

// task signs its output like the Gateway scheduler. It returns the Task with
// the placeholder and the parts of its JWS.
func task() (string, []string) {
	digest := sha256.Sum256([]byte(output))
	claims := scheduler.ReceiptClaims{ReceiptID: "r", TaskID: "t", AttemptID: "a", AgentID: "n",
		OutputSHA256: hex.EncodeToString(digest[:]), IssuedAt: time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)}
	payload, err := json.Marshal(claims)
	check(err)
	jws, err := platform.SignJWS(key("c"), "card", payload)
	check(err)
	receipt := scheduler.Receipt{ReceiptClaims: claims, JWS: jws}
	check(receipt.Verify(key("c").Public().(ed25519.PublicKey), "card", []byte(output)))
	receipt.JWS = placeholder
	metadata, err := json.Marshal(map[string]any{scheduler.ReceiptURI: receipt})
	check(err)
	return `{"id":"t","status":{"state":"TASK_STATE_COMPLETED"},"artifacts":[{"artifactId":"o","parts":[{"data":` +
		output + `}]}],"metadata":` + string(metadata) + `}`, strings.Split(jws, ".")
}

func main() {
	jwk := func(kid, seed string) map[string]string {
		public := key(seed).Public().(ed25519.PublicKey)
		return map[string]string{"kid": kid, "kty": "OKP", "crv": "Ed25519", "x": base64.RawURLEncoding.EncodeToString(public)}
	}
	signedTask, jwsParts := task()
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	check(encoder.Encode(map[string]any{
		"jwks":  map[string]any{"keys": []any{jwk("other", "o"), jwk("card", "c")}},
		"cards": cases(),
		// Exact text of output and of the Task that contains it.
		"output":   output,
		"task":     signedTask,
		"jwsParts": jwsParts,
	}))
}
