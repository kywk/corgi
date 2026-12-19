package config

import (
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
	if err != nil || c.Mode != Worker || c.RedisPassword != "file password" {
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
