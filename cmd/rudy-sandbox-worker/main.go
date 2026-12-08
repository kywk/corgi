// rudy-sandbox-worker executes text drafts with in-memory tool fixtures.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/whippet/corgi/runtime"
)

func main() {
	gatewayURL := flag.String("gateway", "", "Gateway deployment root (without /v1)")
	nodeID := flag.String("node", "", "provisioned dedicated Worker ID")
	flag.Parse()
	client, err := runtime.NewNodeClient(*gatewayURL, *nodeID, os.Getenv("CORGI_SANDBOX_NODE_TOKEN"), nil)
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := runtime.RunRudySandboxWorker(ctx, client); err != nil {
		log.Fatal(err)
	}
}
