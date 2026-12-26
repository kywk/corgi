package main

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/whippet/corgi/internal/monitoring/capacity"
	"github.com/whippet/corgi/internal/monitoring/projector"
	"github.com/whippet/corgi/internal/monitoring/rollup"
)

func (g gateway) runMonitoring(ctx context.Context, interval time.Duration) error {
	// Each job owns at most one transaction. Advisory lock waits on other
	// replicas must never borrow connections from dispatch.
	cfg := g.pool.Config()
	cfg.MinConns, cfg.MinIdleConns, cfg.MaxConns = 0, 0, 3
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		slog.Error("monitoring pool unavailable", "error", err)
		return nil
	}
	defer db.Close()

	var workers sync.WaitGroup
	start := func(name string, run func(context.Context) error) {
		workers.Go(func() {
			for ctx.Err() == nil {
				err := run(ctx)
				if err != nil && ctx.Err() == nil {
					slog.Warn("monitoring job failed, retrying", "job", name, "error", err)
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(interval):
				}
			}
		})
	}
	start("projector", func(ctx context.Context) error { return projector.Run(ctx, db, 100, interval) })
	start("rollup", func(ctx context.Context) error { return rollup.Run(ctx, db, 1000, interval) })
	samples := capacity.Store{DB: db, Runtime: g.hub}
	start("capacity", samples.Observe)
	workers.Wait()
	return nil
}
