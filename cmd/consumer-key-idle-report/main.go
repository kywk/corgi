package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/whippet/corgi/internal/gateway"
)

func main() {
	flag.Usage = func() {
		_, _ = os.Stderr.WriteString("List due Key lifecycle events and suspensions using a read-only GATEWAY_DATABASE_URL.\n")
	}
	flag.Parse()
	if flag.NArg() != 0 {
		log.Fatal("unexpected report argument")
	}
	dsn := os.Getenv("GATEWAY_DATABASE_URL")
	if dsn == "" {
		log.Fatal("set GATEWAY_DATABASE_URL")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		log.Fatal("could not configure Key lifecycle report database")
	}
	defer db.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	items, err := gateway.PreviewKeyLifecycle(ctx, db)
	if err != nil {
		log.Fatal("could not read Key lifecycle report from the migrated database")
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(items); err != nil {
		log.Fatal("could not write Key lifecycle report")
	}
}
