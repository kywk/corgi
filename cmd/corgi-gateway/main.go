package main

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"flag"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	r "github.com/redis/go-redis/v9"
	"github.com/whippet/corgi/internal/artifact"
	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/catalog"
	cp "github.com/whippet/corgi/internal/controlplane"
	"github.com/whippet/corgi/internal/dataplane/a2a"
	"github.com/whippet/corgi/internal/dataplane/a2a/store"
	"github.com/whippet/corgi/internal/dataplane/mcp"
	"github.com/whippet/corgi/internal/events"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/mount"
	"github.com/whippet/corgi/internal/platform/config"
	"github.com/whippet/corgi/internal/platform/crypto"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/platform/redis"
	"github.com/whippet/corgi/internal/platform/telemetry"
	"github.com/whippet/corgi/internal/protocol"
	"github.com/whippet/corgi/internal/scheduler"
	"github.com/whippet/corgi/internal/scheduler/dispatch"
	"github.com/whippet/corgi/internal/scheduler/outbound"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"golang.org/x/sync/errgroup"
)

func main() {
	slog.SetDefault(telemetry.NewLogger(os.Stderr, slog.LevelInfo))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		slog.Error("gateway stopped", "error", err)
		os.Exit(1)
	}
}

type gateway struct {
	cfg         config.Config
	pool        *pgxpool.Pool
	redis       r.UniversalClient
	ids         *identity.Store
	catalog     catalog.Store
	engine      *scheduler.Engine
	billing     *billing.Store
	events      events.Store
	objects     artifact.Objects
	secrets     eventSecrets
	keyRing     *crypto.KeyRing
	allowlist   httpkit.UpstreamAllowlist
	hub         *outbound.Hub
	dispatchSvc *dispatch.Service
	public      string
}

func run(ctx context.Context, args []string) error {
	// Parse the same environment as start, before tracing, storage or listeners.
	if len(args) == 1 && args[0] == "check-config" {
		if _, err := loadRuntimeConfig(nil); err != nil {
			return errors.New("invalid Gateway configuration or unreadable configuration file")
		}
		if len(config.Unknown(os.Environ())) != 0 {
			return errors.New("unknown GATEWAY_ variable")
		}
		return nil
	}
	if len(args) > 0 && args[0] == "create-admin" {
		return createAdmin(ctx, args[1:], os.Stdout)
	}
	c, err := loadRuntimeConfig(args)
	if err != nil {
		return err
	}
	slog.SetDefault(telemetry.NewLogger(os.Stderr, c.LogLevel))
	for _, name := range config.Unknown(os.Environ()) {
		slog.Warn("unknown environment variable, check the spelling", "name", name)
	}
	g, dStore, cleanup, err := initGateway(ctx, c)
	if err != nil {
		return err
	}
	defer cleanup()
	return runWorkers(ctx, c.Mode, g, dStore)
}

func loadRuntimeConfig(args []string) (config.Config, error) {
	c, err := config.Load(args)
	if err != nil {
		return c, err
	}
	var missing []error
	for name, present := range map[string]bool{
		"GATEWAY_DATABASE_URL, or GATEWAY_DATABASE_HOST with NAME and USER,": c.Database.URL != "",
		"GATEWAY_REDIS_ADDRS":    len(c.Redis.Addrs) > 0,
		"GATEWAY_ENCRYPTION_KEY": len(c.EncryptionKey) == 32,
		"GATEWAY_SIGNING_SEED":   len(c.SigningSeed) == ed25519.SeedSize,
	} {
		if !present {
			missing = append(missing, errors.New(name+" is required"))
		}
	}
	return c, errors.Join(missing...)
}

func initGateway(ctx context.Context, c config.Config) (gateway, dispatch.Store, func(), error) {
	var closers []func()
	cleanup := func() {
		for i := len(closers) - 1; i >= 0; i-- {
			closers[i]()
		}
	}
	provider := telemetry.InitTracing()
	closers = append(closers, func() {
		deadline, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = provider.Shutdown(deadline)
	})
	pool, err := database.Open(ctx, c.Database.URL, c.Database.Tune)
	if err != nil {
		cleanup()
		return gateway{}, nil, nil, err
	}
	closers = append(closers, pool.Close)
	client := redis.New(c.Redis.UniversalOptions)
	closers = append(closers, func() { _ = client.Close() })
	if err = client.Ping(ctx).Err(); err != nil {
		cleanup()
		return gateway{}, nil, nil, err
	}
	g, dStore, err := buildGatewayStores(ctx, c, pool, client, &closers)
	if err != nil {
		cleanup()
		return gateway{}, nil, nil, err
	}
	return g, dStore, cleanup, nil
}

func buildGatewayStores(ctx context.Context, c config.Config, pool *pgxpool.Pool, client r.UniversalClient, closers *[]func()) (gateway, dispatch.Store, error) {
	bills, err := billing.New(pool, c.EncryptionKey)
	if err != nil {
		return gateway{}, nil, err
	}
	keys := redis.Keys{Prefix: c.Redis.KeyPrefix}
	engine := &scheduler.Engine{
		DB: pool, Sessions: redis.Sessions{Client: client, Keys: keys},
		Key: ed25519.NewKeyFromSeed(c.SigningSeed), KeyID: c.KeyID, TaskTimeout: c.Tasks.Timeout,
		Mounts: executionMounts,
	}
	ids := identity.New(pool)
	ids.SessionTTL = c.Admin.SessionTTL
	g := gateway{
		cfg: c, pool: pool, redis: client, ids: ids, catalog: catalog.Store{Pool: pool},
		events: events.Store{Pool: pool, Timeout: c.Tasks.EventTimeout}, secrets: c.EncryptionKey, keyRing: c.EncryptionKeys,
		allowlist: c.UpstreamAllowlist, engine: engine, billing: bills, public: c.HTTP.PublicURL,
	}
	if err := openGatewayObjects(ctx, &g, closers); err != nil {
		return gateway{}, nil, err
	}
	hub, err := outbound.NewHub(outbound.HubConfig{
		Redis: client, Keys: keys, Engine: engine, Catalog: g.catalog, Billing: bills, Objects: g.objects, DB: pool,
		SessionTTL: c.Tasks.SessionTTL, HeartbeatInterval: c.Tasks.Heartbeat, AttemptLease: c.Tasks.Lease, PollTimeout: c.Tasks.PollTimeout,
	})
	if err != nil {
		return gateway{}, nil, err
	}
	dStore := dispatch.NewStore(pool)
	dSvc, err := dispatch.NewService(dispatch.Config{
		Store: dStore, Engine: engine, Outbound: hub, Billing: bills,
		Direct: newDirectRunner(g.keyRing, g.allowlist, c.Tasks.UpstreamTimeout), Redis: client, Keys: keys, TaskTimeout: engine.TaskTimeout,
	})
	if err != nil {
		return gateway{}, nil, err
	}
	hub.OnDispatchRoster, hub.OnManagerRequest = dSvc.HandleRoster, dSvc.HandleManagerRequest
	g.hub, g.dispatchSvc = hub, dSvc
	return g, dStore, nil
}

// executionMounts connects the scheduler to the mounts of the reviewed version.
func executionMounts(ctx context.Context, tx pgx.Tx, run scheduler.Execution) ([]mount.Resource, error) {
	return catalog.PinnedMounts(ctx, tx, catalog.Member{
		Scope: catalog.Scope{WorkspaceID: run.WorkspaceID, ProjectID: run.PublicationProjectID}, Alias: run.Alias, Revision: run.Revision, AgentID: run.AgentID,
	})
}

func openGatewayObjects(ctx context.Context, g *gateway, closers *[]func()) error {
	c := g.cfg.Storage
	if g.cfg.Mode == config.Worker || c.Bucket == "" && c.Endpoint == "" && c.LocalDir == "" {
		return nil
	}
	sc := artifact.StorageConfig{Bucket: c.Bucket, Endpoint: c.Endpoint, Region: c.Region, LocalDir: c.LocalDir, Development: c.Development}
	objs, err := artifact.OpenStorage(ctx, sc)
	if err != nil {
		return err
	}
	g.objects = objs
	if closer, ok := objs.(io.Closer); ok {
		*closers = append(*closers, func() { _ = closer.Close() })
	}
	return nil
}

func runWorkers(ctx context.Context, mode config.Mode, g gateway, dStore dispatch.Store) error {
	h, err := g.handler(mode)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", g.cfg.HTTP.Listen)
	if err != nil {
		return err
	}
	group, work := errgroup.WithContext(ctx)
	group.Go(func() error { return serve(work, ln, h, g.cfg.HTTP) })
	if mode == config.ControlPlane || mode == config.All || mode == config.Worker {
		group.Go(func() error { return g.hub.Run(work) })
	}
	if mode == config.Worker || mode == config.All {
		group.Go(func() error { return g.runMonitoring(work, 5*time.Second) })
		reaper := newExpiryReaper(g, dStore)
		group.Go(func() error { return reaper.Run(work) })
		group.Go(func() error { return g.events.Run(work, g.cfg.Tasks.EventWorkers, g.secrets.resolve) })
		if checkCards := g.cfg.Tasks.CardCheck; checkCards > 0 {
			group.Go(func() error { return g.watchCards(work, checkCards) })
		}
	}
	slog.Info("gateway started", "mode", mode)
	err = group.Wait()
	if ctx.Err() != nil && errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func newExpiryReaper(g gateway, dStore dispatch.Store) scheduler.ExpiryReaper {
	return scheduler.ExpiryReaper{
		Engine: g.engine, Interval: time.Second,
		OnReap: func(rCtx context.Context, rt scheduler.ReapedTask) {
			if rt.AgentID != "" && rt.AttemptID != "" {
				agent := scheduler.AgentKey{WorkspaceID: rt.WorkspaceID, ProjectID: rt.PublicationProjectID, AgentID: rt.AgentID}
				_ = g.hub.ReleaseAttempt(rCtx, rt.TaskKey, agent, rt.AttemptID)
			}
			if rt.Status == scheduler.Failed {
				if openRes, err := dStore.ListOpenReservations(rCtx, rt.TaskKey); err == nil {
					for _, res := range openRes {
						_ = g.billing.Release(rCtx, res)
					}
				}
			}
		},
	}
}

func serve(ctx context.Context, ln net.Listener, h http.Handler, c config.HTTP) error {
	server := &http.Server{Handler: h, ReadHeaderTimeout: c.ReadHeaderTimeout, IdleTimeout: c.IdleTimeout}
	done := make(chan error, 1)
	go func() { done <- server.Serve(ln) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		deadline, cancel := context.WithTimeout(context.Background(), c.Stop)
		defer cancel()
		if err := server.Shutdown(deadline); err != nil {
			_ = server.Close()
			return err
		}
		return nil
	}
}

func (g gateway) handler(mode config.Mode) (http.Handler, error) {
	mux := http.NewServeMux()
	g.mountHealth(mux)
	if mode == config.All || mode == config.ControlPlane {
		if err := g.mountControlPlane(mux); err != nil {
			return nil, err
		}
	}
	if mode == config.All || mode == config.DataPlane {
		if err := g.mountDataPlane(mux); err != nil {
			return nil, err
		}
	}
	return wrapRequestContext(mux), nil
}

// writeTimeout has a fallback for a gateway assembled without configuration.
func (g gateway) writeTimeout() time.Duration {
	return cmp.Or(g.cfg.HTTP.WriteTimeout, 75*time.Second)
}

func (g gateway) mountControlPlane(mux *http.ServeMux) error {
	c, err := g.control()
	if err != nil {
		return err
	}
	if g.hub != nil {
		mux.HandleFunc("/v1/upstream/outbound/connect", g.hub.HandleWS)
		mux.HandleFunc("/v1/upstream/outbound/poll", g.hub.HandlePoll)
		mux.HandleFunc("/v1/upstream/outbound/send", g.hub.HandleSend)
	}
	mux.Handle("/", httpkit.WriteDeadline(g.writeTimeout(), cp.New(c)))
	return nil
}

func (g gateway) mountDataPlane(mux *http.ServeMux) error {
	d := a2a.Dispatcher{
		Identity: g.ids, Catalog: g.catalog, Scheduler: g.engine, Billing: g.billing,
		KeyRing: g.keyRing, Allowlist: g.allowlist, UpstreamTimeout: g.cfg.Tasks.UpstreamTimeout,
		Open: func(_ context.Context, c a2a.Caller) (a2a.Repository, error) {
			return store.Tasks{
				Issue: g.secrets.issue, Pool: g.pool, Redis: g.redis, Keys: redis.Keys{Prefix: g.cfg.Redis.KeyPrefix}, Caller: c,
				ReceiptKey: g.engine.Key.Public().(ed25519.PublicKey), ReceiptSigner: g.engine.Key,
				KeyID: g.engine.KeyID, Objects: g.objects,
			}, nil
		},
	}
	if g.hub != nil {
		d.NotifyCancel = g.hub.CancelTask
		d.Outbound = outboundDispatcherAdapter{hub: g.hub}
		d.Events = outboundEventsAdapter{hub: g.hub}
	}
	bind := func(r *http.Request, project string) (a2a.Session, error) {
		w, err := g.ids.KeyWorkspace(r.Context(), bearerToken(r))
		if err != nil {
			return a2a.Session{}, protocol.ErrAuth
		}
		return d.APIKey(w)(r, project)
	}
	if g.dispatchSvc != nil {
		bind = a2a.WrapBindCancelCascade(bind, func(req *http.Request) string {
			w, _ := g.ids.KeyWorkspace(req.Context(), bearerToken(req))
			return w
		}, g.dispatchSvc)
	}
	h, err := a2a.Handler(bind, g.public, g.engine.KeyID, g.engine.Key)
	if err != nil {
		return err
	}
	a2a.Mount(mux, httpkit.WriteDeadline(g.writeTimeout(), h))
	mux.Handle("/v1/projects/{projectId}/mcp", mcp.Handler(bind))
	return nil
}

func wrapRequestContext(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := rand.Text()
		w.Header().Set("X-Request-ID", id)
		parent := otel.GetTextMapPropagator().Extract(r.Context(), propagation.HeaderCarrier(r.Header))
		ctx, span := otel.Tracer("corgi-gateway").Start(telemetry.WithRequestID(parent, id), r.Method)
		defer span.End()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
