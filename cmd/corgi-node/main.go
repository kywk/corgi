package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	path := flag.String("config", "node.json", "path to deployment-owned node configuration")
	kind := flag.String("kind", "", "require the configured node kind (manager or worker)")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *path, *kind); err != nil {
		log.Fatal(err)
	}
}
