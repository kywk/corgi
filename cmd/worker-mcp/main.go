package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	path := flag.String("config", "node.json", "path to the deployment-owned worker configuration")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if code := run(ctx, *path); code != "" {
		fmt.Fprintln(os.Stderr, code)
		os.Exit(1)
	}
}

func run(ctx context.Context, path string) fault {
	cfg, ok := loadConfig(path, os.Getenv)
	if !ok {
		return "invalid_configuration"
	}
	store, state, ok := openJournal(cfg.StateDir, cfg.journalScope())
	if !ok {
		return "state_unavailable"
	}
	defer store.close()
	bridge := newBridge(ctx, cfg, store, state)
	defer bridge.close()
	return serveStdio(ctx, os.Stdin, os.Stdout, bridge)
}
