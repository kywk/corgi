package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/whippet/corgi/internal/connector/session"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: connector config.json")
	}
	b, err := os.ReadFile(os.Args[1])
	var cfg session.Config
	if err != nil || json.Unmarshal(b, &cfg) != nil {
		log.Fatal("invalid connector configuration")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	if err = session.Run(ctx, cfg, tr); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatal("connector session rejected")
	}
}
