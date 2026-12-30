// Package rollup maintains monitoring history outside the dispatch path.
package rollup

import (
	"context"
	_ "embed"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed minute.sql
var minuteSQL string

//go:embed merge.sql
var mergeSQL string

// ProcessBatch replaces affected buckets and acknowledges their notifications
// atomically. It claims up to limit notifications and returns that number. Later
// duplicates of the same minutes are acknowledged too, because the rebuild reads
// facts after claiming. A single writer prevents concurrent replacements of the
// same day.
func ProcessBatch(ctx context.Context, db *pgxpool.Pool, limit int) (int, error) {
	if limit <= 0 {
		return 0, errors.New("rollup: limit must be positive")
	}
	var n int
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(7432105, 5)"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "SET LOCAL TIME ZONE 'Asia/Taipei'"); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM (SELECT id FROM monitoring_rollup_dirty ORDER BY id LIMIT $1) q`, limit).Scan(&n); err != nil || n == 0 {
			return err
		}
		_, err := tx.Exec(ctx, `CREATE TEMP TABLE dirty_minutes ON COMMIT DROP AS
 WITH claimed AS (
 DELETE FROM monitoring_rollup_dirty WHERE (workspace_id,bucket) IN
 (SELECT workspace_id,bucket FROM (SELECT workspace_id,bucket FROM monitoring_rollup_dirty ORDER BY id LIMIT $1) q)
 RETURNING workspace_id,bucket)
 SELECT DISTINCT workspace_id,bucket,bucket+interval '1 minute' AS until FROM claimed`, n)
		if err != nil {
			return err
		}
		return rebuild(ctx, tx)
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

// rebuild replaces the claimed minutes, then the hours and days above them.
func rebuild(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, minuteSQL); err != nil {
		return err
	}
	for _, pair := range [][2]string{{"hour", "minute"}, {"day", "hour"}} {
		if _, err := tx.Exec(ctx, `DELETE FROM monitoring_rollups r USING
 (SELECT DISTINCT workspace_id,date_trunc($1::text,bucket) AS b FROM dirty_minutes) d
 WHERE r.grain=$1 AND r.workspace_id=d.workspace_id AND r.bucket=d.b`, pair[0]); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, mergeSQL, pair[0], pair[1]); err != nil {
			return err
		}
	}
	return nil
}

// Run drains pending batches immediately and waits only when caught up.
func Run(ctx context.Context, db *pgxpool.Pool, limit int, interval time.Duration) error {
	if interval <= 0 {
		return errors.New("rollup: interval must be positive")
	}
	for {
		n, err := ProcessBatch(ctx, db, limit)
		if err != nil {
			return err
		}
		if n == 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(interval):
			}
		}
	}
}

// Rebuild queues every minute intersecting [start,end), including empty buckets
// so that stale history is removed. Submit long ranges one day at a time.
func Rebuild(ctx context.Context, db *pgxpool.Pool, workspace string, start, end time.Time) error {
	if workspace == "" || !start.Before(end) {
		return errors.New("rollup: expected workspace and non-empty range")
	}
	_, err := db.Exec(ctx, `INSERT INTO monitoring_rollup_dirty(workspace_id,bucket)
 SELECT $1,b FROM generate_series(date_trunc('minute',$2::timestamptz),
 $3::timestamptz-interval '1 microsecond',interval '1 minute') b`, workspace, start, end)
	return err
}
