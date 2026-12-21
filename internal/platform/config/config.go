package config

import (
	"encoding/base64"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/whippet/corgi/internal/platform/crypto"
	"github.com/whippet/corgi/internal/platform/httpkit"
)

type Mode string

const (
	All          Mode = "all"
	ControlPlane Mode = "control-plane"
	DataPlane    Mode = "data-plane"
	Worker       Mode = "worker"
)

type Config struct {
	Mode                                         Mode
	DatabaseURL                                  string
	EncryptionKey                                []byte
	EncryptionKeys                               *crypto.KeyRing
	UpstreamAllowlist                            httpkit.UpstreamAllowlist
	RedisAddrs                                   []string
	RedisMaster, RedisPassword, SentinelPassword string
}

// Secret reads a text secret. An explicit file takes precedence and never falls back.
func Secret(name string) (string, error) {
	path, set := os.LookupEnv(name + "_FILE")
	if !set {
		return os.Getenv(name), nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("%s_FILE: %w", name, err)
	}
	value := strings.TrimRight(string(b), "\r\n")
	if value == "" {
		return "", fmt.Errorf("%s_FILE is empty", name)
	}
	return value, nil
}

// Load parses arguments without argv[0]. Required services depend on the caller.
func Load(args []string) (Config, error) {
	mode, err := parseMode(args)
	if err != nil {
		return Config{}, err
	}
	c := Config{Mode: mode}
	if err := loadSecrets(&c); err != nil {
		return Config{}, err
	}
	if err := loadEncryption(&c); err != nil {
		return Config{}, err
	}
	if err := loadRedis(&c); err != nil {
		return Config{}, err
	}
	allowlist, err := httpkit.ParseUpstreamAllowlist(os.Getenv("GATEWAY_UPSTREAM_ALLOWLIST"))
	if err != nil {
		return Config{}, fmt.Errorf("GATEWAY_UPSTREAM_ALLOWLIST: %w", err)
	}
	c.UpstreamAllowlist = allowlist
	return c, nil
}

func parseMode(args []string) (Mode, error) {
	fs := flag.NewFlagSet("gateway", flag.ContinueOnError)
	mode := fs.String("mode", string(All), "all|control-plane|data-plane|worker")
	if err := fs.Parse(args); err != nil {
		return "", err
	}
	if fs.NArg() != 0 {
		return "", fmt.Errorf("unexpected positional arguments")
	}
	m := Mode(*mode)
	switch m {
	case All, ControlPlane, DataPlane, Worker:
		return m, nil
	default:
		return "", fmt.Errorf("invalid mode %q", *mode)
	}
}

func loadSecrets(c *Config) error {
	for name, dst := range map[string]*string{
		"GATEWAY_DATABASE_URL":            &c.DatabaseURL,
		"GATEWAY_REDIS_PASSWORD":          &c.RedisPassword,
		"GATEWAY_REDIS_SENTINEL_PASSWORD": &c.SentinelPassword,
	} {
		v, err := Secret(name)
		if err != nil {
			return err
		}
		*dst = v
	}
	return nil
}

func loadEncryption(c *Config) error {
	keysSpec, err := Secret("GATEWAY_ENCRYPTION_KEYS")
	if err != nil {
		return err
	}
	key, err := Secret("GATEWAY_ENCRYPTION_KEY")
	if err != nil {
		return err
	}
	if key != "" {
		decoded, err := base64.StdEncoding.DecodeString(key)
		if err != nil || len(decoded) != 32 {
			return fmt.Errorf("GATEWAY_ENCRYPTION_KEY must encode 32 bytes in base64")
		}
		c.EncryptionKey = decoded
	}
	if keysSpec != "" {
		kr, err := crypto.ParseKeyRing(keysSpec)
		if err != nil {
			return fmt.Errorf("GATEWAY_ENCRYPTION_KEYS: %w", err)
		}
		c.EncryptionKeys = kr
		if len(c.EncryptionKey) == 0 {
			c.EncryptionKey = kr.ActiveKey()
		}
		return nil
	}
	if len(c.EncryptionKey) == 32 {
		kr, err := crypto.NewKeyRing(1, map[int][]byte{1: c.EncryptionKey})
		if err != nil {
			return err
		}
		c.EncryptionKeys = kr
	}
	return nil
}

func loadRedis(c *Config) error {
	c.RedisMaster = os.Getenv("GATEWAY_REDIS_MASTER")
	addrs := os.Getenv("GATEWAY_REDIS_ADDRS")
	if addrs == "" {
		return nil
	}
	for addr := range strings.SplitSeq(addrs, ",") {
		addr = strings.TrimSpace(addr)
		if addr == "" {
			return fmt.Errorf("empty Redis address")
		}
		c.RedisAddrs = append(c.RedisAddrs, addr)
	}
	return nil
}
