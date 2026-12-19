package config

import (
	"encoding/base64"
	"flag"
	"fmt"
	"os"
	"strings"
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
	var c Config
	fs := flag.NewFlagSet("gateway", flag.ContinueOnError)
	mode := fs.String("mode", string(All), "all|control-plane|data-plane|worker")
	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	if fs.NArg() != 0 {
		return Config{}, fmt.Errorf("unexpected positional arguments")
	}
	c.Mode = Mode(*mode)
	switch c.Mode {
	case All, ControlPlane, DataPlane, Worker:
	default:
		return Config{}, fmt.Errorf("invalid mode %q", *mode)
	}
	var key string
	for name, dst := range map[string]*string{
		"GATEWAY_DATABASE_URL": &c.DatabaseURL, "GATEWAY_ENCRYPTION_KEY": &key,
		"GATEWAY_REDIS_PASSWORD": &c.RedisPassword, "GATEWAY_REDIS_SENTINEL_PASSWORD": &c.SentinelPassword,
	} {
		v, err := Secret(name)
		if err != nil {
			return Config{}, err
		}
		*dst = v
	}
	if key != "" {
		decoded, err := base64.StdEncoding.DecodeString(key)
		if err != nil || len(decoded) != 32 {
			return Config{}, fmt.Errorf("GATEWAY_ENCRYPTION_KEY must encode 32 bytes in base64")
		}
		c.EncryptionKey = decoded
	}
	c.RedisMaster = os.Getenv("GATEWAY_REDIS_MASTER")
	if addrs := os.Getenv("GATEWAY_REDIS_ADDRS"); addrs != "" {
		for addr := range strings.SplitSeq(addrs, ",") {
			addr = strings.TrimSpace(addr)
			if addr == "" {
				return Config{}, fmt.Errorf("empty Redis address")
			}
			c.RedisAddrs = append(c.RedisAddrs, addr)
		}
	}
	return c, nil
}
