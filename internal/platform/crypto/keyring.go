package crypto

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

var (
	ErrInvalidKeyRing     = errors.New("invalid encryption key ring")
	ErrInvalidSealedValue = errors.New("invalid sealed ciphertext")
	ErrUnknownKeyVersion  = errors.New("unknown encryption key version")
)

// KeyRing manages versioned AES-256-GCM keys for zero-downtime key rotation.
type KeyRing struct {
	active int
	keys   map[int][]byte
}

// NewKeyRing validates and clones a key map with the designated active version.
func NewKeyRing(active int, keys map[int][]byte) (*KeyRing, error) {
	if active <= 0 || len(keys) == 0 {
		return nil, ErrInvalidKeyRing
	}
	cloned := make(map[int][]byte, len(keys))
	for ver, key := range keys {
		if ver <= 0 || len(key) != 32 {
			return nil, ErrInvalidKeyRing
		}
		cloned[ver] = bytes.Clone(key)
	}
	if _, ok := cloned[active]; !ok {
		return nil, ErrInvalidKeyRing
	}
	return &KeyRing{active: active, keys: cloned}, nil
}

// ParseKeyRing parses comma-separated "<version>:<base64-32-byte-key>" entries.
// The highest version becomes the active encryption key.
func ParseKeyRing(spec string) (*KeyRing, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, ErrInvalidKeyRing
	}
	keys := make(map[int][]byte)
	active := 0
	for entry := range strings.SplitSeq(spec, ",") {
		ver, key, err := parseKeyEntry(entry)
		if err != nil {
			return nil, err
		}
		if _, exists := keys[ver]; exists {
			return nil, fmt.Errorf("%w: duplicate version %d", ErrInvalidKeyRing, ver)
		}
		keys[ver] = key
		if ver > active {
			active = ver
		}
	}
	return NewKeyRing(active, keys)
}

func parseKeyEntry(entry string) (int, []byte, error) {
	entry = strings.TrimSpace(entry)
	verStr, b64, ok := strings.Cut(entry, ":")
	if !ok {
		return 0, nil, ErrInvalidKeyRing
	}
	ver, err := parsePositiveVersion(strings.TrimSpace(verStr))
	if err != nil {
		return 0, nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil || len(raw) != 32 {
		return 0, nil, ErrInvalidKeyRing
	}
	return ver, raw, nil
}

func parsePositiveVersion(s string) (int, error) {
	ver, err := strconv.Atoi(s)
	if err != nil || ver <= 0 || strconv.Itoa(ver) != s {
		return 0, ErrInvalidKeyRing
	}
	return ver, nil
}

// ActiveVersion returns the key version used by Seal, or 0 for a nil KeyRing.
func (kr *KeyRing) ActiveVersion() int {
	if kr == nil {
		return 0
	}
	return kr.active
}

// ActiveKey returns a copy of the active 32-byte key, or nil for a nil KeyRing.
func (kr *KeyRing) ActiveKey() []byte {
	if kr == nil {
		return nil
	}
	return bytes.Clone(kr.keys[kr.active])
}

// Seal encrypts plaintext with the active key and formats it as "v<N>:<base64>".
func (kr *KeyRing) Seal(plaintext, aad []byte) (string, error) {
	if kr == nil {
		return "", ErrInvalidKeyRing
	}
	key, ok := kr.keys[kr.active]
	if !ok || len(key) != 32 {
		return "", ErrInvalidKeyRing
	}
	ct, err := Encrypt(key, plaintext, aad)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("v%d:%s", kr.active, base64.StdEncoding.EncodeToString(ct)), nil
}

// Open decrypts a "v<N>:<base64>" ciphertext using the matching key version.
func (kr *KeyRing) Open(sealed string, aad []byte) ([]byte, error) {
	if kr == nil {
		return nil, ErrInvalidKeyRing
	}
	ver, payload, err := parseSealedPrefix(sealed)
	if err != nil {
		return nil, err
	}
	key, ok := kr.keys[ver]
	if !ok {
		return nil, fmt.Errorf("%w: v%d", ErrUnknownKeyVersion, ver)
	}
	ct, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return nil, ErrInvalidSealedValue
	}
	return Decrypt(key, ct, aad)
}

func parseSealedPrefix(sealed string) (int, string, error) {
	verPart, payload, ok := strings.Cut(sealed, ":")
	if !ok || !strings.HasPrefix(verPart, "v") {
		return 0, "", ErrInvalidSealedValue
	}
	ver, err := parsePositiveVersion(verPart[1:])
	if err != nil {
		return 0, "", ErrInvalidSealedValue
	}
	if payload == "" {
		return 0, "", ErrInvalidSealedValue
	}
	return ver, payload, nil
}
