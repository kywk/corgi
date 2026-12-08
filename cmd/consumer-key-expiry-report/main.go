package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "github.com/lib/pq"
)

type keyExpiry struct {
	ProjectID        string    `json:"project_id"`
	KeyID            string    `json:"key_id"`
	CreatedAt        time.Time `json:"created_at"`
	PlannedExpiresAt time.Time `json:"planned_expires_at"`
}

func main() {
	planned := flag.String("deployment-at", "", "planned migration time in RFC3339 (default: current database time)")
	flag.Parse()
	if flag.NArg() != 0 {
		log.Fatal("unexpected report argument")
	}
	var deploymentAt *time.Time
	if *planned != "" {
		at, err := time.Parse(time.RFC3339, *planned)
		if err != nil {
			log.Fatal("deployment-at must be an RFC3339 timestamp")
		}
		deploymentAt = &at
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Getenv("GATEWAY_DATABASE_URL"), deploymentAt, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, dsn string, deploymentAt *time.Time, out io.Writer) error {
	if dsn == "" {
		return errors.New("set GATEWAY_DATABASE_URL")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return errors.New("could not configure report database")
	}
	defer db.Close()

	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return errors.New("could not start read-only report transaction")
	}
	defer tx.Rollback()

	var days int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(current_setting('gateway.legacy_expiry_backfill_days', true), ''), '90')::integer`).Scan(&days); err != nil || days <= 0 {
		return errors.New("gateway.legacy_expiry_backfill_days must be a positive integer")
	}
	rows, err := tx.QueryContext(ctx, `SELECT project_id, id, created_at,
		COALESCE($1::timestamptz, CURRENT_TIMESTAMP) + $2::integer * INTERVAL '24 hours'
		FROM gateway_keys WHERE revoked_at IS NULL AND expires_at IS NULL
		ORDER BY project_id, id`, deploymentAt, days)
	if err != nil {
		return errors.New("could not query Keys eligible for expiry backfill")
	}
	defer rows.Close()

	report := []keyExpiry{}
	for rows.Next() {
		var item keyExpiry
		if err := rows.Scan(&item.ProjectID, &item.KeyID, &item.CreatedAt, &item.PlannedExpiresAt); err != nil {
			return errors.New("could not read Key expiry report row")
		}
		item.CreatedAt = item.CreatedAt.UTC()
		item.PlannedExpiresAt = item.PlannedExpiresAt.UTC()
		report = append(report, item)
	}
	if rows.Err() != nil || tx.Commit() != nil {
		return errors.New("could not complete Key expiry report")
	}
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(report)
}
