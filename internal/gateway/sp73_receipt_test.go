package gateway

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"maps"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSP73Receipt(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	expires := now.Add(childReceiptTTL)
	op := operation{gateway: &Gateway{cipher: aead}, now: now}
	fields := crObject{"taskId": "task", "attemptId": "attempt", "nodeId": "worker", "leaseVersion": int64(2), "resultDigest": textSHA256("answer"), "issuedAt": now.Format(time.RFC3339Nano), "expiresAt": expires.Format(time.RFC3339Nano)}
	receipt := op.gateway.issueChildReceipt(maps.Clone(fields))
	raw, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("POST", "/", strings.NewReader(string(raw)))
	request.Header.Set("Content-Type", "application/json")
	got, err := subprojectBody(request, 8)
	if err != nil {
		t.Fatal(err)
	}
	check := func(body, want crObject, expected error) {
		t.Helper()
		result, err := op.checkChildReceipt(maps.Clone(body), want, expires)
		if err != expected || err == nil && result["valid"] != true {
			t.Fatalf("got %v %v, want %v", result, err, expected)
		}
	}
	check(got, fields, nil)
	check(got, nil, errChildReceiptInvalid)
	for field := range got {
		changed := maps.Clone(got)
		changed[field] = "forged"
		check(changed, fields, errChildReceiptInvalid)
	}
	forged := maps.Clone(got)
	forged["attemptId"] = "other"
	other := maps.Clone(fields)
	other["attemptId"] = "other"
	check(forged, other, errChildReceiptInvalid)
	op.now = expires
	check(got, fields, errChildReceiptExpired)
	check(forged, fields, errChildReceiptInvalid)
}
