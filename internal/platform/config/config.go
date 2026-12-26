// Package config reads every deployment setting from the environment once, at
// startup. deploy/gateway.env.example documents each variable and its default.
package config

import (
	"crypto/x509"
	"encoding/base64"
	"flag"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"regexp"
	"time"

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
	Mode              Mode
	LogLevel          slog.Level
	Database          Database
	Redis             Redis
	HTTP              HTTP
	Admin             Admin
	Storage           Storage
	Tasks             Tasks
	EncryptionKey     []byte
	EncryptionKeys    *crypto.KeyRing
	SigningSeed       []byte
	KeyID             string
	UpstreamAllowlist httpkit.UpstreamAllowlist
	// SubprojectCreators holds the access clients that may create child projects.
	SubprojectCreators []string
	WorkspaceTimezones map[string]string
}

type HTTP struct {
	Listen, PublicURL                                  string
	ReadHeaderTimeout, WriteTimeout, IdleTimeout, Stop time.Duration
	// TrustedProxies may state the client address in X-Forwarded-For.
	TrustedProxies []netip.Prefix
}

type Admin struct {
	Dir, BasePath, User, Token string
	SessionTTL                 time.Duration
	LDAP                       LDAP
	Login                      Login
}

// Login limits failed logins within a window, by account and by address.
type Login struct {
	AccountLimit, SourceLimit int
	Window                    time.Duration
}

type LDAP struct {
	URL, BaseDN, BindDN, Password string
	// UserAttribute holds the login name, such as uid or sAMAccountName.
	UserAttribute string
	Roots         *x509.CertPool
}

var ldapAttribute = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,63}$`)

type Storage struct {
	Bucket, Endpoint, Region, LocalDir string
	Development                        bool
}

// Tasks holds the timing of dispatch and background work.
type Tasks struct {
	Timeout, Lease, SessionTTL, Heartbeat, PollTimeout time.Duration
	CardCheck                                          time.Duration // Zero turns the check off.
	EventWorkers                                       int
	EventTimeout, UpstreamTimeout, CredentialTTL       time.Duration
}

// Load parses arguments without argv[0]. Required services depend on the caller.
func Load(args []string) (Config, error) {
	e := &reader{lookup: os.LookupEnv}
	c := load(e)
	mode, err := parseMode(args, c.Mode)
	if err != nil {
		return Config{}, err
	}
	c.Mode = mode
	return c, e.err()
}

func load(e *reader) Config {
	c := Config{
		WorkspaceTimezones: e.workspaceTimezones(),
		Mode:               Mode(e.text("GATEWAY_MODE", string(All))), Database: loadDatabase(e), Redis: loadRedis(e),
		HTTP: loadHTTP(e), Admin: loadAdmin(e), Storage: loadStorage(e), Tasks: loadTasks(e),
		KeyID: e.text("GATEWAY_KEY_ID", "gateway"), SubprojectCreators: e.list("GATEWAY_SUBPROJECT_CREATORS"),
	}
	if c.LogLevel.UnmarshalText([]byte(e.text("GATEWAY_LOG_LEVEL", "INFO"))) != nil {
		e.fail("GATEWAY_LOG_LEVEL", "must be DEBUG, INFO, WARN or ERROR")
	}
	loadKeys(e, &c)
	allowlist, err := httpkit.ParseUpstreamAllowlist(e.text("GATEWAY_UPSTREAM_ALLOWLIST", ""))
	if err != nil {
		e.errs = append(e.errs, fmt.Errorf("GATEWAY_UPSTREAM_ALLOWLIST: %w", err))
	}
	c.UpstreamAllowlist = allowlist
	return c
}

func parseMode(args []string, fallback Mode) (Mode, error) {
	fs := flag.NewFlagSet("gateway", flag.ContinueOnError)
	mode := fs.String("mode", string(fallback), "all|control-plane|data-plane|worker, or set GATEWAY_MODE")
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

func loadHTTP(e *reader) HTTP {
	return HTTP{
		Listen: e.text("GATEWAY_LISTEN", ":8080"), PublicURL: e.text("GATEWAY_PUBLIC_URL", "http://localhost:8080"),
		ReadHeaderTimeout: e.duration("GATEWAY_HTTP_READ_HEADER_TIMEOUT", 10*time.Second, time.Second, 5*time.Minute),
		WriteTimeout:      e.duration("GATEWAY_HTTP_WRITE_TIMEOUT", 75*time.Second, 5*time.Second, time.Hour),
		IdleTimeout:       e.duration("GATEWAY_HTTP_IDLE_TIMEOUT", 2*time.Minute, time.Second, time.Hour),
		Stop:              e.duration("GATEWAY_SHUTDOWN_TIMEOUT", 20*time.Second, time.Second, 10*time.Minute),
		TrustedProxies:    e.networks("GATEWAY_TRUSTED_PROXIES"),
	}
}

func loadAdmin(e *reader) Admin {
	c := Admin{
		Dir: e.text("GATEWAY_ADMIN_DIR", ""), BasePath: e.text("GATEWAY_ADMIN_BASE_PATH", "/admin"),
		User: e.text("GATEWAY_ADMIN_USER", ""), Token: e.secret("GATEWAY_ADMIN_TOKEN"),
		SessionTTL: e.duration("GATEWAY_ADMIN_SESSION_TTL", 8*time.Hour, 5*time.Minute, 7*24*time.Hour),
		LDAP: LDAP{
			URL: e.text("GATEWAY_LDAP_URL", ""), BaseDN: e.text("GATEWAY_LDAP_BASE_DN", ""),
			BindDN: e.text("GATEWAY_LDAP_BIND_DN", ""), Password: e.secret("GATEWAY_LDAP_PASSWORD"),
			UserAttribute: e.text("GATEWAY_LDAP_USER_ATTRIBUTE", "uid"), Roots: e.certificates("GATEWAY_LDAP_CA_FILE"),
		},
		Login: Login{
			AccountLimit: e.integer("GATEWAY_LOGIN_ACCOUNT_LIMIT", 10, 1, 1000),
			SourceLimit:  e.integer("GATEWAY_LOGIN_SOURCE_LIMIT", 50, 1, 100_000),
			Window:       e.duration("GATEWAY_LOGIN_WINDOW", 15*time.Minute, time.Minute, 24*time.Hour),
		},
	}
	if !ldapAttribute.MatchString(c.LDAP.UserAttribute) {
		e.fail("GATEWAY_LDAP_USER_ATTRIBUTE", "must be an attribute name such as uid or sAMAccountName")
	}
	return c
}

func loadStorage(e *reader) Storage {
	return Storage{
		Bucket: e.text("GATEWAY_S3_BUCKET", ""), Endpoint: e.text("GATEWAY_S3_ENDPOINT", ""), Region: e.text("GATEWAY_S3_REGION", ""),
		LocalDir: e.text("GATEWAY_ARTIFACT_DIR", ""), Development: e.flag("GATEWAY_DEVELOPMENT"),
	}
}

func loadTasks(e *reader) Tasks {
	t := Tasks{
		Timeout:      e.duration("GATEWAY_TASK_TIMEOUT", 30*time.Minute, time.Minute, 24*time.Hour),
		Lease:        e.duration("GATEWAY_ATTEMPT_LEASE", 3*time.Minute, 30*time.Second, 10*time.Minute),
		SessionTTL:   e.duration("GATEWAY_OUTBOUND_SESSION_TTL", 30*time.Second, 5*time.Second, 10*time.Minute),
		Heartbeat:    e.duration("GATEWAY_OUTBOUND_HEARTBEAT", 10*time.Second, time.Second, 5*time.Minute),
		PollTimeout:  e.duration("GATEWAY_OUTBOUND_POLL_TIMEOUT", 25*time.Second, time.Second, 5*time.Minute),
		CardCheck:    e.duration("GATEWAY_CARD_CHECK_INTERVAL", 15*time.Minute, 0, 30*24*time.Hour),
		EventWorkers: e.integer("GATEWAY_EVENT_WORKERS", 8, 1, 256),
		EventTimeout: e.duration("GATEWAY_EVENT_TIMEOUT", 10*time.Second, time.Second, 25*time.Second),

		UpstreamTimeout: e.duration("GATEWAY_UPSTREAM_TIMEOUT", 30*time.Second, time.Second, 10*time.Minute),
		CredentialTTL:   e.duration("GATEWAY_AGENT_CREDENTIAL_TTL", 365*24*time.Hour, time.Hour, 5*365*24*time.Hour),
	}
	if 2*t.Heartbeat > t.SessionTTL {
		e.fail("GATEWAY_OUTBOUND_SESSION_TTL", "must be at least twice GATEWAY_OUTBOUND_HEARTBEAT")
	}
	if t.CardCheck > 0 && t.CardCheck < time.Minute {
		e.fail("GATEWAY_CARD_CHECK_INTERVAL", "must be 0 or at least 1m")
	}
	return t
}

func loadKeys(e *reader, c *Config) {
	c.EncryptionKey = e.key("GATEWAY_ENCRYPTION_KEY")
	c.SigningSeed = e.key("GATEWAY_SIGNING_SEED")
	spec := e.secret("GATEWAY_ENCRYPTION_KEYS")
	if spec == "" {
		if len(c.EncryptionKey) == 32 {
			c.EncryptionKeys, _ = crypto.NewKeyRing(1, map[int][]byte{1: c.EncryptionKey})
		}
		return
	}
	ring, err := crypto.ParseKeyRing(spec)
	if err != nil {
		e.errs = append(e.errs, fmt.Errorf("GATEWAY_ENCRYPTION_KEYS: %w", err))
		return
	}
	c.EncryptionKeys = ring
	if len(c.EncryptionKey) == 0 {
		c.EncryptionKey = ring.ActiveKey()
	}
}

// key reads 32 bytes in standard Base64.
func (e *reader) key(name string) []byte {
	raw := e.secret(name)
	if raw == "" {
		return nil
	}
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(b) != 32 {
		e.fail(name, "must encode 32 bytes in base64")
		return nil
	}
	return b
}
