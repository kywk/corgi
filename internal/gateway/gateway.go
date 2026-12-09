// Package gateway runs the Corgi HTTP API with a host-owned database.
package gateway

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "github.com/lib/pq"
)

type Role string

const (
	RolePlatformAdmin Role = "platform_admin"
	RoleProjectAdmin  Role = "project_admin"
	RoleProject       Role = "project"
	roleNode          Role = "node"
)

// Identity is an assertion from a trusted host's authentication layer.
type Identity struct {
	Role         Role
	ProjectID    string
	WorkspaceIDs []string
	UserID       string
}

// IdentityProvider returns an empty identity to defer to Gateway credentials.
type IdentityProvider func(*http.Request) (Identity, error)

// defaultDBMaxOpenConns sizes the pool for the capacity baseline: 4,000 idle
// sessions plus request traffic on one instance.
const defaultDBMaxOpenConns = 40

type Config struct {
	DatabaseURL       string
	AdminToken        string
	EncryptionKey     []byte
	AdminOrigin       string
	Identity          IdentityProvider
	A2A               *A2AConfig
	HeartbeatInterval time.Duration
	LeaseTTL          time.Duration
	// DBMaxOpenConns is GATEWAY_DB_MAX_OPEN_CONNS, the PostgreSQL pool size of
	// one instance (default 40; range 4 to 500).
	DBMaxOpenConns int
	// Sessions tunes the outbound session transport; zero values use defaults.
	Sessions SessionConfig
	// ModelCallTimeout is GATEWAY_MODEL_CALL_TIMEOUT: the deadline of every model
	// call, whatever the Provider kind. Zero means 300 seconds; the range is 10 to 3600 seconds.
	ModelCallTimeout time.Duration
}

const (
	defaultModelCallTimeout = 300 * time.Second
	minModelCallTimeout     = 10 * time.Second
	maxModelCallTimeout     = 3600 * time.Second
)

// AdminConfig enables enterprise authentication alongside the v1 Config.
type AdminConfig struct {
	BasePath         string                `json:"base_path,omitempty"`
	Identity         AdminIdentityProvider `json:"-"`
	OIDC             *OIDCConfig           `json:"oidc,omitempty"`
	BootstrapTokens  []BootstrapToken      `json:"bootstrap_tokens,omitempty"`
	EmergencyTokens  map[string]string     `json:"emergency_tokens,omitempty"`
	EvaluationScopes []Scope               `json:"evaluation_scopes,omitempty"`

	// Enable only after every entry point and worker gate can honor enforced Projects.
	AgentResourcePolicyEnforcementEnabled bool                              `json:"agent_resource_policy_enforcement_enabled,omitempty"`
	AgentResourcePolicyHostApprovals      []AgentResourcePolicyHostApproval `json:"agent_resource_policy_host_approvals,omitempty"`
	RudySandboxTestSites                  []RudySandboxTestSite             `json:"rudy_sandbox_test_sites,omitempty"`
}

type Gateway struct {
	// sessionExpireAt is the last unix-nano time a session request ran the
	// lease expiry pass; see sessionExpireDue.
	sessionExpireAt  atomic.Int64
	db               *sql.DB
	mux              *http.ServeMux
	cipher           cipher.AEAD
	adminOrigin      string
	identity         IdentityProvider
	adminIdentity    AdminIdentityProvider
	adminBasePath    string
	workbenchScopes  bool
	bootstrap        []bootstrapCredential
	oidc             *oidcLogin
	a2a              *a2aAgent
	heartbeat        time.Duration
	leaseTTL         time.Duration
	clock            func() time.Time
	modelHTTP        *http.Client
	evaluationScopes []Scope
	stop             context.CancelFunc
	background       sync.WaitGroup
	metrics          *gatewayMetrics
	keyRateLimits    *keyRateLimiter
	sessions         *sessionTransport
	modelCallTimeout time.Duration
	runCtx           context.Context

	workbenchDispatch workbenchDispatchSource

	agentResourcePolicyEnforcementEnabled bool
	resourcePolicyHosts                   map[resourcePolicyHostKey][]string
	sandboxTestSites                      map[sandboxTestSiteKey]sandboxTestSite
	sandboxTicketHTTP                     *http.Client
}

// defaultLeaseTTL is the lease and session time-to-live when Config.LeaseTTL is zero.
const defaultLeaseTTL = 60 * time.Second

//go:embed migrations/*.sql
var migrations embed.FS

// Open migrates the configured database and starts lease expiration.
func Open(ctx context.Context, cfg Config) (*Gateway, error) {
	return OpenWithAdmin(ctx, cfg, AdminConfig{})
}

// OpenWithAdmin adds enterprise authentication while accepting the v1 Config.
func OpenWithAdmin(ctx context.Context, cfg Config, admin AdminConfig) (*Gateway, error) {
	return open(ctx, cfg, admin, false, nil)
}

// OpenWithMetrics enables collection for the separately mounted MetricsHandler.
func OpenWithMetrics(ctx context.Context, cfg Config, admin AdminConfig) (*Gateway, error) {
	return open(ctx, cfg, admin, true, nil)
}

// clock optionally supplies transaction time for requests and background work.
// It must support concurrent calls. A nil clock uses the database clock.
func open(ctx context.Context, cfg Config, admin AdminConfig, collectMetrics bool, clock func() time.Time) (*Gateway, error) {
	if cfg.DatabaseURL == "" || len(cfg.EncryptionKey) != 32 {
		return nil, fmt.Errorf("configure a database URL and a 32 byte encryption key")
	}
	var evaluationScopes []Scope
	for _, scope := range admin.EvaluationScopes {
		if !scope.valid() || scope.WorkspaceID == "" {
			return nil, fmt.Errorf("evaluation scopes require a Project and Workspace")
		}
		if !slices.Contains(evaluationScopes, scope) {
			evaluationScopes = append(evaluationScopes, scope)
		}
	}
	policyHosts, err := configureResourcePolicyHosts(admin.AgentResourcePolicyHostApprovals)
	if err != nil {
		return nil, err
	}
	testSites, err := configureSandboxTestSites(admin.RudySandboxTestSites, cfg.EncryptionKey)
	if err != nil {
		return nil, err
	}
	if cfg.AdminToken == "" && cfg.Identity == nil && admin.Identity == nil && admin.OIDC == nil &&
		len(admin.BootstrapTokens) == 0 && len(admin.EmergencyTokens) == 0 {
		return nil, fmt.Errorf("configure admin credentials, OIDC or a host identity provider")
	}
	basePath, adminOrigin, oidc, err := configureOIDC(ctx, admin, cfg.AdminOrigin)
	if err != nil {
		return nil, err
	}
	bootstrap, err := configuredBootstrap(cfg.AdminToken, admin)
	if err != nil {
		return nil, err
	}
	if cfg.AdminOrigin != "" {
		origin, err := url.Parse(cfg.AdminOrigin)
		if err != nil || (origin.Scheme != "http" && origin.Scheme != "https") ||
			origin.Host == "" || origin.User != nil || origin.Path != "" ||
			origin.RawQuery != "" || origin.ForceQuery || origin.Fragment != "" {
			return nil, fmt.Errorf("configure an absolute admin origin without a path")
		}
	}
	if cfg.HeartbeatInterval == 0 {
		cfg.HeartbeatInterval = 10 * time.Second
	}
	if cfg.LeaseTTL == 0 {
		// D5: 60 seconds, so a 25 second long poll stays below LeaseTTL/2 - 5.
		cfg.LeaseTTL = max(defaultLeaseTTL, 3*cfg.HeartbeatInterval)
	}
	// The long poll wait never exceeds 25 seconds.
	if cfg.Sessions.PollWaitMax <= 0 || cfg.Sessions.PollWaitMax > defaultPollWaitMax {
		cfg.Sessions.PollWaitMax = defaultPollWaitMax
	}
	if cfg.HeartbeatInterval < time.Second || cfg.LeaseTTL <= cfg.HeartbeatInterval ||
		cfg.HeartbeatInterval%time.Second != 0 || cfg.LeaseTTL%time.Second != 0 {
		return nil, fmt.Errorf("configure whole-second intervals with a lease longer than the heartbeat")
	}
	if cfg.ModelCallTimeout == 0 {
		cfg.ModelCallTimeout = defaultModelCallTimeout
	}
	if cfg.ModelCallTimeout < minModelCallTimeout || cfg.ModelCallTimeout > maxModelCallTimeout ||
		cfg.ModelCallTimeout%time.Second != 0 {
		return nil, fmt.Errorf("configure a model call timeout of 10 to 3600 whole seconds")
	}
	a2a, err := newA2AAgent(cfg.A2A, cfg.EncryptionKey)
	if err != nil {
		return nil, err
	}

	block, err := aes.NewCipher(cfg.EncryptionKey)
	if err != nil {
		return nil, err
	}
	sealer, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("postgres", cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	maxConns := cfg.DBMaxOpenConns
	if maxConns <= 0 {
		maxConns = defaultDBMaxOpenConns
	}
	db.SetMaxOpenConns(maxConns)
	db.SetMaxIdleConns(maxConns)
	g := &Gateway{
		db: db, cipher: sealer, mux: http.NewServeMux(),
		adminOrigin: adminOrigin, adminBasePath: basePath, identity: cfg.Identity, adminIdentity: admin.Identity,
		bootstrap: bootstrap, oidc: oidc, a2a: a2a,
		heartbeat: cfg.HeartbeatInterval, leaseTTL: cfg.LeaseTTL, clock: clock,
		evaluationScopes:    evaluationScopes,
		resourcePolicyHosts: policyHosts,
		sandboxTestSites:    testSites,
		sandboxTicketHTTP:   newSandboxTicketClient(),
		modelCallTimeout:    cfg.ModelCallTimeout,
		modelHTTP: &http.Client{Timeout: cfg.ModelCallTimeout, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
		agentResourcePolicyEnforcementEnabled: admin.AgentResourcePolicyEnforcementEnabled,
		workbenchDispatch:                     workbenchDispatchOwners{},
	}
	g.sessions = newSessionTransport(cfg.Sessions, cfg.LeaseTTL)
	g.keyRateLimits = newKeyRateLimiter()
	if collectMetrics {
		g.metrics = newGatewayMetrics()
	}
	if err := g.migrate(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize gateway database: %w", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('gateway_workbench_scope_mappings') IS NOT NULL`).Scan(&g.workbenchScopes); err != nil {
		db.Close()
		return nil, fmt.Errorf("check Workbench scope catalog: %w", err)
	}
	if err := g.registerBootstrap(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize gateway admin credentials: %w", err)
	}
	g.routes()
	runCtx, stop := context.WithCancel(context.Background())
	g.stop, g.runCtx = stop, runCtx
	g.background.Add(4)
	go g.sweep(runCtx)
	go g.runEvaluations(runCtx)
	go g.refreshWorkbenchManagers(runCtx)
	go g.sweepProviderCalls(runCtx)
	g.startEventOutlet(runCtx, ctx)
	g.startKeyLifecycleSweep(runCtx)
	g.startKeyHandoverSweep(runCtx)
	g.startKeyReviews(runCtx)
	g.sessions.start(runCtx, &g.background, cfg.DatabaseURL, func(ctx context.Context, n Notification) error {
		return notifyTx(ctx, g.db, n, g.sessions.origin())
	})
	return g, nil
}

func (g *Gateway) Handler() http.Handler { return g }

// AdminBasePath is the configured external prefix without a trailing slash.
func (g *Gateway) AdminBasePath() string { return g.adminBasePath }

func (g *Gateway) Close() error {
	g.sessions.Close()
	g.stop()
	g.background.Wait()
	g.sandboxTicketHTTP.CloseIdleConnections()
	return g.db.Close()
}

func (g *Gateway) transaction(ctx context.Context) (*sql.Tx, time.Time, error) {
	return g.beginTransaction(ctx, ctx.Value(lockFreeKey{}) == nil)
}

// beginTransaction opens a transaction; lock takes the global advisory lock.
func (g *Gateway) beginTransaction(ctx context.Context, lock bool) (*sql.Tx, time.Time, error) {
	tx, err := g.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, time.Time{}, err
	}
	// Serialize lease, quota, and authorization changes across Gateway processes.
	if lock {
		var started time.Time
		if g.metrics != nil {
			started = time.Now()
		}
		_, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(741409, 1)`)
		if g.metrics != nil {
			g.metrics.observeLock(time.Since(started), err)
		}
		if err != nil {
			tx.Rollback()
			return nil, time.Time{}, err
		}
	}
	if g.clock != nil {
		return tx, g.clock().UTC(), nil
	}
	var now time.Time
	if err := tx.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		tx.Rollback()
		return nil, time.Time{}, err
	}
	return tx, now.UTC(), nil
}

func (g *Gateway) migrate(ctx context.Context) error {
	tx, _, err := g.transaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS gateway_schema_migrations (
		version integer PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	files, err := fs.ReadDir(migrations, "migrations")
	if err != nil {
		return err
	}
	for _, file := range files {
		version, err := strconv.Atoi(strings.TrimSuffix(file.Name(), ".sql"))
		if err != nil {
			return err
		}
		var applied bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (
			SELECT 1 FROM gateway_schema_migrations WHERE version=$1)`, version).Scan(&applied); err != nil {
			return err
		}
		if applied {
			continue
		}
		body, err := migrations.ReadFile("migrations/" + file.Name())
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, string(body)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO gateway_schema_migrations(version) VALUES ($1)`, version); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (g *Gateway) sweep(ctx context.Context) {
	defer g.background.Done()
	ticker := time.NewTicker(g.heartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			tx, now, err := g.transaction(ctx)
			if err == nil {
				op := operation{ctx: ctx, tx: tx, now: now, gateway: g}
				err = op.expireWithKeyRotations()
				if err == nil {
					err = op.expireKeyRequests()
				}
				if err == nil {
					err = op.expireRudySandbox()
				}
				if err == nil {
					err = op.observeQueueDuringSweep()
				}
				if err == nil {
					err = op.commit()
				}
				tx.Rollback()
			}
			if err != nil && ctx.Err() == nil {
				log.Print("gateway: lease sweep could not commit")
			}
		}
	}
}
