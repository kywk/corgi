package config

import (
	"bytes"
	"encoding/base64"
	"os"
	"testing"
)

func TestLoad(t *testing.T) {
	path := t.TempDir() + "/secret"
	if err := os.WriteFile(path, []byte("file password\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GATEWAY_REDIS_PASSWORD", "fallback")
	t.Setenv("GATEWAY_REDIS_PASSWORD_FILE", path)
	c, err := Load([]string{"--mode=worker"})
	if err != nil || c.Mode != Worker || c.Redis.Password != "file password" {
		t.Fatal("file or mode", err)
	}
	if _, err := Load([]string{"--mode=invalid"}); err == nil {
		t.Fatal("accepted invalid mode")
	}
	t.Setenv("GATEWAY_REDIS_PASSWORD_FILE", path+".missing")
	if _, err := Load(nil); err == nil {
		t.Fatal("ignored missing secret")
	}
}

func TestLoadEncryptionKeysAndFallback(t *testing.T) {
	k1 := bytes.Repeat([]byte{0x01}, 32)
	k2 := bytes.Repeat([]byte{0x02}, 32)
	b1 := base64.StdEncoding.EncodeToString(k1)
	b2 := base64.StdEncoding.EncodeToString(k2)

	// 1. GATEWAY_ENCRYPTION_KEYS sets EncryptionKeys and populates EncryptionKey with active key.
	t.Setenv("GATEWAY_ENCRYPTION_KEYS", "1:"+b1+",2:"+b2)
	c, err := Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(c.EncryptionKey, k2) {
		t.Fatalf("expected active key v2 for startup compatibility")
	}
	if c.EncryptionKeys == nil || c.EncryptionKeys.ActiveVersion() != 2 {
		t.Fatalf("expected KeyRing active v2, got %v", c.EncryptionKeys)
	}
	sealedV1, err := c.EncryptionKeys.Seal([]byte("v2data"), []byte("aad"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := c.EncryptionKeys.Open(sealedV1, []byte("aad")); err != nil || string(got) != "v2data" {
		t.Fatalf("KeyRing roundtrip failed: %q, %v", got, err)
	}

	// 2. GATEWAY_ENCRYPTION_KEYS_FILE takes precedence via Secret().
	keysFile := t.TempDir() + "/keys"
	if err := os.WriteFile(keysFile, []byte("1:"+b1+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GATEWAY_ENCRYPTION_KEYS_FILE", keysFile)
	c, err = Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(c.EncryptionKey, k1) || c.EncryptionKeys.ActiveVersion() != 1 {
		t.Fatalf("expected file keys v1, got v%d", c.EncryptionKeys.ActiveVersion())
	}

	// 3. Fallback: GATEWAY_ENCRYPTION_KEY loads as v1 when GATEWAY_ENCRYPTION_KEYS is unset.
	t.Setenv("GATEWAY_ENCRYPTION_KEYS_FILE", "")
	os.Unsetenv("GATEWAY_ENCRYPTION_KEYS_FILE")
	os.Unsetenv("GATEWAY_ENCRYPTION_KEYS")
	t.Setenv("GATEWAY_ENCRYPTION_KEY", b1)
	c, err = Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(c.EncryptionKey, k1) || c.EncryptionKeys == nil || c.EncryptionKeys.ActiveVersion() != 1 {
		t.Fatalf("fallback v1 failed")
	}

	// 4. Invalid GATEWAY_ENCRYPTION_KEYS fails fast.
	t.Setenv("GATEWAY_ENCRYPTION_KEYS", "bad-spec")
	if _, err := Load(nil); err == nil {
		t.Fatal("accepted invalid GATEWAY_ENCRYPTION_KEYS")
	}
}

func TestLoadUpstreamAllowlist(t *testing.T) {
	t.Setenv("GATEWAY_UPSTREAM_ALLOWLIST", "10.0.0.0/8, agent.internal")
	c, err := Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !c.UpstreamAllowlist.AllowsHost("http://10.1.2.3:8080") || !c.UpstreamAllowlist.AllowsHost("http://AGENT.INTERNAL") {
		t.Fatal("expected parsed allowlist to permit configured targets")
	}

	t.Setenv("GATEWAY_UPSTREAM_ALLOWLIST", "10.0.0.0/99")
	if _, err := Load(nil); err == nil {
		t.Fatal("accepted invalid GATEWAY_UPSTREAM_ALLOWLIST")
	}
}
