package store

import (
	"context"
	"errors"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	r "github.com/redis/go-redis/v9"
	"github.com/whippet/corgi/internal/scheduler"
)

// Cut only the local connection under test. Never stop a shared service.
type admissionLink struct {
	offline atomic.Bool
	dialer  net.Dialer
}

func (l *admissionLink) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	if l.offline.Load() {
		return nil, net.ErrClosed
	}
	return l.dialer.DialContext(ctx, network, addr)
}

func TestAdmissionDependencyOutage(t *testing.T) {
	addr := os.Getenv("GATEWAY_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("requires disposable Redis")
	}
	db, s, _ := openDirectStoreTest(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if _, err := db.Exec(ctx, `UPDATE catalog_projects SET rate_limit_rps=100 WHERE project_id='p'`); err != nil {
		t.Fatal(err)
	}
	var cache, pg admissionLink
	s.Redis = r.NewClient(&r.Options{Addr: addr, Dialer: cache.dial, MaxRetries: -1, DialerRetries: 1})
	defer s.Redis.Close()
	cache.offline.Store(true)
	if _, err := s.PrepareInitial(ctx, s.Caller); err == nil {
		t.Fatal("Redis outage bypassed rate limit")
	}
	cache.offline.Store(false)
	start := time.Now()
	check, err := s.PrepareInitial(ctx, s.Caller)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("H7 Redis reconnect through rate check %s", time.Since(start))

	cfg := db.Config()
	cfg.ConnConfig.DialFunc = pg.dial
	pg.offline.Store(true)
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	e := scheduler.Engine{DB: pool, TaskTimeout: time.Minute}
	req := scheduler.InitialSubmission{Admission: check, MessageID: "outage", Input: []byte("{}"), Task: scheduler.Task{
		TaskKey: scheduler.TaskKey{WorkspaceID: "w", ProjectID: "p"}, ClientID: "c", Alias: "d1", Revision: 1,
	}}
	if _, created, err := e.SubmitInitial(ctx, req); !errors.Is(err, net.ErrClosed) || created {
		t.Fatalf("PostgreSQL outage: created=%t error=%v", created, err)
	}
	pg.offline.Store(false)
	start = time.Now()
	task, created, err := e.SubmitInitial(ctx, req)
	if err != nil || !created {
		t.Fatalf("recovery: created=%t error=%v", created, err)
	}
	got, ok, err := s.LookupInitial(ctx, "d1", req.MessageID)
	if err != nil || !ok || got.ID != task.TaskID {
		t.Fatal("peer failed to reconcile after recovery", err)
	}
	t.Logf("H7 PostgreSQL reconnect through peer lookup %s", time.Since(start))
}
