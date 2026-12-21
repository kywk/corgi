package crypto

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func testKey(b byte) []byte {
	return bytes.Repeat([]byte{b}, 32)
}

func TestKeyRingRotation(t *testing.T) {
	k1 := testKey(0x11)
	k2 := testKey(0x22)
	aad := []byte("catalog_upstream_agents\x00ws\x00proj\x00agt\x00https://a.example")

	ringV1, err := NewKeyRing(1, map[int][]byte{1: k1})
	if err != nil {
		t.Fatal(err)
	}
	sealedV1, err := ringV1.Seal([]byte("secret-v1"), aad)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(sealedV1, "v1:") {
		t.Fatalf("unexpected v1 format: %q", sealedV1)
	}

	spec := "1:" + base64.StdEncoding.EncodeToString(k1) + ", 2:" + base64.StdEncoding.EncodeToString(k2)
	ringV2, err := ParseKeyRing(spec)
	if err != nil {
		t.Fatal(err)
	}
	if ringV2.ActiveVersion() != 2 || !bytes.Equal(ringV2.ActiveKey(), k2) {
		t.Fatalf("expected active v2, got v%d", ringV2.ActiveVersion())
	}

	gotV1, err := ringV2.Open(sealedV1, aad)
	if err != nil || string(gotV1) != "secret-v1" {
		t.Fatalf("open v1 with rotated ring: got %q, err=%v", gotV1, err)
	}

	sealedV2, err := ringV2.Seal([]byte("secret-v2"), aad)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(sealedV2, "v2:") {
		t.Fatalf("unexpected v2 format: %q", sealedV2)
	}
	gotV2, err := ringV2.Open(sealedV2, aad)
	if err != nil || string(gotV2) != "secret-v2" {
		t.Fatalf("open v2: got %q, err=%v", gotV2, err)
	}

	if _, err := ringV1.Open(sealedV2, aad); !errors.Is(err, ErrUnknownKeyVersion) {
		t.Fatalf("expected ErrUnknownKeyVersion, got %v", err)
	}
	if _, err := ringV2.Open(sealedV2, []byte("wrong-aad")); err == nil {
		t.Fatal("accepted tampered AAD")
	}
}

func TestKeyRingValidationAndErrors(t *testing.T) {
	k1 := testKey(0x33)
	b64 := base64.StdEncoding.EncodeToString(k1)

	for _, badSpec := range []string{
		"",
		"   ",
		"1:" + b64 + ",",
		"0:" + b64,
		"-1:" + b64,
		"+1:" + b64,
		"01:" + b64,
		"v1:" + b64,
		"1:not-base64",
		"1:" + base64.StdEncoding.EncodeToString([]byte("short")),
		"1:" + b64 + ",1:" + b64,
	} {
		if _, err := ParseKeyRing(badSpec); err == nil {
			t.Errorf("ParseKeyRing(%q) succeeded, want error", badSpec)
		}
	}

	if _, err := NewKeyRing(0, map[int][]byte{0: k1}); err == nil {
		t.Fatal("accepted version 0")
	}
	if _, err := NewKeyRing(2, map[int][]byte{1: k1}); err == nil {
		t.Fatal("accepted missing active key")
	}
	if _, err := NewKeyRing(1, map[int][]byte{1: []byte("short")}); err == nil {
		t.Fatal("accepted short key")
	}

	ring, err := NewKeyRing(1, map[int][]byte{1: k1})
	if err != nil {
		t.Fatal(err)
	}
	k1[0] ^= 0xff // mutating caller slice must not affect KeyRing
	sealed, err := ring.Seal([]byte("hello"), nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ring.Open(sealed, nil)
	if err != nil || string(got) != "hello" {
		t.Fatalf("defensive clone failed: %q, %v", got, err)
	}

	for _, badSealed := range []string{
		"",
		"v0:AAAA",
		"v-1:AAAA",
		"v01:AAAA",
		"1:AAAA",
		"v1:",
		"v1:%%%notb64%%%",
	} {
		if _, err := ring.Open(badSealed, nil); !errors.Is(err, ErrInvalidSealedValue) {
			t.Errorf("Open(%q): got %v, want ErrInvalidSealedValue", badSealed, err)
		}
	}

	var nilRing *KeyRing
	if _, err := nilRing.Seal([]byte("x"), nil); !errors.Is(err, ErrInvalidKeyRing) {
		t.Fatalf("nil Seal: %v", err)
	}
	if _, err := nilRing.Open("v1:AAAA", nil); !errors.Is(err, ErrInvalidKeyRing) {
		t.Fatalf("nil Open: %v", err)
	}
}
