package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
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
	slog.SetDefault(telemetry.NewLogger(os.Stderr))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		slog.Error("gateway stopped", "error", err)
		os.Exit(1)
	}
}

type gateway struct {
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

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func run(ctx context.Context, args []string) error {
	c, seed, err := loadRuntimeConfig(args)
	if err != nil {
		return err
	}
	g, dStore, cleanup, err := initGateway(ctx, c, seed)
	if err != nil {
		return err
	}
	defer cleanup()
	return runWorkers(ctx, c.Mode, g, dStore)
}

func loadRuntimeConfig(args []string) (config.Config, []byte, error) {
	c, err := config.Load(args)
	if err != nil {
		return c, nil, err
	}
	if c.DatabaseURL == "" || len(c.RedisAddrs) == 0 || len(c.EncryptionKey) != 32 {
		return c, nil, errors.New("GATEWAY_DATABASE_URL, GATEWAY_REDIS_ADDRS and GATEWAY_ENCRYPTION_KEY are required")
	}
	raw, err := config.Secret("GATEWAY_SIGNING_SEED")
	if err != nil {
		return c, nil, err
	}
	seed, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(seed) != ed25519.SeedSize {
		return c, nil, errors.New("GATEWAY_SIGNING_SEED must encode 32 bytes in base64")
	}
	return c, seed, nil
}

func initGateway(ctx context.Context, c config.Config, seed []byte) (gateway, dispatch.Store, func(), error) {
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
	pool, err := database.Open(ctx, c.DatabaseURL)
	if err != nil {
		cleanup()
		return gateway{}, nil, nil, err
	}
	closers = append(closers, pool.Close)
	client := redis.New(r.UniversalOptions{Addrs: c.RedisAddrs, MasterName: c.RedisMaster, Password: c.RedisPassword, SentinelPassword: c.SentinelPassword})
	closers = append(closers, func() { _ = client.Close() })
	if err = client.Ping(ctx).Err(); err != nil {
		cleanup()
		return gateway{}, nil, nil, err
	}
	g, dStore, err := buildGatewayStores(ctx, c, seed, pool, client, &closers)
	if err != nil {
		cleanup()
		return gateway{}, nil, nil, err
	}
	return g, dStore, cleanup, nil
}

func buildGatewayStores(ctx context.Context, c config.Config, seed []byte, pool *pgxpool.Pool, client r.UniversalClient, closers *[]func()) (gateway, dispatch.Store, error) {
	bills, err := billing.New(pool, c.EncryptionKey)
	if err != nil {
		return gateway{}, nil, err
	}
	engine := &scheduler.Engine{DB: pool, Sessions: redis.Sessions{Client: client}, Key: ed25519.NewKeyFromSeed(seed), KeyID: env("GATEWAY_KEY_ID", "gateway"), TaskTimeout: 30 * time.Minute}
	g := gateway{
		pool: pool, redis: client, ids: identity.New(pool), catalog: catalog.Store{Pool: pool},
		events: events.Store{Pool: pool}, secrets: c.EncryptionKey, keyRing: c.EncryptionKeys,
		allowlist: c.UpstreamAllowlist, engine: engine, billing: bills, public: env("GATEWAY_PUBLIC_URL", "http://localhost:8080"),
	}
	if err := openGatewayObjects(ctx, c.Mode, &g, closers); err != nil {
		return gateway{}, nil, err
	}
	hub, err := outbound.NewHub(outbound.HubConfig{Redis: client, Engine: engine, Catalog: g.catalog, Billing: bills, Objects: g.objects, DB: pool})
	if err != nil {
		return gateway{}, nil, err
	}
	dStore := dispatch.NewStore(pool)
	dSvc, err := dispatch.NewService(dispatch.Config{
		Store: dStore, Engine: engine, Outbound: hub, Billing: bills,
		Direct: directRunner{keyRing: g.keyRing, allowlist: g.allowlist}, Redis: client, TaskTimeout: engine.TaskTimeout,
	})
	if err != nil {
		return gateway{}, nil, err
	}
	hub.OnDispatchRoster, hub.OnManagerRequest = dSvc.HandleRoster, dSvc.HandleManagerRequest
	g.hub, g.dispatchSvc = hub, dSvc
	return g, dStore, nil
}

func openGatewayObjects(ctx context.Context, mode config.Mode, g *gateway, closers *[]func()) error {
	if mode != config.All && mode != config.DataPlane && mode != config.ControlPlane {
		return nil
	}
	sc := artifact.StorageConfig{
		Bucket: os.Getenv("GATEWAY_S3_BUCKET"), Endpoint: os.Getenv("GATEWAY_S3_ENDPOINT"),
		Region: os.Getenv("GATEWAY_S3_REGION"), LocalDir: os.Getenv("GATEWAY_ARTIFACT_DIR"),
		Development: os.Getenv("GATEWAY_DEVELOPMENT") == "true",
	}
	if sc.Bucket == "" && sc.Endpoint == "" && sc.LocalDir == "" {
		return nil
	}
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
	group, work := errgroup.WithContext(ctx)
	if h != nil {
		ln, err := net.Listen("tcp", env("GATEWAY_LISTEN", ":8080"))
		if err != nil {
			return err
		}
		group.Go(func() error { return serve(work, ln, h) })
	}
	if mode == config.ControlPlane || mode == config.All || mode == config.Worker {
		group.Go(func() error { return g.hub.Run(work) })
	}
	if mode == config.Worker || mode == config.All {
		reaper := newExpiryReaper(g, dStore)
		group.Go(func() error { return reaper.Run(work) })
		group.Go(func() error { return g.events.Run(work, 8, g.secrets.resolve) })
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

func serve(ctx context.Context, ln net.Listener, h http.Handler) error {
	server := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	done := make(chan error, 1)
	go func() { done <- server.Serve(ln) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		deadline, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := server.Shutdown(deadline); err != nil {
			_ = server.Close()
			return err
		}
		return nil
	}
}

func (g gateway) handler(mode config.Mode) (http.Handler, error) {
	if mode == config.Worker {
		return nil, nil
	}
	mux := http.NewServeMux()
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
	mux.Handle("/", httpkit.WriteDeadline(75*time.Second, cp.New(c)))
	return nil
}

func (g gateway) mountDataPlane(mux *http.ServeMux) error {
	d := a2a.Dispatcher{
		Identity: g.ids, Catalog: g.catalog, Scheduler: g.engine, Billing: g.billing, Usage: g.billing,
		KeyRing: g.keyRing, Allowlist: g.allowlist,
		Open: func(_ context.Context, c a2a.Caller) (a2a.Repository, error) {
			return store.Tasks{
				Issue: g.secrets.issue, Pool: g.pool, Redis: g.redis, Caller: c,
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
	a2a.Mount(mux, httpkit.WriteDeadline(75*time.Second, h))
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
