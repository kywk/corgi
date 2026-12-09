package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/lib/pq"
)

type projectKeys struct {
	ProjectID      string   `json:"project_id"`
	ActiveKeyCount int      `json:"active_key_count"`
	KeyIDs         []string `json:"key_ids"`
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Getenv("GATEWAY_DATABASE_URL"), os.Stdout); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, dsn string, out io.Writer) error {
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

	rows, err := tx.QueryContext(ctx, `SELECT project_id,count(*),array_agg(id ORDER BY id)
		FROM gateway_keys
		WHERE purpose='consumer' AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>CURRENT_TIMESTAMP)
		GROUP BY project_id HAVING count(*)>1 ORDER BY project_id`)
	if err != nil {
		return errors.New("could not query active consumer Keys")
	}
	defer rows.Close()

	report := []projectKeys{}
	for rows.Next() {
		var project projectKeys
		if err := rows.Scan(&project.ProjectID, &project.ActiveKeyCount, pq.Array(&project.KeyIDs)); err != nil {
			return errors.New("could not read consumer Key report row")
		}
		report = append(report, project)
	}
	if rows.Err() != nil || tx.Commit() != nil {
		return errors.New("could not complete consumer Key report")
	}
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(report)
}
