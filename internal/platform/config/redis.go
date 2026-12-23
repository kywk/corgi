package config

import (
	"crypto/tls"
	"crypto/x509"
	"os"
	"regexp"

	"github.com/redis/go-redis/v9"
)

type Redis struct {
	redis.UniversalOptions
	// KeyPrefix separates deployments that share one Redis.
	KeyPrefix string
}

var keyPrefix = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

func loadRedis(e *reader) Redis {
	c := Redis{
		KeyPrefix: e.text("GATEWAY_REDIS_KEY_PREFIX", "corgi"),
		UniversalOptions: redis.UniversalOptions{
			Addrs: e.list("GATEWAY_REDIS_ADDRS"), MasterName: e.text("GATEWAY_REDIS_MASTER", ""),
			IsClusterMode: e.flag("GATEWAY_REDIS_CLUSTER"), DB: e.integer("GATEWAY_REDIS_DB", 0, 0, 1023),
			Username: e.text("GATEWAY_REDIS_USERNAME", ""), Password: e.secret("GATEWAY_REDIS_PASSWORD"),
			SentinelUsername: e.text("GATEWAY_REDIS_SENTINEL_USERNAME", ""), SentinelPassword: e.secret("GATEWAY_REDIS_SENTINEL_PASSWORD"),
			PoolSize: e.integer("GATEWAY_REDIS_POOL_SIZE", 0, 1, 10_000),
		},
	}
	if !keyPrefix.MatchString(c.KeyPrefix) {
		e.fail("GATEWAY_REDIS_KEY_PREFIX", "must be 1 to 64 letters, digits, dots, dashes or underscores")
	}
	cluster := c.IsClusterMode || c.MasterName == "" && len(c.Addrs) > 1
	if cluster && c.DB != 0 {
		e.fail("GATEWAY_REDIS_DB", "must be 0 in cluster mode, use GATEWAY_REDIS_KEY_PREFIX instead")
	}
	c.TLSConfig = loadRedisTLS(e)
	return c
}

func loadRedisTLS(e *reader) *tls.Config {
	enabled, roots := e.flag("GATEWAY_REDIS_TLS"), e.certificates("GATEWAY_REDIS_TLS_CA_FILE")
	if !enabled {
		return nil
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}
}

// certificates returns nil when the variable is unset, which means the system
// certificates.
func (e *reader) certificates(name string) *x509.CertPool {
	path := e.text(name, "")
	if path == "" {
		return nil
	}
	pem, err := os.ReadFile(path)
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(pem) {
		e.fail(name, "must be a readable PEM file with certificates")
	}
	return roots
}
