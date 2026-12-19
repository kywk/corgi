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
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	r "github.com/redis/go-redis/v9"
	"github.com/whippet/corgi/internal/artifact"
	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/catalog"
	"github.com/whippet/corgi/internal/controlplane"
	"github.com/whippet/corgi/internal/dataplane/a2a"
	"github.com/whippet/corgi/internal/dataplane/a2a/store"
	"github.com/whippet/corgi/internal/dataplane/mcp"
	"github.com/whippet/corgi/internal/events"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/config"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/platform/httpkit"
	"github.com/whippet/corgi/internal/platform/redis"
	"github.com/whippet/corgi/internal/platform/telemetry"
	"github.com/whippet/corgi/internal/protocol"
	"github.com/whippet/corgi/internal/scheduler"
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
	pool    *pgxpool.Pool
	ids     *identity.Store
	catalog catalog.Store
	engine  *scheduler.Engine
	billing *billing.Store
	events  events.Store
	objects artifact.Objects
	secrets eventSecrets
	public  string
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func run(ctx context.Context, args []string) error {
	c, err := config.Load(args)
	if err != nil {
		return err
	}
	if c.DatabaseURL == "" || len(c.RedisAddrs) == 0 || len(c.EncryptionKey) != 32 {
		return errors.New("GATEWAY_DATABASE_URL, GATEWAY_REDIS_ADDRS and GATEWAY_ENCRYPTION_KEY are required")
	}
	raw, err := config.Secret("GATEWAY_SIGNING_SEED")
	if err != nil {
		return err
	}
	seed, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(seed) != ed25519.SeedSize {
		return errors.New("GATEWAY_SIGNING_SEED must encode 32 bytes in base64")
	}
	provider := telemetry.InitTracing()
	defer func() {
		deadline, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = provider.Shutdown(deadline)
	}()
	pool, err := database.Open(ctx, c.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	client := redis.New(r.UniversalOptions{Addrs: c.RedisAddrs, MasterName: c.RedisMaster, Password: c.RedisPassword, SentinelPassword: c.SentinelPassword})
	defer client.Close()
	if err = client.Ping(ctx).Err(); err != nil {
		return err
	}
	bills, err := billing.New(pool, c.EncryptionKey)
	if err != nil {
		return err
	}
	engine := &scheduler.Engine{DB: pool, Sessions: redis.Sessions{Client: client}, Key: ed25519.NewKeyFromSeed(seed), KeyID: env("GATEWAY_KEY_ID", "gateway"), LeaseTTL: 30 * time.Second, TaskTimeout: 30 * time.Minute}
	g := gateway{pool: pool, ids: identity.New(pool), catalog: catalog.Store{Pool: pool}, events: events.Store{Pool: pool}, secrets: c.EncryptionKey, engine: engine, billing: bills, public: env("GATEWAY_PUBLIC_URL", "http://localhost:8080")}
	if c.Mode == config.All || c.Mode == config.DataPlane {
		sc := artifact.StorageConfig{Bucket: os.Getenv("GATEWAY_S3_BUCKET"), Endpoint: os.Getenv("GATEWAY_S3_ENDPOINT"), Region: os.Getenv("GATEWAY_S3_REGION"), LocalDir: os.Getenv("GATEWAY_ARTIFACT_DIR"), Development: os.Getenv("GATEWAY_DEVELOPMENT") == "true"}
		if sc.Bucket != "" || sc.Endpoint != "" || sc.LocalDir != "" {
			g.objects, err = artifact.OpenStorage(ctx, sc)
			if err != nil {
				return err
			}
			if closer, ok := g.objects.(io.Closer); ok {
				defer closer.Close()
			}
		}
	}
	h, err := g.handler(c.Mode)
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
	if c.Mode == config.Worker || c.Mode == config.All {
		reaper := scheduler.ExpiryReaper{Engine: engine, Interval: time.Second}
		group.Go(func() error { return reaper.Run(work) })
		group.Go(func() error { return g.events.Run(work, 8, g.secrets.resolve) })
	}
	slog.Info("gateway started", "mode", c.Mode)
	err = group.Wait()
	if ctx.Err() != nil && errors.Is(err, context.Canceled) {
		return nil
	}
	return err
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
		c, err := g.control()
		if err != nil {
			return nil, err
		}
		control := controlplane.New(c)
		mux.Handle("/", httpkit.WriteDeadline(75*time.Second, control))
		mux.Handle("POST /v1/nodes/{nodeId}/attempts/{attemptId}/model", control)
	}
	if mode == config.All || mode == config.DataPlane {
		endpoints := strings.Fields(os.Getenv("GATEWAY_REMOTE_ENDPOINTS"))
		d := a2a.Dispatcher{Identity: g.ids, Catalog: g.catalog, Scheduler: g.engine, Billing: g.billing, Open: func(_ context.Context, c a2a.Caller) (a2a.Repository, error) {
			return store.Tasks{RemoteEndpoints: endpoints, Issue: g.secrets.issue, Pool: g.pool, Caller: c, ReceiptKey: g.engine.Key.Public().(ed25519.PublicKey), KeyID: g.engine.KeyID, Objects: g.objects}, nil
		}}
		bind := func(r *http.Request, project string) (a2a.Session, error) {
			w, err := g.ids.KeyWorkspace(r.Context(), bearerToken(r))
			if err != nil {
				return a2a.Session{}, protocol.ErrAuth
			}
			return d.APIKey(w)(r, project)
		}
		h, err := a2a.Handler(bind, g.public, g.engine.KeyID, g.engine.Key)
		if err != nil {
			return nil, err
		}
		mux.Handle("/v1/projects/{projectId}/agents/{alias}/{operation...}", httpkit.WriteDeadline(75*time.Second, h))
		mux.Handle("/v1/projects/{projectId}/mcp", mcp.Handler(bind))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := rand.Text()
		w.Header().Set("X-Request-ID", id)
		parent := otel.GetTextMapPropagator().Extract(r.Context(), propagation.HeaderCarrier(r.Header))
		ctx, span := otel.Tracer("corgi-gateway").Start(telemetry.WithRequestID(parent, id), r.Method)
		defer span.End()
		mux.ServeHTTP(w, r.WithContext(ctx))
	}), nil
}
