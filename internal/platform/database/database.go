package database

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Open checks the schema version before returning. tune adjusts the pool.
func Open(ctx context.Context, dsn string, tune ...func(*pgxpool.Config)) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.MaxConnLifetimeJitter = 2 * time.Minute
	cfg.MaxConnIdleTime = 5 * time.Minute
	cfg.HealthCheckPeriod = 30 * time.Second
	for _, fn := range tune {
		fn(cfg)
	}
	// Transaction pooling cannot rely on prepared statements surviving across transactions.
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := CheckVersion(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// SchemaVersion is the newest migration that this program relies on.
const SchemaVersion = 1

// CheckVersion refuses a schema that is older than the program. A newer schema
// is accepted, because every migration after V1 keeps the previous release
// working. This allows rolling upgrades and a return to the old image.
func CheckVersion(ctx context.Context, pool *pgxpool.Pool) error {
	var applied, failed int
	err := pool.QueryRow(ctx, `SELECT coalesce(max(version::int) FILTER (WHERE success),0), count(*) FILTER (WHERE NOT success)
 FROM flyway_schema_history WHERE version IS NOT NULL`).Scan(&applied, &failed)
	if err != nil {
		return err
	}
	if failed > 0 {
		return errors.New("a Flyway migration failed, repair the schema first")
	}
	if applied < SchemaVersion {
		return fmt.Errorf("the schema is at V%d but this version needs V%d, run Flyway first", applied, SchemaVersion)
	}
	if applied > SchemaVersion {
		slog.Warn("the schema is newer than this version", "schema", applied, "expected", SchemaVersion)
	}
	return nil
}

func WithTx(ctx context.Context, pool *pgxpool.Pool, opts pgx.TxOptions, fn func(pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, pool, opts, fn)
}
