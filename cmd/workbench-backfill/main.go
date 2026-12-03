package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/whippet/corgi/internal/gateway"
)

func main() {
	manifest := flag.String("manifest", "", "path to a JSON ownership manifest with a mappings array")
	cutoff := flag.String("as-of", "", "RFC3339 time for the key inventory (default: database time)")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *manifest, *cutoff); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, path, cutoff string) error {
	dsn := os.Getenv("GATEWAY_DATABASE_URL")
	if path == "" || dsn == "" {
		return errors.New("provide -manifest and GATEWAY_DATABASE_URL")
	}
	var asOf time.Time
	if cutoff != "" {
		var err error
		asOf, err = time.Parse(time.RFC3339, cutoff)
		if err != nil {
			return fmt.Errorf("parse -as-of: %w", err)
		}
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	var manifest struct {
		Mappings []gateway.WorkbenchScopeMapping `json:"mappings"`
	}
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&manifest); err != nil {
		return fmt.Errorf("decode ownership manifest: %w", err)
	}
	if manifest.Mappings == nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		return errors.New("manifest must contain one JSON object with a mappings array")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	report, err := gateway.BackfillWorkbenchScopes(ctx, db, manifest.Mappings, asOf)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(report)
}
